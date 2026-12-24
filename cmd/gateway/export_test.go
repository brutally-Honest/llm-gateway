package main

import (
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	_ "modernc.org/sqlite"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

const exportSession = "fixture-id-1"

// fixtureStore builds a store from the committed session fixture (the timeline tests use
// the same one) and returns its directory.
func fixtureStore(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	subs, err := filepath.Glob("../../testdata/sessions/*")
	if err != nil || len(subs) != 1 {
		t.Fatalf("want one session fixture, got %v (%v)", subs, err)
	}
	for _, f := range []struct{ file, table string }{
		{"content.jsonl", "content"}, {"exchanges.jsonl", "exchanges"}, {"events.jsonl", "events"},
	} {
		raw, err := os.ReadFile(filepath.Join(subs[0], f.file))
		if err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
			var row map[string]any
			if err := json.Unmarshal([]byte(line), &row); err != nil {
				t.Fatal(err)
			}
			if f.table == "content" {
				row["size"] = len(row["data"].(string))
				row["location"] = "inline"
			}
			cols := make([]string, 0, len(row))
			for k := range row {
				cols = append(cols, k)
			}
			sort.Strings(cols)
			args := make([]any, len(cols))
			for i, c := range cols {
				args[i] = row[c]
			}
			q := "INSERT INTO " + f.table + " (" + strings.Join(cols, ",") + ") VALUES (?" + strings.Repeat(",?", len(cols)-1) + ")"
			if _, err := db.Exec(q, args...); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dir
}

// sessionURLID is the id the UI uses in /api/sessions/{id}/view.
func sessionURLID(principal, client, key string) string {
	b, _ := json.Marshal([]string{principal, client, key})
	return base64.RawURLEncoding.EncodeToString(b)
}

func exportRun(t *testing.T, dir string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	var out, errOut syncBuffer
	env := map[string]string{"GATEWAY_CAPTURE_DIR": dir}
	code = run(t.Context(), deps{
		args: append([]string{"export"}, args...),
		lookupEnv: func(name string) (string, bool) {
			v, ok := env[name]
			return v, ok
		},
		stdout: &out,
		stderr: &errOut,
	})
	return code, out.String(), errOut.String()
}

// exportCmd is exportRun with both streams in one string, for the tests that only look
// for a message.
func exportCmd(t *testing.T, dir string, args ...string) (int, string) {
	t.Helper()
	code, out, errOut := exportRun(t, dir, args...)
	return code, out + errOut
}

// seedEffects stores a file change and a network connection for the fixture session, at a
// time inside its range. With missing, it adds a second change whose stored copies are not
// in the store, so the view cannot read them.
func seedEffects(t *testing.T, dir string, missing bool) {
	t.Helper()
	r, err := store.OpenReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := r.SessionRows(0)
	_ = r.Close()
	if err != nil {
		t.Fatal(err)
	}
	var at time.Time
	for _, sr := range rows {
		if sr.SessionKey == exportSession {
			at = time.Unix(0, sr.First+(sr.Last-sr.First)/2)
		}
	}
	if at.IsZero() {
		t.Fatal("fixture session not found")
	}
	base := core.Effect{Principal: "local", Client: "claude-code", SessionKey: exportSession, At: at}
	change := base
	change.Kind, change.Root, change.Path, change.Change, change.Size, change.Mode =
		core.EffectFileChange, "/work", "/work/notes `x`.md", core.FileCreated, 12, "scan"
	conn := base
	conn.Kind, conn.Host, conn.Port, conn.Via, conn.BytesUp, conn.BytesDown, conn.EndedAt, conn.Outcome =
		core.EffectNetConn, "example.com", 443, "connect", 10, 20, at.Add(time.Second), core.NetOutcome("ok")
	effs := []core.Effect{change, conn}
	var copies [][]byte
	if missing {
		lost := base
		lost.Kind, lost.Root, lost.Path, lost.Change, lost.Size, lost.Mode =
			core.EffectFileChange, "/work", "/work/lost.go", core.FileModified, 5, "scan"
		before, after := []byte("one\n"), []byte("one\ntwo\n")
		bh, ah := sha256.Sum256(before), sha256.Sum256(after)
		lost.BeforeHash, lost.AfterHash = hex.EncodeToString(bh[:]), hex.EncodeToString(ah[:])
		effs = append(effs, lost)
		copies = [][]byte{before, after}
	}
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveEffects(t.Context(), effs, copies); err != nil {
		_ = s.Close()
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if missing {
		// Say the two copies live in blob files that were never written, as when a blob
		// was deleted: the content is then permanently unavailable.
		db, err := sql.Open("sqlite", filepath.Join(dir, store.DBName))
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = db.Close() }()
		if _, err := db.Exec(`UPDATE content SET location = 'blob', data = NULL WHERE hash IN (?, ?)`,
			effs[2].BeforeHash, effs[2].AfterHash); err != nil {
			t.Fatal(err)
		}
	}
}

// exportStore is the fixture store with one file change and one connection stored.
func exportStore(t *testing.T) string {
	t.Helper()
	dir := fixtureStore(t)
	seedEffects(t, dir, false)
	return dir
}

func TestExport_WritesMarkdownToStdout(t *testing.T) { // AC7, AC10, no -o
	dir := exportStore(t)
	code, out := exportCmd(t, dir, sessionURLID("local", "claude-code", exportSession))
	if code != exitOK {
		t.Fatalf("exit %d, output:\n%s", code, out)
	}
	if !strings.Contains(out[:min(len(out), 600)], "secrets") {
		t.Errorf("AC10: warning missing at the top:\n%.600s", out)
	}
	if !strings.Contains(out, "## Turn 1") {
		t.Errorf("AC7: no turn in the export:\n%s", out)
	}
}

func TestExport_UnknownSessionExits1NamingIt(t *testing.T) { // AC8
	dir := exportStore(t)
	id := sessionURLID("local", "claude-code", "no-such-session")
	code, out := exportCmd(t, dir, id)
	if code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if !strings.Contains(out, id) {
		t.Errorf("message must name the id %q:\n%s", id, out)
	}
	code, out = exportCmd(t, dir, "not-an-id")
	if code != 1 || !strings.Contains(out, "not-an-id") {
		t.Errorf("garbage id: exit %d, out %q", code, out)
	}
}

func TestExport_OutputFileIs0600AndNeverOverwritten(t *testing.T) { // AC9
	dir := exportStore(t)
	id := sessionURLID("local", "claude-code", exportSession)
	target := filepath.Join(t.TempDir(), "s.md")
	code, out := exportCmd(t, dir, "-o", target, id)
	if code != exitOK {
		t.Fatalf("exit %d:\n%s", code, out)
	}
	if strings.Contains(out, "## Turn") {
		t.Errorf("with -o nothing of the export goes to stdout:\n%s", out)
	}
	fi, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
	first, _ := os.ReadFile(target)
	if !strings.Contains(string(first), "secrets") {
		t.Errorf("file lacks the warning")
	}
	if err := os.WriteFile(target, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out = exportCmd(t, dir, "-o", target, id)
	if code != 1 {
		t.Fatalf("existing file: exit %d, want 1", code)
	}
	if !strings.Contains(out, target) {
		t.Errorf("message must name the file:\n%s", out)
	}
	if b, _ := os.ReadFile(target); string(b) != "mine" {
		t.Errorf("existing file was changed: %q", b)
	}
}

func TestExport_UnknownSessionLeavesNoFile(t *testing.T) {
	dir := exportStore(t)
	target := filepath.Join(t.TempDir(), "s.md")
	code, _ := exportCmd(t, dir, "-o", target, sessionURLID("local", "claude-code", "nope"))
	if code != 1 {
		t.Fatalf("exit %d", code)
	}
	if _, err := os.Stat(target); err == nil {
		t.Errorf("a failed export left %s behind", target)
	}
}

func TestExport_HelpPrintsUsageAndExits0(t *testing.T) {
	for _, h := range []string{"-h", "--help"} {
		code, out := exportCmd(t, t.TempDir(), h)
		if code != exitOK || !strings.Contains(out, "gateway export") {
			t.Errorf("%s: exit %d, out %q", h, code, out)
		}
	}
	var out syncBuffer
	code := run(t.Context(), deps{args: []string{"help"}, stdout: &out})
	if code != exitOK || !strings.Contains(out.String(), "gateway export") {
		t.Errorf("main usage lacks export: %q", out.String())
	}
}

func TestExport_ArgumentErrors(t *testing.T) {
	dir := exportStore(t)
	if code, _ := exportCmd(t, dir); code == exitOK {
		t.Error("no id must fail")
	}
	if code, _ := exportCmd(t, dir, "a", "b"); code == exitOK {
		t.Error("two ids must fail")
	}
}

func TestExport_WorksWhileStoreIsOpenForWrite(t *testing.T) {
	dir := exportStore(t)
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	code, out := exportCmd(t, dir, sessionURLID("local", "claude-code", exportSession))
	if code != exitOK {
		t.Fatalf("exit %d with a writer open:\n%s", code, out)
	}
}

func TestExport_MatchesTheSessionView(t *testing.T) { // AC7
	dir := exportStore(t)
	id := sessionURLID("local", "claude-code", exportSession)
	r, err := store.OpenReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	view, incomplete, err := ui.SessionView(t.Context(), r, ui.ViewSettings{Rules: uiRules()}, id)
	if err != nil {
		t.Fatal(err)
	}
	if incomplete {
		t.Error("the seeded store reads as incomplete")
	}
	// the test must not pass by looping over nothing
	if len(view.Turns) == 0 || len(view.Files.Changed) == 0 || len(view.Sites.Items) == 0 {
		t.Fatalf("seeded view lacks parts: %d turns, %d changed files, %d sites",
			len(view.Turns), len(view.Files.Changed), len(view.Sites.Items))
	}
	_, out := exportCmd(t, dir, id)
	// every tool call is one full line, counted: the same name twice must show twice
	want := map[string]int{}
	var addSteps func(steps []timeline.Step)
	addTool := func(tl timeline.ToolLine) {
		want["Tool `"+tl.Name+"` ["+tl.State.Word+"]"]++
		if tl.Sub != nil {
			addSteps(tl.Sub.Steps)
		}
	}
	addSteps = func(steps []timeline.Step) {
		for _, s := range steps {
			for _, tl := range s.Tools {
				addTool(tl)
			}
		}
	}
	for _, tn := range view.Turns {
		if !strings.Contains(out, fmt.Sprintf("## Turn %d\n", tn.N)) {
			t.Errorf("turn %d missing", tn.N)
		}
		addSteps(tn.Steps)
		for _, tl := range tn.HookTools {
			addTool(tl)
		}
	}
	if len(want) == 0 {
		t.Fatal("fixture session has no tool calls")
	}
	for line, n := range want {
		if got := strings.Count(out, "- "+line); got != n {
			t.Errorf("%q appears %d times, the view has %d", line, got, n)
		}
	}
	for _, c := range view.Files.Changed {
		if !strings.Contains(out, "- ``"+c.FullPath+"``") {
			t.Errorf("changed file %s missing as a code span", c.FullPath)
		}
	}
	for _, s := range view.Sites.Items {
		if !strings.Contains(out, fmt.Sprintf("- `%s:%d`: %d connections", s.Host, s.Port, s.Connections)) {
			t.Errorf("site %s missing", s.Host)
		}
	}
}

func TestExport_FlagsMayFollowTheID(t *testing.T) {
	dir := exportStore(t)
	id := sessionURLID("local", "claude-code", exportSession)
	for name, args := range map[string]func(string) []string{
		"before": func(f string) []string { return []string{"-o", f, id} },
		"after":  func(f string) []string { return []string{id, "-o", f} },
		"both":   func(f string) []string { return []string{"-config", "", id, "-o", f} },
	} {
		target := filepath.Join(t.TempDir(), "s.md")
		code, out := exportCmd(t, dir, args(target)...)
		if code != exitOK {
			t.Errorf("%s: exit %d:\n%s", name, code, out)
			continue
		}
		if b, err := os.ReadFile(target); err != nil || !strings.Contains(string(b), "## Turn 1") {
			t.Errorf("%s: no export in the file (%v)", name, err)
		}
	}
	if code, _ := exportCmd(t, dir, id, "-o", filepath.Join(t.TempDir(), "x.md"), "extra"); code == exitOK {
		t.Error("a second positional after the flags must fail")
	}
}

func TestExport_PartialContentIsSaidAndExits0(t *testing.T) {
	dir := fixtureStore(t)
	seedEffects(t, dir, true)
	code, out, errOut := exportRun(t, dir, sessionURLID("local", "claude-code", exportSession))
	if code != exitOK {
		t.Fatalf("exit %d, want 0:\n%s", code, errOut)
	}
	if !strings.Contains(out, "this export is incomplete") {
		t.Errorf("the export does not say it is incomplete:\n%.800s", out)
	}
	if !strings.Contains(errOut, "export incomplete") {
		t.Errorf("no warning logged: %q", errOut)
	}
	if strings.Contains(out, "export incomplete") || strings.Contains(out, "gateway export:") {
		t.Errorf("a log line reached stdout:\n%.800s", out)
	}
}

func TestExport_WholeStoreSaysNothingIsIncomplete(t *testing.T) {
	dir := exportStore(t)
	code, out, errOut := exportRun(t, dir, sessionURLID("local", "claude-code", exportSession))
	if code != exitOK || strings.Contains(out, "incomplete") || errOut != "" {
		t.Errorf("exit %d, stdout incomplete=%v, stderr %q", code, strings.Contains(out, "incomplete"), errOut)
	}
}

func TestExport_ErrorsGoToStderrNotStdout(t *testing.T) {
	dir := exportStore(t)
	code, out, errOut := exportRun(t, dir, sessionURLID("local", "claude-code", "nope"))
	if code != 1 || out != "" || errOut == "" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
}
