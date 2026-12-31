package ui

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/cost"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// CostCell is the calls, usage counters and cost of some calls.
type CostCell struct {
	Calls      int            `json:"calls"`
	Input      counterJSON    `json:"input"`
	Output     counterJSON    `json:"output"`
	CacheWrite counterJSON    `json:"cache_write"`
	CacheRead  counterJSON    `json:"cache_read"`
	Cost       cost.TotalJSON `json:"cost"`
}

// CostSplit is calls split between the main agent and the subagents.
type CostSplit struct {
	Main      CostCell `json:"main"`
	Subagents CostCell `json:"subagents"`
	Total     CostCell `json:"total"`
}

// ModelCost is one model's split.
type ModelCost struct {
	Model string `json:"model"`
	CostSplit
}

// CostsQuery asks for the cost by model since a time, of every call or of the sessions of
// one account, one source, or both.
type CostsQuery struct {
	Since   time.Time
	Account string
	Source  string
}

// CostsPage is the cost by model of a range (GET /api/costs). Total.Total is what
// GET /api/today says for the same time.
type CostsPage struct {
	Since string      `json:"since"`
	Items []ModelCost `json:"items"`
	Total CostSplit   `json:"total"`
}

// splitCalls collects the calls of one row.
type splitCalls struct{ main, sub, all []timeline.CallUsage }

func (s *splitCalls) add(u timeline.CallUsage, sub bool) {
	s.all = append(s.all, u)
	if sub {
		s.sub = append(s.sub, u)
	} else {
		s.main = append(s.main, u)
	}
}

func (s splitCalls) split() CostSplit {
	out := CostSplit{Main: costCell(s.main), Subagents: costCell(s.sub), Total: costCell(s.all)}
	// A side with no call beside one with calls used nothing: a known 0, not an unknown.
	for _, c := range []*CostCell{&out.Main, &out.Subagents} {
		if c.Calls == 0 && len(s.all) > 0 {
			for _, n := range []*counterJSON{&c.Input, &c.Output, &c.CacheWrite, &c.CacheRead} {
				n.Value = new(int64)
			}
		}
	}
	return out
}

func costCell(calls []timeline.CallUsage) CostCell {
	u := usageToJSON(timeline.Summary{Total: timeline.Summarize(calls).Total})
	return CostCell{Calls: len(calls), Input: u.Input, Output: u.Output,
		CacheWrite: u.CacheWrite, CacheRead: u.CacheRead, Cost: u.Cost}
}

// Costs is the cost by model of the calls since q.Since, the same calls GET /api/today
// totals, each given to the main agent or to the subagents by its request headers alone: a
// subagent's call captured without an agent id counts as the main agent's, since telling
// would take a build of every session.
func (d Deps) Costs(ctx context.Context, q CostsQuery) (CostsPage, error) {
	c := d.Reader.WithContext(ctx)
	exs, err := c.ExchangeStubsSince(q.Since.UnixNano())
	if err != nil {
		return CostsPage{}, err
	}
	in, err := d.inPicked(ctx, c, q.Since.UnixNano(), picked{q.Account, q.Source})
	if err != nil {
		return CostsPage{}, err
	}
	exs = stubsIn(exs, in)
	var usages []*timeline.CallUsage
	var subs map[string]bool
	var usagesErr, subsErr error
	var wg sync.WaitGroup
	wg.Go(func() { usages, usagesErr = d.callUsages(ctx, exs) })
	wg.Go(func() { subs, subsErr = d.subagentCalls(c, exs) })
	wg.Wait()
	if errors.Is(usagesErr, errReading) {
		return CostsPage{}, errReading // whatever the headers say, asking again is the way on
	}
	if err := errors.Join(usagesErr, subsErr); err != nil {
		return CostsPage{}, err
	}
	var all splitCalls
	models := map[string]*splitCalls{}
	for i, u := range usages {
		if u == nil {
			continue
		}
		m := models[u.Model]
		if m == nil {
			m = &splitCalls{}
			models[u.Model] = m
		}
		sub := subs[exs[i].RequestID]
		m.add(*u, sub)
		all.add(*u, sub)
	}
	type row struct {
		item   ModelCost
		amount cost.Pico
	}
	rows := make([]row, 0, len(models))
	for name, m := range models {
		var amount cost.Pico
		for _, u := range m.all {
			if u.Cost.Status == cost.StatusPriced {
				amount += u.Cost.Amount
			}
		}
		rows = append(rows, row{ModelCost{Model: name, CostSplit: m.split()}, amount})
	}
	slices.SortFunc(rows, func(a, b row) int {
		return cmp.Or(cmp.Compare(b.amount, a.amount), cmp.Compare(a.item.Model, b.item.Model))
	})
	out := CostsPage{Since: sinceText(q.Since), Items: make([]ModelCost, len(rows)), Total: all.split()}
	for i, r := range rows {
		out.Items[i] = r.item
	}
	return out, nil
}

// subagentCalls says, by request id, which of the model calls a subagent sent: those whose
// client reads an agent id from their headers. Headers are read only for calls the memo
// does not know yet, and only where the client can tell.
func (d Deps) subagentCalls(c *store.CtxReader, exs []store.ExchangeStub) (map[string]bool, error) {
	out := map[string]bool{}
	readers := map[string]core.CallAgentReader{} // by request id, the calls still to read
	var read []int                               // their places in exs
	for i, ex := range exs {
		if !ex.Parsed {
			continue // no usage yet, and it is read again then
		}
		if ex.Origin == string(core.OriginSessionFile) {
			out[ex.RequestID] = ex.CallerAgent != ""
		} else if sub, known := d.Calls.owner(ex.RequestID); known {
			out[ex.RequestID] = sub
		} else if r, ok := d.Rules[ex.Client].(core.CallAgentReader); ok {
			readers[ex.RequestID] = r
			read = append(read, i)
		}
	}
	var mu sync.Mutex
	err := eachSpan(exs, read, func(from, to int64, _ []int) error {
		return c.EachRequestHeader(from, to, func(id []byte) bool {
			_, ok := readers[string(id)]
			return ok
		}, func(id string, h http.Header) {
			sub := readers[id].CallAgent(h).ID != ""
			d.Calls.putOwner(id, sub)
			mu.Lock()
			defer mu.Unlock()
			out[id] = sub
		})
	})
	return out, err
}

// mountCosts mounts the cost by model route of spec 070 (shapes.md, "Costs").
func mountCosts(api chi.Router, d Deps) { api.Get("/costs", d.getCosts) }

func (d Deps) getCosts(w http.ResponseWriter, r *http.Request) {
	since, p, ok := rangeQuery(w, r)
	if !ok {
		return
	}
	ctx, cancel := storeCtx(r)
	defer cancel()
	page, err := d.Costs(ctx, CostsQuery{Since: since, Account: p.account, Source: p.source})
	if err != nil {
		writeStoreErr(w, d.whileReading(err))
		return
	}
	writeJSON(w, page)
}
