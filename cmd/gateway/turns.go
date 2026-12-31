package main

import (
	"context"
	"fmt"
	"io"
	"text/tabwriter"

	"github.com/brutally-honest/llm-gateway/internal/export"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// turnRow is one turn of `gateway turns`: figures of the view's turn, none of its texts but
// the title.
type turnRow struct {
	N       int                 `json:"n"`
	Kind    string              `json:"kind,omitempty"`
	Title   string              `json:"title"`
	At      string              `json:"at"`
	ClockMS int64               `json:"clock_ms"`
	ModelMS int64               `json:"model_ms"`
	ToolMS  int64               `json:"tool_ms"`
	WaitMS  int64               `json:"wait_ms"`
	Counts  timeline.TurnCounts `json:"counts"`
	Agents  []string            `json:"agents,omitempty"`
	Running bool                `json:"running,omitempty"`
}

// sessionFrom is where a session ran, left out for a terminal.
type sessionFrom struct {
	Source        string `json:"source,omitempty"`
	ClientVersion string `json:"client_version,omitempty"`
}

func fromOf(o timeline.Overview) sessionFrom {
	return sessionFrom{Source: o.Source, ClientVersion: o.ClientVersion}
}

type turnsDoc struct {
	SessionID string `json:"session_id"`
	Title     string `json:"title"`
	sessionFrom
	Items []turnRow `json:"items"`
}

// runTurns is `gateway turns`: one session's turns (spec 070).
var runTurns readCmd = turnsCommand

func turnsCommand(ctx context.Context, d deps) int {
	x, code, done := startRead(ctx, d, "turns", "turns <session-id> [--json] [--config <path>]", nil, oneSessionID)
	if done {
		return code
	}
	defer x.close()
	v, err := x.ui.View(ctx, x.args[0])
	if err != nil {
		return x.failRead(err)
	}
	doc := turnsDoc{SessionID: x.args[0], Title: v.Overview.Title, sessionFrom: fromOf(v.Overview), Items: []turnRow{}}
	for _, t := range v.Turns {
		doc.Items = append(doc.Items, turnRow{N: t.N, Kind: t.Kind, Title: t.Title, At: t.At, ClockMS: t.ClockMS,
			ModelMS: t.ModelMS, ToolMS: t.ToolMS, WaitMS: t.WaitMS, Counts: t.Counts, Agents: t.Agents, Running: t.Running})
	}
	return x.write("llm-gateway.turns", doc, func(w io.Writer) { turnsText(w, doc) })
}

// oneSessionID refuses anything but one argument.
func oneSessionID(x *readRun) string {
	if len(x.args) != 1 || x.args[0] == "" {
		return "takes one session id (gateway sessions lists them)"
	}
	return ""
}

func turnsText(w io.Writer, doc turnsDoc) {
	_, _ = fmt.Fprintf(w, "%s\n\n", termText(doc.Title))
	if len(doc.Items) == 0 {
		_, _ = fmt.Fprintln(w, "No turns.")
		return
	}
	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(t, "TURN\tSTARTED\tKIND\tSTATE\tTIME\tCALLS\tTOOLS\tFAILED\tSUBAGENTS\tTITLE")
	for _, r := range doc.Items {
		kind := r.Kind
		if kind == "" {
			kind = "prompt"
		}
		state := "ended"
		if r.Running {
			state = "running"
		}
		_, _ = fmt.Fprintf(t, "%d\t%s\t%s\t%s\t%s\t%d\t%d\t%d\t%d\t%s\n", r.N, localTime(r.At), kind, state,
			export.Duration(r.ClockMS), r.Counts.Calls, r.Counts.Tools, r.Counts.Failed, len(r.Agents), termText(r.Title))
	}
	_ = t.Flush()
}
