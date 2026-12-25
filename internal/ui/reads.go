package ui

import (
	"context"
	"math"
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
		Accounts: vs.Accounts, OrgLabel: vs.OrgLabel}.withCaches()
}

// SessionsQuery asks for the sessions whose last activity is at or after Since, newest first,
// at most Limit of them. A zero Since is every session.
type SessionsQuery struct {
	Since time.Time
	Limit int
}

// SessionsList is the answer of Sessions: the rows as GET /api/sessions gives them, each with
// its facts read, and how many sessions there are in the range.
type SessionsList struct {
	Since string           `json:"since,omitempty"`
	Items []sessionSummary `json:"items"`
	Total int              `json:"total"`
}

// Sessions lists sessions for a command. Unlike the page's list it waits for every row's
// facts, as a command prints once.
func (d Deps) Sessions(ctx context.Context, q SessionsQuery) (SessionsList, error) {
	const page = 200
	out := SessionsList{Items: []sessionSummary{}}
	since := int64(math.MinInt64)
	if !q.Since.IsZero() {
		since, out.Since = q.Since.UnixNano(), q.Since.Format(time.RFC3339)
	}
	c := d.Reader.WithContext(ctx)
	var rows []store.SessionRow
	var after *store.SessionAfter
	for {
		batch, err := c.SessionPage(after, page)
		if err != nil {
			return SessionsList{}, err
		}
		for _, r := range batch {
			if r.Last < since {
				batch = nil // the rest is older still
				break
			}
			if out.Total++; len(rows) < q.Limit {
				rows = append(rows, r)
			}
			after = afterOfRow(r)
		}
		if len(batch) < page {
			break
		}
	}
	ids := make([]string, len(rows))
	for i, r := range rows {
		ids[i] = sessionID(r)
	}
	items, _, err := d.summarizeRows(ctx, c, ids, rows, d.now())
	if err != nil {
		return SessionsList{}, err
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
