// Package appsession makes made-up session files with the structure Claude Code 2.1.358 writes
// for a session of the Claude app, for tests. No text, path, account or id in it is real. The
// hashes are worked out with encoding/json, not with the reader's own code, so that a test
// that reads such a file proves something.
package appsession

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Version is the Claude Code version the structure was taken from.
const Version = "2.1.358"

// Model is the model of a made-up call.
const Model = "claude-haiku-4-5-20251001"

// Usage is the token counts of a made-up call.
type Usage struct{ Input, Output, CacheRead, CacheWrite int }

// Tool is a tool call of a reply. Sent, when set, is the input as the model sent it, where the
// file's own line has it changed.
type Tool struct {
	ID, Name    string
	Input, Sent map[string]any
	Result      string
	// EndsTurn marks the result as the end of the turn: the model is not asked again, as when a
	// background subagent hands its report back.
	EndsTurn bool
}

// Call is one model call: its reply is one line for each block.
type Call struct {
	ID       string // the provider's message id
	Thinking string
	Text     string
	Tools    []Tool
	Usage    Usage
	Model    string // Model when ""
	// NoRequest leaves the request's own line out, and NoPiece the line of its prompt's hash.
	NoRequest, NoPiece bool
	// NoBlob leaves out the line that has several tool results as the one message they are sent
	// as: Claude Code writes it only when they are sent otherwise than their own lines have them.
	NoBlob bool
}

// File is a session file being written.
type File struct {
	Session, Agent string
	Entrypoint     string // "claude-desktop" when ""
	Version        string // Version when ""
	At             time.Time

	buf      bytes.Buffer
	messages []string // the hashes of the conversation so far
	last     string   // the last request's id
	sent     int      // how many messages it had
	n        int
	shaped   bool
}

// New starts the file of a session; agent is "" for the session's own.
func New(session, agent string, at time.Time) *File {
	return &File{Session: session, Agent: agent, At: at}
}

// Bytes is the file so far.
func (f *File) Bytes() []byte { return bytes.Clone(f.buf.Bytes()) }

func encode(v any) string {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	if err := e.Encode(v); err != nil {
		panic(err)
	}
	return strings.TrimSpace(b.String())
}

func hash(v any) string {
	sum := sha256.Sum256([]byte(encode(v)))
	return hex.EncodeToString(sum[:])
}

func (f *File) id(kind string) string {
	f.n++
	return fmt.Sprintf("%s-%s%s-%04d", kind, f.Session, f.Agent, f.n)
}

func (f *File) tick(d time.Duration) string {
	f.At = f.At.Add(d)
	return f.At.UTC().Format("2006-01-02T15:04:05.000Z")
}

// Line adds a line as it is.
func (f *File) Line(v map[string]any) {
	base := map[string]any{"sessionId": f.Session, "version": or(f.Version, Version)}
	if f.Agent != "" {
		base["agentId"] = f.Agent
	}
	for k, x := range v {
		base[k] = x
	}
	f.buf.WriteString(encode(base) + "\n")
}

// Raw adds bytes as they are.
func (f *File) Raw(s string) { f.buf.WriteString(s) }

func or(a, b string) string {
	if a == "" {
		return b
	}
	return a
}

func (f *File) talk(kind string, at string, message map[string]any, more map[string]any) {
	v := map[string]any{"type": kind, "uuid": f.id("line"), "timestamp": at, "message": message,
		"entrypoint": or(f.Entrypoint, "claude-desktop"), "isSidechain": f.Agent != "", "cwd": "/home/ada/shop", "userType": "external"}
	for k, x := range more {
		v[k] = x
	}
	f.Line(v)
}

// Prompt adds what the user typed.
func (f *File) Prompt(text string) {
	f.talk("user", f.tick(100*time.Millisecond), map[string]any{"role": "user", "content": text}, nil)
	f.messages = append(f.messages, hash(map[string]any{"role": "user", "content": []any{map[string]any{"type": "text", "text": text}}}))
}

func shape() map[string]any {
	return map[string]any{
		"system": []any{map[string]any{"type": "text", "text": "You are a made-up assistant. Use <b> & \u2028 with care."}},
		"tools": []any{
			map[string]any{"name": "Bash", "description": "Run a command", "input_schema": map[string]any{"type": "object"}},
			map[string]any{"name": "Agent", "description": "Start an agent", "input_schema": map[string]any{"type": "object"}},
		},
	}
}

// Request adds the lines of a request without a reply, and gives its id.
func (f *File) Request(noPiece bool) string {
	if !f.shaped {
		f.Line(map[string]any{"type": "api-request-shape", "shapeHash": hash(shape()), "shape": shape()})
		f.shaped = true
	}
	id := f.id("req")
	tail := append([]string{}, f.messages[f.sent:]...)
	if noPiece {
		tail = append(tail, hash("a message no line has"))
	}
	source := "sdk"
	if f.Agent != "" {
		source = "agent:builtin:Explore"
	}
	v := map[string]any{"type": "api-request", "id": id, "timestamp": f.tick(50 * time.Millisecond), "querySource": source,
		"shapeHash": hash(shape()), "keep": f.sent, "tail": tail, "thread": map[string]any{"type": "create"}, "echoWireToolInputs": true,
		"params": map[string]any{"model": Model, "betas": []any{"made-up-beta"}, "max_tokens": 32000},
		"cacheControl": []any{
			map[string]any{"path": []any{"system", 0}, "value": map[string]any{"type": "ephemeral", "ttl": "1h"}},
			map[string]any{"path": []any{"messages", len(f.messages) - 1, "content", 0}, "value": map[string]any{"type": "ephemeral", "ttl": "1h"}},
		},
		"requestDigest": hash(id)}
	if f.last != "" {
		v["base"] = f.last
	}
	f.Line(v)
	f.last, f.sent = id, len(f.messages)
	return id
}

// Call adds a request, its reply and the results of its tools.
func (f *File) Call(c Call) {
	before := f.buf.Len()
	ref := f.Request(c.NoPiece)
	if c.NoRequest {
		f.buf.Truncate(before)
	}
	f.Reply(c, ref)
}

// Reply adds the lines of a reply to the request ref.
func (f *File) Reply(c Call, ref string) {
	usage := map[string]any{"input_tokens": c.Usage.Input, "output_tokens": c.Usage.Output,
		"cache_read_input_tokens": c.Usage.CacheRead, "cache_creation_input_tokens": c.Usage.CacheWrite,
		"cache_creation": map[string]any{"ephemeral_5m_input_tokens": 0, "ephemeral_1h_input_tokens": c.Usage.CacheWrite}}
	stop := "end_turn"
	if len(c.Tools) > 0 {
		stop = "tool_use"
	}
	var whole []any
	n := 0
	block := func(b, sent map[string]any, wire map[string]any) {
		more := map[string]any{"requestRef": ref, "requestId": "req_made_up_" + c.ID, "apiBlockIndex": n}
		if wire != nil {
			more["wireToolInputs"] = wire
		}
		f.talk("assistant", f.tick(700*time.Millisecond), map[string]any{"id": c.ID, "type": "message", "role": "assistant",
			"model": or(c.Model, Model), "content": []any{b}, "stop_reason": stop, "usage": usage}, more)
		whole = append(whole, sent)
		n++
	}
	if c.Thinking != "" {
		b := map[string]any{"type": "thinking", "thinking": c.Thinking, "signature": "bWFkZSB1cA=="}
		block(b, b, nil)
	}
	if c.Text != "" {
		b := map[string]any{"type": "text", "text": c.Text}
		block(b, b, nil)
	}
	var results []any
	for _, t := range c.Tools {
		sent := t.Sent
		if sent == nil {
			sent = t.Input
		}
		block(map[string]any{"type": "tool_use", "id": t.ID, "name": t.Name, "input": t.Input},
			map[string]any{"type": "tool_use", "id": t.ID, "name": t.Name, "input": sent}, map[string]any{t.ID: sent})
		// The first tool runs while the later blocks are still written.
		r := map[string]any{"type": "tool_result", "tool_use_id": t.ID, "content": t.Result}
		f.talk("user", f.tick(20*time.Millisecond), map[string]any{"role": "user", "content": []any{r}}, ends(t))
		results = append(results, r)
	}
	f.messages = append(f.messages, hash(map[string]any{"role": "assistant", "content": whole}))
	if len(results) > 0 {
		m := map[string]any{"role": "user", "content": results}
		f.messages = append(f.messages, hash(m))
		if len(results) > 1 && !c.NoBlob { // several results go as one message, which has a line of its own
			f.Line(map[string]any{"type": "api-request-blob", "hash": hash(m), "message": m})
		}
	}
}

func ends(t Tool) map[string]any {
	if !t.EndsTurn {
		return nil
	}
	return map[string]any{"toolEndsTurn": true}
}

// Failed adds a call the provider refused.
func (f *File) Failed(id string, status int, message string) {
	f.Request(false)
	zero := map[string]any{"input_tokens": 0, "output_tokens": 0, "cache_read_input_tokens": 0, "cache_creation_input_tokens": 0}
	f.talk("assistant", f.tick(10*time.Millisecond), map[string]any{"id": id, "type": "message", "role": "assistant", "model": "<synthetic>",
		"stop_reason": "stop_sequence", "usage": zero, "content": []any{map[string]any{"type": "text", "text": "API Error: " + message}}},
		map[string]any{"isApiErrorMessage": true, "apiErrorStatus": status, "apiErrorType": "invalid_request_error",
			"apiErrorParams": map[string]any{"server_message": message}})
}

// Body is the request body of the conversation as it stands, as the reader should rebuild it.
func Body(messages ...map[string]any) map[string]any {
	s := shape()
	cc := map[string]any{"type": "ephemeral", "ttl": "1h"}
	s["system"].([]any)[0].(map[string]any)["cache_control"] = cc
	list := make([]any, len(messages))
	for i, m := range messages {
		list[i] = m
	}
	messages[len(messages)-1]["content"].([]any)[0].(map[string]any)["cache_control"] = cc
	return map[string]any{"model": Model, "max_tokens": 32000, "system": s["system"], "tools": s["tools"], "messages": list}
}
