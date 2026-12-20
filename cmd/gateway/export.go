package main

import (
	"context"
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
// (spec 051 #26). It opens the store read-only, so it works while the gateway runs.
func runExport(ctx context.Context, d deps) int {
	boot := logging.Plain(d.errOut(), "gateway export", "info")

	flags := flag.NewFlagSet("export", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // the flag package never prints usage text
	configPath := flags.String("config", "", "path to the config file (default ./config.yaml if present)")
	outPath := flags.String("o", "", "write to this file (mode 0600, must not exist); default is stdout")
	format := flags.String("format", export.FormatMarkdown, "markdown or json")
	diffs := flags.Bool("diffs", false, "include the full diff of every file change")
	usage := func(w io.Writer) {
		printUsage(w, "export [-config <path>] [-o <file>] [-format markdown|json] [-diffs] <session-id>...")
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
			return exitConfig, true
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
		return exitConfig
	}

	opts := export.Options{Diffs: *diffs}
	var ferr error
	if opts.Format, ferr = export.ParseFormat(*format); ferr != nil {
		_, _ = fmt.Fprintf(d.errOut(), "gateway export: %v\n\n", ferr)
		usage(d.errOut())
		return exitConfig
	}

	adapters, _ := registered()
	cfg, _, ok := loadConfig(boot, *configPath, d.lookupEnv, adapters)
	if !ok {
		return exitConfig
	}
	log := logging.Plain(d.errOut(), "gateway export", cfg.LogLevel)
	dir, ok := captureDir(cfg.Capture, d.lookupEnv, log)
	if !ok {
		return exitConfig
	}

	r, err := store.OpenReader(dir)
	if err != nil {
		reason := "cannot read store"
		if errors.Is(err, fs.ErrNotExist) {
			reason = "store not found"
		}
		log.Error("export failed", zap.String("path", dir), zap.String("reason", reason), zap.Error(err))
		return exitRuntime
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
		} else if errors.Is(err, ui.ErrNoSession) {
			log.Error("export failed", zap.String("reason", "session not found"), zap.String("session", ids[0]))
		} else {
			log.Error("export failed", zap.String("path", dir), zap.String("reason", "cannot read store"), zap.Error(err))
		}
		return exitRuntime
	}
	if file.Incomplete {
		// The export is still written, and says so in its text; the exit code stays 0.
		log.Warn("export incomplete", zap.String("reason", "some stored content could not be read"))
	}
	md := file.Body

	if *outPath == "" {
		if _, err := d.stdout.Write(md); err != nil {
			log.Error("export failed", zap.String("reason", "cannot write output"), zap.Error(err))
			return exitRuntime
		}
		return exitOK
	}
	// O_EXCL: an existing file, or a link planted at the path, is refused, never followed
	// or overwritten.
	f, err := os.OpenFile(*outPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		reason := "cannot create file"
		if errors.Is(err, fs.ErrExist) {
			reason = "file already exists"
		}
		log.Error("export failed", zap.String("file", *outPath), zap.String("reason", reason))
		return exitRuntime
	}
	_, werr := f.Write(md)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(*outPath) // the file is ours: O_EXCL just created it
		log.Error("export failed", zap.String("file", *outPath), zap.String("reason", "cannot write file"), zap.Error(werr))
		return exitRuntime
	}
	return exitOK
}
