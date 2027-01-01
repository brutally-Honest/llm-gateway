package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/logging"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// pruneUsage is the one usage form of `gateway prune`.
const pruneUsage = "prune --older-than <N>d [--dry-run] [--yes] [--json] [-config <path>]"

// runPrune is `gateway prune` (spec 061): it deletes whole sessions whose last activity is
// older than N days, and the calls, hook events and effects with no session that are older
// by their own time, then the content nothing refers to any more. It shows the plan and asks
// first; --yes skips the question and --dry-run stops after the plan. It opens the store
// like the gateway does, so it runs beside a running gateway: the store's own locking keeps
// both correct.
//
// It never waits for input it cannot get: with no terminal on stdin, or with --json, a real
// run needs --yes and is refused at once without it (round 5, item 4). --json writes one
// JSON document on stdout instead of the text, for a dry run, a real run and every error; its
// schema and the exit codes are in docs/capture.md, section 6.
func runPrune(ctx context.Context, d deps) int {
	boot := logging.Plain(d.errOut(), "gateway prune", "info")
	out := &pruneOutput{w: d.stdout, json: jsonFlagIn(d.args[1:])}

	flags := flag.NewFlagSet("prune", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // the flag package never prints usage text
	configPath := flags.String("config", "", "path to the config file (default ./config.yaml if present)")
	olderThan := flags.String("older-than", "", "delete data older than this many days, for example 30d")
	dryRun := flags.Bool("dry-run", false, "show what would be deleted and change nothing")
	yes := flags.Bool("yes", false, "do not ask before deleting")
	flags.BoolVar(&out.json, "json", out.json, "write one JSON document on stdout instead of text")
	usageErr := func(code string, format string, a ...any) int {
		msg := fmt.Sprintf(format, a...)
		_, _ = fmt.Fprintf(d.errOut(), "gateway prune: %s\n\n", msg)
		printUsage(d.errOut(), pruneUsage)
		return out.fail(exitConfig, code, msg)
	}
	switch err := flags.Parse(d.args[1:]); {
	case errors.Is(err, flag.ErrHelp):
		printUsage(d.stdout, pruneUsage)
		return exitOK
	case err != nil:
		return usageErr(pruneErrUsage, "%v", err)
	case flags.NArg() > 0:
		return usageErr(pruneErrUsage, "unexpected argument %q", flags.Arg(0))
	}
	out.doc.DryRun = *dryRun
	days, ok := parseOlderThan(*olderThan)
	if !ok {
		return usageErr(pruneErrUsage, "--older-than must be a whole number of days from 1 to %d followed by d, for example 30d", store.MaxPruneDays)
	}
	out.doc.Days = days
	// Checked before anything is read or opened, so a script or an agent that forgot --yes
	// changes nothing, learns why at once, and is never left waiting for an answer.
	terminal := d.isTerminal
	if terminal == nil {
		terminal = isTerminalInput
	}
	if !*yes && !*dryRun {
		if out.json {
			return usageErr(pruneErrConfirm, "--json never asks: pass --yes to delete, or --dry-run to see the plan")
		}
		if !terminal(d.stdin) {
			return usageErr(pruneErrConfirm, "stdin is not a terminal, so there is nobody to ask: pass --yes to delete without asking, or --dry-run to see the plan")
		}
	}

	adapters, _ := registered()
	cfg, _, ok := loadConfig(boot, *configPath, d.lookupEnv, adapters)
	if !ok {
		return out.fail(exitConfig, pruneErrConfig, "the config could not be loaded; the reason is on stderr")
	}
	log := logging.Plain(d.errOut(), "gateway prune", cfg.LogLevel)
	dir, ok := captureDir(cfg.Capture, d.lookupEnv, log)
	if !ok {
		return out.fail(exitConfig, pruneErrConfig, "capture.dir is not usable; the reason is on stderr")
	}
	out.doc.Store = dir
	cutoff, err := store.PruneCutoff(time.Now(), days)
	if err != nil {
		return usageErr(pruneErrUsage, "%v", err) // the store's bound is the last word, whatever was parsed
	}
	out.doc.Cutoff = cutoff.UTC().Format(time.RFC3339Nano)
	// store.Open creates the folder and the database, so a missing store is found first:
	// a cleanup never makes a store it has nothing to clean in.
	if _, err := os.Stat(filepath.Join(dir, store.DBName)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			if out.json {
				return out.write(exitOK)
			}
			_, _ = fmt.Fprintf(d.stdout, "nothing to clean up: no store in %s\n", dir)
			return exitOK
		}
		log.Error("prune failed", zap.String("path", dir), zap.String("reason", "cannot read store"), zap.Error(err))
		return out.fail(exitRuntime, pruneErrStore, "cannot read store: "+err.Error())
	}
	out.doc.StoreFound = true

	// A cleanup can run beside the gateway, so it leaves an upgrade to the gateway's start.
	s, err := store.OpenWith(ctx, dir, log, store.OpenOptions{NoUpgrade: true})
	if err != nil {
		log.Error("prune failed", zap.String("path", dir), zap.String("reason", "cannot open store"), zap.Error(err))
		return out.fail(exitRuntime, pruneErrStore, "cannot open store: "+err.Error())
	}
	defer func() { _ = s.Close() }()
	pruner := &ui.Pruner{Store: s, Dir: dir, Log: log}

	plan, err := pruner.Plan(ctx, cutoff)
	if err != nil {
		log.Error("prune failed", zap.String("path", dir), zap.String("reason", "cannot plan"), zap.Error(err))
		return out.fail(exitRuntime, pruneErrPlan, "cannot plan: "+err.Error())
	}
	out.doc.Plan = planJSON(plan)
	// Content normal use queued is not work to offer: the next real cleanup checks it. Only
	// a cleanup that stopped before its end is (review 2, item 2).
	if plan.Sessions+plan.Exchanges+plan.HookEvents+plan.Effects == 0 && !plan.Interrupted {
		if out.json {
			return out.write(exitOK)
		}
		_, _ = fmt.Fprintf(d.stdout, "nothing older than %d days (before %s)\n", days, cutoff.Local().Format(time.RFC3339))
		return exitOK
	}
	if out.json && *dryRun {
		return out.write(exitOK)
	}
	if !out.json {
		printPrunePlan(d.stdout, days, cutoff, plan, *dryRun)
		if *dryRun {
			_, _ = fmt.Fprintln(d.stdout, "dry run: nothing was deleted")
			return exitOK
		}
		if !*yes && !confirmed(d.stdout, d.stdin, "Delete?") {
			_, _ = fmt.Fprintln(d.stdout, "nothing deleted")
			return exitOK
		}
	}

	res, err := pruner.Run(ctx, cutoff, ui.SourceCLI)
	out.doc.Result = resultJSON(res)
	if !out.json {
		printPruneResult(d.stdout, res)
	}
	switch {
	case err == nil:
		return out.write(exitOK)
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		// Every transaction that committed stays; the rest is found again next time.
		msg := "stopped before the end: what is listed above is deleted; run the same command again to finish the rest"
		if !out.json {
			_, _ = fmt.Fprintln(d.stdout, msg)
		}
		return out.fail(exitRuntime, pruneErrInterrupted, "stopped before the end: what result lists is deleted; run the same command again to finish the rest")
	case errors.Is(err, store.ErrOlderWriter):
		if !out.json {
			_, _ = fmt.Fprintln(d.stdout, "stopped: "+err.Error())
		}
		return out.fail(exitRuntime, pruneErrOlderWriter, err.Error())
	case errors.Is(err, store.ErrPruneRunning):
		log.Error("prune failed", zap.String("reason", "a cleanup is already running"))
		return out.fail(exitRuntime, pruneErrRunning, err.Error())
	default:
		log.Error("prune failed", zap.String("path", dir), zap.String("reason", "cleanup stopped on an error; what is listed above is deleted, and the next run finishes the rest"), zap.Error(err))
		return out.fail(exitRuntime, pruneErrFailed, "cleanup stopped on an error; what result lists is deleted, and the next run finishes the rest: "+err.Error())
	}
}

// The error codes of `gateway prune --json` (docs/capture.md, section 6). A code is never
// renamed or reused for another meaning.
const (
	pruneErrUsage       = "usage"                 // a bad flag or --older-than; exit 2
	pruneErrConfirm     = "confirmation_required" // a real run without --yes, with no terminal or with --json; exit 2
	pruneErrConfig      = "config"                // the config or capture.dir is not usable; exit 2
	pruneErrStore       = "store_unreadable"      // the store exists but cannot be read or opened; exit 1
	pruneErrPlan        = "plan_failed"           // counting what would go failed; exit 1
	pruneErrRunning     = "prune_running"         // another cleanup runs on this store; exit 1
	pruneErrOlderWriter = "older_writer"          // an older gateway still writes to this store; exit 1
	pruneErrInterrupted = "interrupted"           // stopped (Ctrl-C, SIGTERM) between two transactions; exit 1
	pruneErrFailed      = "prune_failed"          // the cleanup stopped on an error; exit 1
)

// pruneSchema names the JSON document; pruneSchemaVersion changes only when a field changes
// meaning or goes away. New fields may be added within a version.
const (
	pruneSchema        = "llm-gateway.prune"
	pruneSchemaVersion = 1
)

// pruneDoc is the one JSON document `gateway prune --json` writes on stdout.
type pruneDoc struct {
	Schema     string      `json:"schema"`
	Version    int         `json:"version"`
	DryRun     bool        `json:"dry_run"`
	Days       int         `json:"days,omitempty"`
	Cutoff     string      `json:"cutoff,omitempty"` // RFC 3339, UTC: activity before it goes
	Store      string      `json:"store,omitempty"`  // the capture folder
	StoreFound bool        `json:"store_found"`
	Plan       *pruneJPlan `json:"plan"`   // null until counted
	Result     *pruneJRes  `json:"result"` // null unless a cleanup ran (in part or whole)
	Error      *pruneJErr  `json:"error"`  // null on success
}

type pruneJPlan struct {
	Sessions    int   `json:"sessions"`
	Calls       int   `json:"calls"`
	HookEvents  int   `json:"hook_events"`
	Effects     int   `json:"effects"`
	BlobFiles   int   `json:"blob_files"`
	BlobBytes   int64 `json:"blob_bytes"`
	InlineBytes int64 `json:"inline_bytes"`
	Unindexed   int   `json:"unindexed"`
	Interrupted bool  `json:"interrupted"`
}

type pruneJRes struct {
	Sessions    int   `json:"sessions"`
	Calls       int   `json:"calls"`
	HookEvents  int   `json:"hook_events"`
	Effects     int   `json:"effects"`
	ContentRows int   `json:"content_rows"`
	BlobFiles   int   `json:"blob_files"`
	BlobBytes   int64 `json:"blob_bytes"`
	InlineBytes int64 `json:"inline_bytes"`
	FreeBytes   int64 `json:"free_bytes"`
	DurationMS  int64 `json:"duration_ms"`
}

type pruneJErr struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func planJSON(p store.PrunePlan) *pruneJPlan {
	return &pruneJPlan{Sessions: p.Sessions, Calls: p.Exchanges, HookEvents: p.HookEvents, Effects: p.Effects,
		BlobFiles: p.BlobFiles, BlobBytes: p.BlobBytes, InlineBytes: p.InlineBytes, Unindexed: p.Unindexed, Interrupted: p.Interrupted}
}

func resultJSON(r store.PruneResult) *pruneJRes {
	return &pruneJRes{Sessions: r.Sessions, Calls: r.Exchanges, HookEvents: r.HookEvents, Effects: r.Effects,
		ContentRows: r.Contents, BlobFiles: r.BlobFiles, BlobBytes: r.BlobBytes, InlineBytes: r.InlineBytes,
		FreeBytes: r.FreeBytes, DurationMS: r.Duration.Milliseconds()}
}

// pruneOutput collects the JSON document while the command runs and writes it once, at the
// end, when --json is on; in text mode it writes nothing.
type pruneOutput struct {
	w    io.Writer
	json bool
	doc  pruneDoc
}

// write writes the document (with --json) and returns code.
func (o *pruneOutput) write(code int) int {
	if !o.json {
		return code
	}
	o.doc.Schema, o.doc.Version = pruneSchema, pruneSchemaVersion
	b, err := json.Marshal(o.doc)
	if err != nil {
		return exitRuntime // the document holds only numbers and strings: this cannot happen
	}
	_, _ = o.w.Write(append(b, '\n'))
	return code
}

// fail records the error and writes the document (with --json); it returns code.
func (o *pruneOutput) fail(code int, errCode, msg string) int {
	o.doc.Error = &pruneJErr{Code: errCode, Message: msg}
	return o.write(code)
}

// jsonFlagIn says whether args ask for --json, before they are parsed, so even a flag error
// is answered in JSON. It reads the forms the flag package accepts: -json, --json and
// -json=<bool>; it stops at "--", as the flag package does.
func jsonFlagIn(args []string) bool {
	on := false
	for _, a := range args {
		if a == "--" {
			break
		}
		name, val, hasVal := strings.Cut(strings.TrimPrefix(strings.TrimPrefix(a, "-"), "-"), "=")
		if !strings.HasPrefix(a, "-") || name != "json" {
			continue
		}
		on = true
		if hasVal {
			b, err := strconv.ParseBool(val)
			on = err == nil && b
		}
	}
	return on
}

// parseOlderThan reads --older-than: digits only, a whole number of days from 1 to
// store.MaxPruneDays, then the letter d. A sign, a fraction, an exponent, another unit or
// no unit is refused; leading zeros are accepted ("007d" is 7), as they cannot change what
// is deleted.
func parseOlderThan(v string) (days int, ok bool) {
	num, found := strings.CutSuffix(v, "d")
	if !found || num == "" {
		return 0, false
	}
	for _, r := range num {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(num)
	if err != nil || n < 1 || n > store.MaxPruneDays {
		return 0, false
	}
	return n, true
}

// confirmed asks question once and reads one line: only "y" or "yes", in any case, goes
// ahead. End of input, an empty line or anything else is a no.
func confirmed(out io.Writer, in io.Reader, question string) bool {
	_, _ = fmt.Fprint(out, question+" [y/N] ")
	if in == nil {
		_, _ = fmt.Fprintln(out)
		return false
	}
	line, _ := bufio.NewReader(in).ReadString('\n')
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "y", "yes":
		return true
	}
	return false
}

// printPrunePlan writes the cutoff and what a cleanup would delete.
func printPrunePlan(w io.Writer, days int, cutoff time.Time, p store.PrunePlan, dry bool) {
	lead := "This will delete"
	if dry {
		lead = "This would delete"
	}
	_, _ = fmt.Fprintf(w, "Cutoff: %s (data older than %d days)\n", cutoff.Local().Format(time.RFC3339), days)
	_, _ = fmt.Fprintf(w, "%s:\n  sessions     %d\n  calls        %d\n  hook events  %d\n  effects      %d\n",
		lead, p.Sessions, p.Exchanges, p.HookEvents, p.Effects)
	_, _ = fmt.Fprintf(w, "About %s back to the disk (%d blob %s), about %s freed inside the database for reuse.\n",
		humanBytes(p.BlobBytes), p.BlobFiles, plural(p.BlobFiles, "file", "files"), humanBytes(p.InlineBytes))
	if p.Unindexed > 0 {
		_, _ = fmt.Fprintf(w, "The space estimate leaves out %d %s stored before the upgrade and not indexed yet; the cleanup indexes them first.\n",
			p.Unindexed, plural(p.Unindexed, "call", "calls"))
	}
	if p.Interrupted {
		_, _ = fmt.Fprintln(w, "An earlier cleanup stopped before its end; this one finishes it too.")
	}
}

// printPruneResult writes what a cleanup deleted, and what it gave back. The database file
// does not shrink: its freed pages stay in the file for new captures to reuse, so the two
// sizes are told apart.
func printPruneResult(w io.Writer, r store.PruneResult) {
	_, _ = fmt.Fprintf(w, "Deleted: %d sessions, %d calls, %d hook events, %d effects, %d content rows, %d blob files\n",
		r.Sessions, r.Exchanges, r.HookEvents, r.Effects, r.Contents, r.BlobFiles)
	_, _ = fmt.Fprintf(w, "Given back to the disk: %s\n", humanBytes(r.BlobBytes))
	_, _ = fmt.Fprintf(w, "Free inside the database for reuse: %s (not given back to the disk; new captures reuse it)\n", humanBytes(r.FreeBytes))
	_, _ = fmt.Fprintf(w, "Took %s\n", r.Duration.Round(time.Millisecond))
}

// plural picks the word for n.
func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// humanBytes writes n with a binary unit and one decimal: 1536 is "1.5 KiB".
func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	v, suffix := float64(n), ""
	for _, s := range []string{"KiB", "MiB", "GiB", "TiB"} {
		v /= unit
		suffix = s
		if v < unit {
			break
		}
	}
	return fmt.Sprintf("%.1f %s", v, suffix)
}

// isTerminalInput says r is a terminal a person can answer on: a character device other
// than /dev/null, which is one too but only ever reads as end of file.
func isTerminalInput(r io.Reader) bool {
	f, ok := r.(*os.File)
	if !ok {
		return false
	}
	st, err := f.Stat()
	if err != nil || st.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	if null, err := os.Stat(os.DevNull); err == nil && os.SameFile(st, null) {
		return false
	}
	return true
}
