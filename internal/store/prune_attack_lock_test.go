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

// longestLock builds one old session of hooks hook events and effects effects in a fresh
// store, cleans it up and returns the run's longest lock.
func longestLock(t *testing.T, calls, hooks, effects int) store.PruneResult {
	t.Helper()
	dir := t.TempDir()
	open(t, dir) // schema
	longSession(t, dir, calls, hooks, effects, 3000)
	s, _ := open(t, dir)
	res, err := s.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.HookEvents != hooks || res.Effects != effects || res.Exchanges != calls {
		t.Fatalf("deleted %d calls, %d hooks, %d effects; want %d, %d, %d", res.Exchanges, res.HookEvents, res.Effects,
			calls, hooks, effects)
	}
	return res
}

// Found by the review (D31): each batch of a hidden session's hook events listed them by
// id, sorting every remaining row, so a batch's lock grew with the session (215 ms a batch
// at 200,000 hook events). A batch must cost the same however many rows are left: the
// longest lock on a session 25 times larger stays within a small factor, whatever the load
// on the machine (both runs share it). ATTACK_HOOKS sets the larger size.
func TestPrune_HiddenSessionBatchesDoNotGrowWithIt(t *testing.T) {
	big := envInt("ATTACK_HOOKS", 50000)
	small := longestLock(t, 1, big/25, 1)
	large := longestLock(t, 1, big, 1)
	t.Logf("longest lock: %v (%s) at %d hook events, %v (%s) at %d, in %d batches", small.LongestLock, small.LongestStep,
		big/25, large.LongestLock, large.LongestStep, big, large.Batches)
	if large.LongestLock > 4*small.LongestLock+20*time.Millisecond {
		t.Errorf("the longest lock grew with the session: %v at %d hook events, %v at %d", small.LongestLock, big/25,
			large.LongestLock, big)
	}
}
