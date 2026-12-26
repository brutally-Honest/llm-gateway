package timeline_test

import (
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// A call the gateway answered with its own error failed, whatever is stored of it. When the
// provider cannot be reached the request body is never read, so nothing of it is parsed: the
// exchange has a gateway_error, no event, and the parse status "partial".

// unreached adds such a call.
func (f *fake) unreached(id string, from float64) *store.ExchangeRow {
	x := f.exchange(id, vat(from), "partial")
	x.EndedAt, x.Status, x.GatewayError, x.RequestIncomplete = vat(from+0.1), 502, "upstream_unreachable", true
	return x
}

func TestCallUsage_GatewayErrorIsAFailedCall(t *testing.T) {
	for _, tc := range []struct {
		name, reason, parse string
		status              int
		request, isCall     bool
		noUsage             string
	}{
		{"unreachable, no body stored", "upstream_unreachable", "partial", 502, false, true, timeline.NoUsageErrored},
		{"unreachable, body stored", "upstream_unreachable", "ok", 502, true, true, timeline.NoUsageErrored},
		{"an empty body", "client_body", "failed", 400, false, true, timeline.NoUsageErrored},
		// the provider may have worked on these, so what they cost is not known
		{"timeout", "upstream_timeout", "ok", 504, true, true, timeline.NoUsageMissing},
		{"timeout while connecting", "upstream_timeout", "partial", 504, false, true, timeline.NoUsageMissing},
		{"cut at shutdown", "gateway_shutdown", "partial", 503, false, true, timeline.NoUsageMissing},
		{"no model call", "upstream_unreachable", "skipped", 502, false, false, ""},
		{"not parsed yet", "upstream_unreachable", "", 502, false, false, ""},
		{"no gateway error", "", "partial", 200, false, false, ""},
	} {
		f := newFake()
		x := f.exchange("A", 1, tc.parse)
		x.Status, x.GatewayError = tc.status, tc.reason
		if tc.request {
			f.request("A", "m1")
		}
		c, ok := timeline.CallUsageOf(*x, f.events["A"])
		if ok != tc.isCall || c.NoUsage != tc.noUsage {
			t.Errorf("%s: a call %v with no usage %q, want %v and %q", tc.name, ok, c.NoUsage, tc.isCall, tc.noUsage)
		}
		want := ""
		if tc.isCall {
			want = timeline.UnknownModel
		}
		if tc.request {
			want = "m1"
		}
		if c.Model != want {
			t.Errorf("%s: model %q, want %q", tc.name, c.Model, want)
		}
	}
}

func TestGatewayError_CountsAsError(t *testing.T) {
	f := newFake()
	f.unreached("a", 1)
	f.call(vcallSpec{id: "b", from: 2, to: 3, msgs: []string{"u:hi", "a:hello"}, in: 10})
	timeout := f.exchange("c", vat(4), "ok")
	timeout.EndedAt, timeout.Status, timeout.GatewayError = vat(5), 504, "upstream_timeout"
	f.request("c", "m1")
	f.msg("c", "user", "again")
	side := f.exchange("d", vat(6), "ok")
	side.EndedAt, side.Status, side.GatewayError = vat(7), 502, "upstream_unreachable"
	f.request("d", "m1")
	f.msg("d", "user", "quota")

	sess := store.SessionRow{PrincipalID: "p", Client: "c", SessionKey: "k"}
	st, err := timeline.SessionStats(f, sess)
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "errors", st.Errors, 3)
	eq(t, "model calls", st.ModelCalls, 4)
	eq(t, "calls that cost nothing", st.Usage.Total.Errored, 2)
	dg, err := timeline.SessionDigest(f, sess, viewRules{})
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "main errors", dg.MainErrors, 2)
	eq(t, "side errors", dg.SideErrors, 1)
}

func lookOf(v timeline.View, kind string) (n int, titles []string) {
	for _, it := range v.Overview.NeedsLook {
		if it.Kind == kind {
			n++
			titles = append(titles, it.Title)
		}
	}
	return n, titles
}

func TestView_CallThatNeverReachedTheProviderFailed(t *testing.T) {
	for _, old := range []bool{false, true} {
		x := &fixture{f: newFake(), old: old}
		x.f.unreached("a", 1)
		v := x.view(t, true)
		if len(v.Turns) != 1 || len(v.Turns[0].Steps) != 1 {
			t.Fatalf("old grouping %v: %d turns, want one with the failed call", old, len(v.Turns))
		}
		s := v.Turns[0].Steps[0]
		eq(t, "step failed", s.Errored, true)
		eq(t, "step status", s.Status, "502 Bad Gateway")
		if n, titles := lookOf(v, timeline.LookFailedCall); n != 1 {
			t.Errorf("old grouping %v: failed calls to look at = %v, want one", old, titles)
		}
		eq(t, "calls", v.Overview.Calls, 1)
		eq(t, "failed in the turn", v.Turns[0].Counts.Failed, 1)
		if !old { // version 1 of the JSON export says so of every session with no prompt
			eq(t, "empty line", v.Overview.Empty, "")
		}
		// the call's own page does not say the provider answered
		eq(t, "health", x.details(t, v, "a").Health.Items[0].Text, "The gateway itself answered 502 Bad Gateway.")
	}
}

func TestView_FailedCallStandsUnderThePromptItWasFor(t *testing.T) {
	x := &fixture{f: newFake(), prompts: hookPrompts{}}
	f := x.f
	promptHook(f, 1, "Fix the retry")
	f.unreached("a", 1.5)
	f.unreached("b", 2.5) // the client tried again
	promptHook(f, 10, "Try once more")
	f.unreached("c", 10.5)
	promptHook(f, 20, "Nothing was sent for this one")
	v := x.view(t, true)

	if len(v.Turns) != 3 {
		t.Fatalf("%d turns, want 3", len(v.Turns))
	}
	for i, want := range []struct {
		prompt string
		calls  int
	}{{"Fix the retry", 2}, {"Try once more", 1}, {"Nothing was sent for this one", 0}} {
		tn := v.Turns[i]
		eq(t, "number", tn.N, i+1)
		eq(t, "prompt", tn.Prompt, want.prompt)
		eq(t, "title", tn.Title, want.prompt)
		eq(t, "calls", len(tn.Steps), want.calls)
		eq(t, "hooks only", tn.HooksOnly, want.calls == 0)
		if want.calls > 0 && (tn.End == nil || tn.End.Word != "ended by error") {
			t.Errorf("turn %d ended %v, want by error", tn.N, tn.End)
		}
	}
	if n, titles := lookOf(v, timeline.LookFailedCall); n != 3 {
		t.Errorf("failed calls to look at = %v, want 3", titles)
	}
	eq(t, "session title", v.Overview.Title, "Fix the retry")
}

// A reply the gateway cut at its shutdown has the provider's 200, and failed all the same.
func TestView_CallCutAtShutdownFailed(t *testing.T) {
	x := &fixture{f: newFake()}
	x.f.call(vcallSpec{id: "a", from: 1, to: 2, msgs: []string{"u:hi", "a:hel"}, in: 10})
	x.f.exchanges[0].GatewayError = "gateway_shutdown"
	v := x.view(t, true)
	s := v.Turns[0].Steps[0]
	eq(t, "step failed", s.Errored, true)
	eq(t, "step status", s.Status, "gateway shutdown")
	if n, _ := lookOf(v, timeline.LookFailedCall); n != 1 {
		t.Errorf("%d failed calls to look at, want 1", n)
	}
}
