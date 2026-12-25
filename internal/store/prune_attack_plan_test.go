package store

import (
	"context"
	"strings"
	"testing"

	"go.uber.org/zap"
)

// Attack (perf): the hidden-row predicates must not turn an index search into a scan. Each
// reader query below, as the reader builds it, is planned with and without the predicate;
// a SCAN of a session table appearing only with it is a regression.
func TestPruneAttack_HiddenPredicateKeepsIndexSearches(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	ctx := context.Background()
	// A mark, so the planner cannot assume prune_marks is empty, and some stats.
	if _, err := s.db.ExecContext(ctx, `INSERT INTO prune_marks VALUES ('local', 'c', 'k', 1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.ExecContext(ctx, `ANALYZE`); err != nil {
		t.Fatal(err)
	}
	type q struct{ name, with, without string }
	ex := liveExchange("exchanges")
	queries := []q{
		{"SessionExchanges", `SELECT request_id FROM exchanges WHERE ` + ex + ` AND principal_id = ? AND client = ? AND session_key = ? ORDER BY started_at, request_id`,
			`SELECT request_id FROM exchanges WHERE principal_id = ? AND client = ? AND session_key = ? ORDER BY started_at, request_id`},
		{"Exchange", `SELECT request_id FROM exchanges WHERE request_id = ? AND ` + ex, `SELECT request_id FROM exchanges WHERE request_id = ?`},
		{"UngroupedPage", `SELECT request_id FROM exchanges WHERE ` + ex + ` AND session_key IS NULL ORDER BY started_at DESC, request_id LIMIT 50`,
			`SELECT request_id FROM exchanges WHERE session_key IS NULL ORDER BY started_at DESC, request_id LIMIT 50`},
		{"ExchangeStubsSince", exchangeStubsSinceSQL, `SELECT request_id FROM exchanges WHERE started_at >= ? ORDER BY started_at, request_id`},
		{"Last", `SELECT request_id FROM exchanges WHERE ` + ex + ` ORDER BY started_at DESC, rowid DESC LIMIT 1`,
			`SELECT request_id FROM exchanges ORDER BY started_at DESC, rowid DESC LIMIT 1`},
		{"HookEvents", `SELECT id FROM hook_events WHERE principal_id = ? AND client = ? AND session_key = ? AND ` + liveHook("hook_events") + ` ORDER BY received_at, seq, id`,
			`SELECT id FROM hook_events WHERE principal_id = ? AND client = ? AND session_key = ? ORDER BY received_at, seq, id`},
		{"ListEffects", effectSelect + ` WHERE e.principal_id = ? AND e.client = ? AND e.session_key = ? AND e.id > ? AND ` + liveEffectE + ` ORDER BY e.id LIMIT 10`,
			effectSelect + ` WHERE e.principal_id = ? AND e.client = ? AND e.session_key = ? AND e.id > ? ORDER BY e.id LIMIT 10`},
		{"HookSessionsSince", `SELECT DISTINCT principal_id, client, session_key FROM hook_events WHERE session_key IS NOT NULL AND session_key != '' AND received_at >= ? AND ` + liveHook("hook_events"),
			`SELECT DISTINCT principal_id, client, session_key FROM hook_events WHERE session_key IS NOT NULL AND session_key != '' AND received_at >= ?`},
		{"EffectTotalsSince", `SELECT COUNT(*) FROM effects WHERE session_key IS NOT NULL AND at >= ? AND ` + liveEffect("effects"),
			`SELECT COUNT(*) FROM effects WHERE session_key IS NOT NULL AND at >= ?`},
		{"CallEvents", callEventsSQL, `SELECT seq FROM events ev WHERE ev.request_id = ? AND ev.kind IN ('request', 'usage') ORDER BY ev.seq`},
		{"ToolHooksSince", toolHooksSinceSQL, `SELECT id FROM hook_events WHERE received_at >= ?`},
		{"CallSessionsSince", callSessionsSinceSQL, `SELECT DISTINCT principal_id, client, session_key FROM exchanges WHERE started_at >= ? AND session_key IS NOT NULL`},
		{"CallEventsBetween", callEventsBetweenSQL, `SELECT ev.seq FROM exchanges e CROSS JOIN events ev ON ev.request_id = e.request_id AND ev.seq IN (
			(SELECT a.seq FROM events a WHERE a.request_id = e.request_id AND a.kind = 'request' ORDER BY a.seq LIMIT 1),
			(SELECT b.seq FROM events b WHERE b.request_id = e.request_id AND b.kind = 'usage' ORDER BY b.seq DESC LIMIT 1)) WHERE e.started_at >= ? AND e.started_at < ?`},
		{"EachRequestHeader", headersBetweenSQL, `SELECT request_id FROM exchanges WHERE started_at >= ? AND started_at < ?`},
		{"CapturedTools", capturedToolsSQL, `SELECT ev.seq FROM exchanges e JOIN events ev ON ev.request_id = e.request_id
			WHERE e.principal_id = ? AND e.client = ? AND e.session_key = ? AND ev.kind IN ('tool_call', 'tool_result')`},
		{"HookedSessions", hookedSessionsSQL(2), `WITH s(p, c, k) AS (VALUES (?, ?, ?), (?, ?, ?)) SELECT p FROM s WHERE EXISTS (
			SELECT 1 FROM hook_events h WHERE h.principal_id = s.p AND h.client = s.c AND h.session_key = s.k)`},
	}
	plan := func(sql string) string {
		n := strings.Count(sql, "?")
		args := make([]any, n)
		for i := range args {
			args[i] = "x"
		}
		rows, err := s.db.QueryContext(ctx, `EXPLAIN QUERY PLAN `+sql, args...)
		if err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		defer func() { _ = rows.Close() }()
		var out []string
		for rows.Next() {
			var a, b, c int
			var d string
			if err := rows.Scan(&a, &b, &c, &d); err != nil {
				t.Fatal(err)
			}
			out = append(out, d)
		}
		return strings.Join(out, " | ")
	}
	for _, x := range queries {
		w, wo := plan(x.with), plan(x.without)
		for _, tbl := range []string{"exchanges", "hook_events", "effects", "events"} {
			scan := "SCAN " + tbl
			if strings.Contains(w, scan) && !strings.Contains(wo, scan) {
				t.Errorf("%s: the hidden-row predicate turns a search into a scan of %s:\n with:    %s\n without: %s", x.name, tbl, w, wo)
			}
		}
		t.Logf("%s: %s", x.name, w)
	}
}
