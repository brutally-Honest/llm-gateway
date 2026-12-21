package main

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Spec 061 round 5, item 4: every change the UI can make can be made from the command line,
// with the same checks, by an agent with no terminal. These tests pin `gateway prune --json`,
// the refusal with no terminal, and `gateway export --json`.

// noRead is a stdin that fails the test if anything reads it: a command an agent runs must
// never wait for input.
type noRead struct{ t *testing.T }

func (r noRead) Read([]byte) (int, error) {
	r.t.Error("the command read stdin")
	return 0, io.EOF
}

// pruneAgent runs `gateway prune args...` on dir with stdin that must not be read, a
// terminal or not, and stops the test if the command does not return within 10 seconds.
func pruneAgent(t *testing.T, dir string, terminal bool, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut syncBuffer
	env := map[string]string{"GATEWAY_CAPTURE_DIR": dir}
	done := make(chan int, 1)
	go func() {
		done <- run(t.Context(), deps{
			args: append([]string{"prune"}, args...),
			lookupEnv: func(name string) (string, bool) {
				v, ok := env[name]
				return v, ok
			},
			stdout:     &out,
			stderr:     &errOut,
			stdin:      noRead{t},
			isTerminal: func(io.Reader) bool { return terminal },
		})
	}()
	select {
	case code = <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("gateway prune did not return: it is waiting for something")
	}
	return code, out.String(), errOut.String()
}

// oneDoc parses stdout as exactly one JSON document on one line.
func oneDoc[T any](t *testing.T, stdout string) T {
	t.Helper()
	var doc T
	if strings.Count(stdout, "\n") != 1 || !strings.HasSuffix(stdout, "\n") {
		t.Fatalf("stdout is not one line of JSON:\n%s", stdout)
	}
	if err := json.Unmarshal([]byte(stdout), &doc); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	return doc
}

func TestPruneJSON_DryRunWritesThePlanAndChangesNothing(t *testing.T) {
	dir := t.TempDir()
	seedPrune(t, dir)
	code, out, errOut := pruneAgent(t, dir, false, "--older-than", "30d", "--dry-run", "--json")
	if code != exitOK {
		t.Fatalf("exit = %d, err %q", code, errOut)
	}
	doc := oneDoc[pruneDoc](t, out)
	if doc.Schema != "llm-gateway.prune" || doc.Version != 1 || !doc.DryRun || doc.Days != 30 || !doc.StoreFound || doc.Store != dir {
		t.Errorf("head = %+v", doc)
	}
	if _, err := time.Parse(time.RFC3339Nano, doc.Cutoff); err != nil {
		t.Errorf("cutoff %q: %v", doc.Cutoff, err)
	}
	if doc.Plan == nil || doc.Plan.Sessions != 1 || doc.Plan.Calls != 3 {
		t.Errorf("plan = %+v, want 1 session and 3 calls", doc.Plan)
	}
	if doc.Result != nil || doc.Error != nil {
		t.Errorf("result %+v, error %+v; want both null", doc.Result, doc.Error)
	}
	// the fields are named as documented, nulls included
	for _, key := range []string{`"schema":`, `"version":`, `"dry_run":true`, `"days":30`, `"cutoff":`, `"store_found":true`, `"plan":{`, `"hook_events":`, `"blob_bytes":`, `"inline_bytes":`, `"unindexed":`, `"interrupted":`, `"result":null`, `"error":null`} {
		if !strings.Contains(out, key) {
			t.Errorf("document lacks %s:\n%s", key, out)
		}
	}
	if n := countExchanges(t, dir); n != 5 {
		t.Errorf("exchanges = %d after a dry run, want 5", n)
	}
}

func TestPruneJSON_RealRunWritesTheResult(t *testing.T) {
	dir := t.TempDir()
	seedPrune(t, dir)
	code, out, errOut := pruneAgent(t, dir, false, "--older-than", "30d", "--yes", "--json")
	if code != exitOK {
		t.Fatalf("exit = %d, err %q", code, errOut)
	}
	doc := oneDoc[pruneDoc](t, out)
	if doc.DryRun || doc.Plan == nil || doc.Result == nil || doc.Error != nil {
		t.Fatalf("doc = %s", out)
	}
	if doc.Result.Sessions != 1 || doc.Result.Calls != 3 || doc.Result.DurationMS < 0 {
		t.Errorf("result = %+v, want 1 session and 3 calls", doc.Result)
	}
	if n := countExchanges(t, dir); n != 2 {
		t.Errorf("exchanges = %d, want 2", n)
	}
}

// With no terminal and no --yes, a real run is refused at once, in text and in JSON, and
// stdin is never read; with a terminal, --json without --yes is refused too: it never asks.
func TestPrune_RefusesAtOnceWithNobodyToAsk(t *testing.T) {
	for _, tc := range []struct {
		name     string
		terminal bool
		args     []string
	}{
		{"no terminal, text", false, []string{"--older-than", "30d"}},
		{"no terminal, json", false, []string{"--older-than", "30d", "--json"}},
		{"terminal, json", true, []string{"--older-than", "30d", "--json"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			seedPrune(t, dir)
			code, out, errOut := pruneAgent(t, dir, tc.terminal, tc.args...)
			if code != exitConfig {
				t.Errorf("exit = %d, want %d", code, exitConfig)
			}
			if !strings.Contains(errOut, "--yes") {
				t.Errorf("stderr does not say to pass --yes: %q", errOut)
			}
			if strings.Contains(tc.name, "json") {
				doc := oneDoc[pruneDoc](t, out)
				if doc.Error == nil || doc.Error.Code != "confirmation_required" || !strings.Contains(doc.Error.Message, "--yes") {
					t.Errorf("error = %+v", doc.Error)
				}
				if doc.Plan != nil || doc.Result != nil {
					t.Errorf("refused before anything was read, yet plan %+v result %+v", doc.Plan, doc.Result)
				}
			} else if out != "" {
				t.Errorf("stdout = %q, want nothing", out)
			}
			if n := countExchanges(t, dir); n != 5 {
				t.Errorf("exchanges = %d, want 5", n)
			}
		})
	}
}

func TestPruneJSON_ErrorsAndEmptyAnswers(t *testing.T) {
	t.Run("usage", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "store")
		code, out, _ := pruneAgent(t, dir, false, "--json", "--yes", "--older-than", "0d")
		doc := oneDoc[pruneDoc](t, out)
		if code != exitConfig || doc.Error == nil || doc.Error.Code != "usage" {
			t.Errorf("exit %d, doc %s", code, out)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("the capture dir exists after a usage error (stat err %v)", err)
		}
	})
	t.Run("unknown flag", func(t *testing.T) {
		code, out, _ := pruneAgent(t, t.TempDir(), false, "--json", "--older-than", "30d", "--nope")
		doc := oneDoc[pruneDoc](t, out)
		if code != exitConfig || doc.Error == nil || doc.Error.Code != "usage" {
			t.Errorf("exit %d, doc %s", code, out)
		}
	})
	t.Run("no store", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "store")
		code, out, _ := pruneAgent(t, dir, false, "--json", "--dry-run", "--older-than", "30d")
		doc := oneDoc[pruneDoc](t, out)
		if code != exitOK || doc.StoreFound || doc.Plan != nil || doc.Error != nil || doc.Cutoff == "" {
			t.Errorf("exit %d, doc %s", code, out)
		}
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("the capture dir was created (stat err %v)", err)
		}
	})
	t.Run("nothing older", func(t *testing.T) {
		dir := t.TempDir()
		seedPrune(t, dir)
		code, out, _ := pruneAgent(t, dir, false, "--json", "--yes", "--older-than", "36500d")
		doc := oneDoc[pruneDoc](t, out)
		if code != exitOK || doc.Plan == nil || doc.Plan.Sessions != 0 || doc.Plan.Calls != 0 || doc.Result != nil || doc.Error != nil {
			t.Errorf("exit %d, doc %s", code, out)
		}
		if n := countExchanges(t, dir); n != 5 {
			t.Errorf("exchanges = %d, want 5", n)
		}
	})
}

func TestJSONFlagIn(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want bool
	}{
		{nil, false},
		{[]string{"--json"}, true},
		{[]string{"-json"}, true},
		{[]string{"--json=true"}, true},
		{[]string{"--json=false"}, false},
		{[]string{"--json", "--json=0"}, false},
		{[]string{"--", "--json"}, false},
		{[]string{"json"}, false},
		{[]string{"--jsonx"}, false},
	} {
		if got := jsonFlagIn(tc.args); got != tc.want {
			t.Errorf("jsonFlagIn(%q) = %v, want %v", tc.args, got, tc.want)
		}
	}
}

// exportAgent runs `gateway export args...` with stdin that must not be read and no terminal.
func exportAgent(t *testing.T, dir string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut syncBuffer
	env := map[string]string{"GATEWAY_CAPTURE_DIR": dir}
	code = run(t.Context(), deps{
		args: append([]string{"export"}, args...),
		lookupEnv: func(name string) (string, bool) {
			v, ok := env[name]
			return v, ok
		},
		stdout:     &out,
		stderr:     &errOut,
		stdin:      noRead{t},
		isTerminal: func(io.Reader) bool { return false },
	})
	return code, out.String(), errOut.String()
}

func TestExportJSON_ErrorsAreOneDocumentAndNothingIsAsked(t *testing.T) {
	dir := exportStore(t)
	id := sessionURLID("local", "claude-code", exportSession)

	// success: the export itself, unchanged, with no terminal and nothing read
	code, out, errOut := exportAgent(t, dir, "--json", "-format", "json", id)
	if code != exitOK || !strings.Contains(out, `"llm-gateway.session-export"`) {
		t.Fatalf("exit %d, err %q, out %.300s", code, errOut, out)
	}

	missing := sessionURLID("local", "claude-code", "no-such-session")
	for _, tc := range []struct {
		name    string
		args    []string
		exit    int
		code    string
		session string
	}{
		{"unknown session", []string{"--json", missing}, exitRuntime, "session_not_found", missing},
		{"bad format", []string{"--json", "-format", "pdf", id}, exitConfig, "usage", ""},
		{"no id", []string{"--json"}, exitConfig, "usage", ""},
		{"flag after the id", []string{id, "-nope", "--json"}, exitConfig, "usage", ""},
		{"file exists", []string{"--json", "-o", filepath.Join(dir, "gateway.db"), id}, exitRuntime, "file_exists", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			code, out, _ := exportAgent(t, dir, tc.args...)
			if code != tc.exit {
				t.Errorf("exit = %d, want %d", code, tc.exit)
			}
			doc := oneDoc[exportErrDoc](t, out)
			if doc.Schema != "llm-gateway.export-error" || doc.Version != 1 || doc.Error.Code != tc.code || doc.Error.Session != tc.session || doc.Error.Message == "" {
				t.Errorf("doc = %s", out)
			}
		})
	}

	// without --json an error writes nothing on stdout, as before
	if code, out, _ := exportAgent(t, dir, missing); code != exitRuntime || out != "" {
		t.Errorf("text mode: exit %d, stdout %q", code, out)
	}
}

func TestExportJSON_NoStore(t *testing.T) {
	code, out, _ := exportAgent(t, filepath.Join(t.TempDir(), "none"), "--json", sessionURLID("local", "claude-code", "x"))
	doc := oneDoc[exportErrDoc](t, out)
	if code != exitRuntime || doc.Error.Code != "store_not_found" {
		t.Errorf("exit %d, doc %s", code, out)
	}
}
