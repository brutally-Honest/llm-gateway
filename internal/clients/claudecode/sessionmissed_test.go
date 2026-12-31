package claudecode_test

import (
	"bytes"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode/appsession"
	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/sessionfile"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// Calls whose own event is missing, late, or says something else (spec 076 AC9, AC13, D32).

// withAgent writes a session of one turn whose subagent a1 made one call.
func withAgent(g *rig, session string) {
	f := g.file(session)
	say(f, "m1", "Go", "Done.")
	g.write(g.path(session), f.Bytes())
	s := appsession.New(session, "a1", g.start)
	say(s, "x1", "Look around", "Found it.")
	g.write(g.sub(session, "a1"), s.Bytes())
}

// No event says that the subagent ended: the turn's end finds its call.
func TestReader_NoSubagentEnd(t *testing.T) {
	g := newRig(t)
	withAgent(g, "s1")
	g.stop("s1", "Done.")
	if by := g.byAgent("s1"); by[""] != 1 || by["a1"] != 1 {
		t.Errorf("calls by agent = %v", by)
	}
}

// The event names a file in another project's folder than the real one, for the subagent and for
// the session: both are found by their ids.
func TestReader_WrongFolder(t *testing.T) {
	g := newRig(t)
	withAgent(g, "s1")
	wrong := filepath.Join(g.root, "elsewhere", "s1.jsonl")
	g.hook("s1", core.PhaseAgentEnd, g.start, core.HarnessFiles{Session: wrong, AgentID: "a1", Reply: "Found it.",
		Agent: filepath.Join(g.root, "elsewhere", "s1", "subagents", "agent-a1.jsonl")})
	g.settle()
	if n := g.byAgent("s1")["a1"]; n != 1 {
		t.Errorf("%d calls of the subagent", n)
	}
	g.hook("s1", core.PhaseTurnEnd, g.start, core.HarnessFiles{Session: wrong, Reply: "Done."})
	g.settle()
	g.want("s1", 2)
}

// The event's text is not the file's: the call is taken once the file rests, not after the whole
// wait for the text.
func TestReader_OtherText(t *testing.T) {
	g := newRig(t)
	g.wait = 30 * time.Second
	g.restart()
	withAgent(g, "s1")
	g.hook("s1", core.PhaseAgentEnd, g.start, core.HarnessFiles{Session: g.path("s1"), AgentID: "a1", Reply: "Something else.", Agent: g.sub("s1", "a1")})
	g.until("s1", 2)
}

// handBack writes the file of a background subagent as Claude Code 2.1.358 does: its last reply
// has no text, only the tool call that hands the report back, whose result ends the turn.
func handBack(g *rig, session string) {
	s := appsession.New(session, "a1", g.start)
	s.Prompt("Look around")
	s.Call(appsession.Call{ID: "x-" + session, Tools: []appsession.Tool{{ID: "h1", Name: "SubagentHandback", Input: map[string]any{"message": "three"}, Result: "ok", EndsTurn: true}},
		Usage: appsession.Usage{Input: 2, Output: 51, CacheWrite: 31604}})
	g.write(g.sub(session, "a1"), s.Bytes())
}

// What the real session had: a last reply that is a tool call. It is taken with the subagent's
// event, whose text it can never have, and without it.
func TestReader_HandBack(t *testing.T) {
	g := newRig(t)
	g.wait = 30 * time.Second
	g.restart()
	handBack(g, "s1")
	g.hook("s1", core.PhaseAgentEnd, g.start, core.HarnessFiles{Session: g.path("s1"), AgentID: "a1", Reply: "three", Agent: g.sub("s1", "a1")})
	g.until("s1", 1)

	g.wait = 0
	g.restart()
	f := g.file("s2")
	say(f, "m2", "Go", "Done.")
	g.write(g.path("s2"), f.Bytes())
	handBack(g, "s2")
	g.stop("s2", "Done.")
	if by := g.byAgent("s2"); by[""] != 1 || by["a1"] != 1 {
		t.Errorf("calls by agent = %v", by)
	}
}

// A background subagent ends after the turn's Stop, and its notification starts another turn:
// neither has an event of its own.
func TestReader_BackgroundAfterStop(t *testing.T) {
	g := newRig(t)
	f := g.file("s1")
	say(f, "m1", "Go", "Started it.")
	g.write(g.path("s1"), f.Bytes())
	s := appsession.New("s1", "a1", g.start)
	s.Prompt("Look around")
	s.Call(appsession.Call{ID: "x1", Tools: []appsession.Tool{{ID: "t1", Name: "Bash", Input: map[string]any{"command": "true"}, Result: "ok"}}})
	g.write(g.sub("s1", "a1"), s.Bytes())
	g.hook("s1", core.PhaseTurnEnd, g.start, core.HarnessFiles{Session: g.path("s1"), Reply: "Started it."})
	g.until("s1", 1)
	time.Sleep(120 * time.Millisecond) // longer than a file must rest
	s.Call(appsession.Call{ID: "x2", Tools: []appsession.Tool{{ID: "h1", Name: "SubagentHandback", Input: map[string]any{"message": "three"}, Result: "ok", EndsTurn: true}}})
	g.write(g.sub("s1", "a1"), s.Bytes())
	f.Prompt("A task ended")
	f.Call(appsession.Call{ID: "m2", Tools: []appsession.Tool{{ID: "t2", Name: "Bash", Input: map[string]any{"command": "true"}, Result: "ok"}}})
	f.Call(appsession.Call{ID: "m3", Text: "It found three."})
	g.write(g.path("s1"), f.Bytes())
	g.until("s1", 5)
	g.settle()
	g.want("s1", 5)
	if by := g.byAgent("s1"); by[""] != 3 || by["a1"] != 2 {
		t.Errorf("calls by agent = %v", by)
	}
}

// A reply that is still being written is not cut, however long its next block takes: not one that
// has only thought yet, and not a tool call of the turn that began after the last Stop.
func TestReader_StillBeingWritten(t *testing.T) {
	g := newRig(t)
	for session, c := range map[string]appsession.Call{
		"thinks": {ID: "k2", Thinking: "Hm.", Text: "Second."},
		"tools": {ID: "t2", Tools: []appsession.Tool{
			{ID: "u1", Name: "Bash", Input: map[string]any{"command": "one"}, Result: "ok"},
			{ID: "u2", Name: "Write", Input: map[string]any{"content": "Second."}, Result: "ok"}}},
	} {
		f := g.file(session)
		say(f, session, "One", "First.")
		g.write(g.path(session), f.Bytes())
		g.hook(session, core.PhaseTurnEnd, g.start, core.HarnessFiles{Session: g.path(session), Reply: "First."})
		g.until(session, 1)
		f.At = time.Now().Add(time.Millisecond)
		f.Prompt("Two")
		before := len(f.Bytes())
		f.Call(c)
		all := f.Bytes()
		cut := before + bytes.LastIndex(all[before:], []byte(`"type":"assistant"`))
		cut = bytes.LastIndexByte(all[:cut], '\n') + 1 // the second block is not there yet
		g.write(g.path(session), all[:cut])
		g.hook(session, core.PhasePrompt, g.start, core.HarnessFiles{Session: g.path(session)})
		time.Sleep(200 * time.Millisecond)
		g.want(session, 1)
		g.write(g.path(session), all)
		f.Call(appsession.Call{ID: session + "-end", Text: "Bye."})
		g.write(g.path(session), f.Bytes())
		g.stop(session, "Bye.")
		exs := g.want(session, 3)
		if body, err := g.r.Content(exs[1].ResponseBody); err != nil || !bytes.Contains(body, []byte("Second.")) {
			t.Errorf("%s: reply = %s, %v", session, body, err)
		}
	}
}

// What is open in the end is taken at the next event, at the session's end, or at the next start.
func TestReader_LeftOpen(t *testing.T) {
	for name, then := range map[string]func(g *rig){
		"next event": func(g *rig) {
			g.hook("s1", core.PhaseTurnEnd, g.start, core.HarnessFiles{Session: g.path("s1")})
		},
		"session end": func(g *rig) {
			g.hook("s1", core.PhaseSessionEnd, g.start, core.HarnessFiles{Session: g.path("s1")})
		},
		"next start": func(g *rig) {
			g.restart()
			g.rd.Notify(sessionfile.Event{Session: ident("s1"), Phase: core.PhasePrompt, MissedEnd: true})
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := newRig(t)
			f := g.file("s1")
			f.Prompt("Go")
			g.write(g.path("s1"), f.Bytes())
			g.hook("s1", core.PhasePrompt, g.start, core.HarnessFiles{Session: g.path("s1")})
			g.settle()
			withAgent(g, "s1") // after the reader came to rest, and with no event
			g.want("s1", 0)
			then(g)
			g.until("s1", 2)
		})
	}
}

// Calls made while recording was off (AC8, D33).
func TestReader_WhileOff(t *testing.T) {
	g := newRig(t)
	day := 24 * time.Hour
	base := time.Now().Add(-5 * day)
	add := func(f *appsession.File, at time.Duration, id string) {
		f.At = base.Add(at)
		say(f, id, "Ask "+id, "Reply "+id)
	}
	// On at day 1: a session begins.
	g.rec = sessionfile.Recording{Since: base}
	g.restart()
	f := g.file("old")
	add(f, time.Hour, "o1")
	g.write(g.path("old"), f.Bytes())
	g.hook("old", core.PhaseTurnEnd, base.Add(time.Hour), core.HarnessFiles{Session: g.path("old"), Reply: "Reply o1"})
	g.settle()
	g.want("old", 1)

	// Off at day 2: no file is read, whatever comes.
	g.rec = sessionfile.Recording{Off: true}
	g.restart()
	add(f, 2*day, "o2")
	g.write(g.path("old"), f.Bytes())
	g.hook("old", core.PhaseTurnEnd, base.Add(2*day), core.HarnessFiles{Session: g.path("old"), Reply: "Reply o2"})
	g.settle()
	g.want("old", 1)
	n := g.file("new")
	add(n, 2*day, "n1")
	g.write(g.path("new"), n.Bytes())
	g.hook("new", core.PhaseSessionEnd, base.Add(2*day), core.HarnessFiles{Session: g.path("new")})
	g.settle()
	if s := g.source("new"); s.ReadState != store.ReadPending || s.ClientVersion != "" {
		t.Errorf("read while off: %+v", s)
	}

	// On again at day 4, in the middle of a call.
	on := base.Add(4 * day)
	g.rec = sessionfile.Recording{Since: on}
	g.restart()
	add(f, 4*day-time.Second, "o3") // asked before, answered after
	add(f, 4*day+time.Hour, "o4")
	add(n, 4*day+time.Hour, "n2")
	g.write(g.path("old"), f.Bytes())
	g.write(g.path("new"), n.Bytes())
	check := func(step string) {
		t.Helper()
		g.hook("old", core.PhaseTurnEnd, on.Add(time.Hour), core.HarnessFiles{Session: g.path("old"), Reply: "Reply o4"})
		g.hook("new", core.PhaseTurnEnd, on.Add(time.Hour), core.HarnessFiles{Session: g.path("new"), Reply: "Reply n2"})
		g.settle()
		if a, b := len(g.calls("old")), len(g.calls("new")); a != 2 || b != 1 {
			t.Fatalf("%s: %d calls of the old session, %d of the new one; want 2 and 1", step, a, b)
		}
	}
	check("on again")
	g.restart()
	check("after a restart")
	// The file has another beginning, so it is read again from its start.
	moved := g.file("old")
	moved.Prompt("Something first")
	g.write(g.path("old"), append(moved.Bytes(), f.Bytes()...))
	check("read from its start")
}

// A reply of a turn that began after the event the reader goes by is not cut: not after a restart
// whose last event is an older end, and not when a session that ended goes on.
func TestReader_OlderEndCutsNothing(t *testing.T) {
	tools := appsession.Call{ID: "m2", Tools: []appsession.Tool{
		{ID: "u1", Name: "Bash", Input: map[string]any{"command": "one"}, Result: "ok"},
		{ID: "u2", Name: "Write", Input: map[string]any{"content": "Second."}, Result: "ok"}}}
	thinks := appsession.Call{ID: "m2", Thinking: "Hm.", Text: "Second."}
	for name, c := range map[string]struct {
		call  appsession.Call
		phase core.HarnessPhase
		live  bool
	}{
		"stop, restart":         {tools, core.PhaseTurnEnd, false},
		"session end, restart":  {thinks, core.PhaseSessionEnd, false},
		"session end, goes on":  {thinks, core.PhaseSessionEnd, true},
		"session end, goes on2": {tools, core.PhaseSessionEnd, true},
	} {
		t.Run(name, func(t *testing.T) {
			g := newRig(t)
			f := g.file("s1")
			say(f, "m1", "One", "First.")
			g.write(g.path("s1"), f.Bytes())
			g.stop("s1", "First.")
			end := time.Now()
			time.Sleep(20 * time.Millisecond) // a file's time is a little coarser than the clock
			f.At = end.Add(time.Second)
			f.Prompt("Two")
			before := len(f.Bytes())
			f.Call(c.call)
			all := f.Bytes()
			cut := before + bytes.LastIndex(all[before:], []byte(`"type":"assistant"`))
			cut = bytes.LastIndexByte(all[:cut], '\n') + 1
			if !c.live { // it was written while the gateway was stopped
				g.write(g.path("s1"), all[:cut])
				g.restart()
			}
			g.rd.Notify(sessionfile.Event{Session: ident("s1"), Phase: c.phase, At: end, MissedEnd: !c.live, Files: core.HarnessFiles{Session: g.path("s1")}})
			if c.live {
				g.write(g.path("s1"), all[:cut])
				g.rd.Notify(sessionfile.Event{Session: ident("s1"), Phase: core.PhasePrompt, Files: core.HarnessFiles{Session: g.path("s1")}})
			}
			time.Sleep(250 * time.Millisecond)
			g.want("s1", 1)
			f.Call(appsession.Call{ID: "m3", Text: "Bye."})
			g.write(g.path("s1"), f.Bytes())
			g.until("s1", 3)
			if body, err := g.r.Content(g.calls("s1")[1].ResponseBody); err != nil || !bytes.Contains(body, []byte("Second.")) {
				t.Errorf("reply = %s, %v", body, err)
			}
		})
	}
}

// A subagent that was stopped after a tool has no end at all: its last call is taken once nothing
// came for long.
func TestReader_StoppedSubagent(t *testing.T) {
	g := newRig(t)
	f := g.file("s1")
	say(f, "m1", "Go", "Done.")
	g.write(g.path("s1"), f.Bytes())
	s := appsession.New("s1", "a1", g.start)
	s.Prompt("Look around")
	s.Call(appsession.Call{ID: "x1", Tools: []appsession.Tool{{ID: "t1", Name: "Bash", Input: map[string]any{"command": "true"}, Result: "ok"}}})
	g.write(g.sub("s1", "a1"), s.Bytes())
	g.stop("s1", "Done.")
	if n := g.byAgent("s1")["a1"]; n != 1 {
		t.Errorf("%d calls of the subagent", n)
	}
}

// A save that fails long after the last event is made again.
func TestReader_FailsWhileWatching(t *testing.T) {
	g := newRig(t)
	g.broken = &brokenStore{Store: g.st}
	g.restart()
	f := g.file("s1")
	f.Prompt("Go")
	g.write(g.path("s1"), f.Bytes())
	g.hook("s1", core.PhasePrompt, g.start, core.HarnessFiles{Session: g.path("s1")})
	time.Sleep(600 * time.Millisecond) // the wait of an event is over, the file is still watched
	g.broken.fails.Store(2)
	f.Call(appsession.Call{ID: "m1", Text: "Done."})
	g.write(g.path("s1"), f.Bytes())
	g.settle()
	g.want("s1", 1)
}

// Subagents that are done are not read again at every event, not after a restart either.
func TestReader_ManySubagents(t *testing.T) {
	g := newRig(t)
	f := g.file("s1")
	say(f, "m1", "Go", "Done.")
	f.Prompt("More") // so that the main file's own turn goes on
	g.write(g.path("s1"), f.Bytes())
	const n = 80 // more than stay in memory
	for i := range n {
		a := "a" + strconv.Itoa(i)
		s := appsession.New("s1", a, g.start)
		say(s, "x-"+a, "Look around", "Found it.")
		g.write(g.sub("s1", a), s.Bytes())
	}
	g.stop("s1", "Done.")
	g.want("s1", n+1)
	g.restart()
	g.parsers.Store(0)
	g.rd.Notify(sessionfile.Event{Session: ident("s1"), Phase: core.PhaseTurnEnd, At: g.start, MissedEnd: true, Files: core.HarnessFiles{Session: g.path("s1")}})
	g.settle()
	for range 5 {
		g.hook("s1", core.PhasePostTool, g.start, core.HarnessFiles{Session: g.path("s1")})
		g.settle()
	}
	if got := g.parsers.Load(); got > 2*(n+1) {
		t.Errorf("%d files read from their start for %d subagents", got, n)
	}
	g.want("s1", n+1)
}
