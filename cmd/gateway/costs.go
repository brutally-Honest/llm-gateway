package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/cost"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// runCosts is `gateway costs`: the cost by model of a range (spec 070), as GET /api/costs
// gives it.
var runCosts readCmd = costsCommand

func costsCommand(ctx context.Context, d deps) int {
	var since string
	var from time.Time
	var pick accountFlag
	x, code, done := startRead(ctx, d, "costs", "costs [--since 30d] [--account <name>] [--source terminal|app] [--json] [--config <path>]",
		func(f *flag.FlagSet) {
			f.StringVar(&since, "since", "30d", "whole days (30d) or an RFC 3339 time")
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
	page, err := x.ui.Costs(ctx, ui.CostsQuery{Since: from, Account: pick.name, Source: pick.source})
	if err != nil {
		return x.failRead(err)
	}
	return x.write("llm-gateway.costs", page, func(w io.Writer) { costsText(w, page, &pick) })
}

// costText is an amount as the page words it: "-" when no call of it has a price, and a
// lower bound marked so.
func costText(t cost.TotalJSON) string {
	switch {
	case t.Priced == 0 && t.NoPrice+t.NoUsage > 0:
		return "-"
	case t.Partial:
		return ">= $" + t.USD
	}
	return "$" + t.USD
}

func costsText(w io.Writer, page ui.CostsPage, pick *accountFlag) {
	_, _ = fmt.Fprintf(w, "API-equivalent cost by model since %s%s\n\n", page.Since, pick.words())
	if len(page.Items) == 0 {
		_, _ = fmt.Fprintln(w, "No model calls.")
		return
	}
	t := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	_, _ = fmt.Fprintln(t, "MODEL\tCALLS\tMAIN AGENT\tSUBAGENTS\tTOTAL")
	row := func(name string, s ui.CostSplit) {
		_, _ = fmt.Fprintf(t, "%s\t%d\t%s\t%s\t%s\n", name, s.Total.Calls,
			costText(s.Main.Cost), costText(s.Subagents.Cost), costText(s.Total.Cost))
	}
	for _, m := range page.Items {
		row(termText(m.Model), m.CostSplit)
	}
	row("All models", page.Total)
	_ = t.Flush()
	if models := page.Total.Total.Cost.NoPriceModels; len(models) > 0 {
		_, _ = fmt.Fprintf(w, "No price, not in the amounts: %s\n", termText(strings.Join(models, ", ")))
	}
	_, _ = fmt.Fprintln(w, "Subagent calls captured without an agent id count as main agent.")
}
