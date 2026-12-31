package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strconv"
	"text/tabwriter"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/export"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// sessionsDefaultLimit is how many sessions `gateway sessions` lists without --limit; the
// most it ever lists is ui.MaxSessions.
const sessionsDefaultLimit = 50

// runSessions is `gateway sessions`: the sessions list of a range (spec 070), its rows as
// GET /api/sessions gives them.
var runSessions readCmd = sessionsCommand

func sessionsCommand(ctx context.Context, d deps) int {
	var since string
	var limit int
	var from time.Time
	var pick accountFlag
	usage := fmt.Sprintf("sessions [--since 7d] [--limit N, up to %d] [--account <name>] [--source terminal|app] [--json] [--config <path>]", ui.MaxSessions)
	x, code, done := startRead(ctx, d, "sessions", usage,
		func(f *flag.FlagSet) {
			f.StringVar(&since, "since", "7d", "whole days (7d) or an RFC 3339 time")
			f.IntVar(&limit, "limit", sessionsDefaultLimit, "the most sessions to list")
			pick.define(f)
		},
		func(x *readRun) string {
			switch {
			case len(x.args) != 0:
				return "takes no arguments"
			case limit < 1:
				return "--limit must be 1 or more"
			}
			var err error
			if from, err = parseSince(since, x.clock()); err != nil {
				return err.Error()
			}
			return pick.check(x)
		})
	if done {
		return code
	}
	defer x.close()
	list, err := x.ui.Sessions(ctx, ui.SessionsQuery{Since: from, Limit: limit, Account: pick.name, Source: pick.source})
	if err != nil {
		return x.failRead(err)
	}
	return x.write("llm-gateway.sessions", list, func(w io.Writer) { sessionsText(w, list, &pick) })
}

// sessionsText is the table of the sessions list, its states and figures as the page's rows
// show them. A row whose facts cannot be read says so and shows no figure.
func sessionsText(w io.Writer, list ui.SessionsList, pick *accountFlag) {
	_, _ = fmt.Fprintf(w, "Sessions since %s%s: %d of %d\n\n", localTime(list.Since), pick.words(), len(list.Items), list.Total)
	if len(list.Items) == 0 {
		_, _ = fmt.Fprintln(w, "No sessions.")
		return
	}
	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(t, "LAST ACTIVITY\tSTATE\tPROMPTS\tCOMMANDS\t! COMMANDS\tSUBAGENTS\tCOST\tID\tTITLE")
	for _, s := range list.Items {
		state := "ended"
		switch {
		case s.Pending:
			state = "unreadable"
		case s.Active:
			state = "active"
		case s.HooksOnly:
			state = "hooks only"
		case s.ToolStates["failed"] > 0 || s.MainErrors > 0:
			state = "failed"
		}
		prompts, commands, yours, subagents, cost, title := "—", "—", "—", "—", "—", "—"
		if l := s.List; l != nil && !s.Pending {
			prompts, commands = strconv.Itoa(l.Prompts), strconv.Itoa(l.Commands)
			yours, subagents = strconv.Itoa(l.UserCmds), strconv.Itoa(l.Subagents)
			title = termText(s.Title)
			if s.Source == core.SourceApp && pick.source == "" {
				title = "App · " + title
			}
			if !s.HooksOnly {
				cost = export.Cost(s.Usage.Cost)
			}
		}
		_, _ = fmt.Fprintf(t, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n", localTime(s.LastAt), state, prompts, commands, yours,
			subagents, cost, termText(s.ID), title)
	}
	_ = t.Flush()
}
