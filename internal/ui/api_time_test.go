package ui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// turn stores one turn of session key: a prompt hook at at, a call of 1 s with n tool calls, each
// with its hooks 2 s apart, and a last call of 1 s.
func (e *digestEnv) turn(key, folder string, at, n int) {
	e.t.Helper()
	hook := func(ev core.HarnessEvent, s int) {
		hookSeq++
		ev.SessionKey = key
		payload := fmt.Sprintf(`{"n":%d}`, hookSeq)
		if folder != "" {
			payload = fmt.Sprintf(`{"n":%d,"transcript_path":"%s/projects/p/%s.jsonl"}`, hookSeq, folder, key)
		}
		if err := e.s.SaveHook(e.t.Context(), &store.HookRecord{PrincipalID: core.PrincipalLocal, Client: "cc", Seq: hookSeq,
			ReceivedAt: baseTime.Add(time.Duration(s) * time.Second), Payload: []byte(payload), Event: ev}); err != nil {
			e.t.Fatal(err)
		}
	}
	hook(core.HarnessEvent{Phase: core.PhasePrompt, SourceName: "prompt"}, at)
	id := func(i int) string { return fmt.Sprintf("%s-t%d-%d", key, at, i) }
	msg := func(role, text string) core.StoredEvent {
		return core.StoredEvent{Kind: core.KindMessage, ContentHash: sha(text), Payload: fmt.Appendf(nil,
			`{"role":%q,"index":0,"blocks":[{"index":0,"type":"text","text_hash":%q}]}`, role, sha(text))}
	}
	var calls []core.StoredEvent
	for i := range n {
		calls = append(calls, core.StoredEvent{Kind: core.KindToolCall,
			Payload: fmt.Appendf(nil, `{"id":%q,"name":"sh","input_hash":""}`, id(i))})
	}
	prompt := fmt.Sprintf("go on %s at %d", key, at)
	e.agentCallWith(fmt.Sprintf("%s-%d-a", key, at), key, "", "m1", at+1, 10*n, []string{prompt},
		append([]core.StoredEvent{msg("user", prompt)}, calls...)...)
	for i := range n {
		hook(toolEvent(core.PhasePreTool, id(i), "sh", ""), at+3+2*i)
		hook(toolEvent(core.PhasePostTool, id(i), "sh", ""), at+4+2*i)
	}
	e.agentCall(fmt.Sprintf("%s-%d-b", key, at), key, "", "m2", at+6+2*n, 5)
}

func (e *digestEnv) read(path string, into any) {
	e.t.Helper()
	for range 200 {
		rec := e.get(path)
		if rec.Code == http.StatusGatewayTimeout && strings.Contains(rec.Body.String(), "still_reading") {
			continue
		}
		if rec.Code != 200 {
			e.t.Fatalf("%s = %d %s", path, rec.Code, rec.Body)
		}
		if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
			e.t.Fatal(err)
		}
		return
	}
	e.t.Fatalf("%s: still reading", path)
}

// 074 item 4: what the chart says of one session is what its page says: the model time, the
// waiting and the clock are the sums of the page's turns, and the tool time is what is left.
func TestTime_AgreesWithTheSessionPage(t *testing.T) {
	e := withRules(t)
	e.h = testHandler(t, e.d)
	e.turn("k", "", 100, 3)
	e.turn("k", "", 200, 1)
	var got TimePage
	e.read("/api/time?since="+sinceAt(0), &got)
	view, err := ReadDeps(t.Context(), e.d.Reader, e.d.viewSettings()).View(t.Context(), acctID("k"))
	if err != nil {
		t.Fatal(err)
	}
	var clock, model, tool, wait int64
	for _, turn := range view.Turns {
		clock, model, tool, wait = clock+turn.ClockMS, model+turn.ModelMS, tool+turn.ToolMS, wait+turn.WaitMS
	}
	if model == 0 || tool == 0 || wait == 0 || len(view.Turns) != 2 {
		t.Fatalf("the view proves nothing: %d turns, %d %d %d", len(view.Turns), model, tool, wait)
	}
	want := TimePage{Since: baseTime.UTC().Format(time.RFC3339), Sessions: 1, Turns: 2, ClockMS: clock, ModelMS: model, ToolsMS: clock - model - wait, WaitingMS: wait}
	if got != want || got.ToolsMS > tool {
		t.Errorf("chart %+v, page %+v (tools %d)", got, want, tool)
	}
	// a turn counts where it started; time between turns is nobody's
	var late TimePage
	e.read("/api/time?since="+sinceAt(150), &late)
	if late.Turns != 1 || late.ClockMS != view.Turns[1].ClockMS {
		t.Errorf("since between the turns: %+v, want the second turn's %d ms", late, view.Turns[1].ClockMS)
	}
	var none TimePage
	if e.read("/api/time?since="+sinceAt(1000), &none); none.Turns != 0 || none.Sessions != 0 || none.ClockMS != 0 {
		t.Errorf("an empty range = %+v", none)
	}
}

// Facts at the session's version stand; older ones for a moment only, and none from before a
// cleanup. A failure or a memo with a hole is tried again.
func TestFacts_HowLongTheyStand(t *testing.T) {
	now := time.Now()
	v1, v2, pruned := store.Version{ExCount: 1, ExMaxRow: 1}, store.Version{ExCount: 2, ExMaxRow: 2}, store.Version{ExCount: 1, ExMaxRow: 1, Gen: 1}
	old, fresh := now.Add(-factsFresh), now.Add(-factsFresh+time.Second)
	for _, c := range []struct {
		name string
		f    sessionFacts
		ver  store.Version
		want bool
	}{
		{"at the version, read long ago", sessionFacts{ver: v1, read: old, settled: true}, v1, true},
		{"the session went on, read just now", sessionFacts{ver: v1, read: fresh, settled: true}, v2, true},
		{"the session went on, read long ago", sessionFacts{ver: v1, read: old, settled: true}, v2, false},
		{"a memo with a hole, read long ago", sessionFacts{ver: v1, read: old}, v1, false},
		{"from before a cleanup", sessionFacts{ver: v1, read: now, settled: true}, pruned, false},
	} {
		if got := c.f.stands(c.ver, now); got != c.want {
			t.Errorf("%s: stands = %v", c.name, got)
		}
	}
	c := newDigestCache(2)
	id := store.SessionIdent{Key: "k"}
	keep := func(ver store.Version, turns int, degraded bool) {
		c.store(&digestEntry{id: id, ver: ver, memo: digestMemo{degraded: degraded, row: rowFacts{turns: make([]turnTime, turns)}}})
	}
	turns := func() int { f, _, _ := c.factsOf(id, v2); return len(f.turns) }
	keep(v2, 2, false)
	keep(v1, 1, false) // a compute that started on older data finished last
	keep(v2, 3, true)  // and one with a hole does not replace a whole one
	if got := turns(); got != 2 {
		t.Errorf("%d turns kept, want the newest whole memo's 2", got)
	}
	c.failFacts(id, v2)
	if f, _, ok := c.factsOf(id, v2); !ok || f.failed {
		t.Error("a failure replaced facts that stand")
	}
	// they outlive the memo, which the cache drops for newer ones
	for i := range 4 {
		c.store(&digestEntry{id: store.SessionIdent{Key: fmt.Sprint(i)}, ver: v1})
	}
	if _, held := c.peek(id); held || turns() != 2 {
		t.Errorf("memo held %v, %d turns; want the facts alone", held, turns())
	}
	c.purge(1)
	if _, _, ok := c.factsOf(id, pruned); ok {
		t.Error("facts survived a cleanup")
	}
}

// The sessions of a range are read after the list's and before the background pass.
func TestGate_ARangeRanksBetweenListAndBackground(t *testing.T) {
	list, rng, back := gatePrio{class: classList}, gatePrio{class: classRange, tick: 9}, gatePrio{class: classBackground, tick: 99}
	if !list.above(rng) || !rng.above(back) || back.above(list) {
		t.Error("the order is not list, range, background")
	}
	c := newDigestCache(8)
	block := make(chan struct{})
	defer close(block)
	for i := range c.gate.slots + 1 {
		c.queue(store.SessionIdent{Key: fmt.Sprint(i)}, store.Version{}, rng, func(context.Context) (digestMemo, error) { <-block; return digestMemo{}, nil })
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if c.waitListIdle(ctx); ctx.Err() != nil {
		t.Error("the background pass waits for a range as if it were the list")
	}
}
