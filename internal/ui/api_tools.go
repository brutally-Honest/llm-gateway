package ui

import (
	"cmp"
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// ToolStat is one tool's numbers. The times are nil when no call has a known time, and for a
// tool that spawns a subagent, whose span is not tool time.
type ToolStat struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Calls     int    `json:"calls"`
	Failed    int    `json:"failed"`
	Timed     int    `json:"timed"`
	Approx    int    `json:"approx"` // timed from the gap between the hooks
	MedianMS  *int64 `json:"median_ms"`
	LongestMS *int64 `json:"longest_ms"`
	TotalMS   *int64 `json:"total_ms"`
}

// ToolsQuery asks for the tool stats since a time, of every session or of those of one
// account, one source, or both.
type ToolsQuery struct {
	Since   time.Time
	Account string
	Source  string
}

// ToolsPage is the tool stats of a range (GET /api/tools).
type ToolsPage struct {
	Since                string     `json:"since"`
	Sessions             int        `json:"sessions"`
	SessionsWithoutHooks int        `json:"sessions_without_hooks"`
	Items                []ToolStat `json:"items"`
}

// AgentTools is the tool stats of one agent of a session; the main agent's ID is "".
type AgentTools struct {
	ID    string     `json:"id"`
	Name  string     `json:"name"`
	Items []ToolStat `json:"items"`
}

// SessionToolsPage is one session's tool stats (GET /api/sessions/{id}/tools). The agents
// add up to Items.
type SessionToolsPage struct {
	SessionID string       `json:"session_id"`
	HasHooks  bool         `json:"has_hooks"`
	Items     []ToolStat   `json:"items"`
	Agents    []AgentTools `json:"agents"`
}

// toolRun is one tool call as the stats count it.
type toolRun struct {
	id, client, name, agent string
	failed, approx          bool
	ms                      *int64 // nil: the time is not known
}

// Tools is the tool stats of every session since q.Since, or of one account's. It reads hook rows
// and the list of sessions with calls; only an account needs the sessions themselves.
func (d Deps) Tools(ctx context.Context, q ToolsQuery) (ToolsPage, error) {
	c := d.Reader.WithContext(ctx)
	hooks, err := c.ToolHooksSince(q.Since.UnixNano())
	if err != nil {
		return ToolsPage{}, err
	}
	called, err := c.CallSessionsSince(q.Since.UnixNano())
	if err != nil {
		return ToolsPage{}, err
	}
	in, err := d.inPicked(ctx, c, q.Since.UnixNano(), picked{q.Account, q.Source})
	if err != nil {
		return ToolsPage{}, err
	}
	if in != nil {
		hooks = slices.DeleteFunc(hooks, func(h store.ToolHook) bool {
			return !in.has(store.SessionIdent{Principal: h.PrincipalID, Client: h.Client, Key: h.SessionKey})
		})
		called = slices.DeleteFunc(called, func(id store.SessionIdent) bool { return !in.has(id) })
	}
	hooked := map[store.SessionIdent]bool{}
	for _, h := range hooks {
		if h.SessionKey != "" {
			hooked[store.SessionIdent{Principal: h.PrincipalID, Client: h.Client, Key: h.SessionKey}] = true
		}
	}
	out := ToolsPage{Since: sinceText(q.Since), Sessions: len(hooked), Items: d.toolStats(runsOfHooks(hooks))}
	var quiet []store.SessionIdent // sessions with calls but no hook event in the range
	for _, id := range called {
		if !hooked[id] {
			quiet = append(quiet, id)
		}
	}
	// one whose hooks all came before the range does have hooks
	earlier, err := c.HookedSessions(quiet)
	if err != nil {
		return ToolsPage{}, err
	}
	out.Sessions += len(quiet)
	out.SessionsWithoutHooks = len(quiet) - len(earlier)
	return out, nil
}

// SessionTools is one session's tool stats, split by agent: from its hook rows, or, when it
// has none, from the tool calls its exchanges hold, which have no times. An id that names no
// session is ErrNoSession.
func (d Deps) SessionTools(ctx context.Context, id string) (SessionToolsPage, error) {
	principal, client, key, ok := parseSessionID(id)
	if !ok {
		return SessionToolsPage{}, ErrNoSession
	}
	ident := store.SessionIdent{Principal: principal, Client: client, Key: key}
	c := d.Reader.WithContext(ctx)
	vers, err := c.SessionVersions([]store.SessionIdent{ident})
	if err != nil {
		return SessionToolsPage{}, err
	}
	if v := vers[ident]; v.ExCount == 0 && v.HookCount == 0 {
		return SessionToolsPage{}, ErrNoSession
	}
	rows, err := c.HookEvents(principal, client, key)
	if err != nil {
		return SessionToolsPage{}, err
	}
	var runs []toolRun
	if len(rows) > 0 {
		hooks := make([]store.ToolHook, len(rows))
		for i, h := range rows {
			hooks[i] = store.ToolHook{PrincipalID: h.PrincipalID, Client: h.Client, SessionKey: h.SessionKey,
				ToolUseID: h.ToolUseID, Phase: h.Phase, ToolName: h.ToolName, AgentID: h.AgentID,
				ReceivedAt: h.ReceivedAt, DurationMS: h.DurationMS}
		}
		runs = runsOfHooks(hooks)
	} else if runs, err = d.capturedRuns(c, ident); err != nil {
		return SessionToolsPage{}, err
	}
	// whose a call is, and that agent's name, is what the session's view says
	v, err := d.cachedView(ctx, sessIdent{principal, client, key}, false)
	if err != nil {
		return SessionToolsPage{}, err
	}
	out := SessionToolsPage{SessionID: id, HasHooks: len(rows) > 0, Items: d.toolStats(runs)}
	order, names := []string{""}, map[string]string{"": "Main agent"}
	for _, a := range v.Agents {
		order = append(order, a.ID)
		names[a.ID] = a.Name
	}
	owners := v.ToolAgents()
	byAgent := map[string][]toolRun{}
	for _, r := range runs {
		if o, ok := owners[r.id]; ok {
			r.agent = o.ID
		}
		if _, ok := names[r.agent]; !ok { // a call newer than the view
			order = append(order, r.agent)
			names[r.agent] = "Subagent " + r.agent[:min(4, len(r.agent))]
		}
		byAgent[r.agent] = append(byAgent[r.agent], r)
	}
	for _, a := range order {
		if a == "" || len(byAgent[a]) > 0 {
			out.Agents = append(out.Agents, AgentTools{ID: a, Name: names[a], Items: d.toolStats(byAgent[a])})
		}
	}
	return out, nil
}

// runsOfHooks makes one call of the hook events of one tool use id of a session, however
// often they were delivered, in the order each id first appears. An event without a tool
// use id is no call of its own. The time is the one the post hook reports; without it, the
// gap between the first pre and the first post hook.
func runsOfHooks(hooks []store.ToolHook) []toolRun {
	type key struct{ principal, client, session, call string }
	type seen struct {
		run                  toolRun
		pre, post, durAt     int64 // receive times; 0: none
		reported             *int64
		postSeen, failedSeen bool
	}
	at := map[key]int{}
	var all []*seen
	for _, h := range hooks {
		if h.ToolUseID == "" {
			continue
		}
		k := key{h.PrincipalID, h.Client, h.SessionKey, h.ToolUseID}
		i, ok := at[k]
		if !ok {
			i = len(all)
			at[k] = i
			all = append(all, &seen{run: toolRun{id: h.ToolUseID, client: h.Client}})
		}
		s := all[i]
		if s.run.name == "" {
			s.run.name = h.ToolName
		}
		if s.run.agent == "" {
			s.run.agent = h.AgentID
		}
		switch core.HarnessPhase(h.Phase) {
		case core.PhasePreTool:
			if s.pre == 0 || h.ReceivedAt < s.pre {
				s.pre = h.ReceivedAt
			}
		case core.PhasePostTool, core.PhasePostToolFailed:
			s.failedSeen = s.failedSeen || core.HarnessPhase(h.Phase) == core.PhasePostToolFailed
			if !s.postSeen || h.ReceivedAt < s.post {
				s.post, s.postSeen = h.ReceivedAt, true
			}
			if h.DurationMS != nil && (s.reported == nil || h.ReceivedAt < s.durAt) {
				s.reported, s.durAt = h.DurationMS, h.ReceivedAt
			}
		}
	}
	out := make([]toolRun, len(all))
	for i, s := range all {
		r := s.run
		r.failed = s.failedSeen
		switch {
		case s.reported != nil:
			r.ms = s.reported
		case s.pre != 0 && s.postSeen && s.post >= s.pre:
			ms := (s.post - s.pre) / int64(time.Millisecond)
			r.ms, r.approx = &ms, true
		}
		out[i] = r
	}
	return out
}

// capturedRuns is the calls of a session without hooks.
func (d Deps) capturedRuns(c *store.CtxReader, id store.SessionIdent) ([]toolRun, error) {
	tools, err := c.CapturedTools(id)
	if err != nil {
		return nil, err
	}
	out := make([]toolRun, len(tools))
	for i, t := range tools {
		out[i] = toolRun{id: t.ID, client: id.Client, name: t.Name, failed: t.Failed}
	}
	return out, nil
}

// toolKind is what a tool does, by its name alone, as the client's rules say it.
func (d Deps) toolKind(client, name string) core.ToolKind {
	rules := d.Rules[client]
	kind := core.ToolOther
	if s, ok := rules.(core.ToolSummarizer); ok {
		kind = s.SummarizeTool(name, nil, "").Kind
	}
	if kind == core.ToolOther && rules != nil && rules.IsAgentTool(name) {
		kind = core.ToolAgent
	}
	return kind
}

// toolStats groups calls by tool name: most calls first, then name. Never nil.
func (d Deps) toolStats(runs []toolRun) []ToolStat {
	type group struct {
		stat  ToolStat
		times []int64
	}
	by := map[string]*group{}
	for _, r := range runs {
		g := by[r.name]
		if g == nil {
			g = &group{stat: ToolStat{Name: r.name, Kind: string(core.ToolOther)}}
			by[r.name] = g
		}
		// a name two clients use takes the kind of the one that knows it
		if g.stat.Kind == string(core.ToolOther) {
			g.stat.Kind = string(d.toolKind(r.client, r.name))
		}
		g.stat.Calls++
		if r.failed {
			g.stat.Failed++
		}
		if r.ms == nil {
			continue
		}
		if rules := d.Rules[r.client]; rules != nil && rules.IsAgentTool(r.name) {
			continue
		}
		g.times = append(g.times, *r.ms)
		if r.approx {
			g.stat.Approx++
		}
	}
	out := make([]ToolStat, 0, len(by))
	for _, g := range by {
		if n := len(g.times); n > 0 {
			slices.Sort(g.times)
			var total int64
			for _, t := range g.times {
				total += t
			}
			median := (g.times[(n-1)/2] + g.times[n/2]) / 2
			longest := g.times[n-1]
			g.stat.Timed, g.stat.MedianMS, g.stat.LongestMS, g.stat.TotalMS = n, &median, &longest, &total
		}
		out = append(out, g.stat)
	}
	slices.SortFunc(out, func(a, b ToolStat) int {
		return cmp.Or(cmp.Compare(b.Calls, a.Calls), cmp.Compare(a.Name, b.Name))
	})
	return out
}

// mountTools mounts the tool stats routes of spec 070 (shapes.md, "Tools").
func mountTools(api chi.Router, d Deps) {
	api.Get("/tools", d.getTools)
	api.Get("/sessions/{id}/tools", d.getSessionTools)
}

func (d Deps) getTools(w http.ResponseWriter, r *http.Request) {
	since, p, ok := rangeQuery(w, r)
	if !ok {
		return
	}
	ctx, cancel := storeCtx(r)
	defer cancel()
	page, err := d.Tools(ctx, ToolsQuery{Since: since, Account: p.account, Source: p.source})
	if err != nil {
		writeStoreErr(w, d.whileReading(err))
		return
	}
	writeJSON(w, page)
}

func (d Deps) getSessionTools(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := storeCtx(r)
	defer cancel()
	page, err := d.SessionTools(ctx, chi.URLParam(r, "id"))
	if errors.Is(err, ErrNoSession) {
		writeErr(w, http.StatusNotFound, "not_found", "no such session")
		return
	}
	if err != nil {
		writeStoreErr(w, err)
		return
	}
	writeJSON(w, page)
}
