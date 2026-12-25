package ui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// The file history API (spec 070 AC13): GET /api/files, /api/files/history and /api/files/by.

type filesEnv struct {
	*apiEnv
	seq int64
}

func newFilesEnv(t *testing.T) *filesEnv {
	t.Helper()
	e := newAPIEnv(t)
	r, err := store.OpenReader(e.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	e.h = testHandler(t, Deps{Addr: addr, Reader: r, Rules: map[string]ClientRules{"cc": attrTestRules{}},
		Now: func() time.Time { return baseTime.Add(time.Hour) }})
	return &filesEnv{apiEnv: e}
}

func fileAt(sec int) time.Time { return baseTime.Add(time.Duration(sec) * time.Second) }

// change stores one file change of session key, seen at second at by a checkpoint that started
// looking at second from. body is the file's new content; "" for a deleted file.
func (e *filesEnv) change(key, root, path string, c core.FileChange, from, at int, before, body string) {
	e.t.Helper()
	ef := core.Effect{Kind: core.EffectFileChange, At: fileAt(at), Principal: core.PrincipalLocal, Client: "cc",
		SessionKey: key, Root: root, Path: path, Change: c, Size: int64(len(body)), Mode: "git",
		WindowFrom: fileAt(from), WindowTo: fileAt(at)}
	var copies [][]byte
	if before != "" {
		ef.BeforeHash = store.ContentHash([]byte(before))
		copies = append(copies, []byte(before))
	}
	if body != "" {
		ef.AfterHash = store.ContentHash([]byte(body))
		copies = append(copies, []byte(body))
	}
	id := store.SessionIdent{Principal: core.PrincipalLocal, Client: "cc", Key: key}
	if err := e.s.SaveCheckpoint(e.t.Context(), id, store.Checkpoint{Effects: []core.Effect{ef}, Copies: copies}); err != nil {
		e.t.Fatal(err)
	}
}

func (e *filesEnv) hook(key string, phase core.HarnessPhase, tool, agent string, at int, input string) {
	e.t.Helper()
	e.seq++
	ev := core.HarnessEvent{Phase: phase, SessionKey: key, SourceName: string(phase), AgentID: agent}
	if tool != "" {
		ev.ToolCallID, ev.ToolName, ev.ToolInput = tool, "Edit", []byte(input)
	}
	rec := &store.HookRecord{PrincipalID: core.PrincipalLocal, Client: "cc", Seq: e.seq, ReceivedAt: fileAt(at),
		Payload: []byte(fmt.Sprintf(`{"n":%d}`, e.seq)), Event: ev}
	if err := e.s.SaveHook(e.t.Context(), rec); err != nil {
		e.t.Fatal(err)
	}
}

func getInto[T any](e *filesEnv, path string) T {
	e.t.Helper()
	rec := e.get(path)
	var out T
	if rec.Code != http.StatusOK {
		e.t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		e.t.Fatal(err)
	}
	return out
}

func filesURL(sinceSec int, rest string) string {
	return "/api/files?since=" + url.QueryEscape(fileAt(sinceSec).UTC().Format(time.RFC3339)) + rest
}

func historyURL(path, rest string) string {
	return "/api/files/history?path=" + url.QueryEscape(path) + rest
}

func pathsOf(p FilesPage) string {
	var out []string
	for _, f := range p.Items {
		out = append(out, fmt.Sprintf("%s:%d:%d:%s", f.Path, f.Changes, f.Sessions, f.LastChange))
	}
	return strings.Join(out, " ")
}

func TestFilesAPI_List(t *testing.T) {
	e := newFilesEnv(t)
	// deleted and re-created: three changes of one file
	e.change("s1", "/w", "/w/a b.go", core.FileCreated, 1, 2, "", "one\n")
	e.change("s1", "/w", "/w/a b.go", core.FileDeleted, 3, 4, "one\n", "")
	e.change("s2", "/w", "/w/a b.go", core.FileCreated, 40, 41, "", "one\n")
	// the same relative path in two project folders is two files
	e.change("s1", "/p", "/p/x.go", core.FileCreated, 5, 6, "", "p\n")
	e.change("s1", "/q", "/q/x.go", core.FileCreated, 5, 7, "", "p\n")
	// literal characters of a search
	e.change("s1", "/w", "/w/100%.txt", core.FileCreated, 8, 9, "", "v\n")
	e.change("s1", "/w", "/w/under_score.txt", core.FileCreated, 9, 10, "", "u\n")

	all := getInto[FilesPage](e, filesURL(0, ""))
	want := "/w/a b.go:3:2:created /w/under_score.txt:1:1:created /w/100%.txt:1:1:created /q/x.go:1:1:created /p/x.go:1:1:created"
	if got := pathsOf(all); got != want || all.Total != 5 || all.NextAfter != nil {
		t.Errorf("list = %s (total %d), want %s", got, all.Total, want)
	}
	if f := all.Items[0]; f.Name != "a b.go" || f.Folder != "/w" || f.LastAt != nsTime(fileAt(41).UnixNano()) {
		t.Errorf("row = %+v", f)
	}
	for q, want := range map[string]string{"%": "/w/100%.txt", "_": "/w/under_score.txt", "a B": "/w/a b.go",
		"/q/": "/q/x.go", "nothing": ""} {
		p := getInto[FilesPage](e, filesURL(0, "&q="+url.QueryEscape(q)))
		var got []string
		for _, f := range p.Items {
			got = append(got, f.Path)
		}
		if strings.Join(got, " ") != want || p.Total != len(got) || p.Items == nil {
			t.Errorf("q=%q: %v (total %d), want %q", q, got, p.Total, want)
		}
	}
	// a range keeps the changes made in it
	if got := pathsOf(getInto[FilesPage](e, filesURL(30, ""))); got != "/w/a b.go:1:1:created" {
		t.Errorf("since 30 = %s", got)
	}
	// paging: every file once, in the same order
	var paged []FileRow
	rest := "&limit=2"
	for range 4 {
		p := getInto[FilesPage](e, filesURL(0, rest))
		if p.Total != 5 {
			t.Errorf("total on a page = %d", p.Total)
		}
		paged = append(paged, p.Items...)
		if p.NextAfter == nil {
			break
		}
		rest = "&limit=2&after=" + *p.NextAfter
	}
	for i := range all.Items {
		all.Items[i].lastNS = 0
	}
	if !reflect.DeepEqual(paged, all.Items) {
		t.Errorf("paged = %+v, want %+v", paged, all.Items)
	}
	for _, bad := range []string{"/api/files", "/api/files?since=x", filesURL(0, "&after=zz"), filesURL(0, "&limit=0")} {
		if rec := e.get(bad); rec.Code != http.StatusBadRequest {
			t.Errorf("GET %s = %d, want 400", bad, rec.Code)
		}
	}
}

func TestFilesAPI_History(t *testing.T) {
	e := newFilesEnv(t)
	path := "/w/a b%_.go"
	e.change("s1", "/w", path, core.FileCreated, 1, 2, "", "one\n")
	e.change("s1", "/w", path, core.FileModified, 3, 4, "one\n", "two\n")
	e.change("s1", "/w", path, core.FileDeleted, 5, 6, "two\n", "")
	e.change("s2", "/w", path, core.FileCreated, 40, 41, "", "one\n")

	h := getInto[FileHistory](e, historyURL(path, ""))
	var got []string
	for _, c := range h.Items {
		size := "null"
		if c.Size != nil {
			size = fmt.Sprint(*c.Size)
		}
		got = append(got, fmt.Sprintf("%s/%s/%t/%t", c.Change, size, c.HasDiff, c.HasCopy))
	}
	want := "created/4/false/true deleted/null/true/false modified/4/true/true created/4/false/true"
	if strings.Join(got, " ") != want || h.Path != path || h.Name != "a b%_.go" || h.Folder != "/w" {
		t.Errorf("history = %v (%s %s), want %s", got, h.Folder, h.Name, want)
	}
	if h.Items[0].SessionID != encodeID(t, core.PrincipalLocal, "cc", "s2") || h.Items[0].At != nsTime(fileAt(41).UnixNano()) {
		t.Errorf("newest = %+v", h.Items[0])
	}
	first := getInto[FileHistory](e, historyURL(path, "&limit=3"))
	if len(first.Items) != 3 || first.NextAfter == nil {
		t.Fatalf("first page = %+v", first)
	}
	second := getInto[FileHistory](e, historyURL(path, "&limit=3&after="+*first.NextAfter))
	if len(second.Items) != 1 || second.NextAfter != nil || second.Items[0].EffectID != h.Items[3].EffectID {
		t.Errorf("second page = %+v", second)
	}
	since := getInto[FileHistory](e, historyURL(path, "&since="+url.QueryEscape(fileAt(30).UTC().Format(time.RFC3339))))
	if len(since.Items) != 1 {
		t.Errorf("since = %+v", since.Items)
	}
	for _, u := range []string{historyURL("/w/none", ""), historyURL("", ""),
		"/api/files/by?path=%2Fw%2Fnone&ids=1"} {
		rec := e.get(u)
		if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"file_not_found"`) {
			t.Errorf("GET %s = %d %s, want file_not_found", u, rec.Code, rec.Body)
		}
	}
	many := strings.Repeat("1,", MaxFilesByIDs) + "1"
	for _, ids := range []string{"", "x", "0", many} {
		if rec := e.get("/api/files/by?path=" + url.QueryEscape(path) + "&ids=" + ids); rec.Code != http.StatusBadRequest {
			t.Errorf("ids=%.20q = %d, want 400", ids, rec.Code)
		}
	}
}

// 070 AC13: a change two sessions of one folder recorded shows once, credited to the session
// whose tool made it, whichever of the two records came first.
func TestFilesAPI_OneChangeTwoSessions(t *testing.T) {
	for _, c := range []struct {
		name             string
		otherFrom, other int // the watching session's checkpoint
	}{
		{"the watcher records first", 9, 11},
		{"the watcher was idle and records much later", 5, 900},
	} {
		t.Run(c.name, func(t *testing.T) {
			e := newFilesEnv(t)
			path := "/w/api.go"
			e.hook("maker", core.PhasePrompt, "", "", 8, "")
			e.hook("maker", core.PhasePreTool, "t1", "", 10, `{"file_path":"/w/api.go"}`)
			e.hook("maker", core.PhasePostTool, "t1", "", 12, `{"file_path":"/w/api.go"}`)
			e.hook("watcher", core.PhasePrompt, "", "", 5, "")
			e.change("maker", "/w", path, core.FileModified, 8, 12, "a\n", "a\nb\n")
			e.change("watcher", "/w", path, core.FileModified, c.otherFrom, c.other, "a\n", "a\nb\n")

			list := getInto[FilesPage](e, filesURL(0, ""))
			if got := pathsOf(list); got != "/w/api.go:1:2:modified" {
				t.Errorf("list = %s", got)
			}
			h := getInto[FileHistory](e, historyURL(path, ""))
			if len(h.Items) != 1 || len(h.Items[0].AlsoIDs) != 1 {
				t.Fatalf("history = %+v", h.Items)
			}
			maker := encodeID(t, core.PrincipalLocal, "cc", "maker")
			for _, asked := range []int64{h.Items[0].EffectID, h.Items[0].AlsoIDs[0]} {
				by := getInto[FilesBy](e, fmt.Sprintf("/api/files/by?path=%s&ids=%d,999999", url.QueryEscape(path), asked))
				if len(by.Items) != 1 {
					t.Fatalf("by = %+v", by.Items)
				}
				b := by.Items[0]
				if b.EffectID != asked || b.Session.ID != maker || b.Label != "named" || b.Turn != 1 ||
					b.Tool == nil || b.Tool.ID != "t1" || b.Tool.Name != "Edit" || b.Agent != nil ||
					!b.Lines || b.Added != 1 || b.Removed != 0 ||
					b.Session.Title != getInto[struct{ Overview struct{ Title string } }](e, "/api/sessions/"+maker+"/view").Overview.Title {
					t.Errorf("by = %+v (tool %+v)", b, b.Tool)
				}
			}
		})
	}
}

// Two changes that only look alike stay two: the same session, another content in between,
// another folder, or a checkpoint that started looking after the first record.
func TestFilesAPI_DifferentChangesStayApart(t *testing.T) {
	e := newFilesEnv(t)
	e.change("s1", "/w", "/w/same", core.FileModified, 1, 2, "a\n", "b\n")
	e.change("s1", "/w", "/w/same", core.FileModified, 1, 3, "a\n", "b\n")
	e.change("s1", "/w", "/w/between", core.FileModified, 1, 2, "a\n", "b\n")
	e.change("s1", "/w", "/w/between", core.FileModified, 3, 4, "b\n", "c\n")
	e.change("s2", "/w", "/w/between", core.FileModified, 1, 5, "a\n", "b\n")
	e.change("s1", "/w", "/w/later", core.FileModified, 1, 2, "a\n", "b\n")
	e.change("s2", "/w", "/w/later", core.FileModified, 20, 30, "a\n", "b\n")
	e.change("s1", "/w", "/w/sub/f", core.FileModified, 1, 2, "a\n", "b\n")
	e.change("s2", "/w/sub", "/w/sub/f", core.FileModified, 1, 3, "a\n", "b\n")
	for path, n := range map[string]int{"/w/same": 2, "/w/between": 3, "/w/later": 2, "/w/sub/f": 2} {
		if h := getInto[FileHistory](e, historyURL(path, "")); len(h.Items) != n {
			t.Errorf("%s: %d changes, want %d", path, len(h.Items), n)
		}
	}
}

// writeRules adds write paths to attrTestRules: only Edit writes the file its input names.
type writeRules struct{ attrTestRules }

func (writeRules) WritePaths(tool string, input []byte) []string {
	var in struct {
		Path string `json:"file_path"`
	}
	if tool != "Edit" || json.Unmarshal(input, &in) != nil {
		return nil
	}
	return []string{in.Path}
}
func (writeRules) ReadTarget(string, []byte) (string, string, bool) { return "", "", false }
func (writeRules) ReadContent([]byte) ([]byte, bool)                { return nil, false }
func (writeRules) ExtraDirs(string) []string                        { return nil }

// record stores one file change as given.
func (e *filesEnv) record(key, path string, c core.FileChange, from, at, to int, body string) {
	e.t.Helper()
	ef := core.Effect{Kind: core.EffectFileChange, At: fileAt(at), Principal: core.PrincipalLocal, Client: "cc",
		SessionKey: key, Root: "/w", Path: path, Change: c, Size: 9, Mode: "git",
		WindowFrom: fileAt(from), WindowTo: fileAt(to)}
	var copies [][]byte
	if body != "" {
		ef.AfterHash, copies = store.ContentHash([]byte(body)), [][]byte{[]byte(body)}
	}
	if err := e.s.SaveEffects(e.t.Context(), []core.Effect{ef}, copies); err != nil {
		e.t.Fatal(err)
	}
}

func (e *filesEnv) changes(path string) int {
	e.t.Helper()
	return len(getInto[FileHistory](e, historyURL(path, "")).Items)
}

// Create then edit, seen by an idle session as one new file, is the same change.
func TestFilesAPI_CreatedThenEditedSeenByAnIdleSession(t *testing.T) {
	e := newFilesEnv(t)
	e.record("maker", "/w/f", core.FileCreated, 1, 2, 2, "a\n")
	e.record("maker", "/w/f", core.FileModified, 3, 4, 4, "a\nb\n")
	e.record("idle", "/w/f", core.FileCreated, 1, 900, 900, "a\nb\n")
	if n := e.changes("/w/f"); n != 2 {
		t.Errorf("%d changes, want 2", n)
	}
}

// With no stored content two versions of one size look alike: only records 10 s apart merge.
func TestFilesAPI_NoContentMergesOnlyWhenClose(t *testing.T) {
	e := newFilesEnv(t)
	for path, at := range map[string]int{"/w/near.png": 12, "/w/far.png": 13} {
		e.record("s1", path, core.FileModified, 1, 2, 2, "")
		e.record("s2", path, core.FileModified, 1, at, at, "")
	}
	if near, far := e.changes("/w/near.png"), e.changes("/w/far.png"); near != 1 || far != 2 {
		t.Errorf("near %d (want 1), far %d (want 2)", near, far)
	}
}

// The other record's window start is compared with the end of the first one's window.
func TestFilesAPI_WindowStartedWhileTheFirstWasLooking(t *testing.T) {
	e := newFilesEnv(t)
	e.record("s1", "/w/f", core.FileCreated, 1, 10, 30, "x\n")
	e.record("s2", "/w/f", core.FileCreated, 20, 40, 41, "x\n")
	if n := e.changes("/w/f"); n != 1 {
		t.Errorf("%d changes, want 1", n)
	}
}

// The list and a file's history fold an old change the same way, however far back it is.
func TestFilesAPI_ListAndHistoryAgreeAcrossALongIdle(t *testing.T) {
	e := newFilesEnv(t)
	const month = 30 * 24 * 3600
	e.record("maker", "/w/f", core.FileCreated, 1, 2, 2, "a\n")
	e.record("idle", "/w/f", core.FileCreated, 1, month, month, "a\n")
	since := month - 3600
	list := getInto[FilesPage](e, filesURL(since, ""))
	h := getInto[FileHistory](e, historyURL("/w/f", "&since="+url.QueryEscape(fileAt(since).UTC().Format(time.RFC3339))))
	if len(list.Items) != 0 || len(h.Items) != 0 {
		t.Errorf("list %+v, history %+v; want neither: the change is a month old", list.Items, h.Items)
	}
}

// filesDeps serves with view and timeline caches the test can look into.
func (e *filesEnv) filesDeps(rules ClientRules) Deps {
	e.t.Helper()
	r, err := store.OpenReader(e.dir)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { _ = r.Close() })
	d := Deps{Addr: addr, Reader: r, Rules: map[string]ClientRules{"cc": rules}, Views: NewViewCache(),
		Timelines: NewTimelineCache(e.t.Context(), nil), Now: func() time.Time { return baseTime.Add(time.Hour) }}
	e.h = testHandler(e.t, d)
	return d
}

// by asks who made the newest change of path.
func (e *filesEnv) by(path string) FilesBy {
	e.t.Helper()
	h := getInto[FileHistory](e, historyURL(path, ""))
	return getInto[FilesBy](e, fmt.Sprintf("/api/files/by?path=%s&ids=%d", url.QueryEscape(path), h.Items[0].EffectID))
}

// toolRun is a session whose tool named path between seconds 3 and 5.
func (e *filesEnv) toolRun(key, tool, path string) {
	e.t.Helper()
	e.hook(key, core.PhasePrompt, "", "", 1, "")
	for i, phase := range []core.HarnessPhase{core.PhasePreTool, core.PhasePostTool} {
		e.tool(key, "t-"+key, tool, phase, 3+2*i, `{"file_path":"`+path+`"}`)
	}
}

// tool stores one hook of a tool call.
func (e *filesEnv) tool(key, id, name string, phase core.HarnessPhase, at int, input string) {
	e.t.Helper()
	e.seq++
	rec := &store.HookRecord{PrincipalID: core.PrincipalLocal, Client: "cc", Seq: e.seq, ReceivedAt: fileAt(at),
		Payload: []byte(fmt.Sprintf(`{"n":%d}`, e.seq)), Event: core.HarnessEvent{Phase: phase, SessionKey: key,
			ToolCallID: id, ToolName: name, ToolInput: []byte(input)}}
	if err := e.s.SaveHook(e.t.Context(), rec); err != nil {
		e.t.Fatal(err)
	}
}

// Of two sessions that both name the file, the one whose tool writes it is credited.
func TestFilesAPI_ByPrefersTheWriter(t *testing.T) {
	e := newFilesEnv(t)
	e.filesDeps(writeRules{})
	e.toolRun("reader", "Bash", "/w/f")
	e.toolRun("writer", "Edit", "/w/f")
	e.record("reader", "/w/f", core.FileCreated, 1, 5, 5, "x\n")
	e.record("writer", "/w/f", core.FileCreated, 1, 6, 6, "x\n")
	by := e.by("/w/f")
	if len(by.Items) != 1 || by.Items[0].Session.ID != encodeID(t, core.PrincipalLocal, "cc", "writer") || by.Items[0].Tool.Name != "Edit" {
		t.Errorf("by = %+v", by.Items)
	}
}

// A tool call that began after another session had recorded the change cannot have made it: an
// idle session's checkpoint finds the old change just before that call runs.
func TestFilesAPI_ByLeavesOutACallThatCameLater(t *testing.T) {
	e := newFilesEnv(t)
	e.filesDeps(writeRules{})
	bash := `{"command":"make gen"}`
	e.hook("maker", core.PhasePrompt, "", "", 9, "")
	e.tool("maker", "t1", "Bash", core.PhasePreTool, 10, bash)
	e.tool("maker", "t1", "Bash", core.PhasePostTool, 12, bash)
	e.change("maker", "/w", "/w/f", core.FileModified, 9, 12, "v0\n", "v1\n")
	e.hook("idle", core.PhasePrompt, "", "", 99, "")
	e.tool("idle", "t2", "Edit", core.PhasePreTool, 100, `{"file_path":"/w/f"}`)
	e.change("idle", "/w", "/w/f", core.FileModified, 2, 100, "v0\n", "v1\n")
	e.tool("idle", "t2", "Edit", core.PhasePostTool, 102, `{"file_path":"/w/f"}`)
	e.change("idle", "/w", "/w/f", core.FileModified, 100, 102, "v1\n", "v2\n")
	h := getInto[FileHistory](e, historyURL("/w/f", ""))
	if len(h.Items) != 2 {
		t.Fatalf("history = %+v", h.Items)
	}
	for i, want := range []string{"t2", "t1"} { // newest first
		by := getInto[FilesBy](e, fmt.Sprintf("/api/files/by?path=/w/f&ids=%d", h.Items[i].EffectID))
		if b := by.Items[0]; b.Tool == nil || b.Tool.ID != want {
			t.Errorf("change %d: by %+v tool %+v, want %s", i, b, b.Tool, want)
		}
	}
}

// The diff offered is the one the line counts are of, and it holds this change alone, whoever
// recorded the change first.
func TestFilesAPI_DiffIsOfTheCreditedChange(t *testing.T) {
	for _, watcherBefore := range []string{"a\n", ""} { // "": the file was new to the watcher
		e := newFilesEnv(t)
		d := e.filesDeps(writeRules{})
		e.change("maker", "/w", "/w/f", core.FileModified, 9, 10, "a\n", "a\nb\nc\nd\n")
		e.hook("maker", core.PhasePrompt, "", "", 17, "")
		e.tool("maker", "t1", "Edit", core.PhasePreTool, 18, `{"file_path":"/w/f"}`)
		kind := core.FileModified
		if watcherBefore == "" {
			kind = core.FileCreated
		}
		e.change("watcher", "/w", "/w/f", kind, 1, 19, watcherBefore, "a\nb\nc\nd\ne\n")
		e.tool("maker", "t1", "Edit", core.PhasePostTool, 20, `{"file_path":"/w/f"}`)
		e.change("maker", "/w", "/w/f", core.FileModified, 18, 20, "a\nb\nc\nd\n", "a\nb\nc\nd\ne\n")
		c := getInto[FileHistory](e, historyURL("/w/f", "")).Items[0]
		b := e.by("/w/f").Items[0]
		if c.Change != "modified" || !c.HasDiff || c.EffectID != b.CreditID || !b.HasDiff || b.Added != 1 || b.Removed != 0 {
			t.Errorf("watcher had %q: change %+v, by %+v", watcherBefore, c, b)
		}
		diff, _, ok, err := d.FileDiff(t.Context(), b.CreditID)
		if err != nil || !ok || strings.Count(diff, "\n+")-strings.Count(diff, "\n+++") != 1 || !strings.Contains(diff, "\n+e") {
			t.Errorf("watcher had %q: diff %q ok %v err %v, want one line added", watcherBefore, diff, ok, err)
		}
	}
}

// One session deletes a file and makes it again; an idle one saw a single change over both. The
// change is described as the first saw it, not by the wider diff of the other.
func TestFilesAPI_ARecreatedFileIsCreated(t *testing.T) {
	e := newFilesEnv(t)
	e.change("maker", "/w", "/w/f", core.FileDeleted, 9, 10, "a\n", "")
	e.change("maker", "/w", "/w/f", core.FileCreated, 19, 20, "", "b\n")
	e.change("watcher", "/w", "/w/f", core.FileModified, 1, 21, "a\n", "b\n")
	items := getInto[FileHistory](e, historyURL("/w/f", "")).Items
	if len(items) != 2 || items[0].Change != "created" || items[0].HasDiff || items[1].Change != "deleted" {
		t.Errorf("changes = %+v", items)
	}
	if by := e.by("/w/f").Items[0]; by.CreditID != items[0].EffectID || by.HasDiff {
		t.Errorf("credited to %+v, shown as %+v", by, items[0])
	}
}

// A cached view that names no call for a labelled change is built again.
func TestFilesAPI_ByRebuildsAViewThatCannotPlaceTheCall(t *testing.T) {
	e := newFilesEnv(t)
	d := e.filesDeps(attrTestRules{})
	e.toolRun("s", "Edit", "/w/f")
	e.record("s", "/w/f", core.FileCreated, 1, 5, 5, "x\n")
	ident := store.SessionIdent{Principal: core.PrincipalLocal, Client: "cc", Key: "s"}
	c := d.Reader.WithContext(t.Context())
	vers, err := c.SessionVersions([]store.SessionIdent{ident})
	if err != nil {
		t.Fatal(err)
	}
	evs, err := c.EffectVersions([]store.SessionIdent{ident})
	if err != nil {
		t.Fatal(err)
	}
	line := timeline.EffectLine{ID: evs[ident].MaxID, Label: "named", Added: -1, Removed: -1}
	stale := timeline.View{Files: timeline.FilesList{Changed: []timeline.FileItem{{FullPath: "/w/f", Changes: []timeline.EffectLine{line}}}}}
	d.Views.put(&viewEntry{id: ident, key: viewKeyOf(vers[ident], evs[ident]), view: stale}, vers[ident].Gen)
	if by := e.by("/w/f"); len(by.Items) != 1 || by.Items[0].Turn != 1 {
		t.Errorf("by = %+v, want the turn of a fresh build", by.Items)
	}
}

// Asking who made a change stores nothing in the caches the open session page lives in, and a
// request out of time answers what it has and leaves the rest pending.
func TestFilesAPI_ByStoresNothingAndLeavesTheRestPending(t *testing.T) {
	budget := filesByBudget
	filesByBudget = 0
	t.Cleanup(func() { filesByBudget = budget })
	e := newFilesEnv(t)
	d := e.filesDeps(attrTestRules{})
	e.toolRun("a", "Edit", "/w/f")
	e.toolRun("b", "Edit", "/w/f")
	e.record("a", "/w/f", core.FileCreated, 1, 5, 5, "x\n")
	e.record("b", "/w/f", core.FileCreated, 1, 6, 6, "x\n")
	if first := e.by("/w/f"); len(first.Items) != 0 || len(first.Pending) != 1 {
		t.Fatalf("first ask = %+v", first)
	}
	if second := e.by("/w/f"); len(second.Items) != 1 || len(second.Pending) != 0 {
		t.Errorf("second ask = %+v", second)
	}
	if d.Views.ll.Len() != 0 || d.Timelines.len() != 0 {
		t.Errorf("stored %d views and %d builds", d.Views.ll.Len(), d.Timelines.len())
	}
}

// A subagent's change names the subagent.
func TestFilesAPI_BySubagent(t *testing.T) {
	e := newFilesEnv(t)
	e.hook("s", core.PhasePrompt, "", "", 1, "")
	e.hook("s", core.PhasePreTool, "t1", "a1f0c2d3", 3, `{"file_path":"/w/f"}`)
	e.hook("s", core.PhasePostTool, "t1", "a1f0c2d3", 5, `{"file_path":"/w/f"}`)
	e.change("s", "/w", "/w/f", core.FileCreated, 1, 5, "", "x\n")
	h := getInto[FileHistory](e, historyURL("/w/f", ""))
	by := getInto[FilesBy](e, fmt.Sprintf("/api/files/by?path=%%2Fw%%2Ff&ids=%d", h.Items[0].EffectID))
	if len(by.Items) != 1 || by.Items[0].Agent == nil || by.Items[0].Agent.ID != "a1f0c2d3" ||
		by.Items[0].Agent.Name != "Subagent a1f0" {
		t.Errorf("by = %+v", by.Items)
	}
}
