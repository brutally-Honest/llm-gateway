package store_test

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// longSession writes, with raw SQL, one session 40 days old with calls (headers of hdr
// bytes, as real calls carry), hook events and effects, plus one shared content row.
func longSession(t *testing.T, dir string, calls, hooks, effects, hdr int) {
	t.Helper()
	db := rawDB(t, dir)
	db.SetMaxOpenConns(1)
	old := pruneNow.Add(-40 * 24 * time.Hour).UnixNano()
	h := strings.Repeat("a", 64)
	stmts := []string{
		`PRAGMA journal_mode=WAL`,
		`BEGIN`,
		`INSERT INTO content (hash, size, location, data) VALUES ('` + h + `', 1, 'inline', x'00')`,
		fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i < %d)
		 INSERT INTO exchanges (request_id, principal_id, protocol, client, auth, method, path, query,
		  request_headers, response_headers, status, started_at, ended_at, stream, request_truncated,
		  response_truncated, request_incomplete, client_disconnected, upstream_aborted, session_key)
		 SELECT 'L' || i, 'local', 'test', 'client-a', 'api_key', 'POST', '/v1/x', '',
		  '{"x":["' || hex(randomblob(%d)) || '"]}', '{}', 200, %d + i, %d + i + 1000, 0, 0, 0, 0, 0, 0, 'long' FROM n`,
			calls-1, hdr/2, old, old),
		fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i < %d)
		 INSERT INTO hook_events (seq, principal_id, client, session_key, phase, source_name, tool_name,
		  agent_id, agent_type, payload_hash, received_at)
		 SELECT i, 'local', 'client-a', 'long', 'post_tool', '', 'Bash', '', '', '%s', %d + (i * 7919) %% %d FROM n`,
			hooks-1, h, old, hooks),
		fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i < %d)
		 INSERT INTO effects (principal_id, client, session_key, kind, at, path)
		 SELECT 'local', 'client-a', 'long', 'file_read', %d + i, '/w/f' || i FROM n`, effects-1, old),
		`COMMIT`,
	}
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%.60s: %v", q, err)
		}
	}
	_ = db.Close()
}

func envInt(name string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(name)); err == nil {
		return v
	}
	return def
}

// Attack (perf): one old session with many hook events, effects and calls. Every cleanup
// transaction is meant to stay near the 20 ms budget; the mark transaction reads the
// session's last activity under the write lock (sessionLastSQL: the effects and exchanges
// parts read every row, ended_at is in no index), and each session batch lists hook events
// with ORDER BY id over the received_at range (a sort of every remaining hook row).
func TestPruneAttack_LongSessionLocks(t *testing.T) {
	dir := t.TempDir()
	open(t, dir) // schema
	calls := envInt("ATTACK_CALLS", 1)
	hooks := envInt("ATTACK_HOOKS", 200000)
	effects := envInt("ATTACK_EFFECTS", 1)
	t0 := time.Now()
	longSession(t, dir, calls, hooks, effects, 3000)
	t.Logf("fixture: %d calls, %d hooks, %d effects in %v", calls, hooks, effects, time.Since(t0))
	s, _ := open(t, dir)

	db := rawDB(t, dir)
	for _, q := range []string{
		`SELECT id FROM hook_events WHERE principal_id = 'local' AND client = 'client-a' AND session_key = 'long' AND received_at < 1 ORDER BY id LIMIT 200`,
		`SELECT MAX(MAX(at, COALESCE(ended_at, at))) FROM effects WHERE principal_id = 'local' AND client = 'client-a' AND session_key = 'long'`,
		`SELECT MAX(MAX(started_at, ended_at)) FROM exchanges WHERE principal_id = 'local' AND client = 'client-a' AND session_key = 'long'`,
	} {
		rows, err := db.Query(`EXPLAIN QUERY PLAN ` + q)
		if err != nil {
			t.Fatal(err)
		}
		var plan []string
		for rows.Next() {
			var a, b, c int
			var d string
			_ = rows.Scan(&a, &b, &c, &d)
			plan = append(plan, d)
		}
		_ = rows.Close()
		t.Logf("%.50s…: %s", q, strings.Join(plan, " | "))
	}

	t1 := time.Now()
	res, err := s.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("run %v: %d batches, longest lock %v (%s); exchanges %d hooks %d effects %d",
		time.Since(t1), res.Batches, res.LongestLock, res.LongestStep, res.Exchanges, res.HookEvents, res.Effects)
	if res.LongestLock > 100*time.Millisecond {
		t.Errorf("a cleanup transaction held the write lock for %v (%s): capture waits that long", res.LongestLock, res.LongestStep)
	}
}
