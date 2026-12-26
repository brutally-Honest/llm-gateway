package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

var filesNow = time.Date(2026, 5, 20, 12, 0, 0, 0, time.UTC)

// filesStore is a store with a made-up session that created a file and changed it, its path
// being inside folder. The store stays open, as under a running gateway.
func filesStore(t *testing.T, folder string) (dir, path string) {
	t.Helper()
	dir = t.TempDir()
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	path = filepath.Join(folder, "a.go")
	at := func(sec int) time.Time { return filesNow.Add(time.Duration(sec-3600) * time.Second) }
	id := store.SessionIdent{Principal: core.PrincipalLocal, Client: "claude-code", Key: "made-up"}
	for i, phase := range []core.HarnessPhase{core.PhasePreTool, core.PhasePostTool} {
		rec := &store.HookRecord{PrincipalID: id.Principal, Client: id.Client, Seq: int64(i + 1), ReceivedAt: at(10 + i),
			Payload: []byte(fmt.Sprintf(`{"n":%d}`, i)), Event: core.HarnessEvent{Phase: phase, SessionKey: id.Key,
				ToolCallID: "t1", ToolName: "Write", ToolInput: []byte(`{"file_path":"` + path + `"}`)}}
		if err := s.SaveHook(t.Context(), rec); err != nil {
			t.Fatal(err)
		}
	}
	v1, v2 := []byte("one\n"), []byte("one\ntwo\x1b[2J\n")
	change := func(c core.FileChange, sec int, before, after []byte) core.Effect {
		e := core.Effect{Kind: core.EffectFileChange, At: at(sec), Principal: id.Principal, Client: id.Client, SessionKey: id.Key,
			Root: folder, Path: path, Change: c, Size: int64(len(after)), Mode: "git", AfterHash: store.ContentHash(after),
			WindowFrom: at(9), WindowTo: at(sec)}
		if before != nil {
			e.BeforeHash = store.ContentHash(before)
		}
		return e
	}
	cp := store.Checkpoint{Effects: []core.Effect{change(core.FileCreated, 12, nil, v1), change(core.FileModified, 20, v1, v2)},
		Copies: [][]byte{v1, v2}}
	if err := s.SaveCheckpoint(t.Context(), id, cp); err != nil {
		t.Fatal(err)
	}
	return dir, path
}

func runFilesCmd(t *testing.T, dir string, args ...string) (int, string, string) {
	t.Helper()
	var out, errs bytes.Buffer
	cmd := readCommand("files")
	if cmd == nil {
		t.Fatal("gateway files is not a command")
	}
	code := cmd(t.Context(), deps{args: append([]string{"files"}, args...), stdout: &out, stderr: &errs, stdin: noRead{t},
		now: func() time.Time { return filesNow },
		lookupEnv: func(k string) (string, bool) {
			if k == "GATEWAY_CAPTURE_DIR" {
				return dir, true
			}
			return "", false
		}})
	return code, out.String(), errs.String()
}

func decodeDoc(t *testing.T, b []byte) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("%v: %s", err, b)
	}
	return m
}

// 070 AC17: `gateway files` answers what the API answers, with format and version, for the
// list and for one file (with who made each change and, with --diffs, its diff).
func TestFilesCommand_AgreesWithTheAPI(t *testing.T) {
	folder := t.TempDir()
	dir, path := filesStore(t, folder)
	t.Chdir(folder)
	r, err := store.OpenReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	const addr = "127.0.0.1:1"
	api := ui.Handler(ui.Deps{Addr: addr, Ctx: t.Context(), Reader: r, Rules: uiRules(), Now: func() time.Time { return filesNow }})
	get := func(u string) map[string]any {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "http://"+addr+u, nil)
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d %s", u, rec.Code, rec.Body)
		}
		return decodeDoc(t, rec.Body.Bytes())
	}
	// command runs the command and takes format and version off its document.
	command := func(format string, args ...string) map[string]any {
		t.Helper()
		code, out, errs := runFilesCmd(t, dir, append(args, "--json")...)
		if code != exitOK || !strings.HasPrefix(out, `{"format":"`+format+`","version":1,`) {
			t.Fatalf("files %v: exit %d, %s %s", args, code, out, errs)
		}
		m := decodeDoc(t, []byte(out))
		delete(m, "format")
		delete(m, "version")
		return m
	}

	y, m, day := filesNow.Date()
	since := url.QueryEscape(time.Date(y, m, day-29, 0, 0, 0, 0, time.UTC).Format(time.RFC3339))
	list := command("llm-gateway.files", "--match", "a.g", "--limit", "5")
	if want := get("/api/files?since=" + since + "&q=a.g&limit=5"); !reflect.DeepEqual(list, want) || list["total"] != 1.0 {
		t.Errorf("list = %v\nwant %v", list, want)
	}

	history := command("llm-gateway.file-history", "a.go", "--diffs") // from the current folder
	items := history["items"].([]any)
	if len(items) != 2 {
		t.Fatalf("items = %v", items)
	}
	p := url.QueryEscape(path)
	for _, it := range items {
		c := it.(map[string]any)
		id := int64(c["effect_id"].(float64))
		by := get(fmt.Sprintf("/api/files/by?path=%s&ids=%d", p, id))["items"].([]any)
		if !reflect.DeepEqual(c["by"], by[0]) || c["by"].(map[string]any)["label"] != "named" {
			t.Errorf("by = %v, want %v", c["by"], by[0])
		}
		if c["has_diff"] == true {
			want := get(fmt.Sprintf("/api/effects/%d/diff", id))["diff"]
			if c["diff"] != want {
				t.Errorf("diff = %v, want %v", c["diff"], want)
			}
		} else if _, ok := c["diff"]; ok {
			t.Errorf("a change with no diff has one: %v", c)
		}
		delete(c, "by")
		delete(c, "diff")
	}
	if want := get("/api/files/history?path=" + p); !reflect.DeepEqual(history, want) {
		t.Errorf("history = %v\nwant %v", history, want)
	}
}

// 070 AC17: the text output holds no control characters of stored text; errors keep their
// codes and exit codes.
func TestFilesCommand_TextAndErrors(t *testing.T) {
	folder := t.TempDir()
	dir, path := filesStore(t, folder)
	code, out, _ := runFilesCmd(t, dir)
	if code != exitOK || !strings.Contains(out, path) || !strings.Contains(out, "modified") {
		t.Errorf("list: exit %d, %q", code, out)
	}
	code, out, _ = runFilesCmd(t, dir, path, "--diffs")
	if code != exitOK || !strings.Contains(out, "+two") || !strings.Contains(out, "Write | main agent") || strings.ContainsRune(out, 0x1b) {
		t.Errorf("history: exit %d, %q", code, out)
	}
	code, out, _ = runFilesCmd(t, dir, "--match", "%", "--json")
	if code != exitOK || !strings.Contains(out, `"items":[],"total":0,"next_after":null`) {
		t.Errorf("no match: exit %d, %s", code, out)
	}
	code, out, _ = runFilesCmd(t, dir, path, "--since", "2026-06-01T00:00:00Z", "--json")
	if code != exitOK || !strings.Contains(out, `"items":[]`) {
		t.Errorf("history since later: exit %d, %s", code, out)
	}
	for _, c := range []struct {
		args []string
		code string
		exit int
	}{
		{[]string{filepath.Join(folder, "none.go")}, readErrNoFile, exitRuntime},
		{[]string{"a", "b"}, readErrUsage, exitConfig},
		{[]string{""}, readErrUsage, exitConfig},
		{[]string{"--diffs"}, readErrUsage, exitConfig},
		{[]string{path, "--match", "x"}, readErrUsage, exitConfig},
		{[]string{"--limit", "0"}, readErrUsage, exitConfig},
		{[]string{"--since", "soon"}, readErrUsage, exitConfig},
	} {
		code, out, _ := runFilesCmd(t, dir, append(c.args, "--json")...)
		if code != c.exit || !strings.Contains(out, `"code":"`+c.code+`"`) {
			t.Errorf("files %q: exit %d, %s; want %d %s", c.args, code, out, c.exit, c.code)
		}
	}
}

// 070 AC17: a path through a linked folder finds the file, deleted or not; --diffs is bounded;
// a diff whose content is gone is said to be.
func TestFilesCommand_LinksAndDiffBounds(t *testing.T) {
	folder, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir, path := filesStore(t, folder) // the file itself is not on disk, as a deleted one
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(folder, link); err != nil {
		t.Fatal(err)
	}
	through := filepath.Join(link, "a.go")
	code, out, _ := runFilesCmd(t, dir, through, "--json")
	if code != exitOK || !strings.Contains(out, `"path":"`+path+`"`) {
		t.Errorf("through a link: exit %d, %s", code, out)
	}
	if got := resolveFolder(filepath.Join(link, "gone", "x.go")); got != filepath.Join(folder, "gone", "x.go") {
		t.Errorf("a deleted folder under a link = %s", got)
	}

	most, budget := filesDiffMax, filesDiffBudget
	t.Cleanup(func() { filesDiffMax, filesDiffBudget = most, budget })
	filesDiffMax, filesDiffBudget = 20, 20
	code, out, _ = runFilesCmd(t, dir, path, "--diffs", "--json")
	items := decodeDoc(t, []byte(out))["items"].([]any)
	newest := items[0].(map[string]any)
	if text, _ := newest["diff"].(string); code != exitOK || newest["diff_truncated"] != true || text == "" || len(text) > 20 {
		t.Errorf("cut: exit %d, %v", code, newest)
	}
	filesDiffBudget = 0
	code, out, _ = runFilesCmd(t, dir, path, "--diffs")
	if code != exitOK || !strings.Contains(out, "left out") || strings.Contains(out, "@@") {
		t.Errorf("no room: exit %d, %q", code, out)
	}
	filesDiffMax, filesDiffBudget = most, budget

	db, err := sql.Open("sqlite", filepath.Join(dir, store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec("DELETE FROM content WHERE hash = ?", store.ContentHash([]byte("one\n"))); err != nil {
		t.Fatal(err)
	}
	code, out, _ = runFilesCmd(t, dir, path, "--diffs")
	if code != exitOK || !strings.Contains(out, "the diff is not available") {
		t.Errorf("gone: exit %d, %q", code, out)
	}
	code, out, _ = runFilesCmd(t, dir, path, "--diffs", "--json")
	if code != exitOK || !strings.Contains(out, `"diff_unavailable":true`) {
		t.Errorf("gone, json: exit %d, %s", code, out)
	}
}

// Only a named tool is shown as a fact, and no character reorders or drives the terminal.
func TestFilesCommand_Words(t *testing.T) {
	got := byWords(&ui.FileBy{Label: "only_one", Tool: &ui.ByRef{Name: "Edit"}, Session: ui.BySession{ID: "s", Title: "a\u202eb\u2066c"}})
	if got != "Edit | main agent | only one running | a\ufffdb\ufffdc | s" {
		t.Errorf("only one = %q", got)
	}
	if got := byWords(&ui.FileBy{Label: "named", Tool: &ui.ByRef{Name: "Edit"}}); strings.Contains(got, "running") || strings.Contains(got, "named") {
		t.Errorf("named = %q", got)
	}
	var b bytes.Buffer
	next := "c"
	filesText(&b, ui.FilesPage{Items: make([]ui.FileRow, filesMaxLimit), Total: filesMaxLimit + 1})
	historyText(&b, fileHistoryDoc{Items: make([]fileChangeDoc, filesMaxLimit), NextAfter: &next})
	if strings.Contains(b.String(), "--limit") {
		t.Error("the --limit hint is printed at the largest limit")
	}
}
