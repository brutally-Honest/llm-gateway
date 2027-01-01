package store_test

import (
	"fmt"
	"os"
	"slices"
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

// typicalLock builds one old session in a fresh store, cleans it up and returns how long the
// slowest kind of transaction typically held the write lock: the median of 101 transactions
// of one step in a row (of all, when there are fewer), the slowest such stretch of the run.
// Neighbours do the same work, so a stall of the machine, which makes some of them long, does not
// move the median. A short stretch does not do: a large session has a thousand of them and a small
// one three, so the slowest one of the large session is the machine's worst moment (spec 078 D25).
func typicalLock(t *testing.T, calls, hooks, effects int) (lock time.Duration, step string, res store.PruneResult) {
	t.Helper()
	const stretch = 101
	dir := t.TempDir()
	open(t, dir) // schema
	longSession(t, dir, calls, hooks, effects, 3000)
	s, _ := open(t, dir)
	held := map[string][]time.Duration{}
	var begin time.Time
	s.SetPruneStepForTest(func(name string) error {
		if strings.HasSuffix(name, "-begin") {
			begin = time.Now()
		} else if tx, ok := strings.CutSuffix(name, "-commit"); ok {
			held[tx] = append(held[tx], time.Since(begin))
		}
		return nil
	})
	res, err := s.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.HookEvents != hooks || res.Effects != effects || res.Exchanges != calls {
		t.Fatalf("deleted %d calls, %d hooks, %d effects; want %d, %d, %d", res.Exchanges, res.HookEvents, res.Effects,
			calls, hooks, effects)
	}
	for tx, times := range held {
		for i := 0; i == 0 || i+stretch <= len(times); i++ {
			row := slices.Sorted(slices.Values(times[i:min(i+stretch, len(times))]))
			if m := row[len(row)/2]; m > lock {
				lock, step = m, tx
			}
		}
	}
	return lock, step, res
}

// steady runs try until it finds no problem, three times at most, and fails with the last
// one. Locks are timed on the wall clock, so a slow moment of the machine fails a run now and
// then; a defect fails every run.
func steady(t *testing.T, try func() (problem string)) {
	t.Helper()
	const tries = 3
	for i := 1; ; i++ {
		problem := try()
		if problem == "" {
			return
		}
		if i == tries {
			t.Errorf("on each of %d runs; the last: %s", tries, problem)
			return
		}
		t.Logf("run %d: %s; trying again in case the machine stalled", i, problem)
	}
}

// Found by the review (D31): each batch of a hidden session's hook events listed them by
// id, sorting every remaining row, so a batch's lock grew with the session (215 ms a batch
// at 200,000 hook events). A batch must cost the same however many rows are left: on a
// session 100 times larger the typical lock stays within a small factor. The larger size is
// the one of the review: with SQLite outside the race detector the defect holds the lock 80 ms
// there, twice the limit, and at 50,000 hook events it stays below it. The pauses between
// batches do not change a lock's length, so they are off. ATTACK_HOOKS sets the larger size.
func TestPrune_HiddenSessionBatchesDoNotGrowWithIt(t *testing.T) {
	defer store.SetPrunePauseForTest(0, 0)()
	const few = 2000
	big := envInt("ATTACK_HOOKS", 200_000)
	steady(t, func() string {
		small, smallStep, _ := typicalLock(t, 1, few, 1)
		large, largeStep, res := typicalLock(t, 1, big, 1)
		t.Logf("typical lock: %v (%s) at %d hook events, %v (%s) at %d, in %d batches (longest %v)", small, smallStep,
			few, large, largeStep, big, res.Batches, res.LongestLock)
		if large <= 4*small+20*time.Millisecond {
			return ""
		}
		return fmt.Sprintf("the lock grew with the session: %v at %d hook events, %v at %d", small, few, large, big)
	})
}
