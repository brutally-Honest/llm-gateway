package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode/appsession"
	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode/sessionfixtures"
	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/hooks"
)

// sessionView is what the tests read of /api/sessions/{id}/view.
type sessionView struct {
	Overview struct {
		Title   string
		Calls   int
		Source  string
		Version string `json:"client_version"`
		Note    string `json:"source_note"`
		Trouble string `json:"source_trouble"`
		Look    []any  `json:"needs_look"`
		Tokens  json.RawMessage
	}
	Turns []struct {
		Prompt, Answer string
		AnswerSource   string `json:"answer_source"`
		AnswerCall     int    `json:"answer_call"`
		End            *struct{ Word string }
		HookTools      []struct{ Chip string } `json:"hook_tools"`
		Steps          []struct {
			Tools []struct{ Chip string }
		}
	}
	Agents []struct{ ID string }
}

func postAppHook(t *testing.T, api string, payload map[string]any) {
	t.Helper()
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, api+claudecode.HooksPath(), strings.NewReader(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set(hooks.SourceHeader, core.SourceApp)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = res.Body.Close()
}

func fetch(t *testing.T, u string, into any) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, u, nil)
	if err != nil {
		t.Fatal(err)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %d %s", u, res.StatusCode, b)
	}
	if err := json.Unmarshal(b, into); err != nil {
		t.Fatalf("GET %s: %v: %s", u, err, b)
	}
}

// Spec 076 AC8, AC10, AC13, AC15, AC21, AC22 through the running gateway: an app session has its
// prompt, tools and the Stop event's text at once, and its calls, tokens and subagent once the
// session file has them.
func TestRun_AppSession(t *testing.T) {
	home := t.TempDir()
	config := filepath.Join(home, "claude-config")
	g, api := startCapturing(t, captureEnv(t.TempDir(), jsonUpstream(t), map[string]string{
		"GATEWAY_UI_LISTEN_ADDR": "127.0.0.1:0", claudecode.ConfigDirEnv: config,
	}), nil)
	defer g.stop()
	page := "http://" + uiAddr(g)

	const key = "11111111-1111-4111-8111-111111111111"
	path := filepath.Join(config, "projects", "shop", key+".jsonl")
	sub := filepath.Join(config, "projects", "shop", key, "subagents", "agent-a1.jsonl")
	if err := os.MkdirAll(filepath.Dir(sub), 0o700); err != nil {
		t.Fatal(err)
	}
	hook := func(name string, more map[string]any) {
		p := map[string]any{"hook_event_name": name, "session_id": key, "transcript_path": path, "cwd": "/home/ada/shop"}
		for k, v := range more {
			p[k] = v
		}
		postAppHook(t, api, p)
	}
	view := func(ok func(v sessionView) bool) (v sessionView) {
		t.Helper()
		deadline := time.Now().Add(15 * time.Second)
		for {
			v = sessionView{}
			fetch(t, page+"/api/sessions/"+url.PathEscape(sessionIDOf(t, page, key))+"/view", &v)
			if ok(v) || time.Now().After(deadline) {
				return v
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	start := time.Now()
	hook(appsession.HookPrompt, map[string]any{"prompt": "Tidy the shop"})
	hook(appsession.HookPreTool, map[string]any{"tool_use_id": "tu1", "tool_name": "Bash", "tool_input": map[string]any{"command": "true"}})
	hook(appsession.HookPostTool, map[string]any{"tool_use_id": "tu1", "tool_name": "Bash", "tool_input": map[string]any{"command": "true"}, "duration_ms": 5})
	hook(appsession.HookAgentEnd, map[string]any{"agent_id": "a1", "agent_type": "Explore", "agent_transcript_path": sub, "last_assistant_message": "Found it."})
	hook(appsession.HookStop, map[string]any{"last_assistant_message": "All tidy."})

	v := view(func(v sessionView) bool { return len(v.Turns) == 1 && v.Turns[0].Answer != "" })
	if len(v.Turns) != 1 {
		t.Fatalf("turns = %+v", v.Turns)
	}
	turn := v.Turns[0]
	if turn.Answer != "All tidy." || turn.AnswerSource != "hook" || turn.End != nil || len(turn.HookTools) != 1 || turn.HookTools[0].Chip != "ok" {
		t.Errorf("turn before the file = %+v", turn)
	}
	if v.Overview.Source != "app" || v.Overview.Note == "" || v.Overview.Trouble != "" || len(v.Overview.Look) != 0 || v.Overview.Title != "Tidy the shop" {
		t.Errorf("overview before the file = %+v", v.Overview)
	}

	f := appsession.New(key, "", start.Add(10*time.Millisecond))
	f.Prompt("Tidy the shop")
	f.Call(appsession.Call{ID: "msg_1", Tools: []appsession.Tool{{ID: "tu1", Name: "Bash", Input: map[string]any{"command": "true"}, Result: "ok"}},
		Usage: appsession.Usage{Input: 100, Output: 10}})
	f.Call(appsession.Call{ID: "msg_2", Text: "All tidy.", Usage: appsession.Usage{Input: 7, Output: 3}})
	s := appsession.New(key, "a1", start.Add(20*time.Millisecond))
	s.Prompt("Look around")
	s.Call(appsession.Call{ID: "msg_s", Text: "Found it.", Usage: appsession.Usage{Input: 1, Output: 1}})
	for p, b := range map[string][]byte{sub: s.Bytes(), path: f.Bytes()} {
		if err := os.WriteFile(p, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	hook(appsession.HookStop, map[string]any{"last_assistant_message": "All tidy."})
	v = view(func(v sessionView) bool { return v.Overview.Calls == 3 && v.Overview.Version != "" })
	if v.Overview.Calls != 3 || v.Overview.Version != appsession.Version || len(v.Overview.Look) != 0 || len(v.Agents) != 1 || v.Agents[0].ID != "a1" {
		t.Errorf("overview with the file = %+v, agents %+v", v.Overview, v.Agents)
	}
	if len(v.Turns) != 1 || v.Turns[0].AnswerSource != "" || v.Turns[0].AnswerCall == 0 || len(v.Turns[0].HookTools) != 0 {
		t.Errorf("turns with the file = %+v", v.Turns)
	}

	// An answer whose request the file does not have is still the turn's answer.
	f.Prompt("And the yard")
	f.Call(appsession.Call{ID: "msg_3", Text: "The yard too.", NoPiece: true, Usage: appsession.Usage{Input: 2, Output: 2}})
	if err := os.WriteFile(path, f.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	hook(appsession.HookPrompt, map[string]any{"prompt": "And the yard"})
	hook(appsession.HookStop, map[string]any{"last_assistant_message": "The yard too."})
	v = view(func(v sessionView) bool { return v.Overview.Calls == 4 })
	if n := len(v.Turns); v.Overview.Calls != 4 || v.Turns[n-1].Answer != "The yard too." || v.Turns[n-1].AnswerCall == 0 || v.Turns[n-1].AnswerSource != "" {
		t.Errorf("turns with an answer without a request = %+v", v.Turns)
	}
}

// Spec 076, a session as the app wrote it: tools at once, one more tool, the report of a background
// subagent in a reminder tag with an id, then the answer. One prompt is one turn.
func TestRun_AppSessionReportIsNoPrompt(t *testing.T) {
	config := t.TempDir()
	g, api := startCapturing(t, captureEnv(t.TempDir(), jsonUpstream(t), map[string]string{
		"GATEWAY_UI_LISTEN_ADDR": "127.0.0.1:0", claudecode.ConfigDirEnv: config}), nil)
	defer g.stop()
	page := "http://" + uiAddr(g)
	const key, ask = "44444444-4444-4444-8444-444444444444", "Do three things"
	path := filepath.Join(config, "projects", "shop", key+".jsonl")
	tool := func(id, name, out string) appsession.Tool {
		return appsession.Tool{ID: id, Name: name, Input: map[string]any{"n": id}, Result: out}
	}
	f := appsession.New(key, "", time.Now().Add(time.Second))
	f.Prompt(ask)
	f.Call(appsession.Call{ID: "msg_1", NoBlob: true, Tools: []appsession.Tool{tool("tu1", "Write", "ok"), tool("tu2", "Bash", "two"), tool("tu3", "Agent", "started")}})
	f.Call(appsession.Call{ID: "msg_2", Tools: []appsession.Tool{tool("tu4", "WrapUp", "ok")}})
	f.Prompt(sessionfixtures.InIDReminder(sessionfixtures.AgentMessageWhileWorking("a1", "three")))
	f.Call(appsession.Call{ID: "msg_3", Text: "All done."})
	s := appsession.New(key, "a1", time.Now().Add(2*time.Second))
	s.Prompt("Say three")
	s.Call(appsession.Call{ID: "msg_s", Tools: []appsession.Tool{{ID: "tu5", Name: "SubagentHandback", Input: map[string]any{"message": "three"}, Result: "ok", EndsTurn: true}}})
	writeTo(t, path, f.Bytes())
	writeTo(t, filepath.Join(config, "projects", "shop", key, "subagents", "agent-a1.jsonl"), s.Bytes())
	for _, name := range []string{appsession.HookPrompt, appsession.HookStop} {
		postAppHook(t, api, map[string]any{"hook_event_name": name, "session_id": key, "transcript_path": path, "prompt": ask, "last_assistant_message": "All done."})
	}
	var v sessionView
	for deadline := time.Now().Add(15 * time.Second); time.Now().Before(deadline) && v.Overview.Calls < 4; time.Sleep(20 * time.Millisecond) {
		v = sessionView{}
		fetch(t, page+"/api/sessions/"+url.PathEscape(sessionIDOf(t, page, key))+"/view", &v)
	}
	if v.Overview.Calls != 4 || v.Overview.Title != ask || len(v.Turns) != 1 || v.Turns[0].Prompt != ask || v.Turns[0].Answer != "All done." || v.Turns[0].AnswerCall == 0 || v.Turns[0].End != nil {
		t.Errorf("overview %+v, turns %+v", v.Overview, v.Turns)
	}
}

// sessionIDOf is the page's id of the session with that key.
func sessionIDOf(t *testing.T, page, key string) string {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		var list struct {
			Items []struct{ ID string }
		}
		fetch(t, page+"/api/sessions", &list)
		for _, s := range list.Items {
			if b, err := base64.RawURLEncoding.DecodeString(s.ID); err == nil && strings.Contains(string(b), key) {
				return s.ID
			}
		}
	}
	t.Fatal("the session is not in the list")
	return ""
}

// Spec 076 AC8, AC9: what the app did while the gateway was down is read when it starts again,
// without a new hook, and nothing twice.
func TestRun_AppSessionWhileDown(t *testing.T) {
	config, dir := t.TempDir(), t.TempDir()
	env := captureEnv(dir, jsonUpstream(t), map[string]string{"GATEWAY_UI_LISTEN_ADDR": "127.0.0.1:0", claudecode.ConfigDirEnv: config})
	const key = "22222222-2222-4222-8222-222222222222"
	path := filepath.Join(config, "projects", "shop", key+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	f := appsession.New(key, "", time.Now().Add(time.Second))
	turn := func(prompt, id string) {
		f.Prompt(prompt)
		f.Call(appsession.Call{ID: id, Text: "Done " + id, Usage: appsession.Usage{Input: 5, Output: 5}})
		if err := os.WriteFile(path, f.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	calls := func(page string, want int) {
		t.Helper()
		var v sessionView
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			v = sessionView{}
			if fetch(t, page+"/api/sessions/"+sessionIDOf(t, page, key)+"/view", &v); v.Overview.Calls >= want {
				break
			}
		}
		if v.Overview.Calls != want {
			t.Fatalf("%d calls, want %d", v.Overview.Calls, want)
		}
	}
	g, api := startCapturing(t, env, nil)
	turn("one", "msg_1")
	for _, name := range []string{appsession.HookPrompt, appsession.HookStop} {
		postAppHook(t, api, map[string]any{"hook_event_name": name, "session_id": key, "transcript_path": path, "prompt": "one", "last_assistant_message": "Done msg_1"})
	}
	calls("http://"+uiAddr(g), 1)
	if code := g.stop(); code != exitOK {
		t.Fatalf("exit %d", code)
	}
	turn("two", "msg_2")
	turn("three", "msg_3")
	// Its Stop event is lost, so the last reply is whole only because the file rests.
	rested := time.Now().Add(-2 * time.Minute)
	if err := os.Chtimes(path, rested, rested); err != nil {
		t.Fatal(err)
	}
	g, _ = startCapturing(t, env, nil)
	defer g.stop()
	calls("http://"+uiAddr(g), 3)
}
