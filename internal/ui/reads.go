package ui

import (
	"context"
	"errors"
	"math"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// ReadDeps is the Deps a read-only command builds to call what the API routes call (spec 070,
// "Commands"): the same reader, client rules and settings, with empty caches and no sensor,
// stream or cleanup. Each new read is one exported method on Deps that takes a context and a
// query and returns the documented shape; its route and its command both call that method.
func ReadDeps(ctx context.Context, r *store.Reader, vs ViewSettings) Deps {
	return Deps{Ctx: ctx, Reader: r, Rules: vs.Rules, AttributionSkew: vs.Skew, Secrets: vs.Secrets,
		Accounts: vs.Accounts, OrgLabel: vs.OrgLabel, waitRuns: true}.withCaches()
}

// ParseSince reads the RFC 3339 time a range starts at. A time the store cannot compare,
// outside the years 1678 to 2261, is refused like any other bad value.
func ParseSince(v string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339, v)
	if err != nil {
		return time.Time{}, errors.New("an RFC 3339 time")
	}
	if y := t.UTC().Year(); y < 1678 || y > 2261 {
		return time.Time{}, errors.New("an RFC 3339 time in the years 1678 to 2261")
	}
	return t, nil
}

// sinceText is a range's start as every answer prints it.
func sinceText(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

// MaxSessions is the most sessions Sessions returns; the facts of that many fit its cache.
const MaxSessions = 500

// SessionsQuery asks for the sessions whose last activity is at or after Since, newest first,
// at most Limit of them, and never more than MaxSessions; with Account, only that account's, and
// with Source (terminal or app), only that source's.
type SessionsQuery struct {
	Since   time.Time
	Limit   int
	Account string
	Source  string
}

// SessionsList is the answer of Sessions: the rows as GET /api/sessions gives them, and how
// many sessions there are in the range.
type SessionsList struct {
	Since string           `json:"since"`
	Items []sessionSummary `json:"items"`
	Total int              `json:"total"`
}

// Sessions lists sessions for a command. A command prints once, so unlike the page's list it
// builds every row's facts first; a row still pending in the answer is one whose facts
// cannot be read.
func (d Deps) Sessions(ctx context.Context, q SessionsQuery) (SessionsList, error) {
	c, now := d.Reader.WithContext(ctx), d.now()
	rows, err := c.SessionPage(nil, math.MaxInt32) // one statement, so one state of the store
	if err != nil {
		return SessionsList{}, err
	}
	since := q.Since.UnixNano()
	rows = rows[:sort.Search(len(rows), func(i int) bool { return rows[i].Last < since })]
	in, err := d.inPicked(ctx, c, since, picked{q.Account, q.Source})
	if err != nil {
		return SessionsList{}, err
	}
	if in != nil {
		rows = slices.DeleteFunc(rows, func(r store.SessionRow) bool { return !in.has(sessionIdent(r)) })
	}
	out := SessionsList{Since: sinceText(q.Since), Total: len(rows), Items: []sessionSummary{}}
	rows = rows[:min(len(rows), max(q.Limit, 0), MaxSessions)]
	ids, idents := make([]string, len(rows)), make([]store.SessionIdent, len(rows))
	for i, r := range rows {
		ids[i], idents[i] = sessionID(r), sessionIdent(r)
	}
	vers, err := c.SessionVersions(idents)
	if err != nil {
		return SessionsList{}, err
	}
	var wg sync.WaitGroup
	slots := make(chan struct{}, gateSlots)
	for i, r := range rows {
		slots <- struct{}{}
		wg.Go(func() {
			defer func() { <-slots }()
			// a failed build leaves its row pending, as in the page's list
			_, _ = d.Digests.latest(ctx, idents[i], vers[idents[i]], d.digestCompute(r, vers[idents[i]]))
		})
	}
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return SessionsList{}, err
	}
	items, _, err := d.summarizeRowsNoWait(ctx, c, ids, rows, now, d.newListRank())
	if err != nil {
		return SessionsList{}, err
	}
	for i := range items { // this output lists the models by name
		slices.SortFunc(items[i].Models, timeline.CompareModels)
	}
	out.Items = append(out.Items, items...)
	return out, nil
}

// View is the session view the page shows for a session id; ErrNoSession for an id that
// names none.
func (d Deps) View(ctx context.Context, id string) (timeline.View, error) {
	v, _, err := sessionViewAt(ctx, d.Reader, d.viewSettings(), id, d.now())
	return v, err
}
