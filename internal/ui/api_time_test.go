package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// rangeRules read an account's folder and an agent's id, and strip nothing.
type rangeRules struct {
	acctRules
	splitRules
}

func (rangeRules) IsSideCall(t []string) bool                 { return testRules{}.IsSideCall(t) }
func (rangeRules) StripReminders(t string) string             { return testRules{}.StripReminders(t) }
func (rangeRules) SplitReminders(t string) (string, []string) { return testRules{}.SplitReminders(t) }
func (rangeRules) TitleOf(t string) (string, bool)            { return testRules{}.TitleOf(t) }
func (rangeRules) IsAgentTool(n string) bool                  { return splitRules{}.IsAgentTool(n) }

// rangeEnv is a store with sessions of two accounts, sessions with none known, and calls and a
// connection tied to no session. All of it is made up.
func accountRange(t *testing.T) *digestEnv {
	t.Helper()
	t.Setenv("HOME", "/home/u")
	e := newDigestEnv(t, map[string]ClientRules{"cc": rangeRules{}})
	e.d.Accounts = accountNames
	e.h = testHandler(t, e.d)
	for i, s := range []struct{ key, folder string }{
		{"w1", "/home/u/.agent"}, {"w2", "/home/u/.agent"}, {"p1", "/home/u/.agent-personal"}, {"u1", ""}, {"u2", ""},
	} {
		e.turn(s.key, s.folder, 100*(i+1), i+1)
	}
	e.agentCall("loose1", "", "", "m1", 40, 7)
	e.agentCall("loose2", "", "", "m2", 41, 9)
	at := func(s int) time.Time { return baseTime.Add(time.Duration(s) * time.Second) }
	var effs []core.Effect
	for i, key := range []string{"w1", "w2", "p1", "u1"} {
		effs = append(effs, core.Effect{Kind: core.EffectFileChange, At: at(100*(i+1) + 5), Principal: core.PrincipalLocal,
			Client: "cc", SessionKey: key, Root: "/w", Path: "/w/a.go", Change: core.FileModified, Mode: "git"})
	}
	for _, key := range []string{"w1", "p1", ""} {
		effs = append(effs, core.Effect{Kind: core.EffectNetConn, At: at(320), EndedAt: at(321), Principal: core.PrincipalLocal,
			Client: "cc", SessionKey: key, Host: "host-" + key, Port: 443, Via: "connect", Outcome: core.NetOK})
	}
	if err := e.s.SaveEffects(t.Context(), effs, nil); err != nil {
		t.Fatal(err)
	}
	return e
}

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

// 074 item 6: with two accounts, sessions of no known account and calls tied to no session, the
// numbers of the accounts and of what has none add up to those of all accounts.
func TestAccounts_NumbersAddUp(t *testing.T) {
	e := accountRange(t)
	type nums struct {
		calls, input, sessions, changed, costCalls, toolCalls, toolSessions, turns, timed int
		model, tools, waiting                                                             int64
	}
	of := func(account string) (n nums) {
		q := "?since=" + sinceAt(0)
		if account != "" {
			q += "&account=" + account
		}
		var today todayJSON
		var costs CostsPage
		var tools ToolsPage
		var times TimePage
		e.read("/api/today"+q, &today)
		e.read("/api/costs"+q, &costs)
		e.read("/api/tools"+q, &tools)
		e.read("/api/time"+q, &times)
		n = nums{calls: today.Calls, input: int(value(today.Input)), sessions: today.Sessions, changed: today.Changed,
			costCalls: costs.Total.Total.Calls, toolSessions: tools.Sessions, turns: times.Turns, timed: times.Sessions,
			model: times.ModelMS, tools: times.ToolsMS, waiting: times.WaitingMS}
		for _, s := range tools.Items {
			n.toolCalls += s.Calls
		}
		if times.ClockMS != times.ModelMS+times.ToolsMS+times.WaitingMS {
			t.Errorf("account %q: the parts do not add up to the clock: %+v", account, times)
		}
		hours := 0
		for _, c := range today.Hourly.Calls {
			hours += c
		}
		if hours != n.calls {
			t.Errorf("account %q: %d calls by hour, %d in all", account, hours, n.calls)
		}
		var list page
		e.read("/api/sessions?limit=50&account="+account, &list)
		if account != "" && len(list.Items) != n.sessions {
			t.Errorf("account %q: %d sessions in the list, %d in the numbers", account, len(list.Items), n.sessions)
		}
		return n
	}
	all, work, personal, unknown := of(""), of("work"), of("personal"), of("unknown")
	if work.sessions != 2 || personal.sessions != 1 || unknown.sessions != 2 || work.changed != 2 || personal.changed != 1 {
		t.Fatalf("work %+v, personal %+v, unknown %+v", work, personal, unknown)
	}
	sum := nums{calls: 2, input: 16, costCalls: 2} // the calls tied to no session
	for _, n := range []nums{work, personal, unknown} {
		if n.toolCalls == 0 || n.model == 0 || n.tools == 0 || n.waiting == 0 || n.turns == 0 {
			t.Errorf("a part with no number proves nothing: %+v", n)
		}
		sum = nums{sum.calls + n.calls, sum.input + n.input, sum.sessions + n.sessions, sum.changed + n.changed, sum.costCalls + n.costCalls,
			sum.toolCalls + n.toolCalls, sum.toolSessions + n.toolSessions, sum.turns + n.turns, sum.timed + n.timed,
			sum.model + n.model, sum.tools + n.tools, sum.waiting + n.waiting}
	}
	if sum != all {
		t.Errorf("the accounts add up to\n%+v, all accounts are\n%+v", sum, all)
	}
	// the folder and the user's name mean the same, as in the list
	if byFolder := of("/home/u/.agent"); byFolder != work {
		t.Errorf("by folder %+v, by name %+v", byFolder, work)
	}
	if none := of("nobody"); none != (nums{}) {
		t.Errorf("an account nobody has: %+v", none)
	}
	var today todayJSON
	if e.read("/api/today?since="+sinceAt(0)+"&account=work", &today); today.Sites != 1 {
		t.Errorf("work's sites = %d, want its own host only", today.Sites)
	}
	for _, path := range []string{"today", "costs", "tools", "time"} {
		if rec := e.get("/api/" + path + "?since=" + sinceAt(0) + "&account=" + strings.Repeat("x", maxAccountLen+1)); rec.Code != 400 {
			t.Errorf("%s with a long account = %d", path, rec.Code)
		}
		if rec := e.get("/api/" + path + "?since=yesterday"); rec.Code != 400 {
			t.Errorf("%s since yesterday = %d", path, rec.Code)
		}
	}
}

// A range may start between a session's last call and what came after it: tools, a changed file and
// a connection. They count for its account as they count for all.
func TestAccounts_CountWhatCameAfterTheLastCall(t *testing.T) {
	e := accountRange(t)
	since := sinceAt(230) // w2's calls start at 201 and 210
	at := baseTime.Add(240 * time.Second)
	for i, ev := range []core.HarnessEvent{toolEvent(core.PhasePreTool, "late", "sh", ""), toolEvent(core.PhasePostTool, "late", "sh", "")} {
		hookSeq++
		ev.SessionKey = "w2"
		if err := e.s.SaveHook(t.Context(), &store.HookRecord{PrincipalID: core.PrincipalLocal, Client: "cc", Seq: hookSeq,
			ReceivedAt: at.Add(time.Duration(i) * time.Second), Payload: []byte(`{}`), Event: ev}); err != nil {
			t.Fatal(err)
		}
	}
	// w1 has nothing after 230 but a file
	if err := e.s.SaveEffects(t.Context(), []core.Effect{{Kind: core.EffectFileChange, At: at, Principal: core.PrincipalLocal,
		Client: "cc", SessionKey: "w1", Root: "/w", Path: "/w/late.go", Change: core.FileModified, Mode: "git"}}, nil); err != nil {
		t.Fatal(err)
	}
	var tools ToolsPage
	var today, personal todayJSON
	e.read("/api/tools?since="+since+"&account=work", &tools)
	e.read("/api/today?since="+since+"&account=work", &today)
	e.read("/api/today?since="+since+"&account=personal", &personal)
	if len(tools.Items) != 1 || tools.Items[0].Calls != 1 || today.Sessions != 1 || today.Calls != 0 || today.Changed != 1 {
		t.Errorf("work = %+v, %+v", tools, today)
	}
	if personal.Sessions != 1 || personal.Changed != 1 {
		t.Errorf("personal = %+v", personal)
	}
}

// A session has the account its memo says: one that gets another while the page is open moves to
// it whole, and is counted once.
func TestAccounts_ASessionIsCountedOnce(t *testing.T) {
	e := accountRange(t)
	count := func() (out []int) {
		for _, a := range []string{"work", "personal", "unknown"} {
			var today todayJSON
			e.read("/api/today?since="+sinceAt(0)+"&account="+a, &today)
			out = append(out, today.Sessions)
		}
		return out
	}
	if got := count(); !slices.Equal(got, []int{2, 1, 2}) {
		t.Fatalf("sessions = %v", got)
	}
	e.turn("u1", "/home/u/.agent", 900, 1)
	e.settle("u1")
	if got := count(); !slices.Equal(got, []int{3, 1, 1}) {
		t.Errorf("sessions = %v after u1 got an account", got)
	}
}

// settle waits until the facts of session key are at its present version.
func (e *digestEnv) settle(key string) {
	e.t.Helper()
	id := store.SessionIdent{Principal: core.PrincipalLocal, Client: "cc", Key: key}
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		c := e.d.Reader.WithContext(e.t.Context())
		vers, err := c.SessionVersions([]store.SessionIdent{id})
		if err != nil {
			e.t.Fatal(err)
		}
		if _, current, _ := e.d.Digests.factsOf(id, vers[id]); current {
			return
		}
		_, _ = e.d.rangeFacts(e.t.Context(), c, baseTime.UnixNano())
	}
	e.t.Fatalf("the facts of %s do not catch up", key)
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

// 074 item 4: until every session of the range is read the answer is "still reading", for the
// chart and for a picked account, never a part of the sum; and the reading goes on by itself.
func TestTime_StillReadingUntilAllAreRead(t *testing.T) {
	e := accountRange(t)
	release := make(chan struct{})
	was, wait := computeMemoFn, factsWait
	t.Cleanup(func() { computeMemoFn, factsWait = was, wait })
	factsWait = 20 * time.Millisecond
	computeMemoFn = func(base memoSource, vd ViewSettings, row store.SessionRow) (digestMemo, error) {
		if row.SessionKey == "w1" {
			<-release
		}
		return was(base, vd, row)
	}
	for range 3 {
		for _, path := range []string{"time?", "time?account=personal&", "today?account=personal&", "costs?account=personal&", "tools?account=personal&"} {
			rec := e.get("/api/" + path + "since=" + sinceAt(0))
			if rec.Code != http.StatusGatewayTimeout || !strings.Contains(rec.Body.String(), `"still_reading"`) {
				t.Fatalf("%s with a session unread = %d %s", path, rec.Code, rec.Body)
			}
		}
	}
	// a range without that session has its answer, and so has the page without an account
	if rec := e.get("/api/time?since=" + sinceAt(450)); rec.Code != 200 {
		t.Errorf("a range of read sessions = %d %s", rec.Code, rec.Body)
	}
	if rec := e.get("/api/today?since=" + sinceAt(0)); rec.Code != 200 {
		t.Errorf("all accounts = %d %s", rec.Code, rec.Body)
	}
	close(release)
	e.settle("w1")
	var got TimePage
	if e.read("/api/time?since="+sinceAt(0), &got); got.Turns != 5 {
		t.Errorf("turns = %d, want 5", got.Turns)
	}
}

// A session whose memo cannot be read, or not all of it, makes the range unreadable, and says which
// one: a sum without it, or with half of it, would look like the sum.
func TestTime_AnUnreadableSessionIsNoSum(t *testing.T) {
	was := computeMemoFn
	t.Cleanup(func() { computeMemoFn = was })
	for name, broken := range map[string]func(digestMemo) (digestMemo, error){
		"not read": func(digestMemo) (digestMemo, error) { return digestMemo{}, errors.New("made-up failure") },
		"with a hole": func(m digestMemo) (digestMemo, error) {
			m.degraded, m.row.account, m.row.turns = true, timeline.Account{}, nil
			return m, nil
		},
	} {
		e := accountRange(t)
		computeMemoFn = func(base memoSource, vd ViewSettings, row store.SessionRow) (digestMemo, error) {
			m, err := was(base, vd, row)
			if row.SessionKey == "p1" && err == nil {
				return broken(m)
			}
			return m, err
		}
		for _, path := range []string{"time?", "time?", "today?account=personal&", "tools?account=work&"} {
			rec := e.get("/api/" + path + "since=" + sinceAt(0))
			if body := rec.Body.String(); rec.Code != 500 || !strings.Contains(body, `"session_unreadable"`) || !strings.Contains(body, "session p1 ") || strings.Contains(body, "made-up") {
				t.Fatalf("%s: %s = %d %s", name, path, rec.Code, body)
			}
		}
	}
}

// A read that runs out of time while sessions are being read is not a failure: the page asks again.
func TestTime_OutOfTimeWhileSessionsAreReadIsStillReading(t *testing.T) {
	c := newDigestCache(2)
	d := Deps{Calls: NewCallMemo(), Digests: c}
	late := fmt.Errorf("store: %w", context.DeadlineExceeded)
	if got := d.whileReading(late); !errors.Is(got, context.DeadlineExceeded) {
		t.Errorf("with nothing being read: %v", got)
	}
	block := make(chan struct{})
	r := c.queue(store.SessionIdent{Key: "k"}, store.Version{}, gatePrio{class: classRange}, func(context.Context) (digestMemo, error) { <-block; return digestMemo{}, nil })
	if got := d.whileReading(late); !errors.Is(got, errReading) {
		t.Errorf("while a session is read: %v", got)
	}
	if other := errors.New("other"); !errors.Is(d.whileReading(other), other) {
		t.Error("another error was changed")
	}
	close(block)
	<-r.done
}

// The log names a session that could not be read: the numbers of its range fail until it can be.
func TestFacts_TheLogNamesTheSession(t *testing.T) {
	seen, logs := observer.New(zap.WarnLevel)
	c := newDigestCacheCtx(t.Context(), zap.New(seen), 2)
	r := c.queue(store.SessionIdent{Key: "broken"}, store.Version{}, gatePrio{}, func(context.Context) (digestMemo, error) {
		return digestMemo{}, errors.New("made-up failure")
	})
	<-r.done
	if all := logs.All(); len(all) != 1 || all[0].ContextMap()["session"] != "broken" {
		t.Errorf("log = %+v", all)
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
		{"at the version, read long ago", sessionFacts{ver: v1, read: old}, v1, true},
		{"the session went on, read just now", sessionFacts{ver: v1, read: fresh}, v2, true},
		{"the session went on, read long ago", sessionFacts{ver: v1, read: old}, v2, false},
		{"a memo with a hole, read long ago", sessionFacts{ver: v1, read: old, failed: true}, v1, false},
		{"from before a cleanup", sessionFacts{ver: v1, read: now}, pruned, false},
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
