// Package sessionfixtures fills a capture store with made-up and committed sessions, for
// tests only. Every time, id and text is fixed, so two stores filled by the same function
// answer with the same bytes. Each function returns the id (ID) of the session it stored;
// session keys differ, so one store can hold them all.
//
// Calls go through the real parser and hook bodies through the real profile, so message
// texts and headers are stored as a capture stores them.
package sessionfixtures

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/protocols/anthropic"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// Start is when every made-up session begins. It is far enough back that no session is
// active when it is read.
var Start = time.Date(2026, 7, 6, 10, 0, 0, 0, time.UTC)

// The folder the made-up sessions work in, and the Claude config folder their transcript
// paths name. Set HOME to Home to see both under "~".
const (
	Home    = "/home/demo"
	WorkDir = "/home/demo/app"
)

// ID is the session id the UI and the commands use for a stored session.
func ID(client, key string) string {
	b, _ := json.Marshal([]string{core.PrincipalLocal, client, key})
	return base64.RawURLEncoding.EncodeToString(b)
}

// Exchange is one captured call as a fixture gives it.
type Exchange struct {
	ID, Key             string
	Start, End          time.Time
	Status              int // 0 is 200
	Header              http.Header
	Request, Response   []byte
	ResponseContentType string // "" is application/json
	Query               string
}

// AfterWrite, when set, runs after every call and hook a fixture stores, so a test can read
// the session at each point of its life.
var AfterWrite func()

func written() {
	if AfterWrite != nil {
		AfterWrite()
	}
}

// Save stores e as a Claude Code call to the Messages API, parsed by the real parser.
func Save(t testing.TB, s *store.Store, e Exchange) {
	t.Helper()
	if e.Status == 0 {
		e.Status = http.StatusOK
	}
	if e.ResponseContentType == "" {
		e.ResponseContentType = "application/json"
	}
	h := e.Header.Clone()
	if h == nil {
		h = http.Header{}
	}
	h.Set("Content-Type", "application/json")
	h.Set("User-Agent", "claude-cli/2.1.358 (external, cli)")
	h.Set("X-App", "cli")
	h.Set("Anthropic-Version", "2023-06-01")
	h.Set("X-Claude-Code-Session-Id", e.Key)
	parser := anthropic.Adapter{}.Parser()
	stream := e.ResponseContentType != "application/json"
	ex := &core.Exchange{
		RequestID: e.ID, PrincipalID: core.PrincipalLocal, Protocol: anthropic.Adapter{}.Name(), Client: claudecode.Name,
		Auth: core.AuthAPIKey, SessionKey: e.Key, Method: http.MethodPost, Path: "/v1/messages", Query: e.Query,
		RequestHeader: h, ResponseHeader: http.Header{"Content-Type": {e.ResponseContentType}}, Status: e.Status,
		Start: e.Start, End: e.End, Stream: stream, Request: body(e.Request), Response: body(e.Response),
	}
	if err := s.SaveExchange(t.Context(), ex); err != nil {
		t.Fatal(err)
	}
	res := parser.Parse(core.ParseInput{
		Method: ex.Method, Path: ex.Path, Query: ex.Query, Status: ex.Status,
		RequestHeader: ex.RequestHeader, ResponseHeader: ex.ResponseHeader,
		RequestBody: e.Request, ResponseBody: e.Response, Stream: stream, DecodeLimit: 1 << 24,
	})
	events, contents, err := core.Canonicalize(res.Events, parser.HashExcludedFields())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveParse(t.Context(), e.ID, core.PrincipalLocal, res.Status, events, contents); err != nil {
		t.Fatal(err)
	}
	written()
}

func body(b []byte) core.Body {
	return core.Body{Chunks: [][]byte{b}, Size: int64(len(b))}
}

// Hook stores one Claude Code hook body as the hooks endpoint does.
func Hook(t testing.TB, s *store.Store, seq int64, at time.Time, payload []byte) {
	t.Helper()
	rec := &store.HookRecord{PrincipalID: core.PrincipalLocal, Client: claudecode.Name, Seq: seq,
		ReceivedAt: at, Payload: payload, Event: claudecode.Profile{}.MapHarness(payload)}
	if err := s.SaveHook(t.Context(), rec); err != nil {
		t.Fatal(err)
	}
	written()
}

// obj is one JSON object of a request or an answer.
type obj = map[string]any

func text(s string) obj { return obj{"type": "text", "text": s} }

func use(id, name string, input obj) obj {
	return obj{"type": "tool_use", "id": id, "name": name, "input": input}
}

func result(id, out string) obj {
	return obj{"type": "tool_result", "tool_use_id": id, "content": []obj{text(out)}}
}

// session is one made-up session being written.
type session struct {
	t     testing.TB
	s     *store.Store
	key   string
	calls int
	seq   int64
	// noDuration leaves duration_ms out of the tool hooks, as an old capture does.
	noDuration bool
}

// The made-up models. All but the last have a published price from before Start, so a later
// price does not change what a session costs.
const (
	opus     = "claude-opus-5-5"
	sonnet   = "claude-sonnet-5-5"
	haiku    = "claude-haiku-5-5"
	unpriced = "claude-made-up-1"
)

func newSession(t testing.TB, s *store.Store, key string) *session {
	t.Helper()
	return &session{t: t, s: s, key: key}
}

func (ss *session) id() string { return ID(claudecode.Name, ss.key) }

// tid is a tool call id of this session, so two sessions never share one.
func (ss *session) tid(n string) string { return "toolu_" + ss.key + "_" + n }

func at(sec float64) time.Time { return Start.Add(time.Duration(sec * float64(time.Second))) }

// hook stores one event of the session: name is the hook's event name, more its fields.
func (ss *session) hook(sec float64, name string, more obj) {
	ss.t.Helper()
	ss.seq++
	p := obj{"hook_event_name": name, "session_id": ss.key, "cwd": WorkDir,
		"transcript_path": Home + "/.claude/projects/app/" + ss.key + ".jsonl"}
	for k, v := range more {
		p[k] = v
	}
	b, err := json.Marshal(p)
	if err != nil {
		ss.t.Fatal(err)
	}
	Hook(ss.t, ss.s, ss.seq, at(sec), b)
}

func (ss *session) prompt(sec float64, prompt string) {
	ss.t.Helper()
	ss.hook(sec, "UserPromptSubmit", obj{"prompt": prompt})
}

// thread is one agent's conversation: the main one, or a subagent's.
type thread struct {
	*session
	agent, parent string // the agent id headers; "" for the main thread
	agentType     string // what the hooks call the agent; "" says nothing
	model         string
	messages      []obj
	noHeader      bool // its calls carry no id header, as before the client sent one; its hooks do
}

func (ss *session) main() *thread { return &thread{session: ss, model: opus} }

// sub is a subagent's thread. An agent id of "" sends no header and no hook field, as an
// old capture.
func (ss *session) sub(agent, parent, agentType, model string) *thread {
	return &thread{session: ss, agent: agent, parent: parent, agentType: agentType, model: model}
}

// user adds a user message.
func (th *thread) user(blocks ...obj) {
	th.messages = append(th.messages, obj{"role": "user", "content": blocks})
}

// say adds a user message of one text.
func (th *thread) say(s string) { th.user(text(s)) }

// call stores one request with the conversation so far and the reply, which joins it. The
// call takes dur seconds.
func (th *thread) call(sec, dur float64, reply ...obj) {
	th.t.Helper()
	tools := []obj{}
	for _, n := range []string{"Agent", "Bash", "Grep", "Read", "Write", "SendMessage"} {
		tools = append(tools, obj{"name": n, "description": n + " tool", "input_schema": obj{"type": "object"}})
	}
	system := "You are a coding assistant working in this project."
	if th.agentType != "" && th.agent != "" || th.parent != "" {
		system = "You are a subagent. Do the task and report back."
	}
	th.send(sec, dur, obj{"model": th.model, "max_tokens": 32000, "system": []obj{text(system)},
		"tools": tools, "messages": th.messages}, reply)
	th.messages = append(th.messages, obj{"role": "assistant", "content": reply})
}

// fail stores one request that the provider was too busy to answer.
func (th *thread) fail(sec, dur float64) {
	th.t.Helper()
	th.calls++
	req, err := json.Marshal(obj{"model": th.model, "max_tokens": 32000, "messages": th.messages,
		"tools": []obj{{"name": "Bash", "description": "Bash tool", "input_schema": obj{"type": "object"}}}})
	if err != nil {
		th.t.Fatal(err)
	}
	Save(th.t, th.s, Exchange{ID: fmt.Sprintf("%s-%02d", th.key, th.calls), Key: th.key, Start: at(sec), End: at(sec + dur), Status: 529,
		Request: req, Response: []byte(`{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`)})
}

// side stores a call the client makes on its own behalf: no tools, and it does not join
// the conversation.
func (th *thread) side(sec, dur float64, ask, answer string) {
	th.t.Helper()
	th.send(sec, dur, obj{"model": haiku, "max_tokens": 64, "tools": []obj{},
		"messages": []obj{{"role": "user", "content": []obj{text(ask)}}}}, []obj{text(answer)})
}

func (th *thread) send(sec, dur float64, request obj, reply []obj) {
	th.t.Helper()
	th.calls++
	stop := "end_turn"
	for _, b := range reply {
		if b["type"] == "tool_use" {
			stop = "tool_use"
		}
	}
	id := fmt.Sprintf("%s-%02d", th.key, th.calls)
	req, err := json.Marshal(request)
	if err != nil {
		th.t.Fatal(err)
	}
	res, err := json.Marshal(obj{"id": "msg_" + id, "type": "message", "role": "assistant",
		"model": request["model"], "content": reply, "stop_reason": stop,
		"usage": obj{"input_tokens": 100 + th.calls, "output_tokens": 200 + 3*th.calls,
			"cache_creation_input_tokens": 500, "cache_read_input_tokens": 4000 + 10*th.calls}})
	if err != nil {
		th.t.Fatal(err)
	}
	h := http.Header{}
	if th.agent != "" && !th.noHeader {
		h.Set("X-Claude-Code-Agent-Id", th.agent)
	}
	if th.parent != "" && !th.noHeader {
		h.Set("X-Claude-Code-Parent-Agent-Id", th.parent)
	}
	Save(th.t, th.s, Exchange{ID: id, Key: th.key, Start: at(sec), End: at(sec + dur), Header: h, Request: req, Response: res})
}

// hookFields are the fields every tool hook of the thread carries.
func (th *thread) hookFields(id, name string, input obj) obj {
	f := obj{"tool_use_id": id, "tool_name": name, "tool_input": input}
	if th.agent != "" {
		f["agent_id"] = th.agent
	}
	if th.agentType != "" {
		f["agent_type"] = th.agentType
	}
	return f
}

// before stores the hook ahead of a tool call.
func (th *thread) before(sec float64, id, name string, input obj) {
	th.t.Helper()
	th.hook(sec, "PreToolUse", th.hookFields(id, name, input))
}

// after stores the hook that ends a tool call, gap seconds after the one ahead of it. The
// run time it reports is shorter than the gap, the rest being the wait for an approval, so
// a reader of the two can be told apart.
func (th *thread) after(sec, gap float64, id, name string, input obj) {
	th.t.Helper()
	post := th.hookFields(id, name, input)
	if !th.noDuration {
		post["duration_ms"] = int(gap * 600)
	}
	th.hook(sec, "PostToolUse", post)
}

// tool stores the hooks around one tool call that starts at sec, gap seconds apart.
func (th *thread) tool(sec, gap float64, id, name string, input obj) {
	th.t.Helper()
	th.before(sec, id, name, input)
	th.after(sec+gap, gap, id, name, input)
}

// system adds a message the client writes in the system role, mid-conversation.
func (th *thread) system(s string) {
	th.messages = append(th.messages, obj{"role": "system", "content": []obj{text(s)}})
}
