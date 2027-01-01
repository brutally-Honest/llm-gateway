package store_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// convo is a made-up conversation in the shape a coding agent sends: every call resends the
// whole history (messages, with the tool call and tool result events that follow them),
// then the response, under one system prompt and tool list.
type convo struct {
	small   bool // short texts, for a test about the lists and not their contents
	rng     *rand.Rand
	id      string
	history []core.Event
	msgs    int
	tools   int
	// Values shared across sessions: message text, and tool inputs and results. Kept
	// apart, so a shared message text is reached only through its messages' links.
	sharedText, sharedTool []string
}

// text is a JSON text block value: short or, now and then, over the inline limit (a blob).
func (c *convo) text(shared []string) json.RawMessage {
	if len(shared) > 0 && c.rng.IntN(3) == 0 {
		return json.RawMessage(shared[c.rng.IntN(len(shared))])
	}
	n := 40 + c.rng.IntN(400)
	if c.small {
		n = 8 + c.rng.IntN(24)
	} else if c.rng.IntN(6) == 0 {
		n = store.InlineMax + c.rng.IntN(3000)
	}
	b := make([]byte, n)
	for i := range b {
		b[i] = 'a' + byte(c.rng.IntN(26))
	}
	v, _ := json.Marshal(map[string]string{"type": "text", "text": string(b)})
	return v
}

func (c *convo) msg(role string, blocks []core.Block) core.Event {
	c.msgs++
	return core.Event{Kind: core.KindMessage, Message: &core.MessageEvent{Index: c.msgs - 1, Role: role,
		Source: core.SourceRequestHistory, Blocks: blocks}}
}

// turn adds an assistant message with up to two tool calls and the user message with
// their results (or a user prompt), as the next call will resend them.
func (c *convo) turn() {
	var blocks []core.Block
	if c.rng.IntN(2) == 0 {
		blocks = append(blocks, core.Block{Type: core.BlockReasoning, Content: c.text(nil)})
	}
	blocks = append(blocks, core.Block{Type: core.BlockText, Content: c.text(c.sharedText)})
	type call struct {
		id    string
		input json.RawMessage
	}
	var calls []call
	for range c.rng.IntN(3) {
		c.tools++
		cl := call{id: fmt.Sprintf("toolu_%s_%d", c.id, c.tools), input: c.text(c.sharedTool)}
		calls = append(calls, cl)
		blocks = append(blocks, core.Block{Type: core.BlockToolCall, ToolCallID: cl.id})
	}
	c.history = append(c.history, c.msg("assistant", blocks))
	for _, cl := range calls {
		raw, _ := json.Marshal(map[string]any{"type": "tool_use", "id": cl.id, "name": "Bash", "input": json.RawMessage(cl.input)})
		c.history = append(c.history, core.Event{Kind: core.KindToolCall, ToolCall: &core.ToolCallEvent{
			ID: cl.id, Name: "Bash", Input: cl.input, ExecutedBy: core.ExecutedByClient, Source: core.SourceRequestHistory, Raw: raw}})
	}
	if len(calls) == 0 {
		c.history = append(c.history, c.msg("user", []core.Block{{Type: core.BlockText, Content: c.text(c.sharedText)}}))
		return
	}
	var results []core.Block
	var events []core.Event
	for _, cl := range calls {
		out := c.text(c.sharedTool)
		raw, _ := json.Marshal(map[string]any{"type": "tool_result", "tool_use_id": cl.id, "content": json.RawMessage(out)})
		results = append(results, core.Block{Type: core.BlockToolResult, ToolCallID: cl.id})
		events = append(events, core.Event{Kind: core.KindToolResult, ToolResult: &core.ToolResultEvent{
			ToolCallID: cl.id, Content: out, ExecutedBy: core.ExecutedByClient, Source: core.SourceRequestHistory, Raw: raw}})
	}
	c.history = append(c.history, c.msg("user", results))
	c.history = append(c.history, events...)
}

// call is the events of the next call: the request, the history, the response.
func (c *convo) call(system, tools json.RawMessage) []core.Event {
	evs := []core.Event{{Kind: core.KindRequest, Request: &core.RequestEvent{Model: "m", System: system, Tools: tools,
		HasSystem: true, HasTools: true}}}
	evs = append(evs, c.history...)
	resp := core.Event{Kind: core.KindMessage, Message: &core.MessageEvent{Index: -1, Role: "assistant",
		Source: core.SourceResponse, Blocks: []core.Block{{Type: core.BlockReasoning, Content: c.text(nil)}, {Type: core.BlockText, Content: c.text(c.sharedText)}}}}
	one := int64(1)
	return append(evs, resp, core.Event{Kind: core.KindUsage, Usage: &core.UsageEvent{InputTokens: &one}})
}

// fork is a copy of c that continues on its own: a second session resending the same
// opening history, so the two share message content.
func (c *convo) fork(id string) *convo {
	return &convo{rng: c.rng, id: id, small: c.small, history: append([]core.Event(nil), c.history...), msgs: c.msgs, tools: c.tools,
		sharedText: c.sharedText, sharedTool: c.sharedTool}
}

// refsWorld writes made-up sessions through the real write path and remembers every hash
// each call names (its bodies and every content its parse stored).
type refsWorld struct {
	t      *testing.T
	s      *store.Store
	n      int
	needed map[string][]string // request id → hashes
	lists  map[string][]store.EventRow
}

func (w *refsWorld) save(key string, at time.Time, evs []core.Event) string {
	w.t.Helper()
	w.n++
	id := fmt.Sprintf("q%05d", w.n)
	req := []byte(fmt.Sprintf(`{"call":%q,"pad":%q}`, id, strings.Repeat("r", store.InlineMax)))
	ex := exchange(id, req, []byte("response of "+id))
	ex.SessionKey, ex.Client = key, "client-a"
	ex.Start, ex.End = at, at.Add(time.Second)
	if err := w.s.SaveExchange(context.Background(), ex); err != nil {
		w.t.Fatal(err)
	}
	stored, contents, err := core.Canonicalize(evs, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	if err := w.s.SaveParse(context.Background(), id, ex.PrincipalID, core.ParseOK, stored, contents); err != nil {
		w.t.Fatal(err)
	}
	hs := []string{sum(req), sum([]byte("response of " + id))}
	for _, c := range contents {
		hs = append(hs, c.Hash)
	}
	w.needed[id] = hs
	if w.lists == nil {
		w.lists = map[string][]store.EventRow{}
	}
	w.lists[id] = wantList(id, stored)
	return id
}

// build writes sessions of a few calls each: some old, some recent, some old ones forked
// into recent ones, and calls with no session, all under shared system prompts and tools
// and with text blocks shared across sessions.
func (w *refsWorld) build(rng *rand.Rand, sessions int, tag string) {
	systems := []json.RawMessage{json.RawMessage(`[{"type":"text","text":"system one"}]`),
		json.RawMessage(`[{"type":"text","text":"system two ` + strings.Repeat("s", store.InlineMax) + `"}]`)}
	tools := json.RawMessage(`[{"name":"Bash","input_schema":{"type":"object"}}]`)
	sharedText := []string{`{"type":"text","text":"continue"}`,
		`{"type":"text","text":"` + strings.Repeat("z", store.InlineMax+10) + `"}`}
	sharedTool := []string{`{"type":"text","text":"ls"}`, `{"type":"text","text":"ok"}`}
	for i := range sessions {
		key := fmt.Sprintf("%s%d", tag, i)
		c := &convo{rng: rng, id: key, sharedText: sharedText, sharedTool: sharedTool}
		age := []float64{40, 35, 1, 0.5}[rng.IntN(4)]
		calls := 2 + rng.IntN(8)
		sys := systems[rng.IntN(len(systems))]
		for k := range calls {
			c.turn()
			w.save(key, daysAgo(age+float64(calls-k)/1000), c.call(sys, tools))
		}
		if rng.IntN(3) == 0 {
			// A recent session that starts from this one's history.
			f := c.fork(key + "f")
			f.turn()
			w.save(key+"f", daysAgo(0.2), f.call(sys, tools))
		}
		if rng.IntN(3) == 0 {
			w.save("", daysAgo(age), c.call(sys, tools))
		}
	}
}

// check holds after a finished cleanup: every kept call still has every hash it names,
// readable; every deleted call was old; and no content row is left that nothing kept
// needs.
func (w *refsWorld) check(dir string, db *sql.DB) {
	w.t.Helper()
	r := openReader(w.t, dir)
	kept := map[string]bool{}
	rows, err := db.Query(`SELECT request_id FROM exchanges`)
	if err != nil {
		w.t.Fatal(err)
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			w.t.Fatal(err)
		}
		kept[id] = true
	}
	_ = rows.Close()
	needed := map[string]bool{}
	for id, hs := range w.needed {
		if !kept[id] {
			continue
		}
		sameList(w.t, r, id, w.lists[id])
		for _, h := range hs {
			needed[h] = true
			if _, err := r.Content(h); err != nil {
				w.t.Errorf("kept call %s: content %s: %v", id, h[:8], err)
			}
		}
	}
	for h := range contentRows(w.t, db) {
		if !needed[h] {
			w.t.Errorf("content %s left that no kept call names", h[:8])
		}
	}
	assertConsistent(w.t, dir, db)
	assertNoTrash(w.t, dir, db)
}

// D25: whatever the sharing between sessions (system prompts, tools, forked histories,
// identical blocks and tool values under different messages), however the run is split
// into transactions and wherever it is stopped, a cleanup never removes a hash a kept call
// names, directly or through links, and leaves nothing only deleted calls named.
func TestPrune_KeptCallsKeepEveryHashTheyName(t *testing.T) {
	defer store.SetPrunePauseForTest(0, 0)() // nothing waits for the lock, so a pause only costs time
	for seed := range uint64(6) {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			rng := rand.New(rand.NewPCG(seed, 61))
			defer store.SetPruneBatchesForTest(1+rng.IntN(6), 1+rng.IntN(6), 1+rng.IntN(8))()
			dir := t.TempDir()
			s, _ := open(t, dir)
			w := &refsWorld{t: t, s: s, needed: map[string][]string{}}
			w.build(rng, 8, "s")
			// Stop the run at a random commit, a few times, as a crash would.
			for range 3 {
				stopAt, n := 1+rng.IntN(40), 0
				s.SetPruneStepForTest(func(step string) error {
					if strings.HasSuffix(step, "-commit") {
						if n++; n == stopAt {
							return errors.New("crash")
						}
					}
					return nil
				})
				_, _ = s.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{})
				s.SetPruneStepForTest(nil)
				_ = s.Close()
				s, _ = open(t, dir)
				w.s = s
			}
			prune(t, s, 30)
			db := rawDB(t, dir)
			w.check(dir, db)
			if n := count(t, db, `SELECT COUNT(*) FROM exchanges WHERE MAX(started_at, ended_at) < ?`, cutoff(t, 30).UnixNano()); n != 0 {
				t.Errorf("%d old calls left", n)
			}
		})
	}
}

// D27, upgrade: calls parsed before step 7 have no references written. A cleanup indexes
// them first (here also mixed with calls the new version wrote since, which share their
// messages), so it removes nothing they name.
func TestPrune_LegacyCallsIndexedFirst(t *testing.T) {
	t.Cleanup(store.SetPrunePauseForTest(0, 0)) // nothing waits for the lock, so a pause only costs time
	for seed := range uint64(3) {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			t.Parallel()
			rng := rand.New(rand.NewPCG(seed, 27))
			dir := t.TempDir()
			s, _ := open(t, dir)
			w := &refsWorld{t: t, s: s, needed: map[string][]string{}}
			w.build(rng, 6, "old")
			db := rawDB(t, dir)
			// As if parsed before step 7: no references at all, and legacy_below at the top.
			for _, q := range []string{`DELETE FROM event_content`, `DELETE FROM content_links`,
				`UPDATE prune_state SET legacy_below = (SELECT MAX(rowid) FROM exchanges)`} {
				if _, err := db.Exec(q); err != nil {
					t.Fatal(err)
				}
			}
			n, err := s.Unindexed(t.Context())
			if err != nil || n == 0 {
				t.Fatalf("Unindexed = %d, %v; want the legacy calls", n, err)
			}
			plan, err := s.PlanPrune(t.Context(), cutoff(t, 30))
			if err != nil || plan.Unindexed != n {
				t.Errorf("plan.Unindexed = %d, %v; want %d", plan.Unindexed, err, n)
			}
			w.build(rng, 4, "new")
			if _, err := s.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{}); err != nil {
				t.Fatalf("Prune: %v (legacy calls are not an older writer)", err)
			}
			if n, _ := s.Unindexed(t.Context()); n != 0 {
				t.Errorf("%d calls still unindexed", n)
			}
			if n := count(t, db, `SELECT legacy_below FROM prune_state`); n != 0 {
				t.Errorf("legacy_below = %d after indexing, want 0", n)
			}
			w.check(dir, db)
		})
	}
}

// D25: event_content follows unique content, not calls × messages. A long conversation's
// calls each list only the hashes no column reaches (the system prompt, the tools) and
// the marker; the messages it resends are links, written once.
func TestSaveParse_RefsDoNotGrowWithHistory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	s, _ := open(t, dir)
	w := &refsWorld{t: t, s: s, needed: map[string][]string{}}
	rng := rand.New(rand.NewPCG(7, 7))
	c := &convo{rng: rng, id: "long"}
	sys := json.RawMessage(`[{"type":"text","text":"system"}]`)
	tools := json.RawMessage(`[{"name":"Bash"}]`)
	const calls = 60
	for range calls {
		c.turn()
		w.save("long", pruneNow, c.call(sys, tools))
	}
	db := rawDB(t, dir)
	ec := count(t, db, `SELECT COUNT(*) FROM event_content`)
	if ec > 3*calls {
		t.Errorf("event_content has %d rows for %d calls, want at most 3 a call", ec, calls)
	}
	links := count(t, db, `SELECT COUNT(*) FROM content_links`)
	content := count(t, db, `SELECT COUNT(*) FROM content`)
	if links > 3*content {
		t.Errorf("%d links for %d content rows: they must follow unique content", links, content)
	}
	events := count(t, db, `SELECT COUNT(*) FROM events`)
	t.Logf("%d calls: %d events, %d content rows, %d links, %d event_content rows", calls, events, content, links, ec)
}
