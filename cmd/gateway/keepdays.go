package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/configedit"
	"github.com/brutally-honest/llm-gateway/internal/keepdays"
	"github.com/brutally-honest/llm-gateway/internal/logging"
	"github.com/brutally-honest/llm-gateway/internal/observability"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// keepDaysUsage is the one usage form of `gateway keep-days`.
const keepDaysUsage = "keep-days [<N>|forever] [--dry-run] [--yes] [--json] [-config <path>]"

// The error codes of `gateway keep-days --json` that prune and the page do not have already.
// A code is never renamed or reused for another meaning.
const (
	keepErrSave  = "save_failed"   // as ui.KeepErrorCode gives it; exit 1
	keepErrStore = "store_unknown" // the gateway may clean another store than the one counted; exit 2
	keepErrOther = "other_config"  // the running gateway reads another config file, or none; exit 2
)

const (
	keepSchema        = "llm-gateway.keep-days"
	keepSchemaVersion = 1
)

// healthTimeout is how long the command waits for a running gateway; no answer is not running.
const healthTimeout = time.Second

// keepDoc is the one JSON document `gateway keep-days --json` writes on stdout.
type keepDoc struct {
	Format  string `json:"format"`
	Version int    `json:"version"`
	// Days is the number there is now, after a save the new one; 0 is forever.
	Days    int    `json:"days"`
	Source  string `json:"source"` // file, environment or not_set
	File    string `json:"file"`   // "" with no config file
	Running bool   `json:"running"`
	// GatewayDays is what the running gateway still uses, when it is not Days.
	GatewayDays *int `json:"gateway_days,omitempty"`
	// Follows says whether the running gateway takes the number of File up by itself: not when
	// it reads another file or its environment, nor when it is too old to say. Absent with none
	// running.
	Follows *bool `json:"gateway_follows_file,omitempty"`
	// Problem is why the number in the file does not count.
	Problem     string  `json:"problem,omitempty"`
	NextCleanup *string `json:"next_cleanup"` // null when not known or nothing is deleted by itself
	// Requested is the number asked for; absent when the command only shows.
	Requested *int        `json:"requested_days,omitempty"`
	DryRun    bool        `json:"dry_run"`
	Saved     bool        `json:"saved"`
	Cutoff    string      `json:"cutoff,omitempty"` // of the plan
	Plan      *pruneJPlan `json:"plan"`             // what the number would delete now; null unless counted
	Error     *pruneJErr  `json:"error"`
}

// keepCmd is one run of the command.
type keepCmd struct {
	d      deps
	asJSON bool
	doc    keepDoc
}

func (k *keepCmd) printf(format string, a ...any) {
	if !k.asJSON {
		_, _ = fmt.Fprintf(k.d.stdout, format, a...)
	}
}

// done writes the document (with --json) and returns code.
func (k *keepCmd) done(code int) int {
	if !k.asJSON {
		return code
	}
	k.doc.Format, k.doc.Version = keepSchema, keepSchemaVersion
	b, err := json.Marshal(k.doc)
	if err != nil {
		return exitRuntime
	}
	if _, err := k.d.stdout.Write(append(escapeControls(b), '\n')); err != nil {
		return exitRuntime
	}
	return code
}

// fail reports one failure and returns code.
func (k *keepCmd) fail(code int, errCode, msg string) int {
	k.doc.Error = &pruneJErr{Code: errCode, Message: msg}
	if !k.asJSON {
		_, _ = fmt.Fprintf(k.d.errOut(), "gateway keep-days: %s\n", msg)
	}
	return k.done(code)
}

// keepFile is the config file the command reads and writes: -config, else ./config.yaml,
// else the installed one; "" when there is none. A file that is there but cannot be looked
// at counts, so loading it says why.
func keepFile(flagPath string, lookupEnv func(string) (string, bool)) string {
	path := flagPath
	if path == "" {
		candidates := []string{"config.yaml"}
		if home, ok := lookupEnv("HOME"); ok && filepath.IsAbs(home) {
			candidates = append(candidates, filepath.Join(home, ".config", "llm-gateway", "config.yaml"))
		}
		for _, c := range candidates {
			if _, err := os.Stat(c); !errors.Is(err, fs.ErrNotExist) {
				path = c
				break
			}
		}
	}
	if path == "" {
		return ""
	}
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}

// askGateway reads /healthz of the gateway on addr. h is nil when nothing answers as one.
func askGateway(ctx context.Context, addr string) (running bool, h *observability.Health) {
	ctx, cancel := context.WithTimeout(ctx, healthTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/healthz", nil)
	if err != nil {
		return false, nil
	}
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}} // loopback: never a proxy
	resp, err := client.Do(req)
	if err != nil {
		return false, nil
	}
	defer func() { _ = resp.Body.Close() }()
	h = &observability.Health{}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(h) != nil || h.Status == "" {
		return false, nil
	}
	return true, h
}

// keepOf is how long the gateway that answered with h keeps data; nil when it does not say.
func keepOf(h *observability.Health) *observability.Keep {
	if h == nil {
		return nil
	}
	return h.Keep
}

// keepWords is a number of days in words.
func keepWords(days int) string {
	switch days {
	case 0:
		return "forever"
	case 1:
		return "1 day"
	}
	return fmt.Sprintf("%d days", days)
}

// runKeepDays is `gateway keep-days` (spec 075): it shows how long data is kept, or writes a
// new number into the config file, with the preview and the question of the page. It never
// deletes: the gateway's daily cleanup does, so the command never runs a second cleanup
// beside a running one.
func runKeepDays(ctx context.Context, d deps) int {
	boot := logging.Plain(d.errOut(), "gateway keep-days", "info")
	k := &keepCmd{d: d, asJSON: jsonFlagIn(d.args[1:])}

	flags := flag.NewFlagSet("keep-days", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // the flag package never prints usage text
	configPath := flags.String("config", "", "path to the config file")
	dryRun := flags.Bool("dry-run", false, "show what would be deleted and change nothing")
	yes := flags.Bool("yes", false, "do not ask before saving a number that deletes data")
	flags.BoolVar(&k.asJSON, "json", k.asJSON, "write one JSON document on stdout instead of text")
	usageErr := func(msg string) int {
		if !k.asJSON {
			_, _ = fmt.Fprintf(d.errOut(), "gateway keep-days: %s\n\n", msg)
			printUsage(d.errOut(), keepDaysUsage)
			k.doc.Error = &pruneJErr{Code: pruneErrUsage, Message: msg}
			return exitConfig
		}
		return k.fail(exitConfig, pruneErrUsage, msg)
	}
	// The flags may stand before or after the number.
	var args []string
	for rest := d.args[1:]; ; {
		switch err := flags.Parse(rest); {
		case errors.Is(err, flag.ErrHelp):
			printUsage(d.stdout, keepDaysUsage)
			return exitOK
		case err != nil:
			return usageErr(err.Error())
		}
		if flags.NArg() == 0 {
			break
		}
		args = append(args, flags.Arg(0))
		rest = flags.Args()[1:]
	}
	k.doc.DryRun = *dryRun
	if len(args) > 1 {
		return usageErr(fmt.Sprintf("unexpected argument %q", args[1]))
	}
	set, days := len(args) == 1, 0
	if set {
		var ok bool
		if days, ok = ui.ParseKeep(args[0]); !ok {
			return usageErr(fmt.Sprintf("%q: want a whole number of days from 1 to %d, or forever", args[0], store.MaxPruneDays))
		}
		k.doc.Requested = &days
	}

	path := keepFile(*configPath, d.lookupEnv)
	k.doc.File = path
	// The file's text as it is before anything is read from it or planned: a save refuses any other.
	var file configedit.File
	var readErr error
	if path != "" {
		file, readErr = configedit.Read(path)
	}
	adapters, _ := registered()
	cfg, src, ok := loadConfig(boot, path, d.lookupEnv, adapters)
	if !ok {
		return k.fail(exitConfig, pruneErrConfig, "the config could not be loaded; the reason is on stderr")
	}
	load := keepdays.LoaderFor(d.lookupEnv, upstreamSpecs(adapters))
	inFile := 0
	if path != "" {
		own, err := load(path)
		if err != nil {
			return k.fail(exitConfig, pruneErrConfig, "the config file is not valid: "+configedit.Reason(err))
		}
		inFile, k.doc.Problem = keepdays.InFile(path, own.Capture.KeepDays)
	}

	running, health := askGateway(ctx, cfg.ListenAddr)
	keep := keepOf(health)
	k.doc.Running = running
	otherFile := keep != nil && (path == "" || keep.File != keepdays.PathID(path))
	if running {
		follows := keep != nil && !otherFile && keep.Source != keepdays.SourceEnv
		k.doc.Follows = &follows
	}
	k.doc.Days, k.doc.Source = inFile, keepdays.SourceFile
	if inFile == 0 {
		k.doc.Source = keepdays.SourceNone
	}
	switch { // a running gateway knows its own environment; this shell's is a guess at it
	case keep != nil && keep.Source == keepdays.SourceEnv:
		k.doc.Days, k.doc.Source = keep.Days, keepdays.SourceEnv
	case keep == nil && slices.Contains(src.EnvOverrides, keepdays.Key):
		k.doc.Days, k.doc.Source = cfg.Capture.KeepDays, keepdays.SourceEnv
	}
	if keep != nil {
		if keep.Days != k.doc.Days {
			k.doc.GatewayDays = &keep.Days
		}
		if keep.NextCleanup != nil && k.doc.Days > 0 {
			next := keep.NextCleanup.UTC().Format(time.RFC3339)
			k.doc.NextCleanup = &next
		}
	}

	if !set {
		k.show(keep)
		return k.done(exitOK)
	}
	k.printf("Config file: %s\n", orNone(path))
	switch {
	case k.doc.Source == keepdays.SourceEnv:
		return k.fail(exitConfig, keepdays.CodeEnv, fmt.Sprintf("%s is set (%s), and it wins over the config file; change it where it is set, then restart the gateway",
			keepdays.EnvName, keepWords(k.doc.Days)))
	case otherFile && path != "":
		reads := "another config file"
		if keep.File == "" {
			reads = "no config file"
		}
		return k.fail(exitConfig, keepErrOther, fmt.Sprintf("the running gateway (%s) reads %s, not %s, so it would not use the number; nothing was saved. "+
			"Name its file with -config, or use its Settings page", cfg.ListenAddr, reads, path))
	case path == "":
		return k.fail(exitConfig, keepdays.CodeNoFile, "there is no config file; run gateway install, or name one with -config")
	case readErr != nil:
		return k.saveFailed(readErr, days)
	}
	if days == inFile && !*dryRun {
		k.printf("Already %s: nothing changed.\n", keepWords(days))
		return k.done(exitOK)
	}
	if days != inFile {
		if err := file.CheckKeepDays(); err != nil {
			return k.saveFailed(err, days)
		}
	}

	deletes := false
	if days > 0 {
		inFile := cfg.Capture.Dir != "" && !slices.Contains(src.EnvOverrides, "capture.dir")
		plan, cutoff, code, done := k.plan(ctx, cfg, days, inFile, keep)
		if done {
			return code
		}
		deletes = ui.PlanDeletes(plan)
		k.doc.Plan, k.doc.Cutoff = planJSON(plan), cutoff.UTC().Format(time.RFC3339Nano)
		if deletes && !k.asJSON {
			printPrunePlan(d.stdout, days, cutoff, plan, *dryRun)
		} else if !deletes {
			k.printf("Nothing is older than %s now.\n", keepWords(days))
		}
	}
	if *dryRun {
		k.printf("dry run: nothing was changed\n")
		return k.done(exitOK)
	}
	if deletes && !*yes {
		terminal := d.isTerminal
		if terminal == nil {
			terminal = isTerminalInput
		}
		if k.asJSON {
			return k.fail(exitConfig, pruneErrConfirm, "--json never asks: pass --yes to save, or --dry-run to see the plan; nothing was saved")
		}
		if !terminal(d.stdin) {
			return k.fail(exitConfig, pruneErrConfirm, "stdin is not a terminal, so there is nobody to ask: pass --yes to save without asking, or --dry-run to see the plan; nothing was saved")
		}
		k.printf("This command deletes nothing: the gateway's daily cleanup does, and nothing can be brought back.\n")
		if !confirmed(d.stdout, d.stdin, "Save this number?") {
			k.printf("nothing saved\n")
			return k.done(exitOK)
		}
	}

	if _, err := configedit.SaveKeepDays(path, days, file.Rev(), load); err != nil {
		return k.saveFailed(err, days)
	}
	k.doc.Saved, k.doc.Days, k.doc.Source = true, days, keepdays.SourceFile
	k.doc.GatewayDays = nil
	if keep != nil && keep.Days != days {
		k.doc.GatewayDays = &keep.Days
	}
	if days == 0 {
		k.doc.Source, k.doc.NextCleanup = keepdays.SourceNone, nil
		k.printf("Saved: data is kept forever. Nothing is deleted by itself.\n")
		if running {
			k.printf("A cleanup that is running right now still finishes.\n")
		}
	} else {
		if keep != nil && keep.NextCleanup != nil {
			next := keep.NextCleanup.UTC().Format(time.RFC3339)
			k.doc.NextCleanup = &next
		}
		k.printf("Saved: data is kept for %s.\n", keepWords(days))
		if deletes {
			k.printf("The older sessions are deleted for good at the next daily cleanup: %s.\n", k.when(keep))
		} else {
			k.printf("A session is deleted for good once it has had no activity for longer. Next cleanup: %s.\n", k.when(keep))
		}
	}
	switch {
	case running && keep == nil:
		k.printf("The running gateway does not say what it keeps: restart it so that it uses the file.\n")
	case running:
		k.printf("The running gateway takes this up within a minute.\n")
	}
	return k.done(exitOK)
}

// sameStore says why dir may not be the store the gateway cleans, "" when it is. A running
// gateway tells; without one the file must name the folder itself (dirInFile), since this
// shell's environment is not the gateway's. What is shown must be what goes.
func sameStore(dir string, dirInFile bool, keep *observability.Keep) string {
	switch {
	case keep != nil && keep.Store != "":
		if keep.Store != keepdays.PathID(dir) {
			return "the running gateway uses another store than " + dir + ", the one this command finds"
		}
	case !dirInFile:
		return "the config file does not name the store (capture.dir), or this shell's environment does, so the gateway may use another one than " + dir
	}
	return ""
}

// plan counts what days would delete now. It only reads: a store of another schema is
// refused, never migrated. One that is not there is refused too: it may be on a disk that is
// not connected now, and "nothing to delete" would be a guess. done: the command ends with code.
func (k *keepCmd) plan(ctx context.Context, cfg config.Config, days int, dirInFile bool, keep *observability.Keep) (p store.PrunePlan, cutoff time.Time, code int, done bool) {
	log := logging.Plain(k.d.errOut(), "gateway keep-days", cfg.LogLevel)
	dir, ok := captureDir(cfg.Capture, k.d.lookupEnv, log)
	if !ok {
		return p, cutoff, k.fail(exitConfig, pruneErrConfig, "capture.dir is not usable; the reason is on stderr"), true
	}
	if why := sameStore(dir, dirInFile, keep); why != "" {
		return p, cutoff, k.fail(exitConfig, keepErrStore, why+"; nothing was saved. Set the number on the Settings page of the running gateway, or put capture.dir in the config file"), true
	}
	cutoff, err := store.PruneCutoff(time.Now(), days)
	if err != nil {
		return p, cutoff, k.fail(exitConfig, pruneErrUsage, err.Error()), true
	}
	if _, err := os.Stat(filepath.Join(dir, store.DBName)); errors.Is(err, fs.ErrNotExist) {
		return p, cutoff, k.fail(exitConfig, keepErrStore, "there is no store in "+dir+" to look at; is its disk connected? Nothing was saved. "+
			"If the gateway never ran, start it once first"), true
	} else if err != nil {
		return p, cutoff, k.fail(exitRuntime, pruneErrStore, "cannot read store, so nothing was saved: "+err.Error()), true
	}
	p, err = store.PlanDir(ctx, dir, cutoff)
	if err != nil {
		return p, cutoff, k.fail(exitRuntime, pruneErrStore, "cannot read store, so nothing was saved: "+err.Error()), true
	}
	return p, cutoff, 0, false
}

// saveFailed is a save that wrote nothing, with the line to add by hand when the file cannot
// be edited.
func (k *keepCmd) saveFailed(err error, days int) int {
	code, msg := ui.KeepErrorCode(err), err.Error()+"; nothing was saved"
	exit := exitRuntime
	switch code {
	case keepdays.CodeUnsafe:
		exit = exitConfig
		if days > 0 {
			msg += fmt.Sprintf("; add this line under capture: by hand, in %s: %s", k.doc.File, configedit.KeepDaysLine(days))
		} else {
			msg += "; remove the keep_days line under capture: by hand, in " + k.doc.File
		}
	case keepErrSave:
		if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) {
			code, exit = keepdays.CodeUnsafe, exitConfig
		}
	}
	return k.fail(exit, code, msg)
}

// when is the next cleanup as far as it is known.
func (k *keepCmd) when(keep *observability.Keep) string {
	switch {
	case !k.doc.Running:
		return "a minute after the gateway starts"
	case keep != nil && keep.NextCleanup != nil:
		return keep.NextCleanup.Local().Format(time.RFC3339)
	}
	return "within a day (gateway keep-days shows the time)"
}

// orNone is path, or the word for no file.
func orNone(path string) string {
	if path == "" {
		return "none"
	}
	return path
}

// show is the text of `gateway keep-days` with no number.
func (k *keepCmd) show(keep *observability.Keep) {
	source := map[string]string{
		keepdays.SourceFile: "the config file",
		keepdays.SourceEnv:  keepdays.EnvName + " (environment), which wins over the config file",
		keepdays.SourceNone: "not set",
	}[k.doc.Source]
	k.printf("Keep data:    %s\nSource:       %s\nConfig file:  %s\n", keepWords(k.doc.Days), source, orNone(k.doc.File))
	if k.doc.Problem != "" {
		k.printf("Problem:      %s\n", k.doc.Problem)
	}
	if k.doc.Days == 0 {
		k.printf("Next cleanup: none, nothing is deleted by itself\n")
	} else {
		k.printf("Next cleanup: %s\n", k.when(keep))
	}
	if k.doc.GatewayDays != nil {
		k.printf("The running gateway uses %s", keepWords(*k.doc.GatewayDays))
		if k.doc.Follows != nil && *k.doc.Follows {
			k.printf("; it takes the file's number up within a minute.\n")
		} else {
			k.printf(": it does not read the number in this file.\n")
		}
	}
}
