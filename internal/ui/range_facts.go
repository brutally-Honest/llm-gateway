package ui

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// What a range's numbers take from its sessions' memos: whose account each is, and where the time
// of its turns went (074). The memos of a month do not fit the digest cache, so these few fields
// of each are kept beside it, for every session whose memo was built or read from disk since the
// start.

const (
	// factsMax bounds the sessions whose facts are kept, some hundred bytes each; a month holds
	// far fewer. Past it they start over, which costs one slow read.
	factsMax = 50_000
	// factsFresh is how long the facts of a session that has gone on since still stand. A session
	// under way changes faster than it can be read, so its numbers may be this much behind; one
	// last read longer ago is read again before its range is answered.
	factsFresh = 20 * time.Second
	// versionBatch is how many sessions' versions one statement reads.
	versionBatch = 500
)

// factsWait is how long a request waits for the sessions it asked for. It is short, because the
// page asks again by itself and a browser has few connections. A var, so tests can change it.
var factsWait = time.Second

// unreadable is the answer when a session of the range, named by its key, cannot be read, or not
// all of it: a sum without it would be wrong and would not say so.
type unreadable struct{ key string }

func (e unreadable) Error() string {
	return "session " + e.key + " of this range could not be read, so the range cannot be added up"
}

// turnTime is when a turn started and where its time went. The three parts add up to its clock:
// model is the time at least one model call ran, tools the time a tool ran and no model call did,
// waiting the rest.
type turnTime struct {
	start                 int64 // unix nanoseconds
	model, tools, waiting int64 // milliseconds
}

// turnTimesOf are the times of a view's turns; a turn that only hooks know has none.
func turnTimesOf(v timeline.View) []turnTime {
	var out []turnTime
	for _, t := range v.Turns {
		if t.StartNS > 0 {
			out = append(out, turnTime{start: t.StartNS, model: t.ModelMS, tools: t.ToolOnlyMS, waiting: t.WaitMS})
		}
	}
	return out
}

// sessionFacts is one session's part. It is never changed after it is kept.
type sessionFacts struct {
	ver     store.Version
	read    time.Time // when the memo it comes from was read
	failed  bool      // the memo could not be read, or a content it needs could not
	account timeline.Account
	turns   []turnTime
}

// stands reports whether the facts still answer for a session now at ver. That it could not be read
// stands for a moment only: then it is tried again.
func (f sessionFacts) stands(ver store.Version, now time.Time) bool {
	if f.ver.Gen != ver.Gen {
		return false // from before a cleanup
	}
	return !f.failed && f.ver == ver || now.Sub(f.read) < factsFresh
}

// factsFrom are the facts of a memo just read.
func factsFrom(e *digestEntry) sessionFacts {
	return sessionFacts{ver: e.ver, read: time.Now(), failed: e.memo.degraded,
		account: e.memo.row.account, turns: e.memo.row.turns}
}

// keepFactsLocked keeps f, unless something newer or better is there: a failed read does not take
// the place of facts that stand. c.mu is held.
func (c *DigestCache) keepFactsLocked(id store.SessionIdent, f sessionFacts) {
	old, known := c.facts[id]
	if f.ver.Gen < c.minGen || known && (versionAfter(old.ver, f.ver) || f.failed && !old.failed && old.stands(f.ver, f.read)) {
		return
	}
	if c.facts == nil || !known && len(c.facts) >= factsMax {
		c.facts = map[store.SessionIdent]sessionFacts{}
	}
	c.facts[id] = f
}

// failFacts notes that a session could not be read at ver.
func (c *DigestCache) failFacts(id store.SessionIdent, ver store.Version) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.keepFactsLocked(id, sessionFacts{ver: ver, read: time.Now(), failed: true})
}

// factsOf returns the session's facts when they stand at ver, and whether they are at ver.
func (c *DigestCache) factsOf(id store.SessionIdent, ver store.Version) (f sessionFacts, current, ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok = c.facts[id]
	if !ok || !f.stands(ver, time.Now()) {
		return sessionFacts{}, false, false
	}
	return f, !f.failed && f.ver == ver, true
}

// rangeFacts are the facts of every session with anything since a time (unix ns). The sessions not read
// yet, or not since they went on, are read in the background, after the list's own and before the
// background pass. It waits for them a moment, a command until all are there, and answers
// errReading when some are still missing: never with a part of them.
func (d Deps) rangeFacts(ctx context.Context, c *store.CtxReader, since int64) (map[store.SessionIdent]sessionFacts, error) {
	rows, err := c.SessionsSince(since)
	if err != nil {
		return nil, err
	}
	vers := make(map[store.SessionIdent]store.Version, len(rows))
	for batch := range slices.Chunk(rows, versionBatch) {
		ids := make([]store.SessionIdent, len(batch))
		for i, r := range batch {
			ids[i] = sessionIdent(r)
		}
		vs, err := c.SessionVersions(ids)
		if err != nil {
			return nil, err
		}
		for id, v := range vs {
			vers[id] = v
		}
	}
	out := make(map[store.SessionIdent]sessionFacts, len(rows))
	missing := map[store.SessionIdent]*digestRun{}
	tick := d.Digests.newListTick()
	for pos, row := range rows {
		id := sessionIdent(row)
		f, current, ok := d.Digests.factsOf(id, vers[id])
		if ok {
			out[id] = f
		}
		if current || f.failed {
			continue // a failed one is tried again once it no longer stands
		}
		r := d.Digests.queue(id, vers[id], gatePrio{class: classRange, tick: tick, pos: pos}, d.digestCompute(row, vers[id]))
		if !ok {
			missing[id] = r
		}
	}
	if len(missing) > 0 && !d.waitRuns {
		wait, cancel := context.WithTimeout(ctx, factsWait)
		defer cancel()
		ctx = wait
	}
	for id, r := range missing {
		select {
		case <-r.done:
			switch {
			case errors.Is(r.err, errStopped), errors.Is(r.err, context.Canceled):
				return nil, errReading // the gateway is stopping
			case r.err != nil:
				return nil, unreadable{id.Key}
			}
			out[id] = factsFrom(r.res)
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, errReading
			}
			return nil, ctx.Err()
		}
	}
	for id, f := range out {
		if f.failed {
			return nil, unreadable{id.Key}
		}
	}
	return out, nil
}

// sessionSet says whether a range's numbers count a session; nil counts everything, what is tied
// to no session included.
type sessionSet func(store.SessionIdent) bool

// has reports whether the set counts what is tied to id, whose Key is "" for no session.
func (s sessionSet) has(id store.SessionIdent) bool { return s == nil || id.Key != "" && s(id) }

// Picked narrows a read to the sessions of one account, of one source, or both; the zero value is
// every one, what is tied to no session included.
type picked struct{ account, source string }

// SourceTerminal is the source a read takes for the sessions that ran in a terminal; the store
// keeps no row for them. The other one is core.SourceApp.
const SourceTerminal = "terminal"

// inPicked is the set of the sessions with anything since a time (unix ns) that p takes; nil when p
// takes everything. Only an account needs the sessions themselves.
func (d Deps) inPicked(ctx context.Context, c *store.CtxReader, since int64, p picked) (sessionSet, error) {
	if p == (picked{}) {
		return nil, nil
	}
	var facts map[store.SessionIdent]sessionFacts
	if p.account != "" {
		var err error
		if facts, err = d.rangeFacts(ctx, c, since); err != nil {
			return nil, err
		}
	}
	return d.pickedSet(c, facts, p)
}

// pickedSet is the set p takes, given the facts of the range's sessions, which only an account
// reads. Both picks are by the words GET /api/sessions takes. A session has one account at a time,
// the one its memo says, and one source, so it is counted once, and the two sources add up to all
// sessions.
func (d Deps) pickedSet(c *store.CtxReader, facts map[store.SessionIdent]sessionFacts, p picked) (sessionSet, error) {
	if p == (picked{}) {
		return nil, nil
	}
	var sources map[store.SessionIdent]store.SessionSource
	if p.source != "" {
		var err error
		if sources, err = c.SessionSources(); err != nil {
			return nil, err
		}
	}
	return func(id store.SessionIdent) bool {
		if p.source != "" && (sources[id].Source == core.SourceApp) != (p.source == core.SourceApp) {
			return false
		}
		if p.account == "" {
			return true
		}
		f, ok := facts[id]
		return ok && f.account.Named(d.Accounts).Is(p.account)
	}, nil
}

// stubsIn are the exchanges of the sessions in s.
func stubsIn(exs []store.ExchangeStub, s sessionSet) []store.ExchangeStub {
	if s == nil {
		return exs
	}
	var out []store.ExchangeStub
	for _, ex := range exs {
		if s.has(store.SessionIdent{Principal: ex.PrincipalID, Client: ex.Client, Key: ex.SessionKey}) {
			out = append(out, ex)
		}
	}
	return out
}

// rangeQuery reads a range read's since and picks; with ok false the answer is written.
func rangeQuery(w http.ResponseWriter, r *http.Request) (since time.Time, p picked, ok bool) {
	since, err := ParseSince(r.URL.Query().Get("since"))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", "since must be "+err.Error())
		return time.Time{}, picked{}, false
	}
	p, ok = pickedQuery(w, r)
	return since, p, ok
}

// pickedQuery reads the account and the source a read is narrowed to; with ok false the answer is
// written.
func pickedQuery(w http.ResponseWriter, r *http.Request) (p picked, ok bool) {
	p.account = strings.TrimSpace(r.URL.Query().Get("account"))
	if bad := CheckAccount(p.account); p.account != "" && bad != "" {
		writeErr(w, http.StatusBadRequest, "bad_request", "account "+bad)
		return picked{}, false
	}
	p.source = strings.TrimSpace(r.URL.Query().Get("source"))
	if bad := CheckSource(p.source); p.source != "" && bad != "" {
		writeErr(w, http.StatusBadRequest, "bad_request", "source "+bad)
		return picked{}, false
	}
	return p, true
}

// CheckSource says what is wrong with a picked source, "" for nothing.
func CheckSource(v string) string {
	if v == SourceTerminal || v == core.SourceApp {
		return ""
	}
	return "must be terminal or app"
}

// CheckAccount says what is wrong with the name or folder of a picked account, "" for nothing.
func CheckAccount(v string) string {
	switch {
	case strings.TrimSpace(v) == "":
		return "must not be empty"
	case len(v) > maxAccountLen:
		return "must be at most 4096 bytes"
	}
	return ""
}
