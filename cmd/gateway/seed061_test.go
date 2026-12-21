package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// TestSeed061 is the seed for docs/manual-checks/061-cleanup.md. It is not a behaviour
// test. Run it with LLMGW_SEED_061 set to a directory that does not yet hold a gateway.db;
// it writes a fresh capture store there with made-up sessions, dated by age from the run:
//
//   - two sessions from today (last activity within the last hour),
//   - two from 10 days ago, two from 40 days ago, two from 90 days ago,
//   - "old-but-active": started 90 days ago, with a call 2 days ago (it must survive a
//     30-day cleanup),
//   - three calls with no session (today, 40 days ago, 90 days ago),
//   - "long-sixty-days" and "long-fifty-days": 500 calls each, a minute apart, ending 60 and
//     50 days ago, each resending the whole conversation so far, as Claude Code does, with a
//     tool call and its result per turn and the long system prompt. Two, so a 30-day cleanup
//     takes over a minute and the page's progress can be watched (review 2 of PR #103).
//
// The long system prompt is the same bytes in the 10-, 40- and 90-day sessions, so it is
// shared content: deleting the old sessions must keep it for the 10-day one. Without the
// variable the test skips.
func TestSeed061(t *testing.T) {
	dir := os.Getenv("LLMGW_SEED_061")
	if dir == "" {
		t.Skip("LLMGW_SEED_061 is not set; this is the manual-check seed, not a behaviour test")
	}
	if _, err := os.Stat(filepath.Join(dir, store.DBName)); err == nil {
		t.Fatalf("%s already holds a %s; give a fresh directory", dir, store.DBName)
	}
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()

	sd := &seed061{t: t, s: s}
	now := time.Now()
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	days := func(n int) time.Duration { return time.Duration(n) * 24 * time.Hour }

	// Same bytes in three sessions, so the stored copy is shared by hash.
	shared := "You are a careful coding assistant for this project. " +
		strings.Repeat("Follow the project's rules, keep diffs small and say what you changed. ", 100)

	sd.session("today-1", "", "prompt from today", ago(50*time.Minute), ago(40*time.Minute))
	sd.hook("today-1", ago(45*time.Minute), "t1")
	sd.session("today-2", "", "prompt from today, second session", ago(20*time.Minute), ago(10*time.Minute))

	sd.session("ten-days-1", shared, "prompt from 10 days ago", ago(days(10)+time.Hour), ago(days(10)))
	sd.hook("ten-days-1", ago(days(10)+30*time.Minute), "t2")
	sd.session("ten-days-2", "", "prompt from 10 days ago, second session", ago(days(10)+2*time.Hour), ago(days(10)+time.Hour))

	sd.session("forty-days-1", shared, "prompt from 40 days ago",
		ago(days(40)+2*time.Hour), ago(days(40)+time.Hour), ago(days(40)))
	sd.hook("forty-days-1", ago(days(40)+time.Hour), "t3")
	sd.session("forty-days-2", "", "prompt from 40 days ago, second session", ago(days(40)+3*time.Hour), ago(days(40)+2*time.Hour))

	sd.session("ninety-days-1", shared, "prompt from 90 days ago", ago(days(90)+time.Hour), ago(days(90)))
	sd.session("ninety-days-2", "", "prompt from 90 days ago, second session", ago(days(90)+2*time.Hour), ago(days(90)+time.Hour))

	// Started 90 days ago, active again 2 days ago: kept whole by a 30-day cleanup.
	sd.session("old-but-active", "", "prompt from 90 days ago, still in use", ago(days(90)), ago(days(89)), ago(days(2)))
	sd.hook("old-but-active", ago(days(2)+time.Minute), "t4")

	// A long conversation, resent in full on every call (review of PR #103).
	sd.long("long-sixty-days", shared, 500, ago(days(60)))
	sd.long("long-fifty-days", shared, 500, ago(days(50)))

	// Calls with no session, judged by their own time.
	sd.call("", ago(30*time.Minute), "", "no session, prompt from today")
	sd.call("", ago(days(40)), "", "no session, prompt from 40 days ago")
	sd.call("", ago(days(90)), "", "no session, prompt from 90 days ago")

	t.Logf("seeded %s: sessions today-1, today-2, ten-days-1, ten-days-2, forty-days-1, forty-days-2, "+
		"ninety-days-1, ninety-days-2, old-but-active, long-sixty-days, long-fifty-days (claude-code); 3 calls with no session; %d calls, %d hook events",
		dir, sd.calls, sd.hooks)
}

// seed061 holds what the seed helpers need: the test, the store, and running counts.
type seed061 struct {
	t     *testing.T
	s     *store.Store
	calls int
	hooks int64
}

// call stores one exchange of session key (or none for "") that started at start. Its parse
// is a request with system prompt sys (none when sys is "") and one user message with text.
func (sd *seed061) call(key string, start time.Time, sys, text string) {
	sd.t.Helper()
	sd.calls++
	id := fmt.Sprintf("seed061-%03d", sd.calls)
	ex := &core.Exchange{RequestID: id, PrincipalID: core.PrincipalLocal, Protocol: "anthropic",
		Client: "claude-code", Auth: core.AuthAPIKey, Method: "POST", Path: "/v1/messages", Status: 200,
		SessionKey: key, Start: start, End: start.Add(2 * time.Second)}
	if err := sd.s.SaveExchange(sd.t.Context(), ex); err != nil {
		sd.t.Fatal(err)
	}
	req := &core.RequestEvent{Model: "claude-sonnet-5"}
	if sys != "" {
		sysJSON, _ := json.Marshal([]map[string]string{{"type": "text", "text": sys}})
		req.System, req.HasSystem = sysJSON, true
	}
	block, _ := json.Marshal(map[string]string{"type": "text", "text": text})
	evs, contents, err := core.Canonicalize([]core.Event{
		{Kind: core.KindRequest, Request: req},
		{Kind: core.KindMessage, Message: &core.MessageEvent{Role: "user",
			Blocks: []core.Block{{Type: core.BlockText, Content: block}}}},
	}, nil)
	if err != nil {
		sd.t.Fatal(err)
	}
	if err := sd.s.SaveParse(sd.t.Context(), id, ex.PrincipalID, core.ParseOK, evs, contents); err != nil {
		sd.t.Fatal(err)
	}
}

// session stores one call of session key for each start, in order. The prompts name the
// label and the call number, so each session reads clearly in the list.
func (sd *seed061) session(key, sys, label string, starts ...time.Time) {
	sd.t.Helper()
	for i, at := range starts {
		sd.call(key, at, sys, fmt.Sprintf("%s, call %d", label, i+1))
	}
}

// hook stores one post-tool hook event of session key, received at at.
func (sd *seed061) hook(key string, at time.Time, toolID string) {
	sd.t.Helper()
	sd.hooks++
	ev := core.HarnessEvent{Phase: core.PhasePostTool, SessionKey: key, ToolCallID: toolID,
		ToolName: "Bash", WorkDir: "/work/seed061", ToolInput: []byte(`{"command":"ls"}`)}
	rec := &store.HookRecord{PrincipalID: core.PrincipalLocal, Client: "claude-code", Seq: sd.hooks,
		ReceivedAt: at, Payload: []byte(fmt.Sprintf(`{"hook_event_name":%q,"seq":%d}`, string(core.PhasePostTool), sd.hooks)),
		Event: ev}
	if err := sd.s.SaveHook(sd.t.Context(), rec); err != nil {
		sd.t.Fatal(err)
	}
}

// long stores n calls of session key, a minute apart and ending at end. Call i sends the
// system prompt sys, the whole history so far and a new user turn; the history grows by
// the assistant's reply (a text and a Bash tool call) and the user's tool result.
func (sd *seed061) long(key, sys string, n int, end time.Time) {
	sd.t.Helper()
	sysJSON, _ := json.Marshal([]map[string]string{{"type": "text", "text": sys}})
	text := func(s string) json.RawMessage {
		b, _ := json.Marshal(map[string]string{"type": "text", "text": s})
		return b
	}
	var history []core.Event
	for i := range n {
		sd.calls++
		id := fmt.Sprintf("seed061-%03d", sd.calls)
		start := end.Add(-time.Duration(n-1-i) * time.Minute)
		ex := &core.Exchange{RequestID: id, PrincipalID: core.PrincipalLocal, Protocol: "anthropic",
			Client: "claude-code", Auth: core.AuthAPIKey, Method: "POST", Path: "/v1/messages", Status: 200,
			SessionKey: key, Start: start, End: start.Add(2 * time.Second)}
		if err := sd.s.SaveExchange(sd.t.Context(), ex); err != nil {
			sd.t.Fatal(err)
		}
		prompt := core.Event{Kind: core.KindMessage, Message: &core.MessageEvent{Index: len(history), Role: "user",
			Source: core.SourceRequestHistory, Blocks: []core.Block{{Type: core.BlockText,
				Content: text(fmt.Sprintf("long session from 60 days ago, turn %d: check the next file", i+1))}}}}
		history = append(history, prompt)
		evs := []core.Event{{Kind: core.KindRequest, Request: &core.RequestEvent{Model: "claude-sonnet-5",
			System: sysJSON, HasSystem: true}}}
		evs = append(evs, history...)
		stored, contents, err := core.Canonicalize(evs, nil)
		if err != nil {
			sd.t.Fatal(err)
		}
		if err := sd.s.SaveParse(sd.t.Context(), id, ex.PrincipalID, core.ParseOK, stored, contents); err != nil {
			sd.t.Fatal(err)
		}
		// The reply and the tool result join the history the next call resends.
		tool := fmt.Sprintf("toolu_seed061_%d", i)
		input := json.RawMessage(fmt.Sprintf(`{"command":"cat file_%03d.go"}`, i))
		output := text(fmt.Sprintf("package main // file_%03d.go, %s", i, strings.Repeat("x", 200)))
		history = append(history,
			core.Event{Kind: core.KindMessage, Message: &core.MessageEvent{Index: len(history), Role: "assistant",
				Source: core.SourceRequestHistory, Blocks: []core.Block{
					{Type: core.BlockText, Content: text(fmt.Sprintf("Reading file_%03d.go.", i))},
					{Type: core.BlockToolCall, ToolCallID: tool}}}},
			core.Event{Kind: core.KindToolCall, ToolCall: &core.ToolCallEvent{ID: tool, Name: "Bash", Input: input,
				ExecutedBy: core.ExecutedByClient, Source: core.SourceRequestHistory}},
			core.Event{Kind: core.KindMessage, Message: &core.MessageEvent{Index: len(history) + 2, Role: "user",
				Source: core.SourceRequestHistory, Blocks: []core.Block{{Type: core.BlockToolResult, ToolCallID: tool}}}},
			core.Event{Kind: core.KindToolResult, ToolResult: &core.ToolResultEvent{ToolCallID: tool, Content: output,
				ExecutedBy: core.ExecutedByClient, Source: core.SourceRequestHistory}})
	}
	sd.hook(key, end, "t-long")
}
