package ui

import (
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
)

// unreached stores a call the gateway answered itself because the provider could not be
// reached: a gateway_error, no request body and no event.
func (e *digestEnv) unreached(id, key, path string, at int, parse core.ParseStatus) {
	e.t.Helper()
	ex := &core.Exchange{RequestID: id, PrincipalID: core.PrincipalLocal, Protocol: "test", Client: "cc",
		Auth: core.AuthAPIKey, Method: "POST", Path: path, Status: 502, SessionKey: key, RequestIncomplete: true,
		GatewayError: "upstream_unreachable", Start: baseTime.Add(time.Duration(at) * time.Second)}
	ex.End = ex.Start.Add(time.Millisecond)
	if err := e.s.SaveExchange(e.t.Context(), ex); err != nil {
		e.t.Fatal(err)
	}
	if err := e.s.SaveParse(e.t.Context(), id, core.PrincipalLocal, parse, nil, nil); err != nil {
		e.t.Fatal(err)
	}
}

// A call that never reached the provider is failed in the sessions list, in the list of the
// calls that belong to no session, and in every count.
func TestAPI_CallThatNeverReachedTheProviderFailed(t *testing.T) {
	e := withRules(t)
	e.unreached("a", "k", "/v1/x", 1, core.ParsePartial)
	e.unreached("u1", "", "/v1/x", 2, core.ParsePartial)
	e.unreached("u2", "", "/hello", 3, core.ParseSkipped) // no model call
	e.save("u3", "", "cc", 4)

	row := e.freshPage("/api/sessions").Items[0]
	if row["errors"] != 1.0 || row["main_errors"] != 1.0 || row["model_calls"] != 1.0 {
		t.Errorf("row: errors %v, main errors %v, model calls %v; want 1 of each", row["errors"], row["main_errors"], row["model_calls"])
	}
	list := row["list"].(map[string]any)
	if list["needs_look"] != 1.0 || list["look_kinds"].([]any)[0].(map[string]any)["kind"] != "failed_call" {
		t.Errorf("needs a look: %v %v, want one failed call", list["needs_look"], list["look_kinds"])
	}
	if got := keys(e.freshPage("/api/sessions?kind=look")); len(got) != 1 {
		t.Errorf("the needs-a-look filter shows %v, want the session", got)
	}

	want := map[string]float64{"u1": 1, "u2": 1, "u3": 0}
	for _, it := range e.page("/api/ungrouped").Items {
		if id := it["id"].(string); it["errors"] != want[id] || it["main_errors"] != want[id] {
			t.Errorf("%s: errors %v, main errors %v; want %v", id, it["errors"], it["main_errors"], want[id])
		}
	}

	today := e.today(sinceAt(0))
	if cost := today["cost"].(map[string]any); today["calls"] != 2.0 || cost["errored"] != 2.0 {
		t.Errorf("today: %v calls, %v of them failed; want 2 and 2", today["calls"], cost["errored"])
	}
	sameAsToday(t, e, sinceAt(0))
}
