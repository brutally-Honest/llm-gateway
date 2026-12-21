package main

import (
	"database/sql"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// seedPrune writes a small made-up store to dir: session "old-s" (two calls, 40 days old),
// session "new-s" (one recent call), a call with no session 50 days old and one with no
// session an hour old.
func seedPrune(t *testing.T, dir string) {
	t.Helper()
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	now := time.Now()
	save := func(id, key string, start time.Time) {
		t.Helper()
		ex := &core.Exchange{RequestID: id, PrincipalID: core.PrincipalLocal, Protocol: "anthropic",
			Client: "claude-code", Auth: core.AuthAPIKey, Method: "POST", Path: "/v1/messages", Status: 200,
			SessionKey: key, Start: start, End: start.Add(time.Second)}
		if err := s.SaveExchange(t.Context(), ex); err != nil {
			t.Fatal(err)
		}
	}
	day := 24 * time.Hour
	save("old-1", "old-s", now.Add(-40*day))
	save("old-2", "old-s", now.Add(-40*day+time.Minute))
	save("new-1", "new-s", now.Add(-time.Hour))
	save("loose-old", "", now.Add(-50*day))
	save("loose-new", "", now.Add(-time.Hour))
}

// countExchanges counts the exchanges rows of the store in dir.
func countExchanges(t *testing.T, dir string) int {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM exchanges`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// pruneRun runs `gateway prune args...` on the store in dir, with stdin as typed and a
// terminal or not.
func pruneRun(t *testing.T, dir, stdin string, terminal bool, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut syncBuffer
	env := map[string]string{"GATEWAY_CAPTURE_DIR": dir}
	code = run(t.Context(), deps{
		args: append([]string{"prune"}, args...),
		lookupEnv: func(name string) (string, bool) {
			v, ok := env[name]
			return v, ok
		},
		stdout:     &out,
		stderr:     &errOut,
		stdin:      strings.NewReader(stdin),
		isTerminal: func(io.Reader) bool { return terminal },
	})
	return code, out.String(), errOut.String()
}

// AC9, E12: a bad --older-than is a usage error that creates and changes nothing.
func TestPrune_RejectsBadOlderThan(t *testing.T) {
	for _, v := range []string{"", "0d", "-1d", "30", "30h", "1.5d", "1e3d", "+5d", "d", "36501d", " 30d", "30d ", "30D", "99999999999999999999d"} {
		t.Run(fmt.Sprintf("%q", v), func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "store")
			args := []string{"--yes"}
			if v != "" {
				args = append(args, "--older-than", v)
			}
			code, out, errOut := pruneRun(t, dir, "", true, args...)
			if code != exitConfig {
				t.Errorf("exit = %d, want %d (out %q, err %q)", code, exitConfig, out, errOut)
			}
			if _, err := os.Stat(dir); !os.IsNotExist(err) {
				t.Errorf("the capture dir exists after a usage error (stat err %v)", err)
			}
		})
	}
}

// AC9: a bad --older-than leaves an existing store alone.
func TestPrune_BadValueChangesNothing(t *testing.T) {
	dir := t.TempDir()
	seedPrune(t, dir)
	if code, _, _ := pruneRun(t, dir, "", true, "--yes", "--older-than", "0d"); code != exitConfig {
		t.Fatalf("exit = %d, want %d", code, exitConfig)
	}
	if n := countExchanges(t, dir); n != 5 {
		t.Errorf("exchanges = %d, want 5", n)
	}
}

// parseOlderThan takes whole days from 1 to 36500 and the letter d; leading zeros are
// accepted and mean the same number.
func TestParseOlderThan(t *testing.T) {
	for in, want := range map[string]int{"1d": 1, "30d": 30, "36500d": 36500, "007d": 7} {
		if got, ok := parseOlderThan(in); !ok || got != want {
			t.Errorf("parseOlderThan(%q) = %d, %v; want %d, true", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "d", "0d", "00d", "-1d", "+1d", "1.0d", "1e1d", "36501d", "30", "30m", "3 0d", "٣d"} {
		if got, ok := parseOlderThan(in); ok {
			t.Errorf("parseOlderThan(%q) = %d, true; want refused", in, got)
		}
	}
}

// AC10: no store in the folder: say so, exit 0, create nothing.
func TestPrune_NoStoreCreatesNothing(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "store")
	code, out, _ := pruneRun(t, dir, "", true, "--older-than", "30d")
	if code != exitOK {
		t.Fatalf("exit = %d, want 0", code)
	}
	if !strings.Contains(out, "nothing to clean up: no store in "+dir) {
		t.Errorf("output = %q", out)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("the capture dir was created (stat err %v)", err)
	}
	// An empty folder gets no store either.
	empty := t.TempDir()
	if code, _, _ := pruneRun(t, empty, "", false, "--older-than", "30d", "--yes"); code != exitOK {
		t.Fatalf("empty folder: exit = %d, want 0", code)
	}
	if ents, _ := os.ReadDir(empty); len(ents) != 0 {
		t.Errorf("empty folder now holds %d entries", len(ents))
	}
}

// AC8: --dry-run prints the plan, never asks, and changes nothing.
func TestPrune_DryRunChangesNothing(t *testing.T) {
	dir := t.TempDir()
	seedPrune(t, dir)
	code, out, errOut := pruneRun(t, dir, "", false, "--older-than", "30d", "--dry-run")
	if code != exitOK {
		t.Fatalf("exit = %d, err %q", code, errOut)
	}
	t.Logf("dry run output:\n%s", out)
	for _, want := range []string{"Cutoff: ", "This would delete", "sessions     1", "calls        3", "back to the disk", "for reuse", "dry run: nothing was deleted"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Delete?") {
		t.Errorf("a dry run asked a question:\n%s", out)
	}
	if n := countExchanges(t, dir); n != 5 {
		t.Errorf("exchanges = %d after a dry run, want 5", n)
	}
}

// AC8: "n", an empty line and end of input delete nothing; "y" and "YES" delete.
func TestPrune_Asks(t *testing.T) {
	for _, tc := range []struct {
		answer string
		delete bool
	}{{"n\n", false}, {"\n", false}, {"", false}, {"maybe\n", false}, {"y\n", true}, {" YES \n", true}, {"Yes\n", true}} {
		t.Run(fmt.Sprintf("%q", tc.answer), func(t *testing.T) {
			dir := t.TempDir()
			seedPrune(t, dir)
			code, out, errOut := pruneRun(t, dir, tc.answer, true, "--older-than", "30d")
			if code != exitOK {
				t.Fatalf("exit = %d, err %q", code, errOut)
			}
			if !strings.Contains(out, "Delete? [y/N] ") {
				t.Errorf("no question in %q", out)
			}
			want, wantOut := 5, "nothing deleted"
			if tc.delete {
				want, wantOut = 2, "Deleted: 1 sessions, 3 calls"
			}
			if n := countExchanges(t, dir); n != want {
				t.Errorf("exchanges = %d, want %d", n, want)
			}
			if !strings.Contains(out, wantOut) {
				t.Errorf("output lacks %q:\n%s", wantOut, out)
			}
		})
	}
}

// AC8, AC11: --yes deletes without a question and without a terminal, and the report names
// what was given back to the disk and what stays free inside the database.
func TestPrune_YesWithoutTerminal(t *testing.T) {
	dir := t.TempDir()
	seedPrune(t, dir)
	code, out, errOut := pruneRun(t, dir, "", false, "--older-than", "30d", "--yes")
	if code != exitOK {
		t.Fatalf("exit = %d, err %q", code, errOut)
	}
	t.Logf("real run output:\n%s", out)
	if strings.Contains(out, "Delete?") {
		t.Errorf("--yes asked a question:\n%s", out)
	}
	for _, want := range []string{"Deleted: 1 sessions, 3 calls, 0 hook events", "Given back to the disk: ", "Free inside the database for reuse: ", "not given back to the disk", "Took "} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if n := countExchanges(t, dir); n != 2 {
		t.Errorf("exchanges = %d, want 2 (the recent session's call and the recent loose call)", n)
	}
	// A second run finds nothing, and does not ask.
	code, out, _ = pruneRun(t, dir, "", false, "--older-than", "30d", "--yes")
	if code != exitOK || !strings.Contains(out, "nothing older than 30 days") {
		t.Errorf("second run: exit %d, output %q", code, out)
	}
}

// AC9: no terminal and neither --yes nor --dry-run: change nothing, say to use --yes.
func TestPrune_NoTerminalWithoutYesRefuses(t *testing.T) {
	dir := t.TempDir()
	seedPrune(t, dir)
	code, out, errOut := pruneRun(t, dir, "y\n", false, "--older-than", "30d")
	if code != exitConfig {
		t.Fatalf("exit = %d, want %d", code, exitConfig)
	}
	if !strings.Contains(errOut, "--yes") {
		t.Errorf("stderr does not say to use --yes: %q", errOut)
	}
	if strings.Contains(out, "Delete?") {
		t.Errorf("asked a question with nobody to answer: %q", out)
	}
	if n := countExchanges(t, dir); n != 5 {
		t.Errorf("exchanges = %d, want 5", n)
	}
}

// AC8: single-dash flags work as double-dash ones, and a positional argument is refused.
func TestPrune_FlagForms(t *testing.T) {
	dir := t.TempDir()
	seedPrune(t, dir)
	if code, _, _ := pruneRun(t, dir, "", true, "-older-than", "30d", "-dry-run"); code != exitOK {
		t.Errorf("single dash: exit = %d", code)
	}
	if code, _, _ := pruneRun(t, dir, "", true, "--older-than", "30d", "--dry-run", "extra"); code != exitConfig {
		t.Errorf("positional argument: exit = %d, want %d", code, exitConfig)
	}
	if code, _, _ := pruneRun(t, dir, "", true, "--bogus"); code != exitConfig {
		t.Errorf("unknown flag: exit = %d, want %d", code, exitConfig)
	}
	if code, out, _ := pruneRun(t, dir, "", true, "--help"); code != exitOK || !strings.Contains(out, "prune --older-than") {
		t.Errorf("--help: exit %d, output %q", code, out)
	}
}

// seedLegacy writes two parsed calls into dir as a version before spec 061 left them: no
// references, and every call at or below legacy_below.
func seedLegacy(t *testing.T, dir string) {
	t.Helper()
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"legacy-1", "legacy-2"} {
		ex := &core.Exchange{RequestID: id, PrincipalID: core.PrincipalLocal, Protocol: "anthropic",
			Client: "claude-code", Auth: core.AuthAPIKey, Method: "POST", Path: "/v1/messages", Status: 200,
			Start: time.Now(), End: time.Now()}
		if err := s.SaveExchange(t.Context(), ex); err != nil {
			t.Fatal(err)
		}
		evs := []core.Event{{Kind: core.KindRequest, Request: &core.RequestEvent{Model: "m",
			System: []byte(`"system of ` + id + `"`), HasSystem: true}}}
		stored, contents, err := core.Canonicalize(evs, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.SaveParse(t.Context(), id, core.PrincipalLocal, core.ParseOK, stored, contents); err != nil {
			t.Fatal(err)
		}
	}
	_ = s.Close()
	db, err := sql.Open("sqlite", filepath.Join(dir, store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for _, q := range []string{`DELETE FROM event_content`, `DELETE FROM content_links`,
		`UPDATE prune_state SET legacy_below = (SELECT MAX(rowid) FROM exchanges)`} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
}

// Review 2, item 2: content normal use queued (snapshot copies replaced) is not an
// interrupted cleanup. With nothing old the CLI says so and offers nothing; a session an
// earlier cleanup left marked is described as an interrupted cleanup to finish.
func TestPrune_NormalLeftoversAreNothingOld(t *testing.T) {
	dir := t.TempDir()
	seedPrune(t, dir)
	if code, _, _ := pruneRun(t, dir, "", false, "--older-than", "30d", "--yes"); code != exitOK {
		t.Fatalf("first run: exit %d", code)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	for i := range 50 {
		if _, err := db.Exec(`INSERT INTO prune_pending (hash) VALUES (?)`, fmt.Sprintf("%064x", i+1)); err != nil {
			t.Fatal(err)
		}
	}
	code, out, _ := pruneRun(t, dir, "", false, "--older-than", "30d", "--dry-run")
	if code != exitOK || !strings.Contains(out, "nothing older than 30 days") || strings.Contains(out, "stopped before its end") {
		t.Errorf("normal leftovers: exit %d, output %q; want nothing older and no interrupted cleanup", code, out)
	}
	if _, err := db.Exec(`INSERT INTO prune_marks VALUES (?, 'client-a', 'gone', 1)`, string(core.PrincipalLocal)); err != nil {
		t.Fatal(err)
	}
	code, out, _ = pruneRun(t, dir, "", false, "--older-than", "30d", "--dry-run")
	if code != exitOK || !strings.Contains(out, "An earlier cleanup stopped before its end; this one finishes it too.") {
		t.Errorf("a session left marked: exit %d, output %q; want the interrupted cleanup named", code, out)
	}
}
