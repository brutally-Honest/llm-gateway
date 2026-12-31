package ui

import (
	"context"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
)

// TimeQuery asks where the time of the turns since a time went, in every session or in those of
// one account, one source, or both.
type TimeQuery struct {
	Since   time.Time
	Account string
	Source  string
}

// TimePage is where the time inside a range's turns went (GET /api/time). It counts the turns that
// started in the range, over all sessions: turns of two sessions at once count each, so ClockMS
// can be more than the range is long. ModelMS, ToolsMS and WaitingMS add up to ClockMS.
type TimePage struct {
	Since     string `json:"since"`
	Sessions  int    `json:"sessions"` // with a turn in the range
	Turns     int    `json:"turns"`
	ClockMS   int64  `json:"clock_ms"`
	ModelMS   int64  `json:"model_ms"`   // at least one model call ran
	ToolsMS   int64  `json:"tools_ms"`   // a tool ran and no model call did
	WaitingMS int64  `json:"waiting_ms"` // neither: approvals, hooks, the client's own work
}

// Time adds up the turns the sessions' memos hold. The parts are the ones the session page shows
// for each turn, but for tool time beside a model call, which counts as the model's here.
func (d Deps) Time(ctx context.Context, q TimeQuery) (TimePage, error) {
	since := q.Since.UnixNano()
	c := d.Reader.WithContext(ctx)
	facts, err := d.rangeFacts(ctx, c, since)
	if err != nil {
		return TimePage{}, err
	}
	in, err := d.pickedSet(c, facts, picked{q.Account, q.Source})
	if err != nil {
		return TimePage{}, err
	}
	out := TimePage{Since: sinceText(q.Since)}
	for id, f := range facts {
		if !in.has(id) {
			continue
		}
		before := out.Turns
		for _, t := range f.turns {
			if t.start < since {
				continue
			}
			out.Turns++
			out.ModelMS += t.model
			out.ToolsMS += t.tools
			out.WaitingMS += t.waiting
		}
		if out.Turns > before {
			out.Sessions++
		}
	}
	out.ClockMS = out.ModelMS + out.ToolsMS + out.WaitingMS
	return out, nil
}

func mountTime(api chi.Router, d Deps) { api.Get("/time", d.getTime) }

func (d Deps) getTime(w http.ResponseWriter, r *http.Request) {
	since, p, ok := rangeQuery(w, r)
	if !ok {
		return
	}
	ctx, cancel := storeCtx(r)
	defer cancel()
	page, err := d.Time(ctx, TimeQuery{Since: since, Account: p.account, Source: p.source})
	if err != nil {
		writeStoreErr(w, d.whileReading(err))
		return
	}
	writeJSON(w, page)
}
