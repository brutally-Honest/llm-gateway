package ui

import (
	"context"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// ErrNoSession is returned by SessionView for an id that names no stored session, whether
// it does not parse or parses to a session with neither exchanges nor hook events.
var ErrNoSession = errNoSession

// SessionView builds the view the session page shows, for the session id the UI puts in
// its address and in /api/sessions/{id}/view, from a store reader (spec 051 #26). It is the
// same build the handler runs, minus the memos: the full timeline build, then the session
// view, so a CLI export and the page agree. It reads the store only and keeps nothing.
// incomplete is true when some stored content the view refers to could not be read (a blob
// that is missing, unavailable or failed to read), so the view shows less than the store
// holds.
func SessionView(ctx context.Context, r *store.Reader, rules map[string]ClientRules, skew time.Duration, id string) (v timeline.View, incomplete bool, err error) {
	return sessionViewAt(ctx, r, rules, skew, id, time.Now())
}

// sessionViewAt is SessionView with the clock that decides whether the session is active.
func sessionViewAt(ctx context.Context, r *store.Reader, rules map[string]ClientRules, skew time.Duration, id string, now time.Time) (timeline.View, bool, error) {
	principal, client, key, ok := parseSessionID(id)
	if !ok {
		return timeline.View{}, false, ErrNoSession
	}
	who := sessIdent{principal, client, key}
	ident := store.SessionIdent{Principal: principal, Client: client, Key: key}
	c := r.WithContext(ctx)
	vers, err := c.SessionVersions([]store.SessionIdent{ident})
	if err != nil {
		return timeline.View{}, false, err
	}
	if v := vers[ident]; v.ExCount == 0 && v.HookCount == 0 {
		return timeline.View{}, false, ErrNoSession
	}
	bs, err := buildSession(c, who, rules[client], entryCut)
	if err != nil {
		return timeline.View{}, false, err
	}
	hooks, err := c.HookEvents(principal, client, key)
	if err != nil {
		return timeline.View{}, false, err
	}
	active := isActive(lastActivity(bs, hooks), endOnlyHooks(bs, hooks), now)
	vd := viewDeps{rules: rules, skew: skew}
	v, degraded, partial, err := vd.sessionViewPartial(c, who, bs, hooks, active, "")
	return v, degraded || partial, err
}
