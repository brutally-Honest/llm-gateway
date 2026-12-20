package ui

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// benchUnassigned is the unassigned-connection count of spec 060's measurement.
const benchUnassigned = 10000

// seedBenchUnassigned stores benchUnassigned connections linked to no session: nine in ten
// to the harness's own host, the rest spread over 40 other host:port pairs.
func seedBenchUnassigned(b *testing.B, s *store.Store) {
	b.Helper()
	const batch = 500
	for start := 0; start < benchUnassigned; start += batch {
		effs := make([]core.Effect, 0, batch)
		for i := start; i < start+batch; i++ {
			host, port := "harness.example", 443
			if i%10 == 0 {
				host, port = fmt.Sprintf("site%02d.example", i%40), 443+i%3
			}
			at := baseTime.Add(time.Duration(i) * time.Second)
			effs = append(effs, core.Effect{Kind: core.EffectNetConn, At: at, EndedAt: at.Add(time.Second),
				Principal: core.PrincipalLocal, Client: "unknown", Host: host, Port: port, Via: "connect",
				Outcome: core.NetOK, BytesUp: 100, BytesDown: 2000})
		}
		if err := s.SaveEffects(b.Context(), effs, nil); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkUnassigned10k measures, over a store with 500 sessions and 10,000 unassigned
// connections, the sessions list's first page, the list's unassigned section and the full
// unassigned page as the browser loads them. It is spec 060's before/after measurement
// (research.md), not a behaviour test.
func BenchmarkUnassigned10k(b *testing.B) {
	dir := b.TempDir()
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	seedBenchSessions(b, s)
	seedBenchUnassigned(b, s)
	r, err := store.OpenReader(dir)
	if err != nil {
		b.Fatal(err)
	}
	defer func() { _ = r.Close() }()
	h := Handler(Deps{Addr: addr, Reader: r, Rules: map[string]ClientRules{"cc": attrTestRules{}},
		Digests: newDigestCache(1000), Now: func() time.Time { return baseTime.Add(time.Hour) }})
	get := func(path string) int {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest("GET", "http://"+addr+path, nil))
		if rec.Code != http.StatusOK {
			b.Fatalf("%s = %d %s", path, rec.Code, rec.Body.String())
		}
		return rec.Body.Len()
	}
	run := func(name string, paths ...string) {
		b.Run(name, func(b *testing.B) {
			for _, p := range paths {
				get(p) // warm the digest cache and the page cache
			}
			b.ReportAllocs()
			b.ResetTimer()
			bytes := 0
			for range b.N {
				bytes = 0
				for _, p := range paths {
					bytes += get(p)
				}
			}
			b.ReportMetric(float64(bytes), "resp-bytes")
		})
	}
	run("sessions-list", "/api/sessions?limit=50")
	for _, c := range unassignedBenchCases {
		run(c.name, c.paths...)
	}
}

// unassignedBenchCases are the requests the browser makes for the list's unassigned section
// and for the full unassigned page: before spec 060 (rows, kept as "-rows" since the route
// still answers them) and after (groups, plus the file effects on the page; an expanded
// group adds one request for its rows, measured as "group-rows").
var unassignedBenchCases = []struct {
	name  string
	paths []string
}{
	{"section-rows", []string{"/api/effects/unassigned?limit=10"}},
	{"page-rows", []string{"/api/effects/unassigned?limit=5000", "/api/effects/unassigned?after=5000&limit=5000",
		"/api/effects/unassigned?after=10000&limit=5000"}},
	{"section", []string{"/api/effects/unassigned/groups"}},
	{"page", []string{"/api/effects/unassigned/groups", "/api/effects/unassigned?kind=file&limit=5000"}},
	{"group-rows", []string{"/api/effects/unassigned?host=harness.example&port=443&limit=200"}},
}
