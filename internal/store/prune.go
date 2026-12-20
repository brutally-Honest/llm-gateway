package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"go.uber.org/zap"
)

// Cleanup by age (spec 061). A session goes whole, by its last activity, in one
// transaction; calls, hook events and effects with no session go by their own time. The
// hashes the deleted rows referred to are queued in prune_pending in that same transaction,
// and a later transaction removes each content row (and moves its blob file to a trash
// name) only if nothing still refers to it. Work is planned on a read-only connection and
// done in short write transactions, so capture keeps its writer connection; every check
// that decides a deletion is made again inside the deleting transaction, under the write
// lock.

// MaxPruneDays is the largest age a cleanup accepts, in days.
const MaxPruneDays = 36500

// ErrPruneRunning is returned when this store already runs a cleanup.
var ErrPruneRunning = errors.New("a cleanup is already running")

// ErrOlderWriter: a parse was stored without the rows that list the content it names, so a
// gateway older than this store's schema still writes to it. A cleanup then could delete
// content that gateway's new calls name, so it refuses until that gateway is restarted.
var ErrOlderWriter = errors.New("an older gateway is still writing to this store: restart the gateway with this version, then run the cleanup again")

// olderWriterSQL finds parsed calls with no event_content row at all, not even the empty
// marker every parse by this version writes.
const olderWriterSQL = `SELECT DISTINCT ev.request_id FROM events ev
	WHERE NOT EXISTS (SELECT 1 FROM event_content ec WHERE ec.request_id = ev.request_id) LIMIT 500`

// backfillEventContentSQL lists the hashes call ?1's payloads name, as step 7 does.
const backfillEventContentSQL = `INSERT OR IGNORE INTO event_content (hash, request_id)
	SELECT j.value, e.request_id FROM (SELECT request_id, payload FROM events WHERE request_id = ?1 AND json_valid(payload)) e,
		json_tree(e.payload) j
	WHERE j.type = 'text' AND length(j.value) = 64 AND j.value NOT GLOB '*[^0-9a-f]*'
	UNION SELECT content_hash, request_id FROM events WHERE request_id = ?1 AND content_hash IS NOT NULL
	UNION SELECT '', ?1`

// checkOlderWriter refuses the run when an older binary has written parses since step 7.
// It lists what those parses name first, so once that gateway is restarted the next run
// goes ahead.
func (s *Store) checkOlderWriter(ctx context.Context, res *PruneResult) error {
	db, err := s.openRead()
	if err != nil {
		return err
	}
	var ids []string
	rows, err := db.QueryContext(ctx, olderWriterSQL)
	if err == nil {
		for rows.Next() {
			var id string
			if err = rows.Scan(&id); err != nil {
				break
			}
			ids = append(ids, id)
		}
		if err == nil {
			err = rows.Err()
		}
		_ = rows.Close()
	}
	_ = db.Close()
	if err != nil {
		return fmt.Errorf("store %s: cleanup: %w", s.path, err)
	}
	if len(ids) == 0 {
		return nil
	}
	held, err := s.pruneTx(ctx, "backfill", func(c pruneConn) error {
		for _, id := range ids {
			if _, err := c.ExecContext(ctx, backfillEventContentSQL, id); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	res.Batches++
	if held > res.LongestLock {
		res.LongestLock, res.LongestStep = held, "backfill"
	}
	return ErrOlderWriter
}

// The batch sizes and the pause between transactions; vars so tests can change them.
var (
	// pruneSessionRows is the most exchange, hook event and effect rows one session
	// transaction deletes after its first session; a session larger than it goes alone.
	pruneSessionRows = 2000
	// pruneLooseBatch is the most calls, hook events or effects with no session one
	// transaction deletes.
	pruneLooseBatch = 200
	// pruneContentBatch is the most content hashes one transaction checks and removes.
	pruneContentBatch = 500
	// pruneMinYield is the least time the write lock is left free between two cleanup
	// transactions. The pause is at least as long as the transaction before it (capped at
	// pruneMaxYield), so the cleanup holds the lock at most half the time and a writer
	// in another process, sleeping in SQLite's busy handler, finds it free.
	pruneMinYield = 5 * time.Millisecond
	pruneMaxYield = 250 * time.Millisecond
	// pruneTxBudget is how long one session or content transaction keeps adding work: it
	// stops at the first session or hash past it (at least one always runs), so the batch
	// sizes above are upper bounds and a slow disk gets smaller transactions, not longer
	// pauses for capture.
	pruneTxBudget = 20 * time.Millisecond
	// pruneSessionMaxWeight is the most rows (events, their event_content rows, calls,
	// hook events, effects) one session may have and still be deleted while capture runs.
	// A session is deleted in one transaction, never in part, at about 4 µs a row; past
	// this the lock would be held for about a second, a large share of the 5-second wait
	// a writer gets. Such a session stays and is reported (D19).
	pruneSessionMaxWeight = 250_000
)

// sessionWeightSQL counts the rows one session's delete would remove; each part runs on
// an index.
const sessionWeightSQL = `SELECT
	(SELECT COUNT(*) FROM events ev JOIN exchanges e ON ev.request_id = e.request_id
		WHERE e.principal_id = ?1 AND e.client = ?2 AND e.session_key = ?3) +
	(SELECT COUNT(*) FROM event_content ec JOIN exchanges e ON ec.request_id = e.request_id
		WHERE e.principal_id = ?1 AND e.client = ?2 AND e.session_key = ?3) +
	(SELECT COUNT(*) FROM exchanges WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3) +
	(SELECT COUNT(*) FROM hook_events WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3) +
	(SELECT COUNT(*) FROM effects WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3)`

type querier interface {
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
}

// heavySessions lists the sessions q selects (principal, client, key) that are over
// pruneSessionMaxWeight.
func heavySessions(ctx context.Context, c *sql.Conn, q string) ([]SessionIdent, error) {
	rows, err := c.QueryContext(ctx, q)
	if err != nil {
		return nil, err
	}
	var ids []SessionIdent
	for rows.Next() {
		var id SessionIdent
		if err := rows.Scan(&id.Principal, &id.Client, &id.Key); err != nil {
			_ = rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return nil, err
	}
	var big []SessionIdent
	for _, id := range ids {
		heavy, err := tooLarge(ctx, c, id)
		if err != nil {
			return nil, err
		}
		if heavy {
			big = append(big, id)
		}
	}
	return big, nil
}

// tooLarge reports whether session id is over pruneSessionMaxWeight.
func tooLarge(ctx context.Context, q querier, id SessionIdent) (bool, error) {
	var n int
	if err := q.QueryRowContext(ctx, sessionWeightSQL, id.Principal, id.Client, id.Key).Scan(&n); err != nil {
		return false, err
	}
	return n > pruneSessionMaxWeight, nil
}

const pruneGenerationSQL = `SELECT generation FROM prune_state WHERE id = 1`

// PruneGeneration reads the store's prune generation: it moves on every cleanup
// transaction that deleted something.
func (c *CtxReader) PruneGeneration() (int64, error) {
	var g int64
	if err := c.q().QueryRowContext(c.ctx, pruneGenerationSQL).Scan(&g); err != nil {
		return 0, fmt.Errorf("store %s: prune generation: %w", c.r.path, err)
	}
	return g, nil
}

// PruneCutoff is the cutoff of a cleanup of everything older than days whole days at now:
// now minus days × 24 hours. days must be 1 to MaxPruneDays.
func PruneCutoff(now time.Time, days int) (time.Time, error) {
	if days < 1 || days > MaxPruneDays {
		return time.Time{}, fmt.Errorf("days must be a whole number from 1 to %d, not %d", MaxPruneDays, days)
	}
	return now.Add(-time.Duration(days) * 24 * time.Hour), nil
}

// PrunePlan is what a cleanup at Cutoff would delete, read without the write lock. The
// byte counts are estimates: the content that only the deleted rows refer to, blob files
// by their size on disk and inline content by its length. The rows' own bytes are not
// counted.
type PrunePlan struct {
	Cutoff      time.Time
	Sessions    int
	Exchanges   int // in those sessions, and with no session
	HookEvents  int
	Effects     int
	BlobFiles   int
	BlobBytes   int64 // given back to the disk
	InlineBytes int64 // freed inside the database, for reuse
	Pending     int   // content an interrupted cleanup left to remove
	TooLarge    int   // old sessions too large to delete while capture runs: they stay
}

// PruneResult is what a cleanup deleted.
type PruneResult struct {
	Cutoff      time.Time
	Sessions    int
	Exchanges   int
	HookEvents  int
	Effects     int
	Snapshots   int
	Contents    int   // content rows removed
	BlobFiles   int   // blob files removed
	BlobBytes   int64 // their size on disk: given back to the disk
	InlineBytes int64 // inline content removed: freed inside the database
	FreeBytes   int64 // free space inside the database after the run, reused by new captures
	Batches     int   // write transactions
	LongestLock time.Duration
	LongestStep string // the kind of transaction that held it: repair, session, loose or content
	TooLarge    int    // old sessions left because deleting one would hold the lock too long
	Duration    time.Duration
}

// PruneOptions are a cleanup's callbacks.
type PruneOptions struct {
	// Deleted, when set, is called after each committed transaction with the sessions it
	// deleted, so the caller can remove what it keeps about them (the view cache).
	Deleted func([]SessionIdent)
}

// pruneSession is a session the plan found older than the cutoff, with its row counts.
type pruneSession struct {
	id   SessionIdent
	rows int
}

// planSessionsSQL lists every session whose last activity is before ?1, with how many
// exchanges, hook events and effects it holds. A session known only from snapshot rows
// has no activity and is listed.
const planSessionsSQL = `SELECT principal_id, client, session_key, SUM(ex), SUM(hk), SUM(ef) FROM (
	SELECT principal_id, client, session_key, COUNT(*) AS ex, 0 AS hk, 0 AS ef,
		MAX(MAX(started_at, ended_at)) AS last
	FROM exchanges WHERE session_key IS NOT NULL GROUP BY principal_id, client, session_key
	UNION ALL
	SELECT principal_id, client, session_key, 0, COUNT(*), 0, MAX(received_at)
	FROM hook_events WHERE session_key IS NOT NULL GROUP BY principal_id, client, session_key
	UNION ALL
	SELECT principal_id, client, session_key, 0, 0, COUNT(*), MAX(MAX(at, COALESCE(ended_at, at)))
	FROM effects WHERE session_key IS NOT NULL GROUP BY principal_id, client, session_key
	UNION ALL
	SELECT principal_id, client, session_key, 0, 0, 0, NULL
	FROM effect_snapshots GROUP BY principal_id, client, session_key
) GROUP BY principal_id, client, session_key
HAVING COALESCE(MAX(last), 0) < ?1
ORDER BY COALESCE(MAX(last), 0), principal_id, client, session_key`

// The rows with no session that are older than ?1, each by its own time.
const (
	looseExchangesWhere = `started_at < ?1 AND session_key IS NULL AND ended_at < ?1`
	looseHooksWhere     = `session_key IS NULL AND received_at < ?1`
	looseEffectsWhere   = `session_key IS NULL AND at < ?1 AND COALESCE(ended_at, at) < ?1`
)

// sessionLastSQL is one session's last activity, NULL when it has no exchange, hook event
// or effect. Each part runs on the table's session index.
const sessionLastSQL = `SELECT MAX(x) FROM (
	SELECT MAX(MAX(started_at, ended_at)) AS x FROM exchanges WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3
	UNION ALL SELECT MAX(received_at) FROM hook_events WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3
	UNION ALL SELECT MAX(MAX(at, COALESCE(ended_at, at))) FROM effects WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3)`

// queueSessionSQL queues every hash one session's rows refer to. A hash already queued
// and marked trashed was stored again since (its row was gone, so a writer re-inserted it)
// and now has a reference again: it goes back to unchecked.
const queueSessionSQL = `INSERT INTO prune_pending (hash) SELECT h FROM (
	SELECT request_body AS h FROM exchanges WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3
	UNION SELECT response_body FROM exchanges WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3
	UNION SELECT ev.content_hash FROM events ev JOIN exchanges e ON ev.request_id = e.request_id
		WHERE e.principal_id = ?1 AND e.client = ?2 AND e.session_key = ?3
	UNION SELECT ec.hash FROM event_content ec JOIN exchanges e ON ec.request_id = e.request_id
		WHERE e.principal_id = ?1 AND e.client = ?2 AND e.session_key = ?3
	UNION SELECT input_hash FROM hook_events WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3
	UNION SELECT payload_hash FROM hook_events WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3
	UNION SELECT after_hash FROM effects WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3
	UNION SELECT before_hash FROM effects WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3
	UNION SELECT copy_hash FROM effect_snapshots WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3
) WHERE h IS NOT NULL AND h <> '' ON CONFLICT (hash) DO UPDATE SET trashed = 0`

// referencedSQL reports whether any row still refers to hash ?1. Every part is an index
// lookup (events_content and the step-7 indexes).
const referencedSQL = `SELECT EXISTS (SELECT 1 FROM exchanges WHERE request_body = ?1)
	OR EXISTS (SELECT 1 FROM exchanges WHERE response_body = ?1)
	OR EXISTS (SELECT 1 FROM events WHERE content_hash = ?1)
	OR EXISTS (SELECT 1 FROM event_content WHERE hash = ?1)
	OR EXISTS (SELECT 1 FROM hook_events WHERE input_hash = ?1)
	OR EXISTS (SELECT 1 FROM hook_events WHERE payload_hash = ?1)
	OR EXISTS (SELECT 1 FROM effects WHERE after_hash = ?1)
	OR EXISTS (SELECT 1 FROM effects WHERE before_hash = ?1)
	OR EXISTS (SELECT 1 FROM effect_snapshots WHERE copy_hash = ?1)`

// trashPath is where a blob waits between its content transaction and its unlink.
func (s *Store) trashPath(hash string) string { return s.blobPath(hash) + ".del" }

// pruneConn is one held writer connection, inside BEGIN IMMEDIATE.
type pruneConn struct {
	*sql.Conn
	undo *[]func() // run, newest first, when the transaction does not commit
}

// onRollback registers fn to run if the transaction rolls back: a file moved inside it is
// moved back, so a rolled-back row never points at a blob left under its trash name.
func (c pruneConn) onRollback(fn func()) { *c.undo = append(*c.undo, fn) }

// step runs a test hook; an error stops the run there, as a crash would.
func (s *Store) step(name string) error {
	if s.pruneStep == nil {
		return nil
	}
	return s.pruneStep(name)
}

// pruneTx runs fn in one write transaction (BEGIN IMMEDIATE, so the lock is held from
// the start and every read in fn sees the latest commit) with secure_delete on, and
// returns how long the lock was held. Without the store's connection pool limit lifted,
// this holds the store's only writer connection, so capture in this process waits on the
// pool, not on SQLite's busy timeout.
func (s *Store) pruneTx(ctx context.Context, name string, fn func(c pruneConn) error) (held time.Duration, err error) {
	if err := s.checkFile(); err != nil {
		return 0, err
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return 0, fmt.Errorf("store %s: cleanup: %w", s.path, err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(ctx, "PRAGMA secure_delete = ON"); err != nil {
		return 0, fmt.Errorf("store %s: cleanup: %w", s.path, err)
	}
	defer func() { _, _ = conn.ExecContext(context.Background(), "PRAGMA secure_delete = OFF") }()
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return 0, fmt.Errorf("store %s: cleanup: begin: %w", s.path, err)
	}
	start := time.Now()
	committed := false
	var undo []func()
	defer func() {
		if !committed {
			// Files first, while the write lock is still held, so no writer looks between.
			for i := len(undo) - 1; i >= 0; i-- {
				undo[i]()
			}
			_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		}
		held = time.Since(start)
	}()
	if err := fn(pruneConn{Conn: conn, undo: &undo}); err != nil {
		return 0, fmt.Errorf("store %s: cleanup: %w", s.path, err)
	}
	if err := s.step(name + "-tx"); err != nil {
		return 0, err
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return 0, fmt.Errorf("store %s: cleanup: commit: %w", s.path, err)
	}
	committed = true
	return 0, nil
}

// openRead opens a read-only connection pool on the store's file, for planning.
func (s *Store) openRead() (*sql.DB, error) {
	db, err := sql.Open("sqlite", readerDSN(s.path))
	if err != nil {
		return nil, fmt.Errorf("store %s: %w", s.path, err)
	}
	db.SetMaxOpenConns(1)
	return db, nil
}

// PlanPrune reports what a cleanup at cutoff would delete. It reads on its own read-only
// connection and never takes the write lock.
func (s *Store) PlanPrune(ctx context.Context, cutoff time.Time) (PrunePlan, error) {
	p := PrunePlan{Cutoff: cutoff}
	db, err := s.openRead()
	if err != nil {
		return p, err
	}
	defer func() { _ = db.Close() }()
	conn, err := db.Conn(ctx)
	if err != nil {
		return p, fmt.Errorf("store %s: plan: %w", s.path, err)
	}
	defer func() { _ = conn.Close() }()
	fail := func(err error) (PrunePlan, error) {
		return PrunePlan{Cutoff: cutoff}, fmt.Errorf("store %s: plan: %w", s.path, err)
	}
	// Temp tables live in the connection's own temp database, so a read-only main
	// database is fine. One read transaction gives one state of the store.
	for _, q := range []string{
		`CREATE TEMP TABLE IF NOT EXISTS plan_cand (p TEXT, c TEXT, k TEXT, PRIMARY KEY (p, c, k)) WITHOUT ROWID`,
		`CREATE TEMP TABLE IF NOT EXISTS plan_refs (h TEXT PRIMARY KEY, n INTEGER NOT NULL) WITHOUT ROWID`,
		`DELETE FROM temp.plan_cand`, `DELETE FROM temp.plan_refs`,
		`BEGIN`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			return fail(err)
		}
	}
	defer func() { _, _ = conn.ExecContext(context.Background(), "ROLLBACK") }()
	at := cutoff.UnixNano()
	if _, err := conn.ExecContext(ctx, `INSERT INTO temp.plan_cand (p, c, k)
		SELECT principal_id, client, session_key FROM (`+planSessionsSQL+`)`, at); err != nil {
		return fail(err)
	}
	big, err := heavySessions(ctx, conn, `SELECT p, c, k FROM temp.plan_cand`)
	if err != nil {
		return fail(err)
	}
	for _, id := range big {
		if _, err := conn.ExecContext(ctx, `DELETE FROM temp.plan_cand WHERE p = ? AND c = ? AND k = ?`,
			id.Principal, id.Client, id.Key); err != nil {
			return fail(err)
		}
	}
	p.TooLarge = len(big)
	const join = `JOIN temp.plan_cand pc ON t.principal_id = pc.p AND t.client = pc.c AND t.session_key = pc.k`
	counts := []struct {
		q  string
		to *int
	}{
		{`SELECT COUNT(*) FROM temp.plan_cand`, &p.Sessions},
		{`SELECT (SELECT COUNT(*) FROM exchanges t ` + join + `) + (SELECT COUNT(*) FROM exchanges WHERE ` + looseExchangesWhere + `)`, &p.Exchanges},
		{`SELECT (SELECT COUNT(*) FROM hook_events t ` + join + `) + (SELECT COUNT(*) FROM hook_events WHERE ` + looseHooksWhere + `)`, &p.HookEvents},
		{`SELECT (SELECT COUNT(*) FROM effects t ` + join + `) + (SELECT COUNT(*) FROM effects WHERE ` + looseEffectsWhere + `)`, &p.Effects},
		{`SELECT COUNT(*) FROM prune_pending`, &p.Pending},
	}
	for _, c := range counts {
		if err := conn.QueryRowContext(ctx, c.q, at).Scan(c.to); err != nil {
			return fail(err)
		}
	}
	// Every reference the deleted rows hold, counted per hash; a hash whose count equals
	// its count over the whole store is referred to by nothing that stays.
	if _, err := conn.ExecContext(ctx, `INSERT INTO temp.plan_refs (h, n) SELECT h, COUNT(*) FROM (
		SELECT t.request_body AS h FROM exchanges t `+join+`
		UNION ALL SELECT t.response_body FROM exchanges t `+join+`
		UNION ALL SELECT ev.content_hash FROM events ev JOIN exchanges t ON ev.request_id = t.request_id `+join+`
		UNION ALL SELECT ec.hash FROM event_content ec JOIN exchanges t ON ec.request_id = t.request_id `+join+`
		UNION ALL SELECT t.input_hash FROM hook_events t `+join+`
		UNION ALL SELECT t.payload_hash FROM hook_events t `+join+`
		UNION ALL SELECT t.after_hash FROM effects t `+join+`
		UNION ALL SELECT t.before_hash FROM effects t `+join+`
		UNION ALL SELECT t.copy_hash FROM effect_snapshots t `+join+`
		UNION ALL SELECT request_body FROM exchanges WHERE `+looseExchangesWhere+`
		UNION ALL SELECT response_body FROM exchanges WHERE `+looseExchangesWhere+`
		UNION ALL SELECT ev.content_hash FROM events ev JOIN exchanges t ON ev.request_id = t.request_id
			WHERE t.started_at < ?1 AND t.session_key IS NULL AND t.ended_at < ?1
		UNION ALL SELECT ec.hash FROM event_content ec JOIN exchanges t ON ec.request_id = t.request_id
			WHERE t.started_at < ?1 AND t.session_key IS NULL AND t.ended_at < ?1
		UNION ALL SELECT input_hash FROM hook_events WHERE `+looseHooksWhere+`
		UNION ALL SELECT payload_hash FROM hook_events WHERE `+looseHooksWhere+`
		UNION ALL SELECT after_hash FROM effects WHERE `+looseEffectsWhere+`
		UNION ALL SELECT before_hash FROM effects WHERE `+looseEffectsWhere+`
	) WHERE h IS NOT NULL GROUP BY h`, at); err != nil {
		return fail(err)
	}
	rows, err := conn.QueryContext(ctx, `SELECT c.hash, c.location, c.size FROM temp.plan_refs r
		JOIN content c ON c.hash = r.h WHERE r.n =
			(SELECT COUNT(*) FROM exchanges WHERE request_body = r.h) +
			(SELECT COUNT(*) FROM exchanges WHERE response_body = r.h) +
			(SELECT COUNT(*) FROM events WHERE content_hash = r.h) +
			(SELECT COUNT(*) FROM event_content WHERE hash = r.h) +
			(SELECT COUNT(*) FROM hook_events WHERE input_hash = r.h) +
			(SELECT COUNT(*) FROM hook_events WHERE payload_hash = r.h) +
			(SELECT COUNT(*) FROM effects WHERE after_hash = r.h) +
			(SELECT COUNT(*) FROM effects WHERE before_hash = r.h) +
			(SELECT COUNT(*) FROM effect_snapshots WHERE copy_hash = r.h)`)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var hash, loc string
		var size int64
		if err := rows.Scan(&hash, &loc, &size); err != nil {
			return fail(err)
		}
		if loc != "blob" {
			p.InlineBytes += size
			continue
		}
		if !validHash(hash) {
			continue
		}
		if fi, err := os.Stat(s.blobPath(hash)); err == nil {
			p.BlobFiles++
			p.BlobBytes += fi.Size()
		}
	}
	if err := rows.Err(); err != nil {
		return fail(err)
	}
	return p, nil
}

// prunePlan is the work a run found: sessions in last-activity order, then the loose rows.
type prunePlan struct {
	tooLarge     int
	sessions     []pruneSession
	looseEx      []string
	looseHooks   []int64
	looseEffects []int64
}

func (s *Store) planWork(ctx context.Context, cutoff int64) (prunePlan, error) {
	var w prunePlan
	db, err := s.openRead()
	if err != nil {
		return w, err
	}
	defer func() { _ = db.Close() }()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return w, fmt.Errorf("store %s: plan: %w", s.path, err)
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.QueryContext(ctx, planSessionsSQL, cutoff)
	if err != nil {
		return w, fmt.Errorf("store %s: plan: %w", s.path, err)
	}
	for rows.Next() {
		var ps pruneSession
		var ex, hk, ef int
		if err := rows.Scan(&ps.id.Principal, &ps.id.Client, &ps.id.Key, &ex, &hk, &ef); err != nil {
			_ = rows.Close()
			return w, fmt.Errorf("store %s: plan: %w", s.path, err)
		}
		ps.rows = ex + hk + ef
		w.sessions = append(w.sessions, ps)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return w, fmt.Errorf("store %s: plan: %w", s.path, err)
	}
	_ = rows.Close()
	kept := w.sessions[:0]
	for _, ps := range w.sessions {
		big, err := tooLarge(ctx, tx, ps.id)
		if err != nil {
			return w, fmt.Errorf("store %s: plan: %w", s.path, err)
		}
		if big {
			w.tooLarge++
			continue
		}
		kept = append(kept, ps)
	}
	w.sessions = kept
	if err := scanAll(ctx, tx, `SELECT request_id FROM exchanges WHERE `+looseExchangesWhere+` ORDER BY started_at`, cutoff, &w.looseEx); err != nil {
		return w, fmt.Errorf("store %s: plan: %w", s.path, err)
	}
	if err := scanAll(ctx, tx, `SELECT id FROM hook_events WHERE `+looseHooksWhere+` ORDER BY id`, cutoff, &w.looseHooks); err != nil {
		return w, fmt.Errorf("store %s: plan: %w", s.path, err)
	}
	if err := scanAll(ctx, tx, `SELECT id FROM effects WHERE `+looseEffectsWhere+` ORDER BY id`, cutoff, &w.looseEffects); err != nil {
		return w, fmt.Errorf("store %s: plan: %w", s.path, err)
	}
	return w, nil
}

func scanAll[T any](ctx context.Context, tx *sql.Tx, q string, arg any, out *[]T) error {
	rows, err := tx.QueryContext(ctx, q, arg)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var v T
		if err := rows.Scan(&v); err != nil {
			return err
		}
		*out = append(*out, v)
	}
	return rows.Err()
}

// Prune deletes everything older than cutoff (spec 061): whole sessions by their last
// activity, then calls, hook events and effects with no session by their own time, then
// every content row and blob file nothing refers to any more. It first finishes what an
// interrupted run left. A cancelled ctx stops it between transactions; what was committed
// stays committed and the next run finishes the rest. One cleanup runs per store at a
// time (ErrPruneRunning); cleanups in other processes are safe beside it.
func (s *Store) Prune(ctx context.Context, cutoff time.Time, opts PruneOptions) (res PruneResult, err error) {
	res = PruneResult{Cutoff: cutoff}
	if !s.pruneMu.TryLock() {
		return res, ErrPruneRunning
	}
	defer s.pruneMu.Unlock()
	start := time.Now()
	defer func() { res.Duration = time.Since(start) }()

	if err := s.repairPrune(ctx, &res); err != nil {
		return res, err
	}
	if err := s.checkOlderWriter(ctx, &res); err != nil {
		return res, err
	}
	at := cutoff.UnixNano()
	w, err := s.planWork(ctx, at)
	if err != nil {
		return res, err
	}
	res.TooLarge = w.tooLarge
	if w.tooLarge > 0 && s.log != nil {
		s.log.Warn("store: cleanup leaves old sessions too large to delete while capture runs",
			zap.Int("sessions", w.tooLarge), zap.Int("max_rows", pruneSessionMaxWeight))
	}
	run := func(name string, fn func(c pruneConn) error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		held, err := s.pruneTx(ctx, name, fn)
		if err != nil {
			return err
		}
		res.Batches++
		if held > res.LongestLock {
			res.LongestLock, res.LongestStep = held, name
		}
		if err := s.step(name + "-commit"); err != nil {
			return err
		}
		return s.yield(ctx, held)
	}

	// Sessions, a few at a time.
	for i := 0; i < len(w.sessions); {
		j, rows := i, 0
		for j < len(w.sessions) && (j == i || rows+w.sessions[j].rows <= pruneSessionRows) {
			rows += w.sessions[j].rows
			j++
		}
		batch := w.sessions[i:j]
		var deleted []SessionIdent
		taken := 0
		err := run("session", func(c pruneConn) error {
			deleted, taken = deleted[:0], 0
			var n pruneCounts
			t0 := time.Now()
			for k, ps := range batch {
				if k > 0 && time.Since(t0) >= pruneTxBudget {
					break // the rest goes in the next transaction
				}
				taken = k + 1
				ok, err := c.deleteSession(ctx, ps.id, at, &n)
				if err != nil {
					return err
				}
				if ok {
					deleted = append(deleted, ps.id)
				}
			}
			if n.any() {
				if err := c.bumpGeneration(ctx); err != nil {
					return err
				}
			}
			res.add(n)
			return nil
		})
		if err != nil {
			return res, err
		}
		res.Sessions += len(deleted)
		if opts.Deleted != nil && len(deleted) > 0 {
			opts.Deleted(append([]SessionIdent(nil), deleted...))
		}
		i += taken
	}

	// Loose rows, by their own time.
	for i := 0; i < len(w.looseEx); i += pruneLooseBatch {
		ids := w.looseEx[i:min(i+pruneLooseBatch, len(w.looseEx))]
		if err := run("loose", func(c pruneConn) error {
			var n pruneCounts
			if err := c.deleteLooseExchanges(ctx, ids, at, &n); err != nil {
				return err
			}
			if n.any() {
				if err := c.bumpGeneration(ctx); err != nil {
					return err
				}
			}
			res.add(n)
			return nil
		}); err != nil {
			return res, err
		}
	}
	for _, kind := range []struct {
		ids   []int64
		table string
		where string
		cols  []string
		count func(*pruneCounts, int)
	}{
		{w.looseHooks, "hook_events", looseHooksWhere, []string{"input_hash", "payload_hash"}, func(n *pruneCounts, k int) { n.hooks += k }},
		{w.looseEffects, "effects", looseEffectsWhere, []string{"after_hash", "before_hash"}, func(n *pruneCounts, k int) { n.effects += k }},
	} {
		for i := 0; i < len(kind.ids); i += pruneLooseBatch {
			ids := kind.ids[i:min(i+pruneLooseBatch, len(kind.ids))]
			if err := run("loose", func(c pruneConn) error {
				k, err := c.deleteLooseByID(ctx, kind.table, kind.where, kind.cols, ids, at)
				if err != nil {
					return err
				}
				if k > 0 {
					if err := c.bumpGeneration(ctx); err != nil {
						return err
					}
				}
				var n pruneCounts
				kind.count(&n, k)
				res.add(n)
				return nil
			}); err != nil {
				return res, err
			}
		}
	}

	// Checked again before any content goes: an older gateway may have started writing
	// since. What was deleted stays deleted; its content stays queued for the next run.
	if err := s.checkOlderWriter(ctx, &res); err != nil {
		return res, err
	}

	// Content nothing refers to any more. Each transaction first unlinks the trash files
	// the previous one committed, then checks the next batch of queued hashes.
	var trashed []string
	for {
		var next []string
		var done bool
		err := run("content", func(c pruneConn) error {
			if err := s.unlinkTrash(ctx, c, trashed); err != nil {
				return err
			}
			var n contentCounts
			var err error
			next, done, err = s.removeContent(ctx, c, &n)
			if err != nil {
				return err
			}
			res.Contents += n.rows
			res.BlobFiles += n.blobs
			res.BlobBytes += n.blobBytes
			res.InlineBytes += n.inlineBytes
			return nil
		})
		if err != nil {
			return res, err
		}
		trashed = next
		if done && len(trashed) == 0 {
			break
		}
	}

	if err := s.sweepOrphanBlobs(ctx, &res); err != nil {
		return res, err
	}
	if fb, err := s.freeBytes(ctx); err == nil {
		res.FreeBytes = fb
	}
	return res, nil
}

// orphanMinAge is how old a blob file with no content row must be before a cleanup removes
// it: a younger one may belong to a write still on its way to its transaction.
var orphanMinAge = 10 * time.Minute

// sweepOrphanBlobs removes blob files no content row names: left by a write whose
// transaction failed after its blobs were on disk, or by an older version. Each file is
// checked and removed under the write lock; a writer that still needs one rewrites it
// under the same lock (ensureBlobs), so removing it is always safe.
func (s *Store) sweepOrphanBlobs(ctx context.Context, res *PruneResult) error {
	type file struct {
		hash, path string
		size       int64
	}
	var files []file
	root := filepath.Join(s.dir, blobDirName)
	cut := time.Now().Add(-orphanMinAge)
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() {
			return nil
		}
		h := filepath.Base(filepath.Dir(path)) + d.Name()
		if !validHash(h) || path != s.blobPath(h) {
			return nil // a trash or temp name, or not ours
		}
		fi, err := d.Info()
		if err != nil || fi.ModTime().After(cut) {
			return nil
		}
		files = append(files, file{hash: h, path: path, size: fi.Size()})
		return nil
	})
	if err != nil {
		return fmt.Errorf("store %s: cleanup: list blobs: %w", s.path, err)
	}
	for i := 0; i < len(files); {
		taken := 0
		var removed int
		var bytes int64
		held, err := s.pruneTx(ctx, "orphans", func(c pruneConn) error {
			taken, removed, bytes = 0, 0, 0
			t0 := time.Now()
			for k, f := range files[i:min(i+pruneContentBatch, len(files))] {
				if k > 0 && time.Since(t0) >= pruneTxBudget {
					break
				}
				taken = k + 1
				var exists bool
				if err := c.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM content WHERE hash = ?)`, f.hash).Scan(&exists); err != nil {
					return err
				}
				if exists {
					continue
				}
				if err := os.Remove(f.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
				removed++
				bytes += f.size
			}
			return nil
		})
		if err != nil {
			return err
		}
		res.Batches++
		res.BlobFiles += removed
		res.BlobBytes += bytes
		if held > res.LongestLock {
			res.LongestLock, res.LongestStep = held, "orphans"
		}
		i += taken
		if i < len(files) {
			if err := s.yield(ctx, held); err != nil {
				return err
			}
		}
	}
	return nil
}

// pruneCounts is what one transaction deleted.
type pruneCounts struct{ exchanges, hooks, effects, snapshots int }

func (n pruneCounts) any() bool {
	return n.exchanges+n.hooks+n.effects+n.snapshots > 0
}

func (r *PruneResult) add(n pruneCounts) {
	r.Exchanges += n.exchanges
	r.HookEvents += n.hooks
	r.Effects += n.effects
	r.Snapshots += n.snapshots
}

func (c pruneConn) bumpGeneration(ctx context.Context) error {
	_, err := c.ExecContext(ctx, `UPDATE prune_state SET generation = generation + 1 WHERE id = 1`)
	return err
}

func (c pruneConn) exec(ctx context.Context, q string, args ...any) (int, error) {
	r, err := c.ExecContext(ctx, q, args...)
	if err != nil {
		return 0, err
	}
	n, err := r.RowsAffected()
	return int(n), err
}

// deleteSession deletes one session whole if its last activity, read now under the write
// lock, is still before cutoff. It queues every hash the session's rows refer to first.
func (c pruneConn) deleteSession(ctx context.Context, id SessionIdent, cutoff int64, n *pruneCounts) (bool, error) {
	var last sql.NullInt64
	if err := c.QueryRowContext(ctx, sessionLastSQL, id.Principal, id.Client, id.Key).Scan(&last); err != nil {
		return false, fmt.Errorf("session last activity: %w", err)
	}
	if last.Valid && last.Int64 >= cutoff {
		return false, nil // active again since the plan: it stays whole
	}
	args := []any{id.Principal, id.Client, id.Key}
	if _, err := c.ExecContext(ctx, queueSessionSQL, args...); err != nil {
		return false, fmt.Errorf("queue session content: %w", err)
	}
	const who = `principal_id = ?1 AND client = ?2 AND session_key = ?3`
	if _, err := c.ExecContext(ctx, `DELETE FROM events WHERE request_id IN (SELECT request_id FROM exchanges WHERE `+who+`)`, args...); err != nil {
		return false, fmt.Errorf("delete session events: %w", err)
	}
	if _, err := c.ExecContext(ctx, `DELETE FROM event_content WHERE request_id IN (SELECT request_id FROM exchanges WHERE `+who+`)`, args...); err != nil {
		return false, fmt.Errorf("delete session event content: %w", err)
	}
	for _, d := range []struct {
		table string
		to    *int
	}{
		{"exchanges", &n.exchanges}, {"hook_events", &n.hooks}, {"effects", &n.effects}, {"effect_snapshots", &n.snapshots},
	} {
		k, err := c.exec(ctx, `DELETE FROM `+d.table+` WHERE `+who, args...)
		if err != nil {
			return false, fmt.Errorf("delete session %s: %w", d.table, err)
		}
		*d.to += k
	}
	return true, nil
}

// placeholders is "?2, ?3, ..." for n values after the first parameter.
func placeholders(n int) string {
	var b strings.Builder
	for i := range n {
		if i > 0 {
			b.WriteString(", ")
		}
		fmt.Fprintf(&b, "?%d", i+2)
	}
	return b.String()
}

func idArgs[T any](cutoff int64, ids []T) []any {
	args := make([]any, 0, len(ids)+1)
	args = append(args, cutoff)
	for _, id := range ids {
		args = append(args, id)
	}
	return args
}

// deleteLooseExchanges deletes the listed calls with no session that still match the loose
// condition, with their events, queueing their hashes first.
func (c pruneConn) deleteLooseExchanges(ctx context.Context, ids []string, cutoff int64, n *pruneCounts) error {
	sel := `SELECT request_id FROM exchanges WHERE request_id IN (` + placeholders(len(ids)) + `) AND ` + looseExchangesWhere
	args := idArgs(cutoff, ids)
	if _, err := c.ExecContext(ctx, `INSERT INTO prune_pending (hash) SELECT h FROM (
		SELECT request_body AS h FROM exchanges WHERE request_id IN (`+sel+`)
		UNION SELECT response_body FROM exchanges WHERE request_id IN (`+sel+`)
		UNION SELECT content_hash FROM events WHERE request_id IN (`+sel+`)
		UNION SELECT hash FROM event_content WHERE request_id IN (`+sel+`)
	) WHERE h IS NOT NULL AND h <> '' ON CONFLICT (hash) DO UPDATE SET trashed = 0`, args...); err != nil {
		return fmt.Errorf("queue call content: %w", err)
	}
	if _, err := c.ExecContext(ctx, `DELETE FROM events WHERE request_id IN (`+sel+`)`, args...); err != nil {
		return fmt.Errorf("delete call events: %w", err)
	}
	if _, err := c.ExecContext(ctx, `DELETE FROM event_content WHERE request_id IN (`+sel+`)`, args...); err != nil {
		return fmt.Errorf("delete call event content: %w", err)
	}
	k, err := c.exec(ctx, `DELETE FROM exchanges WHERE request_id IN (`+sel+`)`, args...)
	if err != nil {
		return fmt.Errorf("delete calls: %w", err)
	}
	n.exchanges += k
	return nil
}

// deleteLooseByID deletes the listed rows of table that still match where, queueing the
// hashes in cols first.
func (c pruneConn) deleteLooseByID(ctx context.Context, table, where string, cols []string, ids []int64, cutoff int64) (int, error) {
	cond := `id IN (` + placeholders(len(ids)) + `) AND ` + where
	args := idArgs(cutoff, ids)
	parts := make([]string, len(cols))
	for i, col := range cols {
		parts[i] = `SELECT ` + col + ` AS h FROM ` + table + ` WHERE ` + cond
	}
	if _, err := c.ExecContext(ctx, `INSERT INTO prune_pending (hash) SELECT h FROM (`+strings.Join(parts, " UNION ")+
		`) WHERE h IS NOT NULL AND h <> '' ON CONFLICT (hash) DO UPDATE SET trashed = 0`, args...); err != nil {
		return 0, fmt.Errorf("queue %s content: %w", table, err)
	}
	k, err := c.exec(ctx, `DELETE FROM `+table+` WHERE `+cond, args...)
	if err != nil {
		return 0, fmt.Errorf("delete %s: %w", table, err)
	}
	return k, nil
}

// contentCounts is what one content transaction removed.
type contentCounts struct {
	rows, blobs            int
	blobBytes, inlineBytes int64
}

// removeContent checks up to pruneContentBatch unchecked hashes, under the write lock.
// A hash something still refers to, or with no content row, leaves the queue. Otherwise
// its content row is deleted; a blob file is renamed to its trash name in this same
// transaction and its queue row marked trashed, so a rollback finds it (repairPrune). It
// returns the trashed hashes, to unlink after the commit, and whether the queue is empty.
func (s *Store) removeContent(ctx context.Context, c pruneConn, n *contentCounts) (trashed []string, done bool, err error) {
	rows, err := c.QueryContext(ctx, `SELECT p.hash, c.location, c.size FROM prune_pending p
		LEFT JOIN content c ON c.hash = p.hash WHERE p.trashed = 0 LIMIT ?`, pruneContentBatch)
	if err != nil {
		return nil, false, fmt.Errorf("read queue: %w", err)
	}
	type item struct {
		hash string
		loc  sql.NullString
		size sql.NullInt64
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.hash, &it.loc, &it.size); err != nil {
			_ = rows.Close()
			return nil, false, fmt.Errorf("read queue: %w", err)
		}
		items = append(items, it)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, false, fmt.Errorf("read queue: %w", err)
	}
	_ = rows.Close()
	t0 := time.Now()
	for k, it := range items {
		if k > 0 && time.Since(t0) >= pruneTxBudget {
			return trashed, false, nil // the rest is still queued: the next transaction
		}
		dequeue := func() error {
			_, err := c.ExecContext(ctx, `DELETE FROM prune_pending WHERE hash = ?`, it.hash)
			return err
		}
		if !it.loc.Valid {
			if err := dequeue(); err != nil {
				return nil, false, fmt.Errorf("dequeue: %w", err)
			}
			continue
		}
		var used bool
		if err := c.QueryRowContext(ctx, referencedSQL, it.hash).Scan(&used); err != nil {
			return nil, false, fmt.Errorf("check references: %w", err)
		}
		if used {
			if err := dequeue(); err != nil {
				return nil, false, fmt.Errorf("dequeue: %w", err)
			}
			continue
		}
		if it.loc.String == "blob" && validHash(it.hash) {
			path := s.blobPath(it.hash)
			fi, serr := os.Stat(path)
			if serr == nil {
				if err := os.Rename(path, s.trashPath(it.hash)); err != nil {
					return nil, false, fmt.Errorf("move blob %s: %w", path, err)
				}
				trash := s.trashPath(it.hash)
				c.onRollback(func() {
					// Back only if no writer has put the real file there since: same bytes.
					if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
						_ = os.Rename(trash, path)
					} else {
						_ = os.Remove(trash)
					}
				})
				n.blobs++
				n.blobBytes += fi.Size()
			} else if !errors.Is(serr, fs.ErrNotExist) {
				return nil, false, fmt.Errorf("blob %s: %w", path, serr)
			}
			if _, err := c.ExecContext(ctx, `UPDATE prune_pending SET trashed = 1 WHERE hash = ?`, it.hash); err != nil {
				return nil, false, fmt.Errorf("mark trashed: %w", err)
			}
			trashed = append(trashed, it.hash)
		} else {
			n.inlineBytes += it.size.Int64
			if err := dequeue(); err != nil {
				return nil, false, fmt.Errorf("dequeue: %w", err)
			}
		}
		if _, err := c.ExecContext(ctx, `DELETE FROM content WHERE hash = ?`, it.hash); err != nil {
			return nil, false, fmt.Errorf("delete content: %w", err)
		}
		n.rows++
	}
	return trashed, len(items) < pruneContentBatch, nil
}

// unlinkTrash removes the trash files of hashes a committed transaction marked trashed,
// and their queue rows. It runs inside a write transaction, so no other cleanup moves a
// blob of the same hash meanwhile.
func (s *Store) unlinkTrash(ctx context.Context, c pruneConn, hashes []string) error {
	for i, h := range hashes {
		if !validHash(h) {
			continue
		}
		if err := os.Remove(s.trashPath(h)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("unlink trash %s: %w", s.trashPath(h), err)
		}
		if i == len(hashes)/2 {
			if err := s.step("unlink"); err != nil {
				return err
			}
		}
		if _, err := c.ExecContext(ctx, `DELETE FROM prune_pending WHERE hash = ? AND trashed = 1`, h); err != nil {
			return fmt.Errorf("dequeue: %w", err)
		}
	}
	return nil
}

// repairPrune puts right what a stopped cleanup left on disk, in short write transactions
// bounded by pruneTxBudget: a trashed queue row (its content transaction committed) has its
// trash file unlinked and leaves the queue; an unchecked row whose trash file exists was
// rolled back, so the file is renamed back when its content row is there and the real file
// is not, and deleted otherwise. Unchecked rows stay queued for the content phase. Open
// calls it, and every run; res, when not nil, records the lock it held.
func (s *Store) repairPrune(ctx context.Context, res *PruneResult) error {
	var n int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM prune_pending`).Scan(&n); err != nil {
		return fmt.Errorf("store %s: repair cleanup: %w", s.path, err)
	}
	if n == 0 {
		return nil
	}
	var fixed, dropped int
	after := ""
	for {
		more := false
		held, err := s.pruneTx(ctx, "repair", func(c pruneConn) error {
			more = false
			rows, err := c.QueryContext(ctx, `SELECT p.hash, p.trashed, c.hash IS NOT NULL FROM prune_pending p
				LEFT JOIN content c ON c.hash = p.hash WHERE p.hash > ? ORDER BY p.hash LIMIT ?`, after, pruneContentBatch)
			if err != nil {
				return err
			}
			type item struct {
				hash         string
				trashed, row bool
			}
			var items []item
			for rows.Next() {
				var it item
				if err := rows.Scan(&it.hash, &it.trashed, &it.row); err != nil {
					_ = rows.Close()
					return err
				}
				items = append(items, it)
			}
			if err := rows.Err(); err != nil {
				_ = rows.Close()
				return err
			}
			_ = rows.Close()
			more = len(items) == pruneContentBatch
			t0 := time.Now()
			for k, it := range items {
				if k > 0 && time.Since(t0) >= pruneTxBudget {
					more = true
					return nil // the rest in the next transaction
				}
				after = it.hash
				if !validHash(it.hash) {
					continue
				}
				trash := s.trashPath(it.hash)
				if it.trashed {
					if err := os.Remove(trash); err != nil && !errors.Is(err, fs.ErrNotExist) {
						return err
					}
					if _, err := c.ExecContext(ctx, `DELETE FROM prune_pending WHERE hash = ?`, it.hash); err != nil {
						return err
					}
					dropped++
					continue
				}
				if _, err := os.Stat(trash); err != nil {
					continue
				}
				_, rerr := os.Stat(s.blobPath(it.hash))
				if it.row && errors.Is(rerr, fs.ErrNotExist) {
					if err := os.Rename(trash, s.blobPath(it.hash)); err != nil {
						return err
					}
					fixed++
					continue
				}
				if err := os.Remove(trash); err != nil && !errors.Is(err, fs.ErrNotExist) {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		if res != nil {
			res.Batches++
			if held > res.LongestLock {
				res.LongestLock, res.LongestStep = held, "repair"
			}
		}
		if !more {
			break
		}
		if err := s.yield(ctx, held); err != nil {
			return err
		}
	}
	if fixed+dropped > 0 && s.log != nil {
		s.log.Info("store: finished an interrupted cleanup's file moves",
			zap.Int("blobs_restored", fixed), zap.Int("trash_removed", dropped))
	}
	return nil
}

// yield leaves the write lock free after a transaction that held it for held: at least as
// long, within pruneMinYield and pruneMaxYield.
func (s *Store) yield(ctx context.Context, held time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(min(max(held, pruneMinYield), pruneMaxYield)):
		return nil
	}
}

// freeBytes is the free space inside the database file: its free pages.
func (s *Store) freeBytes(ctx context.Context) (int64, error) {
	var pages, size int64
	if err := s.db.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&pages); err != nil {
		return 0, err
	}
	if err := s.db.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&size); err != nil {
		return 0, err
	}
	return pages * size, nil
}

// DiskUsage is how much the store takes on disk.
type DiskUsage struct {
	Database  int64 // gateway.db
	WAL       int64 // gateway.db-wal
	Blobs     int64 // every blob file
	BlobFiles int
	Free      int64 // free pages inside gateway.db, reused by new captures
}

// Total is everything on disk.
func (u DiskUsage) Total() int64 { return u.Database + u.WAL + u.Blobs }

// DiskUsage measures the store: the database and WAL files, the blob files (temp and trash
// files included, since they take space too) and the free pages inside the database.
func (c *CtxReader) DiskUsage() (DiskUsage, error) {
	var u DiskUsage
	if fi, err := os.Stat(c.r.path); err == nil {
		u.Database = fi.Size()
	}
	if fi, err := os.Stat(c.r.path + "-wal"); err == nil {
		u.WAL = fi.Size()
	}
	root := filepath.Join(c.r.dir, blobDirName)
	err := filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if cerr := c.ctx.Err(); cerr != nil {
			return cerr
		}
		if d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				u.Blobs += fi.Size()
				u.BlobFiles++
			}
		}
		return nil
	})
	if err != nil {
		return u, fmt.Errorf("store %s: disk usage: %w", c.r.path, err)
	}
	var pages, size int64
	if err := c.r.db.QueryRowContext(c.ctx, `PRAGMA freelist_count`).Scan(&pages); err != nil {
		return u, fmt.Errorf("store %s: disk usage: %w", c.r.path, err)
	}
	if err := c.r.db.QueryRowContext(c.ctx, `PRAGMA page_size`).Scan(&size); err != nil {
		return u, fmt.Errorf("store %s: disk usage: %w", c.r.path, err)
	}
	u.Free = pages * size
	return u, nil
}

// SessionIdents lists every session the store holds anything of: exchanges, hook events,
// effects or snapshot rows.
func (c *CtxReader) SessionIdents() ([]SessionIdent, error) {
	rows, err := c.r.db.QueryContext(c.ctx, `SELECT principal_id, client, session_key FROM exchanges WHERE session_key IS NOT NULL
		UNION SELECT principal_id, client, session_key FROM hook_events WHERE session_key IS NOT NULL
		UNION SELECT principal_id, client, session_key FROM effects WHERE session_key IS NOT NULL
		UNION SELECT principal_id, client, session_key FROM effect_snapshots`)
	if err != nil {
		return nil, fmt.Errorf("store %s: session idents: %w", c.r.path, err)
	}
	defer func() { _ = rows.Close() }()
	var out []SessionIdent
	for rows.Next() {
		var id SessionIdent
		if err := rows.Scan(&id.Principal, &id.Client, &id.Key); err != nil {
			return nil, fmt.Errorf("store %s: session idents: %w", c.r.path, err)
		}
		out = append(out, id)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store %s: session idents: %w", c.r.path, err)
	}
	return out, nil
}
