// Package ui serves the web UI: a JSON API and the embedded page, on its own loopback
// listener, behind the Host, Origin and header checks. It only reads the store, except for the
// cleanup route (POST /api/prune, ADR 0028).
package ui

import (
	"context"
	"embed"
	"io/fs"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/keepdays"
	"github.com/brutally-honest/llm-gateway/internal/observability"
	"github.com/brutally-honest/llm-gateway/internal/secretscan"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

//go:embed web
var webFS embed.FS

// Deps is what Handler needs.
type Deps struct {
	// Addr is the address the UI listener is bound to (host:port). Its host:port, and
	// localhost on the same port, are the only Hosts and Origins served.
	Addr string
	Log  *zap.Logger
	// Reader is the read-only store view; nil leaves the store routes unmounted.
	Reader *store.Reader
	// Hub fans commits out to SSE streams; nil leaves the stream routes unmounted.
	Hub *Hub
	// Now is the clock for the active flag; nil is time.Now.
	Now func() time.Time
	// Loc is the zone whose midnights bound the days of the daily totals (spec 051); nil is
	// time.Local. Tests set a fixed zone.
	Loc *time.Location
	// Rules maps a client name to its rules; nil means no side calls and whole prompts.
	Rules map[string]ClientRules
	// Digests memoises session digests; nil gets a fresh cache from Handler and NewHub.
	// The server passes one instance to both.
	Digests *DigestCache
	// Timelines memoises whole-session timeline builds; nil gets a fresh cache from
	// Handler and NewHub. The server passes one instance to both.
	Timelines *TimelineCache
	// Views memoises session views (spec 016); nil gets a fresh memo from Handler and
	// NewHub. The server passes one instance to both.
	Views *ViewCache
	// Unwatched lists a session's folders the file sensor marked too big to watch (spec 052
	// AC21), shown on its session page; nil is none.
	Unwatched func(store.SessionIdent) []string
	// Health reports what capture has lost since start, for /api/health (spec 045); nil
	// is ok with zero counts.
	Health func() observability.Health
	// Calls memoises what each parsed call adds to the day's totals; nil gets a fresh memo
	// from Handler.
	Calls *CallMemo
	// unassigned memoises the unassigned groups answer (spec 060); newRouter sets it.
	unassigned *unassignedMemo
	// prune holds the cleanup routes' tokens and memo (spec 061); newRouter sets it.
	prune *pruneState
	// waitRuns: a read of a range waits until its sessions are read. A command prints once
	// (ReadDeps); the page asks again.
	waitRuns bool
	// AttributionSkew widens each tool call's span when effects are labelled
	// (effects.attribution.skew, spec 015).
	AttributionSkew time.Duration
	// Secrets are the rules for the secret files and values a session page points out (spec
	// 063); nil points out none.
	Secrets *secretscan.Rules
	// Accounts and OrgLabel label a session's account (spec 064); see ViewSettings.
	Accounts map[string]string
	OrgLabel func(protocol string, response http.Header) string
	// Ctx is the server's lifetime: digest and timeline builds started by a request run
	// on it, so they finish after the request times out. Nil is context.Background.
	Ctx context.Context
	// Disk is the on-disk view cache (spec 030); nil is none: every entry is built on
	// demand and kept in memory only. The server passes one instance to Handler and NewHub.
	Disk *DiskCache
	// Metrics is the gateway's own metrics (spec 021): /metrics, the UI's request counts
	// and view build times. Nil is metrics off.
	Metrics *observability.Metrics
	// UncapturedRuns is the file the client's shell function appends to when a run misses
	// the gateway (spec 051 #24), from the -uncaptured-runs flag; "" means not known, and
	// /api/uncaptured says so.
	UncapturedRuns string
	// Pruner runs cleanups by age (spec 061, ADR 0028); nil leaves the cleanup routes
	// unmounted. The server passes the one it also gives the schedule.
	Pruner *Pruner
	// Keep is how long data is kept (spec 075); nil, or no Pruner, leaves its routes unmounted.
	Keep *keepdays.Setting
}

// ClientRules is the client-specific knowledge the UI needs, implemented by a client
// profile so this package stays client-agnostic.
type ClientRules interface {
	// IsSideCall reports whether a request's user message texts mark a side call.
	IsSideCall(userTexts []string) bool
	// StripReminders removes injected reminder blocks from a prompt.
	StripReminders(text string) string
	// SplitReminders returns a prompt as the text the user wrote and its reminder
	// blocks, each whole and in order.
	SplitReminders(text string) (body string, reminders []string)
	// TitleOf extracts a generated title from a response; false when unusable.
	TitleOf(responseText string) (string, bool)
	// IsAgentTool reports whether a tool name spawns a sub-agent.
	IsAgentTool(name string) bool
}

// Handler returns the UI router.
func Handler(d Deps) http.Handler { return newRouter(d) }

// allowedHosts is the host:port set the UI answers to (D8): the three loopback forms on
// the bound port, plus the listen host itself when it is a loopback literal.
func allowedHosts(addr string) map[string]bool {
	set := map[string]bool{}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return set
	}
	for _, h := range []string{"127.0.0.1", "localhost", "::1"} {
		set[strings.ToLower(net.JoinHostPort(h, port))] = true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
		set[strings.ToLower(net.JoinHostPort(host, port))] = true
	}
	return set
}

// withCaches is d with an empty cache for each one it was not given.
func (d Deps) withCaches() Deps {
	if d.Digests == nil {
		d.Digests = newDigestCacheCtx(d.Ctx, d.Log, digestCacheSize).WithDisk(d.Disk)
	}
	if d.Timelines == nil {
		d.Timelines = newTimelineCache(d.Ctx, d.Log, timelineCacheSessions, timelineCacheBytes)
	}
	if d.Views == nil {
		d.Views = NewViewCache()
	}
	if d.Calls == nil {
		d.Calls = NewCallMemo()
	}
	if d.unassigned == nil {
		d.unassigned = &unassignedMemo{}
	}
	if d.prune == nil {
		d.prune = newPruneState()
	}
	return d
}

// newRouter builds the router; extra mounts are for tests and later routes.
func newRouter(d Deps, extra ...func(chi.Router)) chi.Router {
	d = d.withCaches()
	log := d.Log
	if log == nil {
		log = zap.NewNop()
	}
	hosts := allowedHosts(d.Addr)
	r := chi.NewRouter()
	r.Use(observability.RequestMetrics(d.Metrics, observability.ListenerUI),
		securityHeaders, recoverer(log), hostCheck(hosts), originCheck(hosts), getOnly)
	if d.Metrics != nil {
		// Behind the host and origin checks, like every UI route (spec 021 AC1).
		r.Get("/metrics", d.Metrics.Handler().ServeHTTP)
	}
	r.Route("/api", func(api chi.Router) {
		born := time.Now()
		api.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
			h := observability.HealthOf(observability.Loss{}, born)
			if d.Health != nil {
				h = d.Health()
			}
			// One flat object: "ok" says the UI is serving, the rest is capture health.
			writeJSON(w, struct {
				OK bool `json:"ok"`
				observability.Health
			}{true, h})
		})
		mountUncaptured(api, d)
		mountClients(api, d)
		if d.Reader != nil {
			mountSessions(api, d)
			mountToday(api, d)
			mountExchanges(api, d)
			mountEffects(api, d)
			mountView(api, d)
			mountExport(api, d)
			mountFiles(api, d)
			mountTools(api, d)
			mountCosts(api, d)
			mountTime(api, d)
		}
		mountPrune(api, d)
		mountKeep(api, d)
		if d.Hub != nil {
			mountStreams(api, d)
		}
		for _, m := range extra {
			m(api)
		}
		api.NotFound(func(w http.ResponseWriter, _ *http.Request) {
			writeErr(w, http.StatusNotFound, "not_found", "no such route")
		})
	})
	sub, err := fs.Sub(webFS, "web")
	if err != nil {
		panic(err) // the embed directive guarantees web/
	}
	files := http.FileServerFS(sub)
	r.Get("/*", files.ServeHTTP)
	return r
}
