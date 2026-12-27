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
	var account accountFlag
	x, code, done := startRead(ctx, d, "time", "time [--since 7d] [--account <name>] [--json] [--config <path>]",
		func(f *flag.FlagSet) {
			f.StringVar(&since, "since", "7d", "whole days (7d) or an RFC 3339 time")
			account.define(f)
		},
		func(x *readRun) string {
			if len(x.args) != 0 {
				return "takes no arguments"
			}
			var err error
			if from, err = parseSince(since, x.clock()); err != nil {
				return err.Error()
			}
			return account.check(x)
		})
	if done {
		return code
	}
	defer x.close()
	page, err := x.ui.Time(ctx, ui.TimeQuery{Since: from, Account: account.name})
	if err != nil {
		return x.failRead(err)
	}
	return x.write("llm-gateway.time", page, func(w io.Writer) { timeText(w, page, &account) })
}

func timeText(w io.Writer, page ui.TimePage, account *accountFlag) {
	_, _ = fmt.Fprintf(w, "Where the time went since %s%s\n\n", page.Since, account.words())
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

// accountFlag is --account: the sessions of one account, by the words GET /api/sessions takes.
type accountFlag struct{ name string }

func (a *accountFlag) define(f *flag.FlagSet) {
	f.StringVar(&a.name, "account", "", "one account's sessions: its name or its folder, or unknown")
}

// check says what is wrong with the flag's value, "" for nothing.
func (a *accountFlag) check(x *readRun) string {
	bad := ""
	a.name = strings.TrimSpace(a.name) // as the API takes it
	x.flags.Visit(func(f *flag.Flag) {
		if f.Name == "account" {
			bad = ui.CheckAccount(a.name)
		}
	})
	if bad != "" {
		return "--account " + bad
	}
	return ""
}

// words are what a heading adds for a picked account.
func (a *accountFlag) words() string {
	if a.name == "" {
		return ""
	}
	return ", account " + termText(a.name)
}
