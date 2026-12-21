package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/export"
	"github.com/brutally-honest/llm-gateway/internal/logging"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// runExport is `gateway export`: it writes one stored session as Markdown or JSON, built from the
// same server-side view the session page shows, and never writes gateway.db or a blob
// (spec 051 #26). It opens the store read-only, so it works while the gateway runs. It never
// reads stdin, so it never waits for input. With --json a failure writes one JSON error
// document on stdout (exportErrDoc, docs/capture.md); a success writes the export as before.
func runExport(ctx context.Context, d deps) int {
	boot := logging.Plain(d.errOut(), "gateway export", "info")
	asJSON := jsonFlagIn(d.args[1:])
	// fail writes the error document with --json and returns code; the log line is written
	// by the caller in both modes.
	fail := func(code int, errCode, msg, session string) int {
		if asJSON {
			writeExportErr(d.stdout, errCode, msg, session)
		}
		return code
	}

	flags := flag.NewFlagSet("export", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // the flag package never prints usage text
	configPath := flags.String("config", "", "path to the config file (default ./config.yaml if present)")
	outPath := flags.String("o", "", "write to this file (mode 0600, must not exist); default is stdout")
	format := flags.String("format", export.FormatMarkdown, "markdown or json")
	diffs := flags.Bool("diffs", false, "include the full diff of every file change")
	flags.BoolVar(&asJSON, "json", asJSON, "write a failure as one JSON document on stdout")
	usage := func(w io.Writer) {
		printUsage(w, "export [-config <path>] [-o <file>] [-format markdown|json] [-diffs] [-json] <session-id>...")
	}
	// Go's flag parser stops at the first argument that is not a flag, so `export <id> -o f`
	// needs a second pass over what follows the id: flags go before or after it.
	parse := func(args []string) (code int, done bool) {
		switch err := flags.Parse(args); {
		case errors.Is(err, flag.ErrHelp):
			usage(d.stdout)
			return exitOK, true
		case err != nil:
			_, _ = fmt.Fprintf(d.errOut(), "gateway export: %v\n\n", err)
			usage(d.errOut())
			return fail(exitConfig, exportErrUsage, err.Error(), ""), true
		}
		return 0, false
	}
	if code, done := parse(d.args[1:]); done {
		return code
	}
	// Every argument that is not a flag is a session id; flags may follow any of them.
	var ids []string
	for flags.NArg() > 0 {
		ids = append(ids, flags.Arg(0))
		if code, done := parse(flags.Args()[1:]); done {
			return code
		}
	}
	ids = ui.DistinctIDs(ids) // a repeated id is exported once
	if n := len(ids); n == 0 || n > export.MaxSessions {
		boot.Error("invalid flags", zap.String("reason", "1 to 20 session ids required"), zap.Int("count", n))
		return fail(exitConfig, exportErrUsage, fmt.Sprintf("1 to %d session ids required, got %d", export.MaxSessions, n), "")
	}

	opts := export.Options{Diffs: *diffs}
	var ferr error
	if opts.Format, ferr = export.ParseFormat(*format); ferr != nil {
		_, _ = fmt.Fprintf(d.errOut(), "gateway export: %v\n\n", ferr)
		usage(d.errOut())
		return fail(exitConfig, exportErrUsage, ferr.Error(), "")
	}

	adapters, _ := registered()
	cfg, _, ok := loadConfig(boot, *configPath, d.lookupEnv, adapters)
	if !ok {
		return fail(exitConfig, exportErrConfig, "the config could not be loaded; the reason is on stderr", "")
	}
	log := logging.Plain(d.errOut(), "gateway export", cfg.LogLevel)
	dir, ok := captureDir(cfg.Capture, d.lookupEnv, log)
	if !ok {
		return fail(exitConfig, exportErrConfig, "capture.dir is not usable; the reason is on stderr", "")
	}

	r, err := store.OpenReader(dir)
	if err != nil {
		reason, code := "cannot read store", exportErrStore
		if errors.Is(err, fs.ErrNotExist) {
			reason, code = "store not found", exportErrNoStore
		}
		log.Error("export failed", zap.String("path", dir), zap.String("reason", reason), zap.Error(err))
		return fail(exitRuntime, code, reason+": "+err.Error(), "")
	}
	defer func() { _ = r.Close() }()

	// One id is the single-session export, unchanged; several share one file (spec 060 AC23).
	var file ui.ExportFile
	if len(ids) == 1 {
		file, err = ui.Export(ctx, r, uiRules(), cfg.Effects.Attribution.Skew, ids[0], opts)
	} else {
		file, err = ui.ExportMany(ctx, r, uiRules(), cfg.Effects.Attribution.Skew, ids, opts)
	}
	if err != nil {
		var none ui.NoSessionError
		if errors.As(err, &none) {
			log.Error("export failed", zap.String("reason", "session not found"), zap.String("session", ids[none.N-1]))
			return fail(exitRuntime, exportErrNoSession, "session not found", ids[none.N-1])
		} else if errors.Is(err, ui.ErrNoSession) {
			log.Error("export failed", zap.String("reason", "session not found"), zap.String("session", ids[0]))
			return fail(exitRuntime, exportErrNoSession, "session not found", ids[0])
		}
		log.Error("export failed", zap.String("path", dir), zap.String("reason", "cannot read store"), zap.Error(err))
		return fail(exitRuntime, exportErrStore, "cannot read store: "+err.Error(), "")
	}
	if file.Incomplete {
		// The export is still written, and says so in its text; the exit code stays 0.
		log.Warn("export incomplete", zap.String("reason", "some stored content could not be read"))
	}
	md := file.Body

	if *outPath == "" {
		if _, err := d.stdout.Write(md); err != nil {
			log.Error("export failed", zap.String("reason", "cannot write output"), zap.Error(err))
			return exitRuntime // stdout itself failed: no JSON can be written there either
		}
		return exitOK
	}
	// O_EXCL: an existing file, or a link planted at the path, is refused, never followed
	// or overwritten.
	f, err := os.OpenFile(*outPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		reason, code := "cannot create file", exportErrWrite
		if errors.Is(err, fs.ErrExist) {
			reason, code = "file already exists", exportErrExists
		}
		log.Error("export failed", zap.String("file", *outPath), zap.String("reason", reason))
		return fail(exitRuntime, code, reason+": "+*outPath, "")
	}
	_, werr := f.Write(md)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(*outPath) // the file is ours: O_EXCL just created it
		log.Error("export failed", zap.String("file", *outPath), zap.String("reason", "cannot write file"), zap.Error(werr))
		return fail(exitRuntime, exportErrWrite, "cannot write file: "+werr.Error(), "")
	}
	return exitOK
}

// The error codes of `gateway export --json` (docs/capture.md). A code is never renamed or
// reused for another meaning.
const (
	exportErrUsage     = "usage"             // a bad flag, format or number of ids; exit 2
	exportErrConfig    = "config"            // the config or capture.dir is not usable; exit 2
	exportErrNoStore   = "store_not_found"   // no store in capture.dir; exit 1
	exportErrStore     = "store_unreadable"  // the store cannot be read; exit 1
	exportErrNoSession = "session_not_found" // an id names no session; exit 1
	exportErrExists    = "file_exists"       // -o names a file that exists; exit 1
	exportErrWrite     = "write_failed"      // the -o file cannot be created or written; exit 1
)

// exportErrDoc is the one JSON document `gateway export --json` writes on stdout on failure.
type exportErrDoc struct {
	Schema  string `json:"schema"`  // "llm-gateway.export-error"
	Version int    `json:"version"` // 1
	Error   struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Session string `json:"session,omitempty"` // the id not found, for session_not_found
	} `json:"error"`
}

func writeExportErr(w io.Writer, code, msg, session string) {
	doc := exportErrDoc{Schema: "llm-gateway.export-error", Version: 1}
	doc.Error.Code, doc.Error.Message, doc.Error.Session = code, msg, session
	b, err := json.Marshal(doc)
	if err != nil {
		return // strings only: this cannot happen
	}
	_, _ = w.Write(append(b, '\n'))
}
