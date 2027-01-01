package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/logging"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// The read commands of spec 070: files, tools, costs, time, sessions, turns and agents, and
// storage of spec 078. Each only
// reads: it opens the store read-only, so it works while the gateway runs or is stopped, never
// reads stdin, and calls the same method of ui.Deps as its API route. With --json it writes one
// document with "format" and "version" in front of the API's answer, or one error document.

type readCmd func(ctx context.Context, d deps) int

// readCommand is the read command called name, or nil when there is none.
func readCommand(name string) readCmd {
	switch name {
	case "files":
		return runFiles
	case "tools":
		return runTools
	case "costs":
		return runCosts
	case "time":
		return runTime
	case "sessions":
		return runSessions
	case "turns":
		return runTurns
	case "agents":
		return runAgents
	case "storage":
		return runStorage
	}
	return nil
}

// The error codes of the read commands. A code is never renamed or reused.
const (
	readErrUsage     = "usage"             // a bad flag or argument; exit 2
	readErrConfig    = "config"            // the config or capture.dir is not usable; exit 2
	readErrNoStore   = "store_not_found"   // no store in capture.dir; exit 1
	readErrStore     = "store_unreadable"  // the store cannot be read; exit 1
	readErrOldSchema = "store_old_schema"  // the gateway has not upgraded the store yet; exit 1
	readErrNoSession = "session_not_found" // the id names no session; exit 1
	readErrNoFile    = "file_not_found"    // no stored change of that path; exit 1
	readErrWrite     = "write_failed"      // stdout failed; exit 1
)

// readFormatVersion is the version of every read command's document.
const readFormatVersion = 1

// readRun is one read command under way.
type readRun struct {
	d      deps
	name   string
	usage  string // what follows "gateway " in the usage line
	asJSON bool
	log    *zap.Logger
	flags  *flag.FlagSet
	args   []string // the arguments that are not flags
	reader *store.Reader
	ui     ui.Deps
}

// startRead parses the command line, as parseRead does, and opens the store. With done true the
// command ends with code; else the caller must close the run.
func startRead(ctx context.Context, d deps, name, usage string, define func(*flag.FlagSet), check func(*readRun) string) (x *readRun, code int, done bool) {
	x, cfg, dir, code, done := parseRead(d, name, usage, define, check)
	if done {
		return nil, code, true
	}
	r, err := store.OpenReader(dir)
	if err != nil {
		return nil, x.failOpen(err), true
	}
	x.reader, x.ui = r, ui.ReadDeps(ctx, r, viewSettings(cfg))
	return x, exitOK, false
}

// failOpen is fail for an error of store.OpenReader.
func (x *readRun) failOpen(err error) int {
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return x.fail(readErrNoStore, "store not found: "+err.Error())
	case errors.Is(err, store.ErrOldSchema):
		return x.fail(readErrOldSchema, err.Error())
	}
	return x.fail(readErrStore, "cannot read store: "+err.Error())
}

// parseRead parses the flags, which may stand before or after the arguments, and loads the
// config. define adds the command's own flags; check, when set, refuses bad values with a
// message. With done true the command ends with code; else dir is capture.dir.
func parseRead(d deps, name, usage string, define func(*flag.FlagSet), check func(*readRun) string) (x *readRun, cfg config.Config, dir string, code int, done bool) {
	x = &readRun{d: d, name: name, usage: usage, asJSON: jsonFlagIn(d.args[1:]), log: logging.Plain(d.errOut(), "gateway "+name, "info")}
	x.flags = flag.NewFlagSet(name, flag.ContinueOnError)
	x.flags.SetOutput(io.Discard) // the flag package never prints usage text
	configPath := x.flags.String("config", "", "path to the config file (default ./config.yaml if present)")
	x.flags.BoolVar(&x.asJSON, "json", x.asJSON, "write one JSON document on stdout")
	if define != nil {
		define(x.flags)
	}
	for rest := d.args[1:]; ; {
		switch err := x.flags.Parse(rest); {
		case errors.Is(err, flag.ErrHelp):
			printUsage(d.stdout, usage)
			return nil, cfg, "", exitOK, true
		case err != nil:
			return nil, cfg, "", x.badUsage(err.Error()), true
		}
		if x.flags.NArg() == 0 {
			break
		}
		x.args = append(x.args, x.flags.Arg(0))
		rest = x.flags.Args()[1:]
	}
	if check != nil {
		if msg := check(x); msg != "" {
			return nil, cfg, "", x.badUsage(msg), true
		}
	}
	adapters, _ := registered()
	var ok bool
	cfg, _, ok = loadConfig(x.log, *configPath, d.lookupEnv, adapters)
	if !ok {
		return nil, cfg, "", x.fail(readErrConfig, "the config could not be loaded; the reason is on stderr"), true
	}
	dir, ok = captureDir(cfg.Capture, d.lookupEnv, x.log)
	if !ok {
		return nil, cfg, "", x.fail(readErrConfig, "capture.dir is not usable; the reason is on stderr"), true
	}
	return x, cfg, dir, exitOK, false
}

func (x *readRun) close() { _ = x.reader.Close() }

func (x *readRun) badUsage(msg string) int {
	if !x.asJSON {
		_, _ = fmt.Fprintf(x.d.errOut(), "gateway %s: %s\n\n", x.name, msg)
		printUsage(x.d.errOut(), x.usage)
		return exitConfig
	}
	return x.fail(readErrUsage, msg)
}

// fail reports one failure, as the error document with --json and else as a log line, and
// returns the exit code of its error code.
func (x *readRun) fail(code, msg string) int {
	if x.asJSON {
		var body struct {
			Error struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		body.Error.Code, body.Error.Message = code, msg
		if doc, err := readDoc("llm-gateway.error", body); err == nil {
			_, _ = x.d.stdout.Write(doc)
		}
	} else {
		x.log.Error(x.name+" failed", zap.String("code", code), zap.String("reason", msg))
	}
	if code == readErrUsage || code == readErrConfig {
		return exitConfig
	}
	return exitRuntime
}

// failRead is fail for an error of a read: an unknown session, or a store that did not answer.
func (x *readRun) failRead(err error) int {
	if errors.Is(err, ui.ErrNoSession) {
		return x.fail(readErrNoSession, "session not found")
	}
	return x.fail(readErrStore, "cannot read store: "+err.Error())
}

// write ends the command with its answer: body as a document of format with --json, else what
// text prints.
func (x *readRun) write(format string, body any, text func(io.Writer)) int {
	var out []byte
	if x.asJSON {
		doc, err := readDoc(format, body)
		if err != nil {
			return x.fail(readErrStore, "cannot encode the answer: "+err.Error())
		}
		out = doc
	} else {
		var b bytes.Buffer
		text(&b)
		out = b.Bytes()
	}
	if _, err := x.d.stdout.Write(out); err != nil {
		// stdout itself failed: no JSON can be written there either
		x.log.Error(x.name+" failed", zap.String("code", readErrWrite), zap.Error(err))
		return exitRuntime
	}
	return exitOK
}

// readDoc is body, a JSON object, with "format" and "version" as its first fields.
func readDoc(format string, body any) ([]byte, error) {
	b, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	rest, ok := bytes.CutPrefix(b, []byte("{"))
	if !ok {
		return nil, fmt.Errorf("the body of %s is not an object", format)
	}
	head := fmt.Sprintf(`{"format":%q,"version":%d`, format, readFormatVersion)
	if !bytes.Equal(rest, []byte("}")) {
		head += ","
	}
	return append(escapeControls(append([]byte(head), rest...)), '\n'), nil
}

// escapeControls writes the characters that act on a terminal or change the reading order
// (C1 controls and bidi marks) as \u escapes. The encoder leaves them as they are, they can
// only stand inside JSON strings, and an escape reads back as the same character.
func escapeControls(doc []byte) []byte {
	if !bytes.ContainsFunc(doc, actsOnTerminal) {
		return doc
	}
	out := make([]byte, 0, len(doc)+64)
	for _, r := range string(doc) {
		if actsOnTerminal(r) {
			out = fmt.Appendf(out, `\u%04x`, r)
			continue
		}
		out = utf8.AppendRune(out, r)
	}
	return out
}

func actsOnTerminal(r rune) bool {
	return r >= 0x7f && r <= 0x9f || unicode.Is(unicode.Bidi_Control, r)
}

// maxSinceDays is the most days --since takes, about 100 years: well inside ui.ParseSince.
const maxSinceDays = 36500

// parseSince reads --since: a number of days ("7d"), counted as the page's ranges count them
// (from local midnight, today being the first day), or an RFC 3339 time.
func parseSince(v string, now time.Time) (time.Time, error) {
	if num, ok := strings.CutSuffix(v, "d"); ok {
		days, err := strconv.ParseUint(num, 10, 32)
		if err != nil || days < 1 || days > maxSinceDays {
			return time.Time{}, fmt.Errorf("--since %q: want whole days from 1d to %dd, or an RFC 3339 time", v, maxSinceDays)
		}
		y, m, day := now.Date()
		return time.Date(y, m, day-int(days)+1, 0, 0, 0, 0, now.Location()), nil
	}
	t, err := ui.ParseSince(v)
	if err != nil {
		return time.Time{}, fmt.Errorf("--since %q: want whole days (7d) or %w", v, err)
	}
	return t, nil
}

// clock is the command's now.
func (x *readRun) clock() time.Time {
	if x.d.now != nil {
		return x.d.now()
	}
	return time.Now()
}
