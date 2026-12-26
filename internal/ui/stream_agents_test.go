package ui

import (
	"fmt"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// 070 AC15: a live event names every sub-agent the view has, in order, and carries only
// those that changed since this stream last sent them; one that is gone and comes back is
// sent again.
func TestViewEvent_SendsOnlyChangedAgents(t *testing.T) {
	agent := func(id, hash string) timeline.Agent { return timeline.Agent{ID: id, Hash: hash} }
	sent := newSentParts()
	send := func(full bool, agents ...timeline.Agent) string {
		ev := viewEvent(timeline.View{Agents: agents}, sent, full)
		var ids []string
		for _, a := range ev.Agents {
			ids = append(ids, a.ID)
		}
		return fmt.Sprint(ev.AgentsOrder, ids)
	}
	for i, tc := range []struct{ got, want string }{
		{send(true, agent("a", "1"), agent("b", "1")), "[a b] [a b]"},
		{send(false, agent("a", "1"), agent("b", "2")), "[a b] [b]"},
		{send(false, agent("c", "1"), agent("a", "1"), agent("b", "2")), "[c a b] [c]"},
		{send(false, agent("b", "2")), "[b] []"},
		{send(false, agent("a", "1"), agent("b", "2")), "[a b] [a]"},
		{send(true, agent("a", "1"), agent("b", "2")), "[a b] [a b]"},
	} {
		if tc.got != tc.want {
			t.Errorf("event %d = %s, want %s", i+1, tc.got, tc.want)
		}
	}
}
