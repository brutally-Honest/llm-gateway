package claudecode_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode/appsession"
	"github.com/brutally-honest/llm-gateway/internal/sessionfile"
)

var t0 = time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)

// readAll hands a file to a parser, whole lines only, and takes its calls.
func readAll(p sessionfile.Parser, b []byte, flush bool) []sessionfile.Call {
	off := int64(0)
	for _, l := range bytes.SplitAfter(b, []byte("\n")) {
		if bytes.HasSuffix(l, []byte("\n")) {
			p.Line(off, bytes.TrimSuffix(l, []byte("\n")), false)
		}
		off += int64(len(l))
	}
	if flush {
		p.Flush(time.Now().AddDate(100, 0, 0))
	}
	var out []sessionfile.Call
	for {
		c, ok := p.Next(bytes.NewReader(b))
		if !ok {
			return out
		}
		out = append(out, c)
	}
}

func parser(agent string) sessionfile.Parser { return claudecode.SessionFormat{}.NewParser(agent) }

func decode(t *testing.T, b []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatalf("not JSON: %v: %.200s", err, b)
	}
	return v
}

func same(t *testing.T, got []byte, want any) {
	t.Helper()
	w, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	if g := decode(t, got); !reflect.DeepEqual(g, decode(t, w)) {
		t.Errorf("got  %s\nwant %s", got, w)
	}
}

func twoTurns(noBlob bool) *appsession.File {
	f := appsession.New("s1", "", t0)
	f.Prompt("Make a <file> & say \u2028 hi")
	f.Call(appsession.Call{ID: "msg_1", NoBlob: noBlob, Thinking: "Let me see.", Usage: appsession.Usage{Input: 3, Output: 40, CacheRead: 500, CacheWrite: 60},
		Tools: []appsession.Tool{
			{ID: "tu_1", Name: "Bash", Input: map[string]any{"command": "true", "added": "by the client"}, Sent: map[string]any{"command": "true"}, Result: "ok"},
			{ID: "tu_2", Name: "Bash", Input: map[string]any{"command": "date"}, Result: "today"},
		}})
	f.Call(appsession.Call{ID: "msg_2", Text: "Done.", Usage: appsession.Usage{Input: 5, Output: 6}})
	f.Prompt("Thanks")
	f.Call(appsession.Call{ID: "msg_3", Text: "Done.", Usage: appsession.Usage{Input: 7, Output: 8}})
	return f
}

// AC9, AC11: the lines of one message are one call with its tokens once, and its request is
// put together from its pieces: the tool inputs as the model sent them, the cache marks where
// they were, the beta names left out.
func TestSessionFile_RebuildsEveryRequest(t *testing.T) {
	t.Run("results with a line of their own", func(t *testing.T) { rebuildsEveryRequest(t, false) })
	t.Run("results only in their own lines", func(t *testing.T) { rebuildsEveryRequest(t, true) })
}

func rebuildsEveryRequest(t *testing.T, noBlob bool) {
	p := parser("")
	calls := readAll(p, twoTurns(noBlob).Bytes(), true)
	if len(calls) != 3 {
		t.Fatalf("calls = %d, want 3", len(calls))
	}
	text := func(role, s string) map[string]any {
		return map[string]any{"role": role, "content": []any{map[string]any{"type": "text", "text": s}}}
	}
	first := func() map[string]any { return text("user", "Make a <file> & say \u2028 hi") }
	same(t, calls[0].Request, appsession.Body(first()))
	reply := map[string]any{"role": "assistant", "content": []any{
		map[string]any{"type": "thinking", "thinking": "Let me see.", "signature": "bWFkZSB1cA=="},
		map[string]any{"type": "tool_use", "id": "tu_1", "name": "Bash", "input": map[string]any{"command": "true"}},
		map[string]any{"type": "tool_use", "id": "tu_2", "name": "Bash", "input": map[string]any{"command": "date"}},
	}}
	results := func() map[string]any {
		return map[string]any{"role": "user", "content": []any{
			map[string]any{"type": "tool_result", "tool_use_id": "tu_1", "content": "ok"},
			map[string]any{"type": "tool_result", "tool_use_id": "tu_2", "content": "today"},
		}}
	}
	same(t, calls[1].Request, appsession.Body(first(), reply, results()))
	same(t, calls[2].Request, appsession.Body(first(), reply, results(), text("assistant", "Done."), text("user", "Thanks")))
	for i, c := range calls {
		if c.Missing != "" || c.Status != 0 || !c.End.After(c.Start) || !c.Start.After(t0) {
			t.Errorf("call %d: missing %q, status %d, %v to %v", i, c.Missing, c.Status, c.Start, c.End)
		}
	}
	var got struct {
		ID      string
		Content []map[string]any
		Usage   map[string]any
	}
	if err := json.Unmarshal(calls[0].Response, &got); err != nil {
		t.Fatal(err)
	}
	if got.ID != "msg_1" || len(got.Content) != 3 || got.Usage["output_tokens"] != 40.0 {
		t.Errorf("reply = %+v", got)
	}
	if s := p.Seen(); s.Unknown || s.Version != appsession.Version || s.Calls != 3 {
		t.Errorf("seen = %+v", s)
	}
}

// The fixture in testdata is the file twoTurns makes, so what a version writes can be looked at
// and compared; docs/clients/claude-desktop.md says how. Run with UPDATE_FIXTURES=1 to write it.
func TestSessionFile_FixtureOfTheTestedVersion(t *testing.T) {
	path := filepath.Join("testdata", "app-session-"+claudecode.TestedVersion+".jsonl")
	want := twoTurns(false).Bytes()
	if os.Getenv("UPDATE_FIXTURES") != "" {
		if err := os.WriteFile(path, want, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Error("the fixture is not what appsession makes; run with UPDATE_FIXTURES=1")
	}
	if calls := readAll(parser(""), got, true); len(calls) != 3 || calls[2].Request == nil {
		t.Errorf("calls = %d", len(calls))
	}
}

// AC11: a request with a piece missing, or changed, is no request at all.
func TestSessionFile_MissingPieceMeansNoRequest(t *testing.T) {
	make := func(c appsession.Call) []byte {
		f := appsession.New("s1", "", t0)
		f.Prompt("Hello there")
		c.ID, c.Text = "msg_1", "Hi."
		f.Call(c)
		return f.Bytes()
	}
	whole := make(appsession.Call{})
	for name, c := range map[string]struct {
		file []byte
		why  string
	}{
		"a hash no line has":  {make(appsession.Call{NoPiece: true}), "a part of the request is not in the session file"},
		"no request line":     {make(appsession.Call{NoRequest: true}), "the request's own line is not in the session file"},
		"a changed prompt":    {bytes.Replace(whole, []byte("Hello there"), []byte("Hello where"), 1), "a part of the request is not in the session file"},
		"a changed shape":     {bytes.ReplaceAll(whole, []byte("Run a command"), []byte("Run no command")), "a part of the request is not in the session file"},
		"a mark that is lost": {bytes.Replace(whole, []byte(`["messages",0,`), []byte(`["messages",9,`), 1), "a part of the request is not in the session file"},
	} {
		calls := readAll(parser(""), c.file, true)
		if len(calls) != 1 {
			t.Fatalf("%s: calls = %d, want 1", name, len(calls))
		}
		if calls[0].Request != nil || calls[0].Missing != c.why {
			t.Errorf("%s: request %.80s, missing %q", name, calls[0].Request, calls[0].Missing)
		}
		if string(calls[0].Parse.RequestBody) != `{"model":"`+appsession.Model+`"}` {
			t.Errorf("%s: the parser is given %s", name, calls[0].Parse.RequestBody)
		}
	}
	if calls := readAll(parser(""), whole, true); calls[0].Request == nil {
		t.Errorf("the whole file has no request: %s", calls[0].Missing)
	}
}

// A call is given only when it is whole, and where the oldest open one begins is where a later
// run must go on.
func TestSessionFile_OpenCallWaits(t *testing.T) {
	f := appsession.New("s1", "", t0)
	f.Prompt("Hello")
	f.Call(appsession.Call{ID: "msg_1", Text: "Hi."})
	p := parser("")
	if calls := readAll(p, f.Bytes(), false); len(calls) != 0 {
		t.Fatalf("an open call was given: %+v", calls)
	}
	off, ok := p.Waiting()
	if !ok || !strings.Contains(string(f.Bytes()[off:off+400]), "msg_1") {
		t.Errorf("waiting at %d, %v", off, ok)
	}
	p.Flush(time.Now().AddDate(100, 0, 0))
	if c, ok := p.Next(bytes.NewReader(f.Bytes())); !ok || c.Key != "msg_1" {
		t.Errorf("after the turn: %+v, %v", c, ok)
	}
	if _, ok := p.Waiting(); ok {
		t.Error("still waiting")
	}
}

// E6: a failed call has its error and status, no request and no tokens. A reply Claude Code
// wrote itself without an error is no call.
func TestSessionFile_FailedCall(t *testing.T) {
	f := appsession.New("s1", "", t0)
	f.Prompt("Hello")
	f.Failed("local-1", 400, "made-up failure")
	f.Line(map[string]any{"type": "assistant", "entrypoint": "claude-desktop", "timestamp": "2026-12-31T09:00:01.000Z",
		"message": map[string]any{"id": "local-2", "model": "<synthetic>", "role": "assistant", "content": []any{}}})
	p := parser("")
	calls := readAll(p, f.Bytes(), true)
	if len(calls) != 1 || calls[0].Status != 400 || calls[0].Request != nil {
		t.Fatalf("calls = %+v", calls)
	}
	same(t, calls[0].Response, map[string]any{"type": "error", "error": map[string]any{"type": "invalid_request_error", "message": "made-up failure"}})
	if p.Seen().Unknown {
		t.Error("a failed call is not an unknown format")
	}
}

// AC15: a reply line without what a call needs is not understood, and gives no call.
func TestSessionFile_UnknownFormat(t *testing.T) {
	whole := appsession.New("s1", "", t0)
	whole.Prompt("Hello")
	whole.Call(appsession.Call{ID: "msg_1", Text: "Hi."})
	for name, r := range map[string][2]string{
		"no usage":         {`"usage":`, `"spent":`},
		"no input tokens":  {`"input_tokens":`, `"in":`},
		"tokens as text":   {`"output_tokens":0`, `"output_tokens":"0"`},
		"no message id":    {`"id":"msg_1"`, `"key":"msg_1"`},
		"content as text":  {`"content":[{"text":"Hi.","type":"text"}]`, `"content":"Hi."`},
		"no model":         {`"message":{"content":[{"text":"Hi.","type":"text"}],"id":"msg_1","model":`, `"message":{"content":[{"text":"Hi.","type":"text"}],"id":"msg_1","engine":`},
		"a line cut short": {`"stop_reason":"end_turn"`, `"stop_reason"`},
	} {
		b := bytes.Replace(whole.Bytes(), []byte(r[0]), []byte(r[1]), 1)
		if bytes.Equal(b, whole.Bytes()) {
			t.Fatalf("%s: nothing was changed", name)
		}
		p := parser("")
		if calls := readAll(p, b, true); len(calls) != 0 || !p.Seen().Unknown {
			t.Errorf("%s: %d calls, unknown %v", name, len(calls), p.Seen().Unknown)
		}
	}
}

// E1: calls the same session made in a terminal are not taken, and are still pieces of the
// app's requests.
func TestSessionFile_TerminalCallsAreNotTaken(t *testing.T) {
	f := appsession.New("s1", "", t0)
	f.Entrypoint = "cli"
	f.Prompt("In the terminal")
	f.Call(appsession.Call{ID: "msg_1", Text: "Hi."})
	f.Entrypoint = ""
	f.Prompt("In the app")
	f.Call(appsession.Call{ID: "msg_2", Text: "Hi again."})
	calls := readAll(parser(""), f.Bytes(), true)
	if len(calls) != 1 || calls[0].Key != "msg_2" || !strings.Contains(string(calls[0].Request), "In the terminal") {
		t.Fatalf("calls = %+v", calls)
	}
}

func TestSessionFormat_Owns(t *testing.T) {
	f := claudecode.SessionFormat{}
	for _, c := range []struct {
		path, session, agent string
		want                 bool
	}{
		{"/c/projects/p/abc.jsonl", "abc", "", true},
		{"/c/projects/p/abc.jsonl", "abd", "", false},
		{"/c/projects/p/abc.txt", "abc", "", false},
		{"/c/projects/p/abc/subagents/agent-a1.jsonl", "abc", "a1", true},
		{"/c/projects/p/abc/subagents/agent-a1.jsonl", "abc", "", false},
		{"/c/projects/p/other/subagents/agent-a1.jsonl", "abc", "a1", false},
		{"/c/projects/p/x.jsonl", "", "", false},
		{"/c/projects/p/x.jsonl", "p/x", "", false},
	} {
		if got := f.Owns(c.path, c.session, c.agent); got != c.want {
			t.Errorf("Owns(%q, %q, %q) = %v", c.path, c.session, c.agent, got)
		}
	}
	if got := f.AgentID("/x/agent-a1.jsonl"); got != "a1" {
		t.Errorf("AgentID = %q", got)
	}
	for in, want := range map[string]string{"abc": "abc", "a*[b": `a\*\[b`, "../x": "x"} {
		if main, agents := f.Patterns(in); main != "*/"+want+".jsonl" || agents != "*/"+want+"/subagents/agent-*.jsonl" {
			t.Errorf("Patterns(%q) = %q, %q", in, main, agents)
		}
	}
}

// A tool event of a subagent names only the session's file: the subagent's is beside it.
func TestHarnessFiles_SubagentFile(t *testing.T) {
	for payload, want := range map[string]string{
		`{"transcript_path":"/c/projects/p/s1.jsonl","agent_id":"a1"}`:                                    "/c/projects/p/s1/subagents/agent-a1.jsonl",
		`{"transcript_path":"/c/projects/p/s1.jsonl","agent_id":"a1","agent_transcript_path":"/x.jsonl"}`: "/x.jsonl",
		`{"transcript_path":"/c/projects/p/s1.jsonl"}`:                                                    "",
		`{"transcript_path":7,"agent_id":"a1"}`:                                                           "",
	} {
		if got := (claudecode.Profile{}).HarnessFiles([]byte(payload)); got.Agent != want {
			t.Errorf("%s: %q, want %q", payload, got.Agent, want)
		}
	}
}
