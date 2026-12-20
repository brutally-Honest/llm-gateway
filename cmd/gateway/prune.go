package main

import (
	"bufio"
	"context"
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
const pruneUsage = "prune --older-than <N>d [--dry-run] [--yes] [-config <path>]"

// runPrune is `gateway prune` (spec 061): it deletes whole sessions whose last activity is
// older than N days, and the calls, hook events and effects with no session that are older
// by their own time, then the content nothing refers to any more. It shows the plan and asks
// first; --yes skips the question and --dry-run stops after the plan. It opens the store
// like the gateway does, so it runs beside a running gateway: the store's own locking keeps
// both correct.
func runPrune(ctx context.Context, d deps) int {
	boot := logging.Plain(d.errOut(), "gateway prune", "info")

	flags := flag.NewFlagSet("prune", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // the flag package never prints usage text
	configPath := flags.String("config", "", "path to the config file (default ./config.yaml if present)")
	olderThan := flags.String("older-than", "", "delete data older than this many days, for example 30d")
	dryRun := flags.Bool("dry-run", false, "show what would be deleted and change nothing")
	yes := flags.Bool("yes", false, "do not ask before deleting")
	usageErr := func(format string, a ...any) int {
		_, _ = fmt.Fprintf(d.errOut(), "gateway prune: "+format+"\n\n", a...)
		printUsage(d.errOut(), pruneUsage)
		return exitConfig
	}
	switch err := flags.Parse(d.args[1:]); {
	case errors.Is(err, flag.ErrHelp):
		printUsage(d.stdout, pruneUsage)
		return exitOK
	case err != nil:
		return usageErr("%v", err)
	case flags.NArg() > 0:
		return usageErr("unexpected argument %q", flags.Arg(0))
	}
	days, ok := parseOlderThan(*olderThan)
	if !ok {
		return usageErr("--older-than must be a whole number of days from 1 to %d followed by d, for example 30d", store.MaxPruneDays)
	}
	// Checked before anything is read or opened, so a script that forgot --yes changes
	// nothing and learns why.
	terminal := d.isTerminal
	if terminal == nil {
		terminal = isTerminalInput
	}
	interactive := terminal(d.stdin)
	if !*yes && !*dryRun && !interactive {
		return usageErr("stdin is not a terminal, so there is nobody to ask: pass --yes to delete without asking, or --dry-run to see the plan")
	}

	adapters, _ := registered()
	cfg, _, ok := loadConfig(boot, *configPath, d.lookupEnv, adapters)
	if !ok {
		return exitConfig
	}
	log := logging.Plain(d.errOut(), "gateway prune", cfg.LogLevel)
	dir, ok := captureDir(cfg.Capture, d.lookupEnv, log)
	if !ok {
		return exitConfig
	}
	// store.Open creates the folder and the database, so a missing store is found first:
	// a cleanup never makes a store it has nothing to clean in.
	if _, err := os.Stat(filepath.Join(dir, store.DBName)); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			_, _ = fmt.Fprintf(d.stdout, "nothing to clean up: no store in %s\n", dir)
			return exitOK
		}
		log.Error("prune failed", zap.String("path", dir), zap.String("reason", "cannot read store"), zap.Error(err))
		return exitRuntime
	}

	cutoff, err := store.PruneCutoff(time.Now(), days)
	if err != nil {
		return usageErr("%v", err) // the store's bound is the last word, whatever was parsed
	}
	s, err := store.Open(dir, log)
	if err != nil {
		log.Error("prune failed", zap.String("path", dir), zap.String("reason", "cannot open store"), zap.Error(err))
		return exitRuntime
	}
	defer func() { _ = s.Close() }()
	pruner := &ui.Pruner{Store: s, Dir: dir, Log: log}

	plan, err := pruner.Plan(ctx, cutoff)
	if err != nil {
		log.Error("prune failed", zap.String("path", dir), zap.String("reason", "cannot plan"), zap.Error(err))
		return exitRuntime
	}
	if plan.Sessions+plan.Exchanges+plan.HookEvents+plan.Effects == 0 && plan.Pending == 0 && plan.TooLarge == 0 {
		_, _ = fmt.Fprintf(d.stdout, "nothing older than %d days (before %s)\n", days, cutoff.Local().Format(time.RFC3339))
		return exitOK
	}
	printPrunePlan(d.stdout, days, cutoff, plan, *dryRun)
	if *dryRun {
		_, _ = fmt.Fprintln(d.stdout, "dry run: nothing was deleted")
		return exitOK
	}
	if !*yes && !confirmDelete(d.stdout, d.stdin) {
		_, _ = fmt.Fprintln(d.stdout, "nothing deleted")
		return exitOK
	}

	res, err := pruner.Run(ctx, cutoff)
	printPruneResult(d.stdout, res)
	switch {
	case err == nil:
		return exitOK
	case errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded):
		// Every transaction that committed stays; the rest is found again next time.
		_, _ = fmt.Fprintln(d.stdout, "stopped before the end: what is listed above is deleted; run the same command again to finish the rest")
	case errors.Is(err, store.ErrOlderWriter):
		_, _ = fmt.Fprintln(d.stdout, "stopped: "+err.Error())
	case errors.Is(err, store.ErrPruneRunning):
		log.Error("prune failed", zap.String("reason", "a cleanup is already running"))
	default:
		log.Error("prune failed", zap.String("path", dir), zap.String("reason", "cleanup stopped on an error; what is listed above is deleted, and the next run finishes the rest"), zap.Error(err))
	}
	return exitRuntime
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

// confirmDelete asks once and reads one line: only "y" or "yes", in any case, goes ahead.
// End of input, an empty line or anything else is a no.
func confirmDelete(out io.Writer, in io.Reader) bool {
	_, _ = fmt.Fprint(out, "Delete? [y/N] ")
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
	if p.TooLarge > 0 {
		_, _ = fmt.Fprintf(w, "%d old %s too large to delete while the gateway captures: %s.\n",
			p.TooLarge, plural(p.TooLarge, "session is", "sessions are"), plural(p.TooLarge, "it stays", "they stay"))
	}
	if p.Pending > 0 {
		_, _ = fmt.Fprintf(w, "Content left by an interrupted cleanup (%d %s) will be finished too.\n",
			p.Pending, plural(p.Pending, "item", "items"))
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
	if r.TooLarge > 0 {
		_, _ = fmt.Fprintf(w, "Left: %d old %s too large to delete while the gateway captures\n",
			r.TooLarge, plural(r.TooLarge, "session", "sessions"))
	}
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
