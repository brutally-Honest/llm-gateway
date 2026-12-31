package main

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/brutally-honest/llm-gateway/internal/export"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// agentRow is one sub-agent of `gateway agents`: the view's, without its hash, its steps and
// its tools seen by hooks only.
type agentRow struct {
	timeline.Agent
	Hash any `json:"hash,omitempty"` // never set: it hides the view's
}

type agentsDoc struct {
	SessionID string `json:"session_id"`
	Title     string `json:"title"`
	sessionFrom
	Split *timeline.Split `json:"split"` // null for a session with no sub-agents
	Items []agentRow      `json:"items"`
}

// runAgents is `gateway agents`: who did what in one session (spec 070).
var runAgents readCmd = agentsCommand

func agentsCommand(ctx context.Context, d deps) int {
	x, code, done := startRead(ctx, d, "agents", "agents <session-id> [--json] [--config <path>]", nil, oneSessionID)
	if done {
		return code
	}
	defer x.close()
	v, err := x.ui.View(ctx, x.args[0])
	if err != nil {
		return x.failRead(err)
	}
	doc := agentsDoc{SessionID: x.args[0], Title: v.Overview.Title, sessionFrom: fromOf(v.Overview), Split: v.Overview.Split, Items: []agentRow{}}
	for _, a := range v.Agents {
		a.HookTools = nil
		a.Runs = slices.Clone(a.Runs)
		for i := range a.Runs {
			a.Runs[i].Steps = nil
		}
		doc.Items = append(doc.Items, agentRow{Agent: a})
	}
	state, models := v.Overview.Status.Word, export.MainModels(v)
	return x.write("llm-gateway.agents", doc, func(w io.Writer) { agentsText(w, doc, state, models) })
}

// agentsText is the table of who did what: the main agent, then each sub-agent with its own
// under it. mainState is the session's state in words, mainModels the main agent's models.
func agentsText(w io.Writer, doc agentsDoc, mainState string, mainModels []string) {
	_, _ = fmt.Fprintf(w, "%s\n\n", termText(doc.Title))
	if doc.Split == nil {
		_, _ = fmt.Fprintln(w, "No subagents in this session.")
		return
	}
	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(t, "AGENT\tTYPE\tMODEL\tRUNS\tCALLS\tTOOLS\tFAILED\tTIME\tCOST\tSTATE")
	row := func(name, typ, models, runs string, n timeline.Totals, state string) {
		_, _ = fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%d\t%d\t%d\t%s\t%s\t%s\n", name, typ, models, runs,
			n.Calls, n.ToolCalls, n.Failed, export.Duration(n.RunMS), export.Cost(n.Tokens.Cost), termText(state))
	}
	row("Main agent", "-", orDash(termText(strings.Join(mainModels, ", "))), "-", doc.Split.Main, mainState)
	agents := make([]timeline.Agent, len(doc.Items))
	for i, a := range doc.Items {
		agents[i] = a.Agent
	}
	for _, a := range export.AgentTree(agents) {
		name := termText(a.Name)
		if a.Depth > 0 {
			name = strings.Repeat("  ", a.Depth) + "↳ " + name
		}
		state := a.State.Word
		if a.Guessed {
			state += " (guessed)"
		}
		row(name, orDash(termText(a.Type)), orDash(termText(strings.Join(a.Models, ", "))), fmt.Sprint(len(a.Runs)), a.Totals, state)
	}
	_ = t.Flush()
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
