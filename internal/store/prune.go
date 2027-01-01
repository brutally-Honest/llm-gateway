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

// Cleanup by age (spec 061). A session goes whole, by its last activity: one short
// transaction marks it, so every reader hides it from then on (hidden.go), and later
// transactions delete its rows a batch at a time (D24). Calls, hook events and effects with
// no session go by their own time, each with its own rows in one transaction. The hashes
// the deleted rows referred to are queued in prune_pending in the transaction that deletes
// them, and a later transaction removes each content row (and moves its blob file to a
// trash name) only if nothing still refers to it: no column, no event_content row and no
// link from an existing parent (refs.go), and no delta that leans on it (delta.go); a removed
// parent's children, and a removed delta's full copy, are queued in turn.
// Work is planned on a read-only connection and done in short write transactions, so
// capture keeps its writer connection; every check that decides a deletion is made again
// inside the deleting transaction, under the write lock.

// MaxPruneDays is the largest age a cleanup accepts, in days.
const MaxPruneDays = 36500

// ErrPruneRunning is returned when this store already runs a cleanup.
var ErrPruneRunning = errors.New("a cleanup is already running")

// The batch sizes and the pause between transactions; vars so tests can change them.
var (
	// pruneSessionRows is the most exchange, hook event and effect rows of a marked session
	// one transaction lists for deletion.
	pruneSessionRows = 200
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
	// pruneTxBudget is how long one transaction keeps adding work: it stops at the first
	// session, call, row or hash past it (at least one always runs), so the batch sizes
	// above are upper bounds and a slow disk gets smaller transactions, not longer pauses
	// for capture.
	pruneTxBudget = 20 * time.Millisecond
)

type querier interface {
	QueryRowContext(ctx context.Context, q string, args ...any) *sql.Row
}

const pruneGenerationSQL = `SELECT generation FROM prune_state WHERE id = 1`

// PruneGeneration reads the store's prune generation: it moves on every cleanup
// transaction that changed what readers see.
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
// byte counts are estimates: the content that only the deleted rows refer to, directly or
// through other such content, blob files by their size on disk and inline content by its
// length. The rows' own bytes are not counted.
type PrunePlan struct {
	Cutoff      time.Time
	Sessions    int
	Exchanges   int // in those sessions, and with no session
	HookEvents  int
	Effects     int
	BlobFiles   int
	BlobBytes   int64 // given back to the disk
	InlineBytes int64 // freed inside the database, for reuse
	Pending     int   // content queued for its check: by normal use or by a stopped cleanup
	// Interrupted is true when a cleanup stopped before its end (a session still marked, or
	// files in their trash state); only then may the plan be described as finishing one.
	Interrupted bool
	// Unindexed counts calls whose content references are not written yet (parsed before
	// the upgrade, and the gateway has not indexed them so far): the byte estimate leaves
	// out what they hold. A cleanup indexes them first.
	Unindexed int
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
	LongestStep string // the kind of transaction that held it: repair, index, mark, session, loose, content or orphans
	Duration    time.Duration
}

// PruneOptions are a cleanup's callbacks.
type PruneOptions struct {
	// Deleted, when set, is called after each committed mark transaction with the sessions
	// it hid, so the caller can remove what it keeps about them (the view cache).
	Deleted func([]SessionIdent)
	// Progress, when set, is called as the run goes: at the start of each phase and after
	// each session it has finished deleting. It runs on the cleanup's goroutine, between
	// transactions, with no lock held; it must return quickly.
	Progress func(PruneProgress)
}

// The phases of a cleanup, in order.
const (
	PhasePrepare = "prepare" // finish an interrupted run, index older calls, plan
	PhaseHide    = "hide"    // mark the old sessions: readers stop showing them
	PhaseDelete  = "delete"  // delete the marked sessions' rows
	PhaseLoose   = "loose"   // delete old rows that belong to no session
	PhaseFree    = "free"    // remove the content and blob files nothing refers to
)

// PruneProgress is where a cleanup is. Sessions counts the sessions of the current phase:
// in PhaseHide, those found old; from PhaseDelete on, those marked (this run's and any an
// interrupted run left), and SessionsDone how many of them are deleted.
type PruneProgress struct {
	Phase         string
	SessionsDone  int
	SessionsTotal int
}

// planSessionsSQL lists every session whose last activity, over the rows no mark hides, is
// before ?1. A session known only from snapshot rows has no activity and is listed: a
// checkpoint is saved only after a hook event of its session is stored (D28), so such rows
// are left behind by a session whose rows are gone.
var planSessionsSQL = `SELECT principal_id, client, session_key FROM (
	SELECT principal_id, client, session_key, MAX(` + exchangeAt("exchanges") + `) AS last
	FROM exchanges WHERE session_key IS NOT NULL AND ` + liveExchange("exchanges") + `
	GROUP BY principal_id, client, session_key
	UNION ALL
	SELECT principal_id, client, session_key, MAX(` + hookAt("hook_events") + `)
	FROM hook_events WHERE session_key IS NOT NULL AND ` + liveHook("hook_events") + `
	GROUP BY principal_id, client, session_key
	UNION ALL
	SELECT principal_id, client, session_key, MAX(` + effectAt("effects") + `)
	FROM effects WHERE session_key IS NOT NULL AND ` + liveEffect("effects") + `
	GROUP BY principal_id, client, session_key
	UNION ALL
	SELECT principal_id, client, session_key, NULL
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

// sessionLastSQL is one session's last activity over all its rows, NULL when it has no
// exchange, hook event or effect. Each part runs on the table's session index.
const sessionLastSQL = `SELECT MAX(x) FROM (
	SELECT MAX(MAX(started_at, ended_at)) AS x FROM exchanges WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3
	UNION ALL SELECT MAX(received_at) FROM hook_events WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3
	UNION ALL SELECT MAX(MAX(at, COALESCE(ended_at, at))) FROM effects WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3)`

// queueTail ends every statement that queues hashes: a hash already queued and marked
// trashed was stored again since (its row was gone, so a writer re-inserted it) and now
// has a reference again, so it goes back to unchecked; an unchecked one is left as it is.
const queueTail = ` WHERE h IS NOT NULL AND h <> '' ON CONFLICT (hash) DO UPDATE SET trashed = 0 WHERE trashed = 1`

// referencedSQL reports whether any row still refers to hash ?1, a delta that leans on it
// included. Every part is an index
// lookup (events_content, content_links_child, content_base and the step-7 indexes). A link counts only
// while its parent exists: a parent's links go in the transaction that removes it.
const referencedSQL = `SELECT EXISTS (SELECT 1 FROM exchanges WHERE request_body = ?1)
	OR EXISTS (SELECT 1 FROM exchanges WHERE response_body = ?1)
	OR EXISTS (SELECT 1 FROM events WHERE content_hash = ?1)
	OR EXISTS (SELECT 1 FROM event_content WHERE hash = ?1)
	OR EXISTS (SELECT 1 FROM content_links WHERE child = ?1)
	OR EXISTS (SELECT 1 FROM hook_events WHERE input_hash = ?1)
	OR EXISTS (SELECT 1 FROM hook_events WHERE payload_hash = ?1)
	OR EXISTS (SELECT 1 FROM effects WHERE after_hash = ?1)
	OR EXISTS (SELECT 1 FROM effects WHERE before_hash = ?1)
	OR EXISTS (SELECT 1 FROM effect_snapshots WHERE copy_hash = ?1)
	OR EXISTS (SELECT 1 FROM content WHERE base = ?1)`

// trashDirName is the folder under blobs/ where a blob waits between its content transaction
// and its unlink. One folder, so whether a cleanup stopped with files in that state is one
// directory read, however many hashes are queued (review 2, item 2; D34).
const trashDirName = "trash"

func (s *Store) trashDir() string { return filepath.Join(s.dir, blobDirName, trashDirName) }

// trashPath is hash's name in the trash folder, as a full copy.
func (s *Store) trashPath(hash string) string { return s.trashFile(blobRef{hash: hash}) }

// trashFile is b's name in the trash folder. Like its own name it says which form it is.
func (s *Store) trashFile(b blobRef) string { return filepath.Join(s.trashDir(), b.name()+".del") }

// trashFiles lists the blobs in the trash folder; none when it is missing.
func (s *Store) trashFiles() ([]blobRef, error) {
	ents, err := os.ReadDir(s.trashDir())
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []blobRef
	for _, e := range ents {
		name, ok := strings.CutSuffix(e.Name(), ".del")
		if b, isBlob := parseBlobName(name); ok && isBlob && !e.IsDir() {
			out = append(out, b)
		}
	}
	return out, nil
}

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
	return s.lockedTx(ctx, name, false, fn)
}

// lockedTx is pruneTx; with durable set the commit is on the disk when it returns. The store
// runs on synchronous=NORMAL, where a power failure can take back the last commits: what is
// deleted from the disk because of a commit must not be able to outlive it (spec 078 D7).
func (s *Store) lockedTx(ctx context.Context, name string, durable bool, fn func(c pruneConn) error) (held time.Duration, err error) {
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
	if durable {
		// fullfsync matters on macOS only, where a plain fsync stops at the drive's cache.
		defer func() {
			_, _ = conn.ExecContext(context.Background(), "PRAGMA synchronous = NORMAL; PRAGMA fullfsync = OFF")
		}()
		if _, err := conn.ExecContext(ctx, "PRAGMA synchronous = FULL; PRAGMA fullfsync = ON"); err != nil {
			return 0, fmt.Errorf("store %s: cleanup: %w", s.path, err)
		}
	}
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		// A context that ends at this instant gives an error for a transaction that began. Left
		// open, it would keep the store's only connection from recording.
		_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		return 0, fmt.Errorf("store %s: cleanup: begin: %w", s.path, err)
	}
	if s.pruneStep != nil {
		s.stepConn = conn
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
	if err := s.step(name + "-begin"); err != nil {
		return 0, err
	}
	if err := fn(pruneConn{Conn: conn, undo: &undo}); err != nil {
		return 0, fmt.Errorf("store %s: cleanup: %w", s.path, err)
	}
	if err := s.step(name + "-tx"); err != nil {
		return 0, err
	}
	// Not stopped by ctx: an error must mean that nothing was committed, or the files of a
	// committed change would be moved back.
	if _, err := conn.ExecContext(context.WithoutCancel(ctx), "COMMIT"); err != nil {
		return 0, fmt.Errorf("store %s: cleanup: commit: %w", s.path, err)
	}
	committed = true
	s.wrote()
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
		`CREATE TEMP TABLE plan_cand (p TEXT, c TEXT, k TEXT, PRIMARY KEY (p, c, k)) WITHOUT ROWID`,
		`CREATE TEMP TABLE plan_calls (id TEXT PRIMARY KEY) WITHOUT ROWID`,
		`CREATE TEMP TABLE plan_hooks (id INTEGER PRIMARY KEY)`,
		`CREATE TEMP TABLE plan_effects (id INTEGER PRIMARY KEY)`,
		`CREATE TEMP TABLE plan_refs (h TEXT PRIMARY KEY, done INTEGER NOT NULL DEFAULT 0, kept INTEGER) WITHOUT ROWID`,
		`CREATE TEMP TABLE plan_free (h TEXT PRIMARY KEY) WITHOUT ROWID`,
		`BEGIN`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			return fail(err)
		}
	}
	defer func() { _, _ = conn.ExecContext(context.Background(), "ROLLBACK") }()
	at := cutoff.UnixNano()
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM (`+unindexedSQL+`)`, 0, int64(1)<<62, -1).Scan(&p.Unindexed); err != nil {
		return fail(err)
	}
	const inCand = `(SELECT 1 FROM temp.plan_cand pc WHERE pc.p = t.principal_id AND pc.c = t.client AND pc.k = t.session_key)`
	// The rows that go: the visible rows of the sessions found old, the rows with no session
	// that are old, and the rows an earlier run marked and has not deleted yet.
	for _, q := range []string{
		`INSERT INTO temp.plan_cand (p, c, k) SELECT principal_id, client, session_key FROM (` + planSessionsSQL + `)`,
		`INSERT OR IGNORE INTO temp.plan_calls SELECT t.request_id FROM exchanges t WHERE EXISTS (SELECT 1 FROM temp.plan_cand pc
			WHERE pc.p = t.principal_id AND pc.c = t.client AND pc.k = t.session_key)
			UNION ALL SELECT request_id FROM exchanges WHERE ` + looseExchangesWhere + `
			UNION ALL SELECT t.request_id FROM exchanges t WHERE ` + markedRow("t", exchangeAt("t")),
		`INSERT OR IGNORE INTO temp.plan_hooks SELECT t.id FROM hook_events t WHERE EXISTS ` + inCand + `
			UNION ALL SELECT id FROM hook_events WHERE ` + looseHooksWhere + `
			UNION ALL SELECT t.id FROM hook_events t WHERE ` + markedRow("t", hookAt("t")),
		`INSERT OR IGNORE INTO temp.plan_effects SELECT t.id FROM effects t WHERE EXISTS ` + inCand + `
			UNION ALL SELECT id FROM effects WHERE ` + looseEffectsWhere + `
			UNION ALL SELECT t.id FROM effects t WHERE ` + markedRow("t", effectAt("t")),
	} {
		if _, err := conn.ExecContext(ctx, q, at); err != nil {
			return fail(err)
		}
	}
	// The counts are of what readers see now: marked rows are already gone to them.
	counts := []struct {
		q  string
		to *int
	}{
		{`SELECT COUNT(*) FROM temp.plan_cand`, &p.Sessions},
		{`SELECT COUNT(*) FROM temp.plan_calls pc JOIN exchanges e ON e.request_id = pc.id WHERE ` + liveExchange("e"), &p.Exchanges},
		{`SELECT COUNT(*) FROM temp.plan_hooks ph JOIN hook_events h ON h.id = ph.id WHERE ` + liveHook("h"), &p.HookEvents},
		{`SELECT COUNT(*) FROM temp.plan_effects pf JOIN effects f ON f.id = pf.id WHERE ` + liveEffect("f"), &p.Effects},
		{`SELECT COUNT(*) FROM prune_pending`, &p.Pending},
	}
	for _, c := range counts {
		if err := conn.QueryRowContext(ctx, c.q).Scan(c.to); err != nil {
			return fail(err)
		}
	}
	if p.Interrupted, err = s.interrupted(ctx, conn); err != nil {
		return fail(err)
	}
	// Every hash the going rows refer to. A call's shared rows are rows of another call of its
	// session, which goes or stays with it (lists.go). Snapshot rows go with a session that has no rows
	// left, which every listed session is.
	if _, err := conn.ExecContext(ctx, `INSERT OR IGNORE INTO temp.plan_refs (h) SELECT h FROM (
		SELECT e.request_body AS h FROM temp.plan_calls pc JOIN exchanges e ON e.request_id = pc.id
		UNION ALL SELECT e.response_body FROM temp.plan_calls pc JOIN exchanges e ON e.request_id = pc.id
		UNION ALL SELECT ev.content_hash FROM temp.plan_calls pc JOIN events ev ON ev.request_id = pc.id
		UNION ALL SELECT ec.hash FROM temp.plan_calls pc JOIN event_content ec ON ec.request_id = pc.id
		UNION ALL SELECT h.input_hash FROM temp.plan_hooks ph JOIN hook_events h ON h.id = ph.id
		UNION ALL SELECT h.payload_hash FROM temp.plan_hooks ph JOIN hook_events h ON h.id = ph.id
		UNION ALL SELECT f.after_hash FROM temp.plan_effects pf JOIN effects f ON f.id = pf.id
		UNION ALL SELECT f.before_hash FROM temp.plan_effects pf JOIN effects f ON f.id = pf.id
		UNION ALL SELECT t.copy_hash FROM effect_snapshots t WHERE EXISTS `+inCand+`
	) WHERE h IS NOT NULL AND h <> ''`); err != nil {
		return fail(err)
	}
	// A hash is freed when no staying row refers to it and every parent that links to it, and
	// every delta that leans on it, is freed too. Parents come first, so this reaches a fixed point in as many rounds as
	// links are deep (a message, its tool reference, that reference's values: three).
	keptSQL := `UPDATE temp.plan_refs SET done = 1, kept = (
		EXISTS (SELECT 1 FROM exchanges e WHERE e.request_body = plan_refs.h AND e.request_id NOT IN (SELECT id FROM temp.plan_calls))
		OR EXISTS (SELECT 1 FROM exchanges e WHERE e.response_body = plan_refs.h AND e.request_id NOT IN (SELECT id FROM temp.plan_calls))
		OR EXISTS (SELECT 1 FROM events ev WHERE ev.content_hash = plan_refs.h AND ev.request_id NOT IN (SELECT id FROM temp.plan_calls))
		OR EXISTS (SELECT 1 FROM event_content ec WHERE ec.hash = plan_refs.h AND ec.request_id NOT IN (SELECT id FROM temp.plan_calls))
		OR EXISTS (SELECT 1 FROM hook_events t WHERE t.input_hash = plan_refs.h AND t.id NOT IN (SELECT id FROM temp.plan_hooks))
		OR EXISTS (SELECT 1 FROM hook_events t WHERE t.payload_hash = plan_refs.h AND t.id NOT IN (SELECT id FROM temp.plan_hooks))
		OR EXISTS (SELECT 1 FROM effects t WHERE t.after_hash = plan_refs.h AND t.id NOT IN (SELECT id FROM temp.plan_effects))
		OR EXISTS (SELECT 1 FROM effects t WHERE t.before_hash = plan_refs.h AND t.id NOT IN (SELECT id FROM temp.plan_effects))
		OR EXISTS (SELECT 1 FROM effect_snapshots t WHERE t.copy_hash = plan_refs.h AND NOT EXISTS ` + inCand + `)
	) WHERE done = 0`
	for round := 0; ; round++ {
		if _, err := conn.ExecContext(ctx, keptSQL); err != nil {
			return fail(err)
		}
		r, err := conn.ExecContext(ctx, `INSERT OR IGNORE INTO temp.plan_free (h) SELECT r.h FROM temp.plan_refs r
			WHERE r.kept = 0 AND r.h NOT IN (SELECT h FROM temp.plan_free) AND NOT EXISTS (
				SELECT 1 FROM content_links l WHERE l.child = r.h AND l.parent NOT IN (SELECT h FROM temp.plan_free))
			AND NOT EXISTS (
				SELECT 1 FROM content d WHERE d.base = r.h AND d.hash NOT IN (SELECT h FROM temp.plan_free))`)
		if err != nil {
			return fail(err)
		}
		added, err := r.RowsAffected()
		if err != nil {
			return fail(err)
		}
		// The children of what is freed may be freed too: they are checked next round.
		if _, err := conn.ExecContext(ctx, `INSERT OR IGNORE INTO temp.plan_refs (h)
			SELECT l.child FROM temp.plan_free f JOIN content_links l ON l.parent = f.h
			UNION SELECT d.base FROM temp.plan_free f JOIN content d ON d.hash = f.h WHERE d.base IS NOT NULL`); err != nil {
			return fail(err)
		}
		var open bool
		if err := conn.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM temp.plan_refs WHERE done = 0)`).Scan(&open); err != nil {
			return fail(err)
		}
		if (added == 0 && !open) || round > 16 {
			break
		}
	}
	rows, err := conn.QueryContext(ctx, `SELECT c.hash, c.location, c.size, COALESCE(c.base, '') FROM temp.plan_free f JOIN content c ON c.hash = f.h`)
	if err != nil {
		return fail(err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var hash, loc, base string
		var size int64
		if err := rows.Scan(&hash, &loc, &size, &base); err != nil {
			return fail(err)
		}
		if loc != "blob" {
			p.InlineBytes += size
			continue
		}
		if !validHash(hash) {
			continue
		}
		if fi, err := os.Stat(s.blobFile(blobRef{hash, base})); err == nil {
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
	sessions     []SessionIdent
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
		var id SessionIdent
		if err := rows.Scan(&id.Principal, &id.Client, &id.Key); err != nil {
			_ = rows.Close()
			return w, fmt.Errorf("store %s: plan: %w", s.path, err)
		}
		w.sessions = append(w.sessions, id)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return w, fmt.Errorf("store %s: plan: %w", s.path, err)
	}
	_ = rows.Close()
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
// interrupted run left and indexes the calls stored before the upgrade. A cancelled ctx
// stops it between transactions; what was committed stays committed, marked sessions stay
// hidden, and the next run finishes the rest. One cleanup runs per store at a time
// (ErrPruneRunning); cleanups in other processes are safe beside it.
func (s *Store) Prune(ctx context.Context, cutoff time.Time, opts PruneOptions) (res PruneResult, err error) {
	res = PruneResult{Cutoff: cutoff}
	if !s.pruneMu.TryLock() {
		return res, ErrPruneRunning
	}
	defer s.pruneMu.Unlock()
	s.cleaning.Store(true)
	defer s.cleaning.Store(false)
	start := time.Now()
	defer func() { res.Duration = time.Since(start) }()
	report := func(p PruneProgress) {
		if opts.Progress != nil {
			opts.Progress(p)
		}
	}
	report(PruneProgress{Phase: PhasePrepare})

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

	// Mark the sessions, many to a transaction: from each commit on, readers no longer
	// see them.
	report(PruneProgress{Phase: PhaseHide, SessionsTotal: len(w.sessions)})
	for i := 0; i < len(w.sessions); {
		var marked []SessionIdent
		taken := 0
		err := run("mark", func(c pruneConn) error {
			marked, taken = marked[:0], 0
			t0 := time.Now()
			for k := i; k < len(w.sessions); k++ {
				if k > i && time.Since(t0) >= pruneTxBudget {
					break
				}
				taken++
				ok, err := c.markSession(ctx, w.sessions[k], at)
				if err != nil {
					return err
				}
				if ok {
					marked = append(marked, w.sessions[k])
				}
			}
			if len(marked) > 0 {
				return c.bumpGeneration(ctx)
			}
			return nil
		})
		if err != nil {
			return res, err
		}
		res.Sessions += len(marked)
		if opts.Deleted != nil && len(marked) > 0 {
			opts.Deleted(append([]SessionIdent(nil), marked...))
		}
		i += taken
	}

	// Delete what is marked: this run's sessions and any an interrupted run left.
	if err := s.finishMarks(ctx, run, &res, report); err != nil {
		return res, err
	}
	report(PruneProgress{Phase: PhaseLoose})

	// Loose rows, by their own time.
	for i := 0; i < len(w.looseEx); {
		ids := w.looseEx[i:min(i+pruneLooseBatch, len(w.looseEx))]
		taken := 0
		if err := run("loose", func(c pruneConn) error {
			var n pruneCounts
			taken = 0
			t0 := time.Now()
			// One call at a time, each with its events, within the time budget: a call's
			// rows go together, so it is never seen half deleted.
			for k, id := range ids {
				if k > 0 && time.Since(t0) >= pruneTxBudget {
					break
				}
				taken++
				if err := c.deleteLooseExchanges(ctx, []string{id}, at, &n); err != nil {
					return err
				}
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
		i += taken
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
	// The watermark is taken first, so every call parsed after the check is above it.
	watch, err := s.writerWatch(ctx)
	if err != nil {
		return res, err
	}
	if err := s.checkOlderWriter(ctx, &res); err != nil {
		return res, err
	}

	report(PruneProgress{Phase: PhaseFree})
	// Content nothing refers to any more. Each transaction first unlinks the trash files
	// the previous one committed, then checks the next batch of queued hashes.
	var trashed []blobRef
	for {
		var next []blobRef
		var done bool
		ahead := watch
		err := run("content", func(c pruneConn) error {
			if err := s.unlinkTrash(ctx, c, trashed); err != nil {
				return err
			}
			// An older gateway may parse a call during this phase, naming content only in
			// its payloads; checked under the lock, before anything goes (review finding).
			var older bool
			if err := c.QueryRowContext(ctx, olderWriterSQL, watch).Scan(&older, &ahead); err != nil {
				return fmt.Errorf("check for an older writer: %w", err)
			}
			if older {
				return ErrOlderWriter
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
		watch = ahead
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

// markSession marks one session if its last activity, read now under the write lock, is
// still before cutoff. A mark already there keeps the later of the two cutoffs.
func (c pruneConn) markSession(ctx context.Context, id SessionIdent, cutoff int64) (bool, error) {
	var last sql.NullInt64
	if err := c.QueryRowContext(ctx, sessionLastSQL, id.Principal, id.Client, id.Key).Scan(&last); err != nil {
		return false, fmt.Errorf("session last activity: %w", err)
	}
	if last.Valid && last.Int64 >= cutoff {
		return false, nil // active again since the plan: it stays whole
	}
	if _, err := c.ExecContext(ctx, `INSERT INTO prune_marks (principal_id, client, session_key, cutoff)
		VALUES (?, ?, ?, ?) ON CONFLICT (principal_id, client, session_key) DO UPDATE SET cutoff = MAX(cutoff, excluded.cutoff)`,
		id.Principal, id.Client, id.Key, cutoff); err != nil {
		return false, fmt.Errorf("mark session: %w", err)
	}
	// The session's own file still has what goes now: no call from before the cutoff is taken
	// from it again (ADR 0031).
	if _, err := c.ExecContext(ctx, `UPDATE session_sources SET since = MAX(since, ?4)
		WHERE principal_id = ?1 AND client = ?2 AND session_key = ?3`, id.Principal, id.Client, id.Key, cutoff); err != nil {
		return false, fmt.Errorf("mark session source: %w", err)
	}
	if _, err := c.ExecContext(ctx, `UPDATE prune_state SET pruned_before = MAX(pruned_before, ?) WHERE id = 1`, cutoff); err != nil {
		return false, fmt.Errorf("keep the cutoff: %w", err)
	}
	return true, nil
}

// mark is one prune_marks row.
type mark struct {
	id     SessionIdent
	cutoff int64
}

// finishMarks deletes the rows of every marked session, a batch per transaction, and then
// the mark. Readers already hide those rows, so these transactions change nothing they
// see and raise no generation.
func (s *Store) finishMarks(ctx context.Context, run func(string, func(pruneConn) error) error, res *PruneResult, report func(PruneProgress)) error {
	db, err := s.openRead()
	if err != nil {
		return err
	}
	var marks []mark
	rows, err := db.QueryContext(ctx, `SELECT principal_id, client, session_key, cutoff FROM prune_marks
		ORDER BY principal_id, client, session_key`)
	if err == nil {
		for rows.Next() {
			var m mark
			if err = rows.Scan(&m.id.Principal, &m.id.Client, &m.id.Key, &m.cutoff); err != nil {
				break
			}
			marks = append(marks, m)
		}
		if err == nil {
			err = rows.Err()
		}
		_ = rows.Close()
	}
	_ = db.Close()
	if err != nil {
		return fmt.Errorf("store %s: cleanup: read marks: %w", s.path, err)
	}
	report(PruneProgress{Phase: PhaseDelete, SessionsTotal: len(marks)})
	for i, m := range marks {
		for done := false; !done; {
			err := run("session", func(c pruneConn) error {
				var n pruneCounts
				var err error
				done, err = c.deleteMarked(ctx, m.id, &n)
				res.add(n)
				return err
			})
			if err != nil {
				return err
			}
		}
		report(PruneProgress{Phase: PhaseDelete, SessionsDone: i + 1, SessionsTotal: len(marks)})
	}
	return nil
}

// deleteMarked deletes, inside one transaction bounded by pruneTxBudget, the next rows of a
// marked session that its mark covers, with their events, queueing every hash they refer
// to. When none are left it deletes the session's snapshot rows, unless the session has
// rows again (used since it was marked: the snapshot is its current checkpoint), and the
// mark. The cutoff is read here, under the write lock, so a mark another process raised
// meanwhile is honoured. It reports whether the session is done.
func (c pruneConn) deleteMarked(ctx context.Context, id SessionIdent, n *pruneCounts) (bool, error) {
	var cutoff int64
	err := c.QueryRowContext(ctx, `SELECT cutoff FROM prune_marks WHERE principal_id = ? AND client = ? AND session_key = ?`,
		id.Principal, id.Client, id.Key).Scan(&cutoff)
	if errors.Is(err, sql.ErrNoRows) {
		return true, nil // finished by another cleanup
	}
	if err != nil {
		return false, fmt.Errorf("read mark: %w", err)
	}
	args := []any{id.Principal, id.Client, id.Key, cutoff, pruneSessionRows}
	const who = `principal_id = ?1 AND client = ?2 AND session_key = ?3`
	t0 := time.Now()
	found := 0

	var calls []string
	// Newest first, so a call goes after those that share its list, which started later. One
	// that is still shared from is passed over, whatever its time: it is listed again when the
	// calls that share it are gone. Equal times need no rule for that; rowid makes them fixed.
	covered := `SELECT request_id FROM exchanges WHERE ` + who + ` AND ` + exchangeAt("exchanges") + ` < ?4 AND `
	if err := scanRows(ctx, c, covered+`NOT `+sharedFrom+` ORDER BY started_at DESC, rowid DESC LIMIT ?5`, args, &calls); err != nil {
		return false, err
	}
	if len(calls) == 0 {
		// Left are at most calls that a call the mark does not cover shares from. Recording never
		// makes one (shareList takes nothing that is marked); should there be one, the call that
		// stays gets its own rows first.
		var held string
		err := c.QueryRowContext(ctx, covered+sharedFrom+` ORDER BY started_at DESC, rowid DESC LIMIT 1`, args[:4]...).Scan(&held)
		if err == nil {
			return false, c.endShares(ctx, held)
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return false, err
		}
	}
	found += len(calls)
	for k, rid := range calls {
		if k > 0 && time.Since(t0) >= pruneTxBudget {
			return false, nil
		}
		done, err := c.deleteCall(ctx, rid, t0, n)
		if err != nil {
			return false, err
		}
		if !done {
			return false, nil // the call's events go on in the next transaction
		}
	}
	// Each table's rows go in the order of its session index (hook_events_session,
	// effects_session), so a batch reads only its own rows instead of sorting the rest.
	for _, t := range []struct {
		table, at, order string
		cols             []string
		count            *int
	}{
		{"hook_events", hookAt("hook_events"), "received_at, seq", []string{"input_hash", "payload_hash"}, &n.hooks},
		{"effects", effectAt("effects"), "id", []string{"after_hash", "before_hash"}, &n.effects},
	} {
		if time.Since(t0) >= pruneTxBudget && found > 0 {
			return false, nil
		}
		var ids []int64
		if err := scanRows(ctx, c, `SELECT id FROM `+t.table+` WHERE `+who+` AND `+t.at+` < ?4 ORDER BY `+t.order+` LIMIT ?5`, args, &ids); err != nil {
			return false, err
		}
		found += len(ids)
		if len(ids) == 0 {
			continue
		}
		list := `id IN (` + placeholders(len(ids)) + `)`
		idArgs := make([]any, 0, len(ids)+1)
		idArgs = append(idArgs, nil)
		for _, v := range ids {
			idArgs = append(idArgs, v)
		}
		parts := make([]string, len(t.cols))
		for i, col := range t.cols {
			parts[i] = `SELECT ` + col + ` AS h FROM ` + t.table + ` WHERE ` + list
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO prune_pending (hash) SELECT h FROM (`+strings.Join(parts, " UNION ")+`)`+queueTail, idArgs...); err != nil {
			return false, fmt.Errorf("queue %s content: %w", t.table, err)
		}
		k, err := c.exec(ctx, `DELETE FROM `+t.table+` WHERE `+list, idArgs...)
		if err != nil {
			return false, fmt.Errorf("delete %s: %w", t.table, err)
		}
		*t.count += k
	}
	if found > 0 {
		return false, nil
	}
	// Nothing the mark covers is left.
	key := []any{id.Principal, id.Client, id.Key}
	var last sql.NullInt64
	if err := c.QueryRowContext(ctx, sessionLastSQL, key...).Scan(&last); err != nil {
		return false, fmt.Errorf("session last activity: %w", err)
	}
	if !last.Valid {
		if _, err := c.ExecContext(ctx, `INSERT INTO prune_pending (hash) SELECT h FROM (
			SELECT copy_hash AS h FROM effect_snapshots WHERE `+who+`)`+queueTail, key...); err != nil {
			return false, fmt.Errorf("queue snapshot content: %w", err)
		}
		k, err := c.exec(ctx, `DELETE FROM effect_snapshots WHERE `+who, key...)
		if err != nil {
			return false, fmt.Errorf("delete snapshots: %w", err)
		}
		n.snapshots += k
	}
	if _, err := c.ExecContext(ctx, `DELETE FROM prune_marks WHERE `+who+` AND cutoff = ?4`, append(key, cutoff)...); err != nil {
		return false, fmt.Errorf("delete mark: %w", err)
	}
	return true, nil
}

// scanRows runs q on c and appends its one column to out.
func scanRows[T any](ctx context.Context, c interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}, q string, args []any, out *[]T) error {
	rows, err := c.QueryContext(ctx, q, args...)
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

// pruneCallEvents is how many of a call's events one step deletes. Small: a long call's
// events lie scattered through a large file, so each one can cost a page read from disk
// (200 at a time took up to half a second on the realistic benchmark).
const pruneCallEvents = 32

// sharedFrom is the condition that another call shares from the exchanges row (lists.go).
const sharedFrom = `EXISTS (SELECT 1 FROM event_shares s WHERE s.source = exchanges.request_id)`

// endShares gives the next call that shares from id its own rows, one call a transaction: a
// list can be thousands of rows.
func (c pruneConn) endShares(ctx context.Context, id string) error {
	var sharer string
	err := c.QueryRowContext(ctx, `SELECT request_id FROM event_shares WHERE source = ? LIMIT 1`, id).Scan(&sharer)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("list the calls that share from %s: %w", id, err)
	}
	return unshare(ctx, c, sharer)
}

// deleteCall deletes one call of a marked session, which no other shares from, queueing every hash it refers to: its
// events pruneCallEvents at a time while the transaction's budget (from t0) lasts, at least
// one chunk, then, once none is left, its index rows and the call. A call deep in a long
// conversation has thousands of events, too many for one short transaction. Nothing shows
// a call whose events are partly gone: its session is marked, so readers hide the call, and
// its events with it, and after a crash the next run goes on. It reports whether the call
// is gone.
func (c pruneConn) deleteCall(ctx context.Context, id string, t0 time.Time, n *pruneCounts) (bool, error) {
	for first := true; ; first = false {
		if !first && time.Since(t0) >= pruneTxBudget {
			return false, nil
		}
		var last sql.NullInt64
		if err := c.QueryRowContext(ctx, `SELECT MAX(seq) FROM (SELECT seq FROM events WHERE request_id = ?
			ORDER BY seq LIMIT ?)`, id, pruneCallEvents).Scan(&last); err != nil {
			return false, fmt.Errorf("list call events: %w", err)
		}
		if !last.Valid {
			break
		}
		if _, err := c.ExecContext(ctx, `INSERT INTO prune_pending (hash) SELECT h FROM (
			SELECT content_hash AS h FROM events WHERE request_id = ?1 AND seq <= ?2)`+queueTail, id, last.Int64); err != nil {
			return false, fmt.Errorf("queue call content: %w", err)
		}
		if _, err := c.ExecContext(ctx, `DELETE FROM events WHERE request_id = ? AND seq <= ?`, id, last.Int64); err != nil {
			return false, fmt.Errorf("delete call events: %w", err)
		}
	}
	if _, err := c.ExecContext(ctx, `INSERT INTO prune_pending (hash) SELECT h FROM (
		SELECT request_body AS h FROM exchanges WHERE request_id = ?1
		UNION SELECT response_body FROM exchanges WHERE request_id = ?1
		UNION SELECT hash FROM event_content WHERE request_id = ?1
	)`+queueTail, id); err != nil {
		return false, fmt.Errorf("queue call content: %w", err)
	}
	if _, err := c.ExecContext(ctx, `DELETE FROM event_content WHERE request_id = ?`, id); err != nil {
		return false, fmt.Errorf("delete call rows: %w", err)
	}
	// The rows it shared stay with the call that has them; that call queues their content.
	if _, err := c.ExecContext(ctx, `DELETE FROM event_shares WHERE request_id = ?`, id); err != nil {
		return false, fmt.Errorf("delete call share: %w", err)
	}
	k, err := c.exec(ctx, `DELETE FROM exchanges WHERE request_id = ?`, id)
	if err != nil {
		return false, fmt.Errorf("delete call: %w", err)
	}
	n.exchanges += k
	return true, nil
}

// orphanMinAge is how old a blob file with no content row must be before a cleanup removes
// it: a younger one may belong to a write still on its way to its transaction.
var orphanMinAge = 10 * time.Minute

// sweepOrphanBlobs removes the blob files no content row uses: left by a write whose
// transaction failed after its blobs were on disk, by a stop, or by an older version. A full
// file whose row is a delta, and a delta file whose row is whole or leans on another full copy,
// are such files too, as long as the files the row does need are there. Each file is
// checked and removed under the write lock; a writer that still needs one rewrites it
// under the same lock (ensureBlobs), so removing it is always safe. A temporary file of
// that age belongs to a write that was stopped.
func (s *Store) sweepOrphanBlobs(ctx context.Context, res *PruneResult) error {
	type file struct {
		blob blobRef
		path string
		tmp  bool
		size int64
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
		f := file{path: path, tmp: strings.HasPrefix(d.Name(), tmpPrefix)}
		if !f.tmp {
			b, ok := parseBlobName(filepath.Base(filepath.Dir(path)) + d.Name())
			if !ok || path != s.blobFile(b) {
				return nil // a trash name, or not ours
			}
			f.blob = b
		}
		fi, err := d.Info()
		if err != nil || fi.ModTime().After(cut) {
			return nil
		}
		f.size = fi.Size()
		files = append(files, f)
		return nil
	})
	if err != nil {
		return fmt.Errorf("store %s: cleanup: list blobs: %w", s.path, err)
	}
	// Nearly all of them are in use: those are told apart without the write lock.
	db, err := s.openRead()
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	maybe := files[:0]
	for _, f := range files {
		if !f.tmp {
			row, exists, err := rowBlob(ctx, db, f.blob.hash)
			if err != nil {
				return fmt.Errorf("store %s: cleanup: %w", s.path, err)
			}
			if exists && row == f.blob {
				continue
			}
		}
		maybe = append(maybe, f)
	}
	files = maybe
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
				if f.tmp {
					if err := os.Remove(f.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
						return err
					}
				} else if gone, err := s.removeUnused(ctx, c, f.blob, false); err != nil {
					return err
				} else if !gone {
					continue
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
// condition, with their events, queueing their hashes first. A call with no session has a full
// list and nothing shares from it; should one, that call gets its own rows first.
func (c pruneConn) deleteLooseExchanges(ctx context.Context, ids []string, cutoff int64, n *pruneCounts) error {
	sel := `SELECT request_id FROM exchanges WHERE request_id IN (` + placeholders(len(ids)) + `) AND ` + looseExchangesWhere
	args := idArgs(cutoff, ids)
	var sharers []string
	if err := scanRows(ctx, c, `SELECT request_id FROM event_shares WHERE source IN (`+sel+`)`, args, &sharers); err != nil {
		return fmt.Errorf("list the calls that share: %w", err)
	}
	for _, id := range sharers {
		if err := unshare(ctx, c, id); err != nil {
			return err
		}
	}
	if _, err := c.ExecContext(ctx, `DELETE FROM event_shares WHERE request_id IN (`+sel+`)`, args...); err != nil {
		return fmt.Errorf("delete call shares: %w", err)
	}
	if _, err := c.ExecContext(ctx, `INSERT INTO prune_pending (hash) SELECT h FROM (
		SELECT request_body AS h FROM exchanges WHERE request_id IN (`+sel+`)
		UNION SELECT response_body FROM exchanges WHERE request_id IN (`+sel+`)
		UNION SELECT content_hash FROM events WHERE request_id IN (`+sel+`)
		UNION SELECT hash FROM event_content WHERE request_id IN (`+sel+`)
	)`+queueTail, args...); err != nil {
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
	if _, err := c.ExecContext(ctx, `INSERT INTO prune_pending (hash) SELECT h FROM (`+strings.Join(parts, " UNION ")+`)`+queueTail, args...); err != nil {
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
// its content row is deleted with its links, and the hashes it linked to are queued; a
// blob file is renamed to its trash name in this same transaction and its queue row marked
// trashed, so a rollback finds it (repairPrune). It returns the trashed hashes, to unlink
// after the commit, and whether no unchecked hash is left.
func (s *Store) removeContent(ctx context.Context, c pruneConn, n *contentCounts) (trashed []blobRef, done bool, err error) {
	rows, err := c.QueryContext(ctx, `SELECT p.hash, c.location, c.size, COALESCE(c.base, '') FROM prune_pending p
		LEFT JOIN content c ON c.hash = p.hash WHERE p.trashed = 0 LIMIT ?`, pruneContentBatch)
	if err != nil {
		return nil, false, fmt.Errorf("read queue: %w", err)
	}
	type item struct {
		hash string
		loc  sql.NullString
		size sql.NullInt64
		base string
	}
	var items []item
	for rows.Next() {
		var it item
		if err := rows.Scan(&it.hash, &it.loc, &it.size, &it.base); err != nil {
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
			blob := blobRef{it.hash, it.base}
			path, trash := s.blobFile(blob), s.trashFile(blob)
			fi, serr := os.Stat(path)
			if serr == nil {
				if err := mkdir0700(s.trashDir()); err != nil {
					return nil, false, fmt.Errorf("trash folder: %w", err)
				}
				if err := os.Rename(path, trash); err != nil {
					return nil, false, fmt.Errorf("move blob %s: %w", path, err)
				}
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
			trashed = append(trashed, blob)
		} else {
			n.inlineBytes += it.size.Int64
			if err := dequeue(); err != nil {
				return nil, false, fmt.Errorf("dequeue: %w", err)
			}
		}
		// The children, and the full copy a delta leans on, go to the queue before the links that kept them are deleted, in the
		// same transaction: each is checked in turn and goes only if nothing else needs it.
		if _, err := c.ExecContext(ctx, `INSERT INTO prune_pending (hash) SELECT h FROM (
			SELECT child AS h FROM content_links WHERE parent = ?1
			UNION SELECT base FROM content WHERE hash = ?1)`+queueTail, it.hash); err != nil {
			return nil, false, fmt.Errorf("queue linked content: %w", err)
		}
		if _, err := c.ExecContext(ctx, `DELETE FROM content_links WHERE parent = ?`, it.hash); err != nil {
			return nil, false, fmt.Errorf("delete links: %w", err)
		}
		if _, err := c.ExecContext(ctx, `DELETE FROM content WHERE hash = ?`, it.hash); err != nil {
			return nil, false, fmt.Errorf("delete content: %w", err)
		}
		n.rows++
	}
	if err := c.QueryRowContext(ctx, `SELECT NOT EXISTS (SELECT 1 FROM prune_pending WHERE trashed = 0)`).Scan(&done); err != nil {
		return nil, false, fmt.Errorf("read queue: %w", err)
	}
	return trashed, done, nil
}

// unlinkTrash removes the trash files of blobs a committed transaction marked trashed,
// and their queue rows. It runs inside a write transaction, so no other cleanup moves a
// blob of the same hash meanwhile.
func (s *Store) unlinkTrash(ctx context.Context, c pruneConn, blobs []blobRef) error {
	for i, b := range blobs {
		if err := os.Remove(s.trashFile(b)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("unlink trash %s: %w", s.trashFile(b), err)
		}
		if i == len(blobs)/2 {
			if err := s.step("unlink"); err != nil {
				return err
			}
		}
		if _, err := c.ExecContext(ctx, `DELETE FROM prune_pending WHERE hash = ? AND trashed = 1`, b.hash); err != nil {
			return fmt.Errorf("dequeue: %w", err)
		}
	}
	return nil
}

// repairPrune puts right what a stopped cleanup left on disk, in short write transactions
// bounded by pruneTxBudget. It looks only at what a stopped cleanup can leave: the files in
// the trash folder and the queue rows marked trashed (an index finds those), never at the
// rest of the queue, which normal use fills too (a snapshot row replaced queues its copy).
// So its work at start does not grow with the queue (review 2, item 2; D34). A trashed row
// (its content transaction committed) has its trash file unlinked and leaves the queue; a
// trash file whose row is not trashed was moved by a transaction that rolled back, so it
// is renamed back when its content row is there and names that form, and the real file is
// not there, and deleted otherwise. Unchecked rows stay queued for the content phase. Open calls it, and every
// run; res, when not nil, records the lock it held.
func (s *Store) repairPrune(ctx context.Context, res *PruneResult) error {
	files, err := s.trashFiles()
	if err != nil {
		return fmt.Errorf("store %s: repair cleanup: %w", s.path, err)
	}
	var rows []string
	if err := scanRows(ctx, s.db, `SELECT hash FROM prune_pending WHERE trashed = 1`, nil, &rows); err != nil {
		return fmt.Errorf("store %s: repair cleanup: %w", s.path, err)
	}
	if len(files)+len(rows) == 0 {
		return nil
	}
	trash := make(map[string][]blobRef, len(files)) // a hash's trash files: one form, as a rule
	var todo []string
	for _, b := range files {
		if trash[b.hash] == nil {
			todo = append(todo, b.hash)
		}
		trash[b.hash] = append(trash[b.hash], b)
	}
	for _, h := range rows {
		if trash[h] == nil {
			todo = append(todo, h)
		}
	}
	var fixed, dropped int
	for len(todo) > 0 {
		taken := 0
		held, err := s.pruneTx(ctx, "repair", func(c pruneConn) error {
			taken = 0
			t0 := time.Now()
			for k, h := range todo[:min(len(todo), pruneContentBatch)] {
				if k > 0 && time.Since(t0) >= pruneTxBudget {
					return nil // the rest in the next transaction
				}
				taken = k + 1
				if !validHash(h) {
					continue
				}
				var trashed, row bool
				var base string
				if err := c.QueryRowContext(ctx, `SELECT
					COALESCE((SELECT trashed FROM prune_pending WHERE hash = ?1), 0),
					EXISTS (SELECT 1 FROM content WHERE hash = ?1),
					COALESCE((SELECT base FROM content WHERE hash = ?1), '')`, h).Scan(&trashed, &row, &base); err != nil {
					return err
				}
				for _, b := range trash[h] {
					file, real := s.trashFile(b), s.blobFile(b)
					if gone(file) {
						continue
					}
					if !trashed && row && b.base == base && gone(real) {
						if err := mkdir0700(filepath.Dir(real)); err != nil {
							return err
						}
						if err := os.Rename(file, real); err != nil {
							return err
						}
						fixed++
						continue
					}
					if err := os.Remove(file); err != nil && !errors.Is(err, fs.ErrNotExist) {
						return err
					}
				}
				if trashed {
					if _, err := c.ExecContext(ctx, `DELETE FROM prune_pending WHERE hash = ?`, h); err != nil {
						return err
					}
					dropped++
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
		todo = todo[taken:]
		if res != nil {
			res.Batches++
			if held > res.LongestLock {
				res.LongestLock, res.LongestStep = held, "repair"
			}
		}
		if len(todo) == 0 {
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

// interrupted reports whether a cleanup stopped before its end: a session still marked, a
// queue row marked trashed, or a file in the trash folder. Content queued by normal use is
// not a sign of one.
func (s *Store) interrupted(ctx context.Context, q interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (bool, error) {
	var yes bool
	if err := q.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM prune_marks)
		OR EXISTS (SELECT 1 FROM prune_pending WHERE trashed = 1)`).Scan(&yes); err != nil || yes {
		return yes, err
	}
	files, err := s.trashFiles()
	return len(files) > 0, err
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

// SessionIdents lists every session the store holds anything of that readers see:
// exchanges, hook events, effects or snapshot rows.
func (c *CtxReader) SessionIdents() ([]SessionIdent, error) {
	rows, err := c.r.db.QueryContext(c.ctx, `SELECT principal_id, client, session_key FROM exchanges
			WHERE session_key IS NOT NULL AND `+liveExchange("exchanges")+`
		UNION SELECT principal_id, client, session_key FROM hook_events
			WHERE session_key IS NOT NULL AND `+liveHook("hook_events")+`
		UNION SELECT principal_id, client, session_key FROM effects
			WHERE session_key IS NOT NULL AND `+liveEffect("effects")+`
		UNION SELECT principal_id, client, session_key FROM effect_snapshots es WHERE NOT EXISTS (
			SELECT 1 FROM prune_marks pm WHERE pm.principal_id = es.principal_id AND pm.client = es.client
				AND pm.session_key = es.session_key)`)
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
