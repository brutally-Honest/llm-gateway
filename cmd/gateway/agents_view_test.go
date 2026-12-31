package main

import (
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode/sessionfixtures"
	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// fixtureView is the view the session page shows of one made-up session.
func fixtureView(t *testing.T, seed func(testing.TB, *store.Store) string) timeline.View {
	t.Helper()
	v, _ := fixtureViewStats(t, seed)
	return v
}

// fixtureViewStats is fixtureView with the session's own totals, read from the store alone.
func fixtureViewStats(t *testing.T, seed func(testing.TB, *store.Store) string) (timeline.View, timeline.Stats) {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	id := seed(t, s)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	r, err := store.OpenReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	v, _, err := ui.SessionView(t.Context(), r, ui.ViewSettings{Rules: uiRules()}, id)
	if err != nil {
		t.Fatal(err)
	}
	st, err := timeline.SessionStats(r.WithContext(t.Context()), store.SessionRow{PrincipalID: core.PrincipalLocal, Client: v.Overview.Client, SessionKey: v.Overview.Key})
	if err != nil {
		t.Fatal(err)
	}
	return v, st
}

// outline is a view's rows, side calls and sub-agents in short lines.
func outline(v timeline.View) string {
	var b strings.Builder
	steps := func(in string, steps []timeline.Step) {
		for _, s := range steps {
			fmt.Fprintf(&b, "%s#%d %s", in, s.N, s.Did)
			for _, r := range s.Reads {
				fmt.Fprintf(&b, " [%s]", r.Text)
			}
			for _, l := range s.Tools {
				fmt.Fprintf(&b, " (%s %s", l.Name, l.State.Word)
				if l.Spawned != nil {
					fmt.Fprintf(&b, " -> %s %s %d/%d", l.Spawned.Name, l.Spawned.State.Word, l.Spawned.Calls, l.Spawned.ToolCalls)
				}
				b.WriteString(")")
			}
			b.WriteString("\n")
		}
	}
	for _, t := range v.Turns {
		fmt.Fprintf(&b, "turn %d", t.N)
		if t.Kind != "" {
			b.WriteString(" " + t.Kind)
		}
		if t.HooksOnly {
			b.WriteString(" hooks-only")
		}
		if t.PromptSource != "" {
			b.WriteString(" from-" + t.PromptSource)
		}
		fmt.Fprintf(&b, " %q", t.Title)
		if c := t.Command; c != nil {
			out := fmt.Sprintf("%q", c.Stdout)
			if len(c.Stdout) > 1000 {
				out = fmt.Sprintf("(%d bytes)", len(c.Stdout))
			}
			fmt.Fprintf(&b, " out=%s err=%q waited=%v replied=%v", out, c.Stderr, c.Waited, c.Replied)
		}
		if len(t.Agents) > 0 {
			fmt.Fprintf(&b, " starts %d", len(t.Agents))
		}
		b.WriteString("\n")
		steps("  ", t.Steps)
		for _, l := range t.HookTools {
			fmt.Fprintf(&b, "  hook tool %s %s\n", l.Name, l.State.Word)
		}
	}
	for _, s := range v.SideCalls {
		fmt.Fprintf(&b, "side #%d %s %s\n", s.N, s.Name, s.Agent)
	}
	for _, a := range v.Agents {
		fmt.Fprintf(&b, "agent %q type=%s depth=%d turn=%d guessed=%v %s calls=%d tools=%d run=%d\n", a.Name, a.Type, a.Depth, a.Turn, a.Guessed,
			a.State.Word, a.Totals.Calls, a.Totals.ToolCalls, a.Totals.RunMS)
		for _, r := range a.Runs {
			fmt.Fprintf(&b, "  run %d %s turn=%d at=%d for=%d %q => %q\n", r.N, r.Kind, r.Turn, r.OffsetMS, r.RunMS, r.Prompt, r.Answer)
			steps("    ", r.Steps)
		}
	}
	return b.String()
}

// 070 AC1 to AC9: the rows, side calls and sub-agents of every made-up session, as text. The
// file was checked by hand against what each session is made of; write it again with
// LLMGW_UPDATE_AGENTS_OUTLINE=1 only after checking the new text the same way.
func TestAgentsView_Outlines(t *testing.T) {
	const file = "testdata/agents_outline.txt"
	var b strings.Builder
	for _, f := range sessionfixtures.All() {
		v := fixtureView(t, f.Fill)
		o := v.Overview
		fmt.Fprintf(&b, "=== %s: %q, %d prompts, %d commands\n%s\n", f.Name, o.Title, o.Prompts, o.UserCommands, outline(v))
	}
	if os.Getenv("LLMGW_UPDATE_AGENTS_OUTLINE") == "1" {
		if err := os.WriteFile(file, []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	got, want := strings.Split(b.String(), "\n"), strings.Split(string(raw), "\n")
	for i := range max(len(got), len(want)) {
		g, w := "(no line)", "(no line)"
		if i < len(got) {
			g = got[i]
		}
		if i < len(want) {
			w = want[i]
		}
		if g != w {
			t.Fatalf("line %d:\n got %s\nwant %s", i+1, g, w)
		}
	}
}

// 070 AC8: 3 typed prompts, 1 "!" command and 3 sub-agents are exactly 4 rows.
func TestAgentsView_FourRows(t *testing.T) {
	v := fixtureView(t, sessionfixtures.FourRows)
	var rows []string
	for _, x := range v.Turns {
		rows = append(rows, fmt.Sprintf("%d%s", x.N, x.Kind))
	}
	if got := strings.Join(rows, " "); got != "1 2 3command 4" {
		t.Errorf("rows = %s", got)
	}
	if o := v.Overview; o.Turns != 4 || o.Prompts != 3 || o.UserCommands != 1 || o.Split.Agents != 3 {
		t.Errorf("turns %d, prompts %d, commands %d, split %+v", o.Turns, o.Prompts, o.UserCommands, o.Split)
	}
}

// 076: a subagent's report in a reminder tag with an id is a step of the open turn, which keeps its
// answer.
func TestAgentsView_ReportInIDReminder(t *testing.T) {
	v := fixtureView(t, sessionfixtures.ReportInIDReminder)
	if len(v.Turns) != 1 || v.Turns[0].Answer != "All done: 3 routes." || v.Turns[0].End != nil || v.Overview.Prompts != 1 {
		t.Errorf("turns = %+v, prompts %d", v.Turns, v.Overview.Prompts)
	}
}

// 070 AC4: the main agent and all sub-agents together are the session, exactly, for calls,
// tool calls, tokens and cost; and the sub-agents' part is the sum of the sub-agents.
func TestAgentsView_TotalsAddUp(t *testing.T) {
	split := 0
	for _, f := range sessionfixtures.All() {
		v, st := fixtureViewStats(t, f.Fill)
		o := v.Overview
		if (o.Split != nil) != (len(v.Agents) > 0) {
			t.Errorf("%s: split %v with %d agents", f.Name, o.Split, len(v.Agents))
		}
		if o.Split == nil {
			continue
		}
		split++
		var each []timeline.Totals
		for _, a := range v.Agents {
			each = append(each, a.Totals)
		}
		m, s := o.Split.Main, o.Split.Subagents
		if got, want := sumTotals(t, m, s), figures(t, o.Tokens, st.ModelCalls, st.ToolCalls+hookTools(v)); got != want {
			t.Errorf("%s: main and sub-agents = %s, session = %s", f.Name, got, want)
		}
		if got, want := sumTotals(t, each...), figures(t, s.Tokens, s.Calls, s.ToolCalls); got != want {
			t.Errorf("%s: each sub-agent = %s, all = %s", f.Name, got, want)
		}
	}
	if split < 6 {
		t.Errorf("only %d sessions with sub-agents", split)
	}
}

// hookTools counts the tool calls only the hooks saw.
func hookTools(v timeline.View) int {
	n := 0
	for _, x := range v.Turns {
		n += len(x.HookTools)
	}
	for _, a := range v.Agents {
		n += len(a.HookTools)
	}
	return n
}

func figures(t *testing.T, k timeline.TokenLine, calls, tools int) string {
	t.Helper()
	var n [4]int64
	for i, p := range []*int64{k.Input, k.Output, k.CacheWrite, k.CacheRead} {
		if p != nil {
			n[i] = *p
		}
	}
	usd, ok := new(big.Rat).SetString(k.Cost.USD)
	if !ok {
		t.Fatalf("cost %q", k.Cost.USD)
	}
	return fmt.Sprintf("calls %d tools %d tokens %v usd %s priced %d no price %d", calls, tools, n, usd.RatString(), k.Cost.Priced, k.Cost.NoPrice)
}

func sumTotals(t *testing.T, all ...timeline.Totals) string {
	t.Helper()
	var n [4]int64
	calls, tools, priced, noPrice, usd := 0, 0, 0, 0, new(big.Rat)
	for _, x := range all {
		calls, tools = calls+x.Calls, tools+x.ToolCalls
		for i, p := range []*int64{x.Tokens.Input, x.Tokens.Output, x.Tokens.CacheWrite, x.Tokens.CacheRead} {
			if p != nil {
				n[i] += *p
			}
		}
		c, ok := new(big.Rat).SetString(x.Tokens.Cost.USD)
		if !ok {
			t.Fatalf("cost %q", x.Tokens.Cost.USD)
		}
		usd.Add(usd, c)
		priced, noPrice = priced+x.Tokens.Cost.Priced, noPrice+x.Tokens.Cost.NoPrice
	}
	return fmt.Sprintf("calls %d tools %d tokens %v usd %s priced %d no price %d", calls, tools, n, usd.RatString(), priced, noPrice)
}

// 070 AC15: after each call and hook of a session, the page's view, built on what the last
// read kept, is the view a full build gives, and the list row counts what that view shows.
func TestAgentsView_LiveEqualsFull(t *testing.T) {
	for _, f := range sessionfixtures.All() {
		t.Run(f.Name, func(t *testing.T) {
			dir := t.TempDir()
			s, err := store.Open(dir, zap.NewNop())
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			r, err := store.OpenReader(dir)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = r.Close() }()
			vs := ui.ViewSettings{Rules: uiRules()}
			deps := ui.ReadDeps(t.Context(), r, vs)
			deps.Addr = "127.0.0.1:7199"
			h := ui.Handler(deps)
			get := func(path string, into any) {
				t.Helper()
				res := httptest.NewRecorder()
				h.ServeHTTP(res, httptest.NewRequest(http.MethodGet, "http://"+deps.Addr+path, nil))
				if err := json.NewDecoder(res.Body).Decode(into); err != nil || res.Code != http.StatusOK {
					t.Fatalf("%s: %d %v", path, res.Code, err)
				}
			}
			reads := 0
			check := func() {
				t.Helper()
				var list struct {
					Items []struct {
						ID string `json:"id"`
					} `json:"items"`
				}
				get("/api/sessions?limit=1", &list)
				if len(list.Items) != 1 {
					return // the first call's own row is not stored yet
				}
				id := list.Items[0].ID
				full, _, err := ui.SessionView(t.Context(), r, vs, id)
				if err != nil {
					t.Fatal(err)
				}
				full.Version = ""
				want, _ := json.Marshal(full)
				// a read while the next view is built answers with the one before, so ask again;
				// the limit is far more than a build needs
				for limit := time.Now().Add(30 * time.Second); ; time.Sleep(time.Millisecond) {
					var live timeline.View
					get("/api/sessions/"+id+"/view", &live)
					live.Version = ""
					if got, _ := json.Marshal(live); string(got) == string(want) {
						break
					}
					if time.Now().After(limit) {
						t.Fatalf("after write %d the live view stays different:\n%s\nfull:\n%s", reads, outline(live), outline(full))
					}
				}
				reads++
			}
			sessionfixtures.AfterWrite = check
			defer func() { sessionfixtures.AfterWrite = nil }()
			f.Fill(t, s)
			check()
			if reads == 0 {
				t.Fatal("nothing was compared")
			}
		})
	}
}
