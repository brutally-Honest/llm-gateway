package timeline_test

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// Spec 056 items 3 and 4: a call the client's rules tell apart by its whole shape (here: no
// tools offered and the answer "GRADE") is a side call named by the rules. It never starts a
// turn, so the main call after it joins the turn it interrupted, which keeps its answer.

// shapeRules is viewRules with a shape rule.
type shapeRules struct{ viewRules }

func (shapeRules) SideCallOf(s timeline.CallShape) (string, bool) {
	if s.Tools == 0 && s.Answered && s.Answer == "GRADE" {
		return "judge", true
	}
	if s.Tools == 0 && !s.Answered && len(s.UserTexts) > 0 && strings.HasPrefix(s.UserTexts[0], "judge:") {
		return "possible judge", true
	}
	return "", viewRules{}.IsSideCall(s.UserTexts)
}

// shapedCall adds a model call whose request offers tools and whose reply is stored as the
// response, as capture stores it.
func shapedCall(f *fake, id string, from, to float64, tools []string, user []string, reply string) {
	x := f.exchange(id, vat(from), "ok")
	x.EndedAt = vat(to)
	payload, _ := json.Marshal(map[string]any{"model": "m1", "has_tools": len(tools) > 0, "tool_names": tools})
	f.add(id, store.EventRow{Kind: "request", Payload: payload})
	for _, u := range user {
		f.msg(id, "user", u)
	}
	if reply != "" {
		raw, _ := json.Marshal(map[string]string{"type": "text", "text": reply})
		p, _ := json.Marshal(map[string]any{"role": "assistant", "blocks": []map[string]string{{"hash": f.put(string(raw)), "type": "text"}}})
		f.add(id, store.EventRow{Kind: "message", Source: "response", ContentHash: hashOf("a|" + id + reply), Payload: p})
	}
	f.usage(id, false, n(10), n(5), n(0), n(0))
}

func classifierView(t *testing.T, f *fake) timeline.View {
	t.Helper()
	sess := store.SessionRow{PrincipalID: "p", Client: "c", SessionKey: "k"}
	entries, err := timeline.Build(f, sess, timeline.Options{Full: true})
	if err != nil {
		t.Fatal(err)
	}
	facts, err := timeline.CallFacts(f, entries, shapeRules{}, f.events)
	if err != nil {
		t.Fatal(err)
	}
	exs := map[string]store.ExchangeRow{}
	for _, e := range f.exchanges {
		exs[e.RequestID] = e
	}
	return timeline.BuildView(timeline.ViewInput{Session: sess, Entries: entries, Facts: facts, Exchanges: exs,
		Content: func(h string) []byte { return f.contents[h] }, Rules: shapeRules{}, Version: "v"})
}

func TestShapeOf_ReadsToolsAndAnswer(t *testing.T) {
	f := newFake()
	shapedCall(f, "a", 1, 2, []string{"Bash", "Read"}, []string{"hello"}, "hi there")
	shapedCall(f, "b", 3, 4, nil, []string{"judge: x"}, "")
	a, err := timeline.ShapeOf(f, f.events["a"])
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "a", fmt.Sprintf("%q %d %v %q", a.UserTexts, a.Tools, a.Answered, a.Answer), `["hello"] 2 true "hi there"`)
	b, err := timeline.ShapeOf(f, f.events["b"])
	if err != nil {
		t.Fatal(err)
	}
	eq(t, "b", fmt.Sprintf("%q %d %v %q", b.UserTexts, b.Tools, b.Answered, b.Answer), `["judge: x"] 0 false ""`)
}

// AC29, E20: an empty tools list offers no tools, like no tools member; tools without names,
// or a tools list the store cannot serve, still count as offered.
func TestShapeOf_EmptyToolListOffersNone(t *testing.T) {
	f := newFake()
	cases := []struct {
		name    string
		payload map[string]any
		want    int
	}{
		{"no tools member", map[string]any{"has_tools": false}, 0},
		{"empty list", map[string]any{"has_tools": true, "tool_names": []string{}, "tools_hash": f.put("[]")}, 0},
		{"unnamed tools", map[string]any{"has_tools": true, "tool_names": []string{}, "tools_hash": f.put(`[{"type":"x"}]`)}, 1},
		{"tools not stored", map[string]any{"has_tools": true, "tools_hash": hashOf("absent")}, 1},
		{"no tools hash", map[string]any{"has_tools": true}, 1},
		{"named tools", map[string]any{"has_tools": true, "tool_names": []string{"Bash"}, "tools_hash": f.put("[]")}, 1},
	}
	for _, c := range cases {
		payload, _ := json.Marshal(c.payload)
		s, err := timeline.ShapeOf(f, []store.EventRow{{Kind: "request", Payload: payload}})
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if s.Tools != c.want {
			t.Errorf("%s: tools = %d, want %d", c.name, s.Tools, c.want)
		}
	}
}

// AC18, AC21: the judge between the call that asks for a tool and the call that answers is a
// side call; the turn holds both main calls and ends with its own answer, not "interrupted".
func TestView_ShapedSideCallNeverStartsATurn(t *testing.T) {
	f := newFake()
	prompt := "Run the command"
	shapedCall(f, "m1", 1, 2, []string{"Bash"}, []string{prompt}, "")
	f.toolCall("m1", "t1", "Bash", `{"command":"echo hi"}`)
	shapedCall(f, "j1", 2.1, 2.5, nil, []string{"judge: the transcript"}, "GRADE")
	shapedCall(f, "j2", 2.6, 2.7, nil, []string{"judge: again"}, "")
	shapedCall(f, "m2", 3, 4, []string{"Bash"}, []string{prompt}, "It printed hi.")
	v := classifierView(t, f)

	var turns []timeline.Turn
	for _, tr := range v.Turns {
		if tr.N > 0 {
			turns = append(turns, tr)
		}
	}
	if len(turns) != 1 {
		t.Fatalf("turns = %d, want 1: %+v", len(turns), turns)
	}
	tr := turns[0]
	eq(t, "prompt", tr.Prompt, prompt)
	eq(t, "answer", tr.Answer, "It printed hi.")
	eq(t, "steps", fmt.Sprint(stepNumbers(tr.Steps)), "[1 4]")
	if tr.End != nil {
		t.Errorf("turn end = %+v, want none (answered)", *tr.End)
	}
	var side []string
	for _, s := range v.SideCalls {
		side = append(side, fmt.Sprintf("#%d %s", s.N, s.Name))
	}
	eq(t, "side calls", strings.Join(side, ", "), "#2 judge, #3 possible judge")
	eq(t, "overview turns", v.Overview.Turns, 1)
}
