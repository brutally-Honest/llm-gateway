package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// The bounds of --diffs: one diff, and all the diffs of one answer, in bytes. Variables so that
// tests can lower them.
var (
	filesDiffMax    = 256 << 10
	filesDiffBudget = 4 << 20
)

// filesMaxLimit is the most --limit gives, the API's own bound.
const filesMaxLimit = 500

const filesUsage = "files [<path> [--diffs]] [--since 30d] [--match text] [--limit N] [--config <path>] [--json]"

// runFiles is `gateway files`: the changed files of a range, or one file's history (spec 070).
var runFiles readCmd = filesCommand

func filesCommand(ctx context.Context, d deps) int {
	var (
		sinceText, match string
		limit            int
		diffs            bool
		flags            *flag.FlagSet
		since            time.Time
	)
	x, code, done := startRead(ctx, d, "files", filesUsage, func(f *flag.FlagSet) {
		flags = f
		f.StringVar(&sinceText, "since", "", "whole days (30d) or an RFC 3339 time; the list's default is 30d")
		f.StringVar(&match, "match", "", "only paths holding this text")
		f.IntVar(&limit, "limit", 0, "the most files, or changes of one file")
		f.BoolVar(&diffs, "diffs", false, "with a path: the diff of every change")
	}, func(x *readRun) string {
		given := map[string]bool{}
		flags.Visit(func(f *flag.Flag) { given[f.Name] = true })
		switch {
		case len(x.args) > 1:
			return "one path at most"
		case len(x.args) == 1 && x.args[0] == "":
			return "the path is empty"
		case len(x.args) == 1 && given["match"]:
			return "--match goes with the list, not with a path"
		case len(x.args) == 0 && diffs:
			return "--diffs needs a path"
		case given["limit"] && limit < 1:
			return "--limit must be 1 or more"
		}
		// without --since the list covers 30 days and one file's history all time
		if !given["since"] {
			if len(x.args) == 1 {
				return ""
			}
			sinceText = "30d"
		}
		t, err := parseSince(sinceText, x.clock())
		if err != nil {
			return err.Error()
		}
		since = t
		return ""
	})
	if done {
		return code
	}
	defer x.close()
	if len(x.args) == 1 {
		return fileHistory(ctx, x, x.args[0], since, limit, diffs)
	}
	page, err := x.ui.Files(ctx, ui.FilesQuery{Since: since, Q: match, Limit: limit})
	if err != nil {
		return x.failRead(err)
	}
	return x.write("llm-gateway.files", page, func(w io.Writer) { filesText(w, page) })
}

// fileChangeDoc is one change as `gateway files <path>` writes it: the API's change, who made
// it and, with --diffs, its diff.
type fileChangeDoc struct {
	ui.FileChange
	By   *ui.FileBy `json:"by"`
	Diff string     `json:"diff,omitempty"`
	// DiffTruncated is a diff cut short, or left out for the answer's size.
	DiffTruncated bool `json:"diff_truncated,omitempty"`
	// DiffUnavailable is a change with a diff whose stored content is gone.
	DiffUnavailable bool `json:"diff_unavailable,omitempty"`
}

type fileHistoryDoc struct {
	Path      string          `json:"path"`
	Folder    string          `json:"folder"`
	Name      string          `json:"name"`
	Items     []fileChangeDoc `json:"items"`
	NextAfter *string         `json:"next_after"`
}

func fileHistory(ctx context.Context, x *readRun, path string, since time.Time, limit int, diffs bool) int {
	// a path is taken from the current folder
	path, err := filepath.Abs(path)
	if err != nil {
		return x.fail(readErrUsage, "the path cannot be made absolute: "+err.Error())
	}
	fail := func(err error) int {
		if errors.Is(err, ui.ErrNoFile) {
			return x.fail(readErrNoFile, "no stored change of that path")
		}
		return x.failRead(err)
	}
	h, err := x.ui.FileHistory(ctx, ui.FileHistoryQuery{Path: path, Since: since, Limit: limit})
	if errors.Is(err, ui.ErrNoFile) {
		// stored paths are under resolved folders: a path through a link is asked again
		if real := resolveFolder(path); real != path {
			path = real
			h, err = x.ui.FileHistory(ctx, ui.FileHistoryQuery{Path: path, Since: since, Limit: limit})
		}
	}
	if err != nil {
		return fail(err)
	}
	doc := fileHistoryDoc{Path: h.Path, Folder: h.Folder, Name: h.Name, Items: []fileChangeDoc{}, NextAfter: h.NextAfter}
	ids := make([]int64, 0, len(h.Items))
	for _, c := range h.Items {
		ids = append(ids, c.EffectID)
		doc.Items = append(doc.Items, fileChangeDoc{FileChange: c})
	}
	told := map[int64]ui.FileBy{}
	if len(ids) > 0 {
		by, err := x.ui.FilesBy(ctx, ui.FilesByQuery{Path: path, IDs: ids})
		if err != nil {
			return fail(err)
		}
		for _, b := range by.Items {
			told[b.EffectID] = b
		}
	}
	room := filesDiffBudget
	for i := range doc.Items {
		c := &doc.Items[i]
		id, has := c.EffectID, c.HasDiff
		if b, ok := told[c.EffectID]; ok {
			c.By = &b
			id, has = b.CreditID, b.HasDiff // the diff its line counts are of
		}
		if !diffs || !has {
			continue
		}
		if room <= 0 {
			c.DiffTruncated = true
			continue
		}
		text, truncated, ok, err := x.ui.FileDiff(ctx, id)
		if err != nil {
			return fail(err)
		}
		if !ok {
			c.DiffUnavailable = true
			continue
		}
		if most := min(filesDiffMax, room); len(text) > most {
			text, truncated = cutText(text, most), true
		}
		room -= len(text)
		c.Diff, c.DiffTruncated = text, truncated
	}
	return x.write("llm-gateway.file-history", doc, func(w io.Writer) { historyText(w, doc) })
}

// cutText is the start of s, at most n bytes, ending at a whole line when there is one, else at
// a whole character. It is a copy, so the long text is not kept.
func cutText(s string, n int) string {
	s = s[:n]
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		s = s[:i+1]
	} else {
		for len(s) > 0 {
			if r, size := utf8.DecodeLastRuneInString(s); r != utf8.RuneError || size > 1 {
				break
			}
			s = s[:len(s)-1]
		}
	}
	return strings.Clone(s)
}

// resolveFolder is path with the links of its nearest existing folder resolved and the rest as
// given, so that a deleted file is still found; path itself when nothing resolves.
func resolveFolder(path string) string {
	rest := filepath.Base(path)
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest)
		}
		if dir == filepath.Dir(dir) {
			return path
		}
		rest = filepath.Join(filepath.Base(dir), rest)
	}
}

// printable is stored text as a terminal may show it: control characters, which could drive
// the terminal, are replaced; line ends and tabs stay when lines is set.
func printable(s string, lines bool) string {
	return strings.Map(func(r rune) rune {
		bidi := (r >= 0x202a && r <= 0x202e) || (r >= 0x2066 && r <= 0x2069) // they reorder what is read
		if bidi || unicode.IsControl(r) && (!lines || (r != '\n' && r != '\t')) {
			return unicode.ReplacementChar
		}
		return r
	}, s)
}

// localTime is a stored time as the text output shows it.
func localTime(rfc string) string {
	t, err := time.Parse(time.RFC3339Nano, rfc)
	if err != nil {
		return rfc
	}
	return t.Local().Format("2006-01-02 15:04")
}

func filesText(w io.Writer, page ui.FilesPage) {
	if len(page.Items) == 0 {
		_, _ = fmt.Fprintln(w, "no changed files")
		return
	}
	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(t, "LAST CHANGE\tKIND\tCHANGES\tSEEN IN\tPATH")
	for _, f := range page.Items {
		seen := fmt.Sprintf("%d sessions", f.Sessions)
		if f.Sessions == 1 {
			seen = "1 session"
		}
		_, _ = fmt.Fprintf(t, "%s\t%s\t%d\t%s\t%s\n", localTime(f.LastAt), f.LastChange, f.Changes, seen, printable(f.Path, false))
	}
	_ = t.Flush()
	if page.Total > len(page.Items) && len(page.Items) < filesMaxLimit {
		_, _ = fmt.Fprintf(w, "%d of %d files; --limit shows more (up to 500)\n", len(page.Items), page.Total)
	}
}

var labelWords = map[string]string{
	"only_one": "only one running",
	"several":  "several running",
	"outside":  "outside any tool call",
	"harness":  "harness",
}

// byWords is who made a change, in one line.
func byWords(b *ui.FileBy) string {
	if b == nil {
		return "not recorded"
	}
	var words []string
	if b.Lines {
		words = append(words, fmt.Sprintf("+%d -%d", b.Added, b.Removed))
	}
	switch {
	case b.Tool != nil && b.Agent != nil:
		words = append(words, b.Tool.Name, b.Agent.Name)
	case b.Tool != nil:
		words = append(words, b.Tool.Name, "main agent")
	}
	// only a named tool is a fact: every other label says what it is
	if said := labelWords[b.Label]; said != "" {
		words = append(words, said)
	}
	if b.Turn > 0 {
		words = append(words, fmt.Sprintf("turn %d", b.Turn))
	}
	words = append(words, b.Session.Title, b.Session.ID)
	return printable(strings.Join(words, " | "), false)
}

func historyText(w io.Writer, doc fileHistoryDoc) {
	_, _ = fmt.Fprintln(w, printable(doc.Path, false))
	if len(doc.Items) == 0 {
		_, _ = fmt.Fprintln(w, "no changes in this range")
		return
	}
	for _, c := range doc.Items {
		_, _ = fmt.Fprintf(w, "%s  %-8s  %s\n", localTime(c.At), c.Change, byWords(c.By))
		if c.Diff != "" {
			_, _ = fmt.Fprintln(w, printable(strings.TrimSuffix(c.Diff, "\n"), true))
		}
		switch {
		case c.DiffUnavailable:
			_, _ = fmt.Fprintln(w, "(the diff is not available)")
		case c.DiffTruncated && c.Diff == "":
			_, _ = fmt.Fprintln(w, "(the diff is left out: the output is full)")
		case c.DiffTruncated:
			_, _ = fmt.Fprintln(w, "(the diff is cut short)")
		}
	}
	if doc.NextAfter != nil && len(doc.Items) < filesMaxLimit {
		_, _ = fmt.Fprintln(w, "older changes are not shown; --limit shows more (up to 500)")
	}
}
