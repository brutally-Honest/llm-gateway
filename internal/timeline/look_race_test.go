package timeline_test

import (
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// lookKindsOf is the view's "Needs a look" item kinds, in order.
func lookKindsOf(v timeline.View) string {
	var ks []string
	for _, l := range v.Overview.NeedsLook {
		ks = append(ks, l.Kind)
	}
	return strings.Join(ks, ",")
}

// raceMidTurn is a session whose second turn is running: its first call asked for t1 and
// is stored, and the hook for t2 has arrived before the call that asked for t2 is stored.
func raceMidTurn(active bool) *fixture {
	f := newFake()
	x := &fixture{f: f, active: active}
	f.vhook(core.PhasePrompt, "", "", 0.9)
	f.call(vcallSpec{id: "a1", from: 1, to: 2, msgs: []string{"u:Fix it", "a:Fixed."}})
	f.vhook(core.PhasePrompt, "", "", 4.9)
	f.call(vcallSpec{id: "b1", from: 5, to: 6, msgs: []string{"u:Fix it", "a:Fixed.", "u:Look", "a:Running"},
		tools: [][3]string{{"t1", "Bash", `{"command":"ls"}`}}})
	f.vhook(core.PhasePreTool, "t1", "Bash", 6.1)
	f.vhook(core.PhasePostTool, "t1", "Bash", 6.3)
	// b2 asked for t2, but the capture worker has not stored b2 yet
	f.vhook(core.PhasePreTool, "t2", "Read", 7.1)
	f.vhook(core.PhasePostTool, "t2", "Read", 7.2)
	return x
}

// 051 #31: a hook event that arrives before the exchange asking for it is stored must not
// raise a "Needs a look" item while its turn runs; the tool shows as pending.
func TestView_HookBeforeItsCallIsNotUnmatchedWhileTurnRuns(t *testing.T) {
	v := raceMidTurn(true).view(t, true)
	eq(t, "look while the turn runs", lookKindsOf(v), "")
	l := mustTool(t, v, "t2")
	eq(t, "t2 chip while the turn runs", l.Chip, timeline.ChipPending)
	eq(t, "t2 state while the turn runs", l.State.Glyph+" "+l.State.Word, "… pending")
	eq(t, "turn 2 running", v.Turns[1].Running, true)
	eq(t, "turn 1 running", v.Turns[0].Running, false)
}

// 051 #31: once the session is no longer active, a hook tool still matching no call is
// unmatched and listed.
func TestView_HookWithNoCallIsUnmatchedOnceTurnEnds(t *testing.T) {
	v := raceMidTurn(false).view(t, true)
	eq(t, "look after the session ends", lookKindsOf(v), timeline.LookUnmatched)
	eq(t, "t2 chip after the session ends", mustTool(t, v, "t2").Chip, timeline.ChipUnmatched)
	eq(t, "turn 2 running after the session ends", v.Turns[1].Running, false)
}

// 051 #31: the turn's first call still being stored makes it look hooks only for a moment;
// while it runs it is no "hooks-only turn" item and its tool no unmatched one.
func TestView_RunningTurnWithNoCallYetIsNotHooksOnlyItem(t *testing.T) {
	f := newFake()
	x := &fixture{f: f, active: true}
	f.vhook(core.PhasePrompt, "", "", 0.9)
	f.call(vcallSpec{id: "a1", from: 1, to: 2, msgs: []string{"u:Fix it", "a:Fixed."}})
	f.vhook(core.PhasePrompt, "", "", 4.9)
	f.vhook(core.PhasePreTool, "t1", "Bash", 6.1)
	eq(t, "look while the first call is being stored", lookKindsOf(x.view(t, true)), "")
	x.active = false
	eq(t, "look after the session ends", lookKindsOf(x.view(t, true)), timeline.LookHooksOnly)
}

// 051 #31: a finished turn is not running, so its unmatched tool is listed even while the
// session is still active.
func TestView_FinishedTurnUnmatchedListedWhileActive(t *testing.T) {
	f := newFake()
	x := &fixture{f: f, active: true}
	f.vhook(core.PhasePrompt, "", "", 0.9)
	f.call(vcallSpec{id: "a1", from: 1, to: 2, msgs: []string{"u:Fix it", "a:Fixed."}})
	f.vhook(core.PhasePreTool, "t9", "Bash", 1.5)
	f.vhook(core.PhasePostTool, "t9", "Bash", 1.6)
	f.vhook(core.PhasePrompt, "", "", 4.9)
	f.call(vcallSpec{id: "b1", from: 5, to: 6, msgs: []string{"u:Fix it", "a:Fixed.", "u:Look", "a:Seen."}})
	eq(t, "look", lookKindsOf(x.view(t, true)), timeline.LookUnmatched)
}

// 051 (D39): the settled view (session not active) names the items that would be held back
// if its last turn were still running, so the sessions list, whose memo cannot follow the
// clock, can count what the live page shows.
func TestView_SettledViewNamesItemsARunningTurnHolds(t *testing.T) {
	kinds := func(ks []timeline.LookKind) string {
		var out []string
		for _, k := range ks {
			out = append(out, k.Kind+"="+strings.Repeat("|", k.Count))
		}
		return strings.Join(out, ",")
	}
	eq(t, "held, last turn open", kinds(raceMidTurn(false).view(t, true).Overview.HeldLook), "unmatched=|")

	f := newFake()
	x := &fixture{f: f}
	f.vhook(core.PhasePrompt, "", "", 0.9)
	f.call(vcallSpec{id: "a1", from: 1, to: 2, msgs: []string{"u:Fix it", "a:Fixed."}})
	f.vhook(core.PhasePrompt, "", "", 4.9)
	f.vhook(core.PhasePreTool, "t1", "Bash", 6.1)
	eq(t, "held, last turn hooks only", kinds(x.view(t, true).Overview.HeldLook), "hooks_only_turn=|")

	done := raceMidTurn(false)
	done.f.call(vcallSpec{id: "b3", from: 8, to: 9, msgs: []string{"u:Fix it", "a:Fixed.", "u:Look", "a:Running", "a:Done."}})
	eq(t, "held, last turn answered", kinds(done.view(t, true).Overview.HeldLook), "")

	// a live view holds them already, so it names none
	eq(t, "held, live view", kinds(raceMidTurn(true).view(t, true).Overview.HeldLook), "")
}

// 051 (D39): taking the held items off a count by kind keeps the other kinds and their words.
func TestWithoutHeld(t *testing.T) {
	all := []timeline.LookKind{{Kind: timeline.LookFailedCall, Count: 2, Words: "2 failed model calls"}, {Kind: timeline.LookUnmatched, Count: 2, Words: "2 unmatched tool calls"}}
	got := timeline.WithoutHeld(all, []timeline.LookKind{{Kind: timeline.LookUnmatched, Count: 1}})
	eq(t, "kinds", len(got), 2)
	eq(t, "unmatched words", got[1].Words, "1 unmatched tool call")
	got = timeline.WithoutHeld(all, []timeline.LookKind{{Kind: timeline.LookUnmatched, Count: 2}})
	eq(t, "kinds once all are held", len(got), 1)
	eq(t, "kept", got[0].Words, "2 failed model calls")
	eq(t, "count", timeline.LookCount(got), 2)
}
