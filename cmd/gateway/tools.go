package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"
	"unicode"

	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// runTools is `gateway tools`: the tool stats of a range or of one session (spec 070), as
// GET /api/tools and GET /api/sessions/{id}/tools give them.
var runTools readCmd = toolsCommand

func toolsCommand(ctx context.Context, d deps) int {
	var since, session string
	var from time.Time
	bySession := false
	var pick accountFlag
	x, code, done := startRead(ctx, d, "tools", "tools [--since 7d] [--account <name>] [--source terminal|app] | [--session <id>] [--json] [--config <path>]",
		func(f *flag.FlagSet) {
			f.StringVar(&since, "since", "7d", "whole days (7d) or an RFC 3339 time")
			f.StringVar(&session, "session", "", "one session's id")
			pick.define(f)
		},
		func(x *readRun) string {
			sinceSet := false
			x.flags.Visit(func(f *flag.Flag) {
				sinceSet = sinceSet || f.Name == "since"
				bySession = bySession || f.Name == "session"
			})
			switch {
			case len(x.args) != 0:
				return "takes no arguments; a session is --session <id>"
			case sinceSet && bySession:
				return "--since and --session cannot be used together"
			case pick.name != "" && bySession:
				return "--account and --session cannot be used together"
			case pick.source != "" && bySession:
				return "--source and --session cannot be used together"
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
	if bySession {
		page, err := x.ui.SessionTools(ctx, session)
		if err != nil {
			return x.failRead(err)
		}
		return x.write("llm-gateway.tools", page, func(w io.Writer) { sessionToolsText(w, page, x.ui.ToolLabel) })
	}
	page, err := x.ui.Tools(ctx, ui.ToolsQuery{Since: from, Account: pick.name, Source: pick.source})
	if err != nil {
		return x.failRead(err)
	}
	return x.write("llm-gateway.tools", page, func(w io.Writer) {
		_, _ = fmt.Fprintf(w, "Tools since %s%s\n\n", page.Since, pick.words())
		toolTable(w, page.Items, x.ui.ToolLabel)
		if n := page.SessionsWithoutHooks; n > 0 {
			_, _ = fmt.Fprintf(w, "\nSessions without hooks, their tool calls not counted: %d of %d\n", n, page.Sessions)
		}
	})
}

func sessionToolsText(w io.Writer, page ui.SessionToolsPage, label func(string) string) {
	if !page.HasHooks {
		_, _ = fmt.Fprint(w, "This session had no hooks: the tool calls its requests hold, with no times.\n\n")
	}
	toolTable(w, page.Items, label)
	if len(page.Agents) < 2 {
		return
	}
	for _, a := range page.Agents {
		_, _ = fmt.Fprintf(w, "\n%s\n", termText(a.Name))
		toolTable(w, a.Items, label)
	}
}

// toolTable prints the tools under the page's words for them, label; --json has the client's names.
func toolTable(w io.Writer, items []ui.ToolStat, label func(string) string) {
	if len(items) == 0 {
		_, _ = fmt.Fprintln(w, "No tool calls.")
		return
	}
	ms := func(v *int64, approx int) string {
		if v == nil {
			return "-"
		}
		text := (time.Duration(*v) * time.Millisecond).String()
		if approx > 0 {
			return "~" + text
		}
		return text
	}
	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(t, "TOOL\tCALLS\tFAILED\tTYPICAL\tLONGEST\tTOTAL")
	approx := false
	for _, s := range items {
		approx = approx || s.Approx > 0
		_, _ = fmt.Fprintf(t, "%s\t%d\t%d\t%s\t%s\t%s\n", termText(label(s.Name)), s.Calls, s.Failed,
			ms(s.MedianMS, s.Approx), ms(s.LongestMS, s.Approx), ms(s.TotalMS, s.Approx))
	}
	_ = t.Flush()
	if approx {
		_, _ = fmt.Fprintln(w, "~ includes times measured between hooks, waits for approval included")
	}
}

// termText is a stored name made safe to print: no control or format character (a text
// direction override, a zero-width space) and no line or paragraph separator reaches the
// terminal.
func termText(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return ' '
		}
		return r
	}, s)
}
