package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// runTime is `gateway time`: where the time inside a range's turns went (074), as GET /api/time
// gives it.
var runTime readCmd = timeCommand

func timeCommand(ctx context.Context, d deps) int {
	var since string
	var from time.Time
	var pick accountFlag
	x, code, done := startRead(ctx, d, "time", "time [--since 7d] [--account <name>] [--source terminal|app] [--json] [--config <path>]",
		func(f *flag.FlagSet) {
			f.StringVar(&since, "since", "7d", "whole days (7d) or an RFC 3339 time")
			pick.define(f)
		},
		func(x *readRun) string {
			if len(x.args) != 0 {
				return "takes no arguments"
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
	page, err := x.ui.Time(ctx, ui.TimeQuery{Since: from, Account: pick.name, Source: pick.source})
	if err != nil {
		return x.failRead(err)
	}
	return x.write("llm-gateway.time", page, func(w io.Writer) { timeText(w, page, &pick) })
}

func timeText(w io.Writer, page ui.TimePage, pick *accountFlag) {
	_, _ = fmt.Fprintf(w, "Where the time went since %s%s\n\n", page.Since, pick.words())
	if page.Turns == 0 {
		_, _ = fmt.Fprintln(w, "No turns.")
		return
	}
	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	row := func(name string, ms int64) {
		share := 0.0
		if page.ClockMS > 0 {
			share = 100 * float64(ms) / float64(page.ClockMS)
		}
		_, _ = fmt.Fprintf(t, "%s\t%s\t%.0f%%\n", name, time.Duration(ms)*time.Millisecond, share)
	}
	_, _ = fmt.Fprintln(t, "PART\tTIME\tSHARE")
	row("Model", page.ModelMS)
	row("Tools", page.ToolsMS)
	row("Waiting", page.WaitingMS)
	row("In turns", page.ClockMS)
	_ = t.Flush()
	_, _ = fmt.Fprintf(w, "\nTurns: %d in %d sessions. Sessions side by side each count.\n", page.Turns, page.Sessions)
	_, _ = fmt.Fprintln(w, "Tools is the time a tool ran and no model call did; Waiting is the rest of the turn.")
}

// accountFlag is --account and --source: the sessions of one account, of one source, or both, by
// the words GET /api/sessions takes.
type accountFlag struct{ name, source string }

func (p *accountFlag) define(f *flag.FlagSet) {
	f.StringVar(&p.name, "account", "", "one account's sessions: its name or its folder, or unknown")
	f.StringVar(&p.source, "source", "", "only the sessions of one source: terminal or app")
}

// check says what is wrong with the flags' values, "" for nothing.
func (p *accountFlag) check(x *readRun) string {
	bad := ""
	p.name, p.source = strings.TrimSpace(p.name), strings.TrimSpace(p.source) // as the API takes them
	x.flags.Visit(func(f *flag.Flag) {
		var name, why string
		switch f.Name {
		case "account":
			name, why = "--account ", ui.CheckAccount(p.name)
		case "source":
			name, why = "--source ", ui.CheckSource(p.source)
		}
		if why != "" {
			bad = name + why
		}
	})
	return bad
}

// words are what a heading adds for what was picked.
func (p *accountFlag) words() string {
	out := ""
	if p.name != "" {
		out = ", account " + termText(p.name)
	}
	if p.source != "" {
		out += ", " + p.source + " sessions"
	}
	return out
}
