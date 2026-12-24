package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/secretscan"
	"github.com/brutally-honest/llm-gateway/internal/secretscan/secretscantest"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// TestSeed063 is the seed for docs/manual-checks/063-secret-alerts.md. It is not a
// behaviour test. Run it with LLMGW_SEED_063 set to a directory that does not yet hold a
// gateway.db; it writes a fresh capture store there with four made-up Claude Code sessions:
// one that touches secrets, one whose tries at secret files were blocked or failed, one with
// many failed tools and one secret, and a clean one. The keys in it are made at run time and are not real. Without the variable it skips.
func TestSeed063(t *testing.T) {
	dir := os.Getenv("LLMGW_SEED_063")
	if dir == "" {
		t.Skip("LLMGW_SEED_063 is not set; this is the manual-check seed, not a behaviour test")
	}
	if _, err := os.Stat(filepath.Join(dir, store.DBName)); err == nil {
		t.Fatalf("%s already holds a %s; give a fresh directory", dir, store.DBName)
	}
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	now := time.Now()
	var seq int64

	// Session 1: each kind of secret touch, and a template file that is none.
	a := &seed063Session{t: t, s: s, seq: &seq, key: "s063-secrets", at: now.Add(-3 * time.Hour)}
	a.turn("Start the server with the local settings.", "The settings are loaded.",
		seed063Tool{name: "Read", input: map[string]string{"file_path": "/work/.env"}, result: "PORT=8080\nDEBUG=true\n"})
	a.turn("Which cloud profile is set up?", "There is one default profile.",
		seed063Tool{name: "Bash", input: map[string]string{"command": "cat ~/.aws/credentials | head"},
			result: "[default]\naws_access_key_id = " + seed063Key(t, "AWS access key") + "\n"})
	a.turn("Use this token for the release: "+seed063Key(t, "GitHub token"), "I will not repeat it. The release is ready.")
	editedAt := a.at
	a.turn("Add a comment line to the server certificate.", "Added the line.",
		seed063Tool{name: "Edit", input: map[string]string{"file_path": "/work/config/server.pem"}, result: "The file was updated."})
	a.turn("What does the settings template list?", "It lists PORT and DEBUG.",
		seed063Tool{name: "Read", input: map[string]string{"file_path": "/work/.env.example"}, result: "PORT=\nDEBUG=\n"})
	before := []byte("made-up certificate text, not a real one\n")
	after := []byte("# local use only\nmade-up certificate text, not a real one\n")
	// the change is seen between the Edit's two hook events
	seed060Changes(t, s, a.key, []core.Effect{
		seed060Change("/work/config/server.pem", core.FileModified, editedAt.Add(3*time.Second+50*time.Millisecond), after, before),
	}, [][]byte{before, after})

	// Session 2: more failed tools than the page lists, and one secret after them.
	b := &seed063Session{t: t, s: s, seq: &seq, key: "s063-many", at: now.Add(-2 * time.Hour)}
	var tools []seed063Tool
	for i := 1; i <= 11; i++ {
		tools = append(tools, seed063Tool{name: "Bash", input: map[string]string{"command": fmt.Sprintf("make step-%02d", i)},
			result: fmt.Sprintf("no rule to make target step-%02d", i), failed: true})
	}
	tools = append(tools, seed063Tool{name: "Read", input: map[string]string{"file_path": "/work/.env"}, result: "PORT=8080\n"})
	b.turn("Run every build step.", "All eleven steps failed.", tools...)

	// Session 3: nothing to point out.
	c := &seed063Session{t: t, s: s, seq: &seq, key: "s063-clean", at: now.Add(-time.Hour)}
	c.turn("Which Go version does this module use?", "The go.mod file names it.",
		seed063Tool{name: "Read", input: map[string]string{"file_path": "/work/go.mod"}, result: "module example.test/app\n\ngo 1.25\n"})

	// Session 4: tries that did not go through, and a failed command that printed a key.
	d := &seed063Session{t: t, s: s, seq: &seq, key: "s063-blocked", at: now.Add(-30 * time.Minute)}
	d.turn("Read the local settings.", "I am not allowed to read that file.",
		seed063Tool{name: "Read", input: map[string]string{"file_path": "/work/.env"}, result: "Permission to use Read has been denied.", denied: true})
	d.turn("Print the settings with a command.", "The sandbox did not let the command open the file.",
		seed063Tool{name: "Bash", input: map[string]string{"command": "cat .env"}, result: "Exit code 1\ncat: .env: Operation not permitted", failed: true})
	d.turn("Compare the two cloud profiles.", "The second file does not exist.",
		seed063Tool{name: "Bash", input: map[string]string{"command": "cat ~/.aws/credentials backup.txt"},
			result: "Exit code 1\n[default]\naws_access_key_id = " + seed063Key(t, "AWS access key") + "\ncat: backup.txt: No such file or directory", failed: true})

	t.Logf("seeded %s: sessions claude-code/s063-secrets, claude-code/s063-many, claude-code/s063-clean, claude-code/s063-blocked", dir)
}

// seed063Key is a made-up key in a format, checked against the built-in rules so that the
// seed never stores a value they do not find.
func seed063Key(t *testing.T, format string) string {
	t.Helper()
	rules, err := secretscan.New(secretscan.Options{})
	if err != nil {
		t.Fatal(err)
	}
	v := secretscantest.Value(format, 63)
	if !slices.Contains(rules.Find(v), format) {
		t.Fatalf("the made-up %s is not found by the rules", format)
	}
	return v
}

// seed063Tool is one tool call of a turn and what it answered.
type seed063Tool struct {
	name   string
	input  map[string]string
	result string
	failed bool
	denied bool // stopped by the client's permission rules: it never ran
}

// seed063Msg is one message of a session's history: its text, or the tools it asks for, or
// the results it carries back.
type seed063Msg struct {
	role, text    string
	uses, results []seed063Tool
	ids           []string
}

// seed063Session stores a session as a client sends it: every request repeats the history,
// so tool calls and their results are captured events, not only hook events. seed060Call
// stores a prompt and a reply alone.
type seed063Session struct {
	t       *testing.T
	s       *store.Store
	seq     *int64
	key     string
	at      time.Time
	history []seed063Msg
	calls   int
	tools   int
}

// turn stores one turn: the prompt, the tools the model asked for with their hook events,
// and the final reply. Turns are a minute apart.
func (ss *seed063Session) turn(prompt, reply string, tools ...seed063Tool) {
	ss.t.Helper()
	start := ss.at
	ss.history = append(ss.history, seed063Msg{role: "user", text: prompt})
	if len(tools) > 0 {
		ask := seed063Msg{role: "assistant", uses: tools}
		for range tools {
			ss.tools++
			ask.ids = append(ask.ids, fmt.Sprintf("%s-t%02d", ss.key, ss.tools))
		}
		ss.call(start, ask)
		for i, tl := range tools {
			input, _ := json.Marshal(tl.input)
			at := start.Add(3*time.Second + time.Duration(i)*200*time.Millisecond)
			end := core.PhasePostTool
			if tl.failed {
				end = core.PhasePostToolFailed
			}
			if tl.denied {
				end = core.PhasePermissionDenied
			}
			*ss.seq++
			seed060Hook(ss.t, ss.s, *ss.seq, ss.key, at, core.PhasePreTool, ask.ids[i], tl.name, string(input))
			*ss.seq++
			seed060Hook(ss.t, ss.s, *ss.seq, ss.key, at.Add(100*time.Millisecond), end, ask.ids[i], tl.name, string(input))
		}
		ss.history = append(ss.history, seed063Msg{role: "user", results: tools, ids: ask.ids})
		start = start.Add(8 * time.Second)
	}
	ss.call(start, seed063Msg{role: "assistant", text: reply})
	ss.at = ss.at.Add(time.Minute)
}

// call stores one request with the history so far and its reply, which joins the history.
func (ss *seed063Session) call(start time.Time, reply seed063Msg) {
	ss.t.Helper()
	ss.calls++
	id := fmt.Sprintf("%s-%02d", ss.key, ss.calls)
	ex := &core.Exchange{RequestID: id, PrincipalID: core.PrincipalLocal, Protocol: "anthropic",
		Client: "claude-code", Auth: core.AuthAPIKey, Method: "POST", Path: "/v1/messages", Status: 200,
		SessionKey: ss.key, Start: start, End: start.Add(2 * time.Second)}
	if err := ss.s.SaveExchange(ss.t.Context(), ex); err != nil {
		ss.t.Fatal(err)
	}
	evs := []core.StoredEvent{{Seq: 0, Kind: core.KindRequest, Payload: []byte(`{"model":"claude-sonnet-5"}`)}}
	var contents []core.Content
	keep := func(v any) string {
		raw, _ := json.Marshal(v)
		h := store.ContentHash(raw)
		contents = append(contents, core.Content{Hash: h, Bytes: raw})
		return h
	}
	add := func(e core.StoredEvent, payload any) {
		e.Seq = len(evs)
		e.Payload, _ = json.Marshal(payload)
		evs = append(evs, e)
	}
	message := func(m seed063Msg) {
		blocks := []map[string]string{}
		if m.text != "" {
			blocks = append(blocks, map[string]string{"type": "text",
				"hash": keep(map[string]string{"type": "text", "text": m.text})})
		}
		for i, u := range m.uses {
			blocks = append(blocks, map[string]string{"type": "tool_call", "tool_call_id": m.ids[i],
				"hash": keep(map[string]any{"type": "tool_use", "id": m.ids[i], "name": u.name, "input": u.input})})
		}
		for i, r := range m.results {
			blocks = append(blocks, map[string]string{"type": "tool_result", "tool_call_id": m.ids[i],
				"hash": keep(map[string]any{"type": "tool_result", "tool_use_id": m.ids[i], "content": r.result, "is_error": r.failed || r.denied})})
		}
		add(core.StoredEvent{Kind: core.KindMessage, ContentHash: keep([]any{m.role, blocks})},
			map[string]any{"role": m.role, "blocks": blocks})
		for i, u := range m.uses {
			add(core.StoredEvent{Kind: core.KindToolCall, ToolCallID: m.ids[i], ContentHash: keep(u.input)},
				map[string]string{"name": u.name, "id": m.ids[i]})
		}
		for i, r := range m.results {
			add(core.StoredEvent{Kind: core.KindToolResult, ToolCallID: m.ids[i], ContentHash: keep(r.result)},
				map[string]bool{"is_error": r.failed || r.denied})
		}
	}
	for _, m := range ss.history {
		message(m)
	}
	message(reply)
	ss.history = append(ss.history, reply)
	add(core.StoredEvent{Kind: core.KindUsage},
		map[string]int{"input_tokens": 1200, "output_tokens": 240, "cache_read_input_tokens": 8000})
	if err := ss.s.SaveParse(ss.t.Context(), id, core.PrincipalLocal, core.ParseOK, evs, contents); err != nil {
		ss.t.Fatal(err)
	}
}
