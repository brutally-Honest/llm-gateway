package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/effects"
	"github.com/brutally-honest/llm-gateway/internal/export"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// ErrNoSession is returned by SessionView for an id that names no stored session, whether
// it does not parse or parses to a session with neither exchanges nor hook events.
var ErrNoSession = errNoSession

// SessionView builds the view the session page shows, for the session id the UI puts in
// its address and in /api/sessions/{id}/view, from a store reader (spec 051 #26). It is the
// same build the handler runs, minus the memos: the full timeline build, then the session
// view, so a CLI export and the page agree. It reads the store only and keeps nothing.
// incomplete is true when some stored content the view refers to could not be read (a blob
// that is missing, unavailable or failed to read), so the view shows less than the store
// holds.
func SessionView(ctx context.Context, r *store.Reader, rules map[string]ClientRules, skew time.Duration, id string) (v timeline.View, incomplete bool, err error) {
	return sessionViewAt(ctx, r, rules, skew, id, time.Now())
}

// sessionViewAt is SessionView with the clock that decides whether the session is active.
func sessionViewAt(ctx context.Context, r *store.Reader, rules map[string]ClientRules, skew time.Duration, id string, now time.Time) (timeline.View, bool, error) {
	principal, client, key, ok := parseSessionID(id)
	if !ok {
		return timeline.View{}, false, ErrNoSession
	}
	who := sessIdent{principal, client, key}
	ident := store.SessionIdent{Principal: principal, Client: client, Key: key}
	c := r.WithContext(ctx)
	vers, err := c.SessionVersions([]store.SessionIdent{ident})
	if err != nil {
		return timeline.View{}, false, err
	}
	if v := vers[ident]; v.ExCount == 0 && v.HookCount == 0 {
		return timeline.View{}, false, ErrNoSession
	}
	bs, err := buildSession(c, who, rules[client], entryCut)
	if err != nil {
		return timeline.View{}, false, err
	}
	hooks, err := c.HookEvents(principal, client, key)
	if err != nil {
		return timeline.View{}, false, err
	}
	active := isActive(lastActivity(bs, hooks), endOnlyHooks(bs, hooks), now)
	vd := viewDeps{rules: rules, skew: skew}
	v, degraded, partial, err := vd.sessionViewPartial(c, who, bs, hooks, active, "")
	return v, degraded || partial, err
}

// The export's limits. A copy over exportCopyMax is not diffed, and once the diffs written
// so far reach exportDiffBudget every later change is listed without its diff; the export
// says so either way. Variables so tests can lower them.
var (
	exportCopyMax    = 1 << 20
	exportDiffBudget = 4 << 20
)

// ExportFile is a rendered session export, ready to be written or downloaded.
type ExportFile struct {
	Name        string // a safe file name
	ContentType string
	Body        []byte
	// Incomplete is true when some stored content could not be read, so the file shows
	// less than the store holds.
	Incomplete bool
}

// Export renders session id with opts: the one path behind both `gateway export` and
// GET /api/sessions/{id}/export, so the same session and options give the same bytes. It
// returns ErrNoSession for an id that names no session. opts.Format must be valid
// (export.ParseFormat); "" is Markdown.
func Export(ctx context.Context, r *store.Reader, rules map[string]ClientRules, skew time.Duration, id string, opts export.Options) (ExportFile, error) {
	return exportAt(ctx, r, rules, skew, id, opts, time.Now())
}

func exportAt(ctx context.Context, r *store.Reader, rules map[string]ClientRules, skew time.Duration, id string, opts export.Options, now time.Time) (ExportFile, error) {
	format, err := export.ParseFormat(opts.Format)
	if err != nil {
		return ExportFile{}, err
	}
	v, incomplete, err := sessionViewAt(ctx, r, rules, skew, id, now)
	if err != nil {
		return ExportFile{}, err
	}
	var set *export.DiffSet
	if opts.Diffs {
		var gone bool
		used := 0
		if set, gone, err = buildDiffs(r.WithContext(ctx), v, &used); err != nil {
			return ExportFile{}, err
		}
		incomplete = incomplete || gone
	}
	_, client, key, _ := parseSessionID(id) // sessionViewAt accepted it
	return ExportFile{
		Name:        export.FileName(client, key, id, format),
		ContentType: export.ContentType(format),
		Body:        export.Render(v, id, incomplete, set, format),
		Incomplete:  incomplete,
	}, nil
}

// ErrTooManySessions is returned by ExportMany for no id or more than export.MaxSessions
// distinct ids.
var ErrTooManySessions = errors.New("ui: export takes 1 to 20 sessions")

// NoSessionError is ExportMany's error for an id that names no session; it matches
// ErrNoSession under errors.Is. N is the id's place in the deduplicated list, from 1.
type NoSessionError struct{ N int }

func (e NoSessionError) Error() string {
	return fmt.Sprintf("ui: session %d of the export not found", e.N)
}

// Is makes errors.Is(err, ErrNoSession) true.
func (NoSessionError) Is(target error) bool { return target == ErrNoSession }

// DistinctIDs is ids with every repeat after the first dropped, order kept.
func DistinctIDs(ids []string) []string {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

// ExportMany renders several sessions as one file, in the order given with repeats dropped:
// the one path behind GET /api/sessions/export and `gateway export` with several ids. The
// sessions share one diff budget. It returns ErrTooManySessions for no id or more than
// export.MaxSessions, and a NoSessionError (ErrNoSession under errors.Is) for an unknown one.
func ExportMany(ctx context.Context, r *store.Reader, rules map[string]ClientRules, skew time.Duration, ids []string, opts export.Options) (ExportFile, error) {
	return exportManyAt(ctx, r, rules, skew, ids, opts, time.Now())
}

func exportManyAt(ctx context.Context, r *store.Reader, rules map[string]ClientRules, skew time.Duration, ids []string, opts export.Options, now time.Time) (ExportFile, error) {
	format, err := export.ParseFormat(opts.Format)
	if err != nil {
		return ExportFile{}, err
	}
	ids = DistinctIDs(ids)
	if len(ids) == 0 || len(ids) > export.MaxSessions {
		return ExportFile{}, ErrTooManySessions
	}
	items := make([]export.Item, 0, len(ids))
	used := 0
	incomplete := false
	for i, id := range ids {
		v, inc, err := sessionViewAt(ctx, r, rules, skew, id, now)
		if errors.Is(err, ErrNoSession) {
			return ExportFile{}, NoSessionError{N: i + 1}
		}
		if err != nil {
			return ExportFile{}, err
		}
		it := export.Item{ID: id, View: v, Incomplete: inc}
		if opts.Diffs {
			set, gone, err := buildDiffs(r.WithContext(ctx), v, &used)
			if err != nil {
				return ExportFile{}, err
			}
			it.Diffs, it.Incomplete = set, it.Incomplete || gone
		}
		incomplete = incomplete || it.Incomplete
		items = append(items, it)
	}
	return ExportFile{
		Name:        export.ManyFileName(ids, format),
		ContentType: export.ContentType(format),
		Body:        export.RenderMany(items, format),
		Incomplete:  incomplete,
	}, nil
}

// buildDiffs makes one entry for every file change in the view, in the order the view
// lists them; a change that cannot be diffed says why. used is the diff text already
// written by this export, shared by every session in it. gone is true when a stored copy
// could not be read.
func buildDiffs(c *store.CtxReader, v timeline.View, used *int) (set *export.DiffSet, gone bool, err error) {
	set = &export.DiffSet{Items: []export.DiffEntry{}, LimitBytes: exportDiffBudget}
	for _, f := range v.Files.Changed {
		for _, line := range f.Changes {
			path := firstNonEmpty(line.FullPath, line.Path, f.FullPath, f.Path)
			ent := export.DiffEntry{EffectID: line.ID, Path: path, Change: line.Change, At: line.At}
			switch {
			case *used >= exportDiffBudget:
				set.LimitHit = true
				ent.Status, ent.Note = export.StatusLimit, "not shown: the export's diff limit was reached"
			default:
				row, err := c.Effect(line.ID)
				switch {
				case errors.Is(err, store.ErrNotFound):
					gone = true
					ent.Status, ent.Note = export.StatusUnreadable, "the stored record of this change could not be read"
				case err != nil:
					return nil, false, err
				default:
					ent.Change = row.Change
					g, err := fillDiff(c, row, &ent)
					if err != nil {
						return nil, false, err
					}
					gone = gone || g
					*used += len(ent.Diff)
				}
			}
			set.Items = append(set.Items, ent)
		}
	}
	return set, gone, nil
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

// fillDiff sets ent's status, note and diff from the stored copies of one file change.
// It reads a copy only when its size is not known to be over the limit and drops it at
// once when it is.
func fillDiff(c *store.CtxReader, e store.EffectRow, ent *export.DiffEntry) (gone bool, err error) {
	set := func(status, note string) { ent.Status, ent.Note = status, note }
	deleted := e.Change == string(core.FileDeleted)
	created := e.Change == string(core.FileCreated)
	switch {
	case !deleted && e.AfterHash == "":
		set(export.StatusNoCopy, noContentReason(e))
		return false, nil
	case !created && e.BeforeHash == "":
		set(export.StatusNoBefore, "no earlier version is stored, so there is no diff")
		return false, nil
	case !deleted && e.Size > int64(exportCopyMax):
		set(export.StatusTooBig, "a copy of this file is over the export's per-copy limit, so there is no diff")
		return false, nil
	}
	read := func(hash string) (text string, status, note string, err error) {
		if hash == "" {
			return "", "", "", nil
		}
		b, err := c.Content(hash)
		switch {
		case errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrContentUnavailable):
			return "", export.StatusUnreadable, "a stored copy of this file could not be read", nil
		case err != nil:
			return "", "", "", err
		case len(b) > exportCopyMax:
			return "", export.StatusTooBig, "a copy of this file is over the export's per-copy limit, so there is no diff", nil
		case bytes.IndexByte(b, 0) >= 0 || !utf8.Valid(b):
			return "", export.StatusBinary, "a copy of this file is binary, so there is no diff", nil
		}
		return string(b), "", "", nil
	}
	before, st, note, err := read(e.BeforeHash)
	if err != nil {
		return false, err
	}
	if st != "" {
		set(st, note)
		return st == export.StatusUnreadable, nil
	}
	after, st, note, err := read(e.AfterHash)
	if err != nil {
		return false, err
	}
	if st != "" {
		set(st, note)
		return st == export.StatusUnreadable, nil
	}
	ent.Diff, ent.Truncated = effects.Diff(before, after, effects.DiffMaxLines)
	ent.Status = export.StatusOK
	return false, nil
}
