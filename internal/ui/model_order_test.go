package ui

import (
	"fmt"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
)

// The sessions list names the model the main agent used most, then the others by use; a call
// with no known model says nothing of the model, so it comes last. The command's --json keeps
// the models by name.
func TestAPI_SessionListNamesTheMainAgentsModelFirst(t *testing.T) {
	e := splitEnv(t)
	e.agentCall("m1", "k", "", "big", 1, 5)
	e.agentCall("m2", "k", "", "big", 2, 5)
	e.agentCall("m3", "k", "", "mid", 3, 5)
	for i := range 4 {
		e.agentCall(fmt.Sprintf("s%d", i), "k", "ag1", "a-small", 10+i, 5)
	}
	e.agentCall("t1", "k", "ag2", "a-rare", 20, 5)
	for i := range 3 {
		e.unreached(fmt.Sprintf("u%d", i), "k", "/v1/x", 30+i, core.ParsePartial)
	}

	want := "[big mid a-small a-rare unknown]"
	if got := fmt.Sprint(e.freshPage("/api/sessions").Items[0]["models"]); got != want {
		t.Errorf("list: models %s, want %s", got, want)
	}
	for _, q := range []string{"big", "mid", "a-small", "a-rare"} {
		if got := keys(e.freshPage("/api/sessions?q=" + q)); len(got) != 1 {
			t.Errorf("a search for %s finds %v, want the session", q, got)
		}
	}

	l, err := e.d.Sessions(t.Context(), SessionsQuery{Since: baseTime.Add(-time.Hour), Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprint(l.Items[0].Models); got != "[a-rare a-small big mid unknown]" {
		t.Errorf("--json: models %s, want them by name", got)
	}
}
