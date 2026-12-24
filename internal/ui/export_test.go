package ui

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

// The export is "the same as the page": the view SessionView builds equals, field for
// field, the JSON the real handler serves at /api/sessions/{id}/view (spec 051 #26).
func TestSessionView_EqualsTheServedView(t *testing.T) {
	e, d := viewEnv(t)
	d.callWith("a", 1, false, []toolSpec{{"Bash", `{"command":"npm test"}`}}, "user:fix the retry")
	d.callWith("q", 2, false, nil, "user:quota")
	d.callWith("b", 3, false, nil, "user:fix the retry", "assistant:Fixed.")
	served := getView(t, e)

	v, incomplete, err := sessionViewAt(t.Context(), e.d.Reader, e.d.viewSettings(), sid(), e.d.Now())
	if err != nil {
		t.Fatal(err)
	}
	if incomplete {
		t.Error("a whole store reported incomplete")
	}
	v.Version = ""
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var built map[string]any
	if err := json.Unmarshal(raw, &built); err != nil {
		t.Fatal(err)
	}
	delete(served, "version")
	delete(built, "version")
	if !reflect.DeepEqual(built, served) {
		t.Errorf("SessionView differs from the served view:\nbuilt  %v\nserved %v", built, served)
	}
	if len(turnsOf(served)) == 0 {
		t.Error("the compared view has no turns")
	}
	if _, _, err := SessionView(t.Context(), e.d.Reader, ViewSettings{Rules: e.d.Rules}, sid()); err != nil {
		t.Errorf("SessionView: %v", err)
	}
	if _, _, err := SessionView(t.Context(), e.d.Reader, ViewSettings{Rules: e.d.Rules}, "bad"); !errors.Is(err, ErrNoSession) {
		t.Errorf("unknown id: %v, want ErrNoSession", err)
	}
}
