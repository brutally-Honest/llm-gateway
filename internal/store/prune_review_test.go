package store_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// Cases an adversarial review of the cleanup found (spec 061, research.md D19–D22). Each
// failed before its fix.

// otherWriter opens a second Store on dir (a second writer connection, as another process
// has) and saves one recent exchange every 10 ms until stop closes. It reports the longest
// write and every failed write. opened, if not nil, runs before the first write: opening a
// store repairs an interrupted cleanup, so a test of the repair sets one up only then.
func otherWriter(t *testing.T, dir string, stop <-chan struct{}, opened func()) (wait func() (time.Duration, []error)) {
	t.Helper()
	s2, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	if opened != nil {
		opened()
	}
	var (
		mu      sync.Mutex
		longest time.Duration
		errs    []error
		n       atomic.Int64
		wg      sync.WaitGroup
	)
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			case <-time.After(10 * time.Millisecond):
			}
			id := fmt.Sprintf("live%06d", n.Add(1))
			ex := exchange(id, []byte("req "+id), []byte("res "+id))
			ex.SessionKey, ex.Client = "live", "client-a"
			ex.Start, ex.End = time.Now(), time.Now()
			t0 := time.Now()
			err := s2.SaveExchange(context.Background(), ex)
			d := time.Since(t0)
			mu.Lock()
			longest = max(longest, d)
			if err != nil {
				errs = append(errs, err)
			}
			mu.Unlock()
		}
	}()
	return func() (time.Duration, []error) {
		wg.Wait()
		_ = s2.Close()
		mu.Lock()
		defer mu.Unlock()
		return longest, errs
	}
}

// D24 (was D19): one long-lived session (many calls, each parse naming every message of
// the conversation so far) is marked in one short transaction and deleted a batch at a
// time, so no transaction holds the lock long and a writer in another process never
// fails on its 5-second busy timeout. The session goes whole; capture goes on.
func TestPrune_GiantSessionDeletedCaptureGoesOn(t *testing.T) {
	if os.Getenv("LLMGW_PRUNE_BENCH") == "" {
		t.Skip("large fixture: set LLMGW_PRUNE_BENCH=1 to run (TestPrune_LargeSessionNeverSeenHalfGone covers the rule)")
	}
	steady(t, func() string { return giantRun(t) })
}

// giantRun is one run of the test above. It returns what was wrong with the times it
// measured, or "".
func giantRun(t *testing.T) (slow string) {
	t.Helper()
	dir := t.TempDir()
	s, _ := open(t, dir)
	giantSession(t, dir)
	stop := make(chan struct{})
	wait := otherWriter(t, dir, stop, nil)
	time.Sleep(50 * time.Millisecond)
	res, err := s.Prune(t.Context(), time.Now().Add(-30*24*time.Hour), store.PruneOptions{})
	close(stop)
	longest, errs := wait()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("deleted %d calls; cleanup longest lock %v (%s); other process: longest write %v, %d failed",
		res.Exchanges, res.LongestLock, res.LongestStep, longest, len(errs))
	if len(errs) > 0 {
		t.Errorf("capture lost in the other process: %v", errs[0])
	}
	if res.Sessions != 1 || count(t, rawDB(t, dir), `SELECT COUNT(*) FROM exchanges WHERE session_key = 'giant'`) != 0 {
		t.Errorf("result = %d sessions deleted; want the giant session gone whole", res.Sessions)
	}
	if res.LongestLock > 250*time.Millisecond || longest > time.Second {
		return fmt.Sprintf("longest lock %v (%s), longest write in the other process %v: want short pauses (spec trap 2)",
			res.LongestLock, res.LongestStep, longest)
	}
	return ""
}

// D24, in the gateway's own process (UI button or keep_days): the read-effect writer
// (internal/effects/reads.go) saves with a 5-second context on the store's one pooled
// connection; it must not time out behind the cleanup.
func TestPrune_GiantSessionInProcessEffectWriteKept(t *testing.T) {
	if os.Getenv("LLMGW_PRUNE_BENCH") == "" {
		t.Skip("large fixture: set LLMGW_PRUNE_BENCH=1 to run (TestPrune_LargeSessionNeverSeenHalfGone covers the rule)")
	}
	dir := t.TempDir()
	s, _ := open(t, dir)
	giantSession(t, dir)
	done := make(chan error, 1)
	go func() {
		_, err := s.Prune(context.Background(), time.Now().Add(-30*24*time.Hour), store.PruneOptions{})
		done <- err
	}()
	time.Sleep(300 * time.Millisecond) // into the session transaction
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	e := core.Effect{Kind: core.EffectFileRead, At: time.Now(), Principal: "local", Client: "client-a",
		SessionKey: "live", Root: "/w", Path: "/w/a.txt"}
	t0 := time.Now()
	err := s.SaveEffects(ctx, []core.Effect{e}, nil)
	waited := time.Since(t0)
	if perr := <-done; perr != nil {
		t.Fatal(perr)
	}
	if err != nil {
		t.Errorf("in-process effect write lost after %v behind the cleanup: %v", waited, err)
	}
}

func giantSession(t *testing.T, dir string) {
	t.Helper()
	db := rawDB(t, dir)
	db.SetMaxOpenConns(1)
	old := time.Now().Add(-40 * 24 * time.Hour).UnixNano()
	const calls, perCall, shared = 3000, 300, 5000
	stmts := []string{
		`PRAGMA journal_mode=WAL`,
		`BEGIN`,
		fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i < %d)
		 INSERT INTO content (hash, size, location, data) SELECT printf('%%064d', i), 10, 'inline', zeroblob(10) FROM n`, shared-1),
		fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i < %d)
		 INSERT INTO exchanges (request_id, principal_id, protocol, client, auth, method, path, query,
		  request_headers, response_headers, status, started_at, ended_at, stream, request_truncated,
		  response_truncated, request_incomplete, client_disconnected, upstream_aborted, parse, session_key)
		 SELECT 'g' || i, 'local', 'test', 'client-a', 'api_key', 'POST', '/v1/x', '', '{}', '{}', 200,
		  %d + i, %d + i, 0, 0, 0, 0, 0, 0, 'ok', 'giant' FROM n`, calls-1, old, old),
		fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i < %d),
		  m(j) AS (SELECT 0 UNION ALL SELECT j+1 FROM m WHERE j < %d)
		 INSERT INTO events (request_id, seq, kind, schema_version, principal_id, partial, content_hash, payload)
		 SELECT 'g' || i, j, 'message', 1, 'local', 0, printf('%%064d', (i + j) %% %d), '{"kind":"message"}' FROM n, m`,
			calls-1, perCall-1, shared),
		`INSERT OR IGNORE INTO event_content (hash, request_id) SELECT content_hash, request_id FROM events`,
		// The empty row that marks a call as indexed: without it these calls look like an older
		// gateway's, and the cleanup refuses to run.
		`INSERT OR IGNORE INTO event_content (hash, request_id) SELECT '', request_id FROM exchanges`,
		`COMMIT`,
	}
	for _, q := range stmts {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%.60s: %v", q, err)
		}
	}
	_ = db.Close()
}

// D21: after a cleanup stopped in its content phase, the queue holds many rows: some marked
// trashed, the rest unchecked. The repair (since D34 it reads only the trashed rows and the
// trash files) and then the content phase (the unchecked rows) walk them in short
// transactions, counted in LongestLock, so a writer in another process never waits long.
func TestPrune_RepairInShortTransactions(t *testing.T) {
	steady(t, func() string { return repairRun(t) })
}

// repairRun is one run of the test above. It returns what was wrong with the times it
// measured, or "".
func repairRun(t *testing.T) (slow string) {
	t.Helper()
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	db.SetMaxOpenConns(1)
	// enough unchecked rows that one transaction for all of them is far over the limit below
	const trashed, pending = 10_000, 50_000
	stop := make(chan struct{})
	wait := otherWriter(t, dir, stop, func() {
		for _, q := range []string{
			`PRAGMA journal_mode=WAL`,
			fmt.Sprintf(`WITH RECURSIVE n(i) AS (SELECT 0 UNION ALL SELECT i+1 FROM n WHERE i < %d)
			 INSERT INTO prune_pending (hash, trashed) SELECT printf('%%064d', i), i %% %d = 0 FROM n`, pending-1, pending/trashed),
		} {
			if _, err := db.Exec(q); err != nil {
				t.Fatalf("%.60s: %v", q, err)
			}
		}
	})
	repairs := 0
	s.SetPruneStepForTest(func(step string) error {
		if step == "repair-tx" {
			repairs++
		}
		return nil
	})
	time.Sleep(50 * time.Millisecond)
	t0 := time.Now()
	res, err := s.Prune(t.Context(), time.Now().Add(-30*24*time.Hour), store.PruneOptions{})
	close(stop)
	longest, errs := wait()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("run took %v, %d repair transactions; reported longest lock %v (%s); other process: longest write %v, %d failed",
		time.Since(t0), repairs, res.LongestLock, res.LongestStep, longest, len(errs))
	if len(errs) > 0 {
		t.Errorf("capture lost in the other process: %v", errs[0])
	}
	if repairs < 2 {
		t.Errorf("repair of %d trashed rows ran in %d transactions: want it split", trashed, repairs)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM prune_pending`); n != 0 {
		t.Errorf("%d queued rows left after the run", n)
	}
	if longest > time.Second {
		return fmt.Sprintf("a capture write in the other process waited %v behind the repair transaction, which LongestLock (%v) does not report",
			longest, res.LongestLock)
	}
	if res.LongestLock > 250*time.Millisecond {
		return fmt.Sprintf("%d queued rows took %d transactions, longest lock %v (%s): want short ones",
			pending, res.Batches, res.LongestLock, res.LongestStep)
	}
	return ""
}

// D22: a write that fails after writeBlobs has put its blobs on disk (here a parse whose
// call is gone) leaves blob files with no content row. A cleanup removes them.
func TestPrune_OrphanBlobOfFailedWriteRemoved(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	secret := big(9001)
	err := s.SaveParse(context.Background(), "no-such-call", "local", "ok",
		nil, []core.Content{{Hash: sum(secret), Bytes: secret}})
	if err == nil {
		t.Fatal("fixture: the parse of a missing call was stored")
	}
	if _, err := os.Stat(blobPath(dir, sum(secret))); err != nil {
		t.Fatalf("fixture: no orphan blob (%v)", err)
	}
	defer store.SetOrphanMinAgeForTest(0)()
	// Delete everything there is: a cutoff in the future.
	if _, err := s.Prune(t.Context(), time.Now().Add(time.Hour), store.PruneOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(blobPath(dir, sum(secret))); err == nil {
		t.Errorf("blob file of content no row refers to (no content row at all) survives a cleanup of everything")
	}
}

// D20, upgrade window: step 7 is applied by the first Open of the new binary, which can be
// `gateway prune` while an OLDER gateway started before the upgrade still captures (it
// checks the schema only when it opens). Its parses write no event_content rows, so content
// they name only in payloads would look unused. The cleanup sees such a parse and refuses,
// listing what it names, so nothing a recent call uses is deleted.
func TestPrune_OlderWriterRefused(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	system := []byte(`[{"type":"text","text":"the shared system prompt"}]`)
	h := sum(system)
	// An old session whose parse names the system prompt (written by this binary).
	ex := exchange("old1", []byte("old req"), []byte("old res"))
	ex.SessionKey, ex.Client = "old", "client-a"
	ex.Start, ex.End = time.Now().Add(-40*24*time.Hour), time.Now().Add(-40*24*time.Hour)
	if err := s.SaveExchange(context.Background(), ex); err != nil {
		t.Fatal(err)
	}
	if err := s.SaveParse(context.Background(), "old1", ex.PrincipalID, core.ParseOK,
		[]core.StoredEvent{{Seq: 0, Kind: core.KindRequest, Payload: []byte(`{"kind":"request","system_hash":"` + h + `"}`)}},
		[]core.Content{{Hash: h, Bytes: system}}); err != nil {
		t.Fatal(err)
	}
	// A recent call stored by the older gateway still running: exchange and events as before
	// spec 061, no event_content row.
	ex2 := exchange("new1", []byte("new req"), []byte("new res"))
	ex2.SessionKey, ex2.Client = "new", "client-a"
	ex2.Start, ex2.End = time.Now(), time.Now()
	if err := s.SaveExchange(context.Background(), ex2); err != nil {
		t.Fatal(err)
	}
	db := rawDB(t, dir)
	if _, err := db.Exec(`INSERT INTO events (request_id, seq, kind, schema_version, principal_id, partial, payload)
		VALUES ('new1', 0, 'request', 1, 'local', 0, ?)`, `{"kind":"request","system_hash":"`+h+`"}`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE exchanges SET parse = 'ok' WHERE request_id = 'new1'`); err != nil {
		t.Fatal(err)
	}
	// The cleanup sees a parse with no event_content row at all, and refuses.
	res, err := s.Prune(t.Context(), time.Now().Add(-30*24*time.Hour), store.PruneOptions{})
	if !errors.Is(err, store.ErrOlderWriter) {
		t.Fatalf("Prune = %v, want ErrOlderWriter", err)
	}
	if res.Sessions != 0 || count(t, db, `SELECT COUNT(*) FROM exchanges WHERE request_id = 'old1'`) != 1 {
		t.Errorf("a refused run deleted something: %+v", res)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM content WHERE hash = ?`, h); n != 1 {
		t.Errorf("the system prompt of a call captured today is gone: its parse names it only in its payload")
	}
	// The older gateway is restarted with this version: the next run goes ahead, and the
	// call it stored keeps the prompt, which the refusal listed for it.
	res, err = s.Prune(t.Context(), time.Now().Add(-30*24*time.Hour), store.PruneOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if res.Sessions != 1 {
		t.Errorf("second run deleted %d sessions, want the old one", res.Sessions)
	}
	if n := count(t, db, `SELECT COUNT(*) FROM content WHERE hash = ?`, h); n != 1 {
		t.Errorf("the system prompt today's call names was deleted after the restart")
	}
}
