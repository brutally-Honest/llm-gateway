package ui

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
)

func (e *digestEnv) costs(since string) CostsPage {
	e.t.Helper()
	var p CostsPage
	e.toolsAt("/api/costs?since="+since, &p)
	return p
}

// sameAsToday checks that the total of the cost by model says what GET /api/today says.
func sameAsToday(t *testing.T, e *digestEnv, since string) {
	t.Helper()
	var costs struct {
		Total struct {
			Total map[string]any `json:"total"`
		} `json:"total"`
	}
	e.toolsAt("/api/costs?since="+since, &costs)
	today := e.today(since)
	for _, k := range []string{"calls", "input", "output", "cache_write", "cache_read", "cost"} {
		if !reflect.DeepEqual(costs.Total.Total[k], today[k]) {
			t.Errorf("%s: costs %v, today %v", k, costs.Total.Total[k], today[k])
		}
	}
}

// 070 AC14, E10: cost by model, main against subagents, adds up to today's total; a model
// with no price is counted with its cost unknown, as is a call with no usage.
func TestCosts_SplitByModelEqualsToday(t *testing.T) {
	e := splitEnv(t)
	e.agentCall("old", "k", "", "m1", 1, 500)
	e.agentCall("a", "k", "", "m1", 10, 3)
	e.agentCall("b", "k", "ag1", "m1", 11, 4)
	e.agentCall("c", "k", "ag1", "mystery", 12, 6)
	e.agentCall("d", "k", "", "m1", 13, 0) // no usage reported
	e.save("hello", "k", "cc", 14)         // not a model call
	p := e.costs(sinceAt(5))
	if len(p.Items) != 2 || p.Items[0].Model != "m1" || p.Items[1].Model != "mystery" {
		t.Fatalf("items = %+v", p.Items)
	}
	m1, unknown := p.Items[0], p.Items[1]
	// m1 is $4 input and $20 output per million: 3 in + 1 out is 32 µ$, 4 + 1 is 36 µ$
	if m1.Main.Calls != 2 || m1.Main.Cost.USD != "0.000032" || m1.Main.Cost.NoUsage != 1 ||
		m1.Subagents.Calls != 1 || m1.Subagents.Cost.USD != "0.000036" || m1.Total.Cost.USD != "0.000068" || m1.Total.Calls != 3 {
		t.Errorf("m1 = %+v", m1)
	}
	if unknown.Total.Cost.NoPrice != 1 || unknown.Total.Cost.Priced != 0 || *unknown.Total.Input.Value != 6 {
		t.Errorf("no price = %+v", unknown.Total)
	}
	if unknown.Main.Calls != 0 || unknown.Main.Input.Value == nil || *unknown.Main.Input.Value != 0 {
		t.Errorf("an empty side = %+v", unknown.Main)
	}
	for _, s := range append([]CostSplit{p.Total, m1.CostSplit}, unknown.CostSplit) {
		if s.Main.Calls+s.Subagents.Calls != s.Total.Calls {
			t.Errorf("calls do not add up: %+v", s)
		}
		for _, n := range [][3]counterJSON{
			{s.Main.Input, s.Subagents.Input, s.Total.Input},
			{s.Main.Output, s.Subagents.Output, s.Total.Output},
		} {
			if value(n[0])+value(n[1]) != value(n[2]) {
				t.Errorf("tokens do not add up: %+v", s)
			}
		}
	}
	sameAsToday(t, e, sinceAt(5))
	sameAsToday(t, e, sinceAt(1000)) // nothing in the range
	if rec := e.get("/api/costs"); rec.Code != 400 {
		t.Errorf("no since = %d", rec.Code)
	}
}

func value(c counterJSON) int64 {
	if c.Value == nil {
		return 0
	}
	return *c.Value
}

// 070 AC20: a request that needs calls another one is reading waits for it, and gives up
// when it is cancelled; calls the memo already knows need no wait.
func TestCosts_WaitsForTheFillUnlessCancelled(t *testing.T) {
	e := splitEnv(t)
	e.agentCall("a", "k", "", "m1", 10, 3)
	e.d.Calls = NewCallMemo()
	exs, err := e.d.Reader.WithContext(t.Context()).ExchangeStubsSince(baseTime.UnixNano())
	if err != nil {
		t.Fatal(err)
	}
	s := holdReads(t)
	first := e.d.askCalls(exs) // another request is having them read
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := e.d.callUsages(ctx, exs); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled wait = %v", err)
	}
	done := make(chan CostsPage, 1)
	go func() {
		p, err := e.d.Costs(t.Context(), CostsQuery{Since: baseTime})
		if err != nil {
			t.Error(err)
		}
		done <- p
	}()
	s.let(1) // the read lands
	if p := <-done; p.Total.Total.Calls != 1 {
		t.Fatalf("after the wait = %+v", p.Total)
	}
	if u, err := e.d.Calls.wait(t.Context(), first); err != nil || u[0] == nil {
		t.Fatalf("the first request got %v, %v", u, err)
	}
	if usages, err := e.d.callUsages(ctx, exs); err != nil || usages[0] == nil {
		t.Fatalf("a known call waited or was lost: %v", err)
	}
	if s.spans != 1 {
		t.Errorf("%d reads, want 1", s.spans)
	}
}

// 070: headers are read once per call, and never for GET /api/today.
func TestCosts_HeadersReadOncePerCall(t *testing.T) {
	read := 0
	d := newDigestEnv(t, map[string]ClientRules{"cc": countingRules{n: &read}})
	d.agentCall("a", "k", "ag1", "m1", 10, 3)
	d.agentCall("b", "k", "", "m1", 11, 3)
	d.today(sinceAt(5))
	if read != 0 {
		t.Fatalf("today read %d headers", read)
	}
	d.costs(sinceAt(5))
	p := d.costs(sinceAt(5))
	if read != 2 || p.Total.Subagents.Calls != 1 || p.Total.Main.Calls != 1 {
		t.Fatalf("read %d headers, total %+v", read, p.Total)
	}
}

// 070 AC20: WarmCalls reads the last month's calls, so the first request after it reads none
// of them, and says what it would say without it. It ends with its context.
func TestWarmCalls_ReadsTheCallsForTheCards(t *testing.T) {
	read := 0
	d := newDigestEnv(t, map[string]ClientRules{"cc": countingRules{n: &read}})
	d.agentCall("a", "k", "ag1", "m1", 10, 3)
	d.agentCall("b", "k", "", "m1", 11, 3)
	want := d.costs(sinceAt(5)) // through a handler with a memo of its own
	d.d.Calls, d.d.Digests = NewCallMemo(), NewDigestCache(t.Context(), nil)
	d.h = Handler(d.d)
	read = 0
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	if WarmCalls(ended, d.d, time.Hour); read != 0 {
		t.Fatal("it read calls although its context had ended")
	}
	WarmCalls(t.Context(), d.d, 0)
	if read == 0 {
		t.Fatal("it read no call")
	}
	read = 0
	if got := d.costs(sinceAt(5)); !reflect.DeepEqual(got, want) {
		t.Errorf("after it = %+v, want %+v", got, want)
	}
	if read != 0 {
		t.Errorf("the first request read %d headers again", read)
	}
}

// The read-ahead waits while a session is being opened, so that it slows none.
func TestWarmCalls_WaitsForASessionBeingOpened(t *testing.T) {
	read := 0
	d := newDigestEnv(t, map[string]ClientRules{"cc": countingRules{n: &read}})
	d.agentCall("a", "k", "ag1", "m1", 10, 3)
	d.d.Calls, d.d.Digests, d.d.Views = NewCallMemo(), NewDigestCache(t.Context(), nil), NewViewCache()
	first, second := d.d.Views.build(), d.d.Views.build()
	first()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	if WarmCalls(ctx, d.d, 0); read != 0 {
		t.Fatalf("it read %d calls while a session was being opened", read)
	}
	second()
	if WarmCalls(t.Context(), d.d, 0); read == 0 {
		t.Fatal("it read no call after the session was open")
	}
}

type countingRules struct {
	splitRules
	n *int
}

func (r countingRules) CallAgent(h http.Header) core.CallAgent {
	*r.n++
	return r.splitRules.CallAgent(h)
}
