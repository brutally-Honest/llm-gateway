package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/logging"
)

// The upgrade to shared lists (spec 079, ADR 0034). Step 1 is part of migration 11, in its one
// transaction: each call's rows are stored again by the rules of lists.go, then the whole list
// of every call is compared with its old rows, and only then the old table goes. Step 2 comes
// after that commit: VACUUM rewrites the database file, which is when the space is given back.
// A stop in step 1 leaves the old store, and one in step 2 the new store in a file that is
// still large: prune_state.rewrite says so, and the next start tries again.
//
// Both steps run on the writer connection before the store is used, and hold a lock on the
// store's folder, so that a second program waits and a reader can say what goes on.

// The steps of an upgrade.
const (
	UpgradeShare   = "share"   // storing the repeated messages once
	UpgradeCompare = "compare" // comparing every call with its old rows
	UpgradeFinish  = "finish"  // removing the old rows
	UpgradeRewrite = "rewrite" // making the file smaller
	UpgradeWait    = "wait"    // another program upgrades this store
)

// UpgradeProgress is where an upgrade is. Done and Total count rows; they are zero in a step
// that cannot say how far it is.
type UpgradeProgress struct {
	Step        string
	Done, Total int64
	Elapsed     time.Duration // since the upgrade began
}

// Words says it for a person: what it does now, how far, and the time so far.
func (p UpgradeProgress) Words() string {
	what := map[string]string{
		UpgradeShare:   "step 1 of 4, storing repeated messages once",
		UpgradeCompare: "step 2 of 4, comparing every call with its old form",
		UpgradeFinish:  "step 3 of 4, removing the old copies",
		UpgradeRewrite: "step 4 of 4, making the file smaller",
		UpgradeWait:    "waiting for another program that is upgrading it",
	}[p.Step]
	if p.Total > 0 {
		what += fmt.Sprintf(", %d%%", p.Done*100/p.Total)
	}
	return what + ", " + p.Elapsed.Round(time.Second).String() + " so far"
}

// NoRoomError says that an upgrade did not start because the disk has too little free space.
// Nothing was changed.
type NoRoomError struct {
	Dir        string
	Need, Free uint64
}

// Reason says how much is needed, for a log line and for a person.
func (e *NoRoomError) Reason() string {
	return fmt.Sprintf("upgrading the store needs about %s of free disk space and %s is free: free some space, then start it again. The store was not changed",
		gigabytes(e.Need), gigabytes(e.Free))
}

func (e *NoRoomError) Error() string { return e.Dir + ": " + e.Reason() }

func gigabytes(n uint64) string { return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30)) }

// UpgradeDifferError says that the comparison of an upgrade found a difference, and which call
// has it. Nothing was changed.
type UpgradeDifferError struct{ what string }

// Reason is what was found, without any stored text.
func (e *UpgradeDifferError) Reason() string {
	return "the upgrade of the store stopped: " + e.what + "; nothing was changed"
}

func (e *UpgradeDifferError) Error() string { return e.what + "; nothing was changed" }

// ErrUpgrading is the error of a read of a store that is being upgraded at this moment.
var ErrUpgrading = fmt.Errorf("%w: it is being upgraded now; try again when that is done", ErrOldSchema)

// OpenOptions changes how a store is opened.
type OpenOptions struct {
	// Progress, when set, is called as an upgrade goes, never by two goroutines at once.
	Progress func(UpgradeProgress)
	// NoUpgrade refuses a store that needs an upgrade (ErrOldSchema, ErrUpgrading), and leaves
	// alone a file that is still to be made smaller: for a command that may run beside the gateway.
	NoUpgrade bool
}

// progressEvery is how often an upgrade says how far it is; a var so tests can change it.
var progressEvery = 250 * time.Millisecond

// upgradeStep, when set (tests only), runs at each named point of an upgrade; an error stops it
// there. q runs statements in the upgrade's own transaction.
var upgradeStep func(name string, q upgradeQuerier) error

type upgradeQuerier interface {
	ExecContext(ctx context.Context, q string, args ...any) (sql.Result, error)
}

func atStep(name string, q upgradeQuerier) error {
	if upgradeStep == nil {
		return nil
	}
	return upgradeStep(name, q)
}

// upgrade is one run.
type upgrade struct {
	dir    string
	log    *zap.Logger
	report func(UpgradeProgress)
	start  time.Time
	last   time.Time
}

func (u *upgrade) say(step string, done, total int64) {
	if u.report == nil || done > 0 && time.Since(u.last) < progressEvery {
		return
	}
	u.last = time.Now()
	u.report(UpgradeProgress{Step: step, Done: done, Total: total, Elapsed: time.Since(u.start)})
}

// ticking reports a step that is one statement: its time goes on until stop is called.
func (u *upgrade) ticking(step string) (stop func()) {
	u.say(step, 0, 0)
	if u.report == nil {
		return func() {}
	}
	quit := make(chan struct{})
	done := logging.Go(zap.NewNop(), "store upgrade progress", func() error {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-quit:
				return nil
			case <-t.C:
				u.say(step, 0, 0)
			}
		}
	})
	return func() {
		close(quit)
		<-done
	}
}

// logProgress reports an upgrade in the log: each step, and then at most every ten seconds.
func logProgress(log *zap.Logger) func(UpgradeProgress) {
	var step string
	var last time.Time
	return func(p UpgradeProgress) {
		if p.Step == step && time.Since(last) < 10*time.Second {
			return
		}
		step, last = p.Step, time.Now()
		log.Info("upgrading the store: " + p.Words())
	}
}

// storeState is what Open asks a store before it uses it.
type storeState struct {
	version int
	rewrite bool // the file is still to be made smaller
}

func readState(ctx context.Context, db rowQuerier) (st storeState, err error) {
	if err := db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&st.version); err != nil {
		return st, fmt.Errorf("read user_version: %w", err)
	}
	if st.version >= listsVersion {
		if err := db.QueryRowContext(ctx, `SELECT rewrite FROM prune_state WHERE id = 1`).Scan(&st.rewrite); err != nil {
			return st, fmt.Errorf("read the upgrade's state: %w", err)
		}
	}
	return st, nil
}

// upgrade brings the store to this version (migrate), and makes its file smaller when that is
// still to do. Only step 1 can fail it: a file that stays large is right.
func (s *Store) upgrade(ctx context.Context, o OpenOptions) error {
	st, err := readState(ctx, s.db)
	if err != nil {
		return err
	}
	switch {
	case st.version > len(migrations):
		return &NewSchemaError{Has: st.version, Knows: len(migrations)}
	case st.version == len(migrations) && (!st.rewrite || o.NoUpgrade):
		return nil
	case st.version == 0:
		return migrate(ctx, s.db, nil) // a new store, or one that another program makes right now
	case o.NoUpgrade && folderLocked(s.dir):
		return ErrUpgrading
	case o.NoUpgrade:
		return fmt.Errorf("%w (database version %d, gateway knows %d); start the gateway once to upgrade it", ErrOldSchema, st.version, len(migrations))
	}
	u := &upgrade{dir: s.dir, log: s.log, report: o.Progress, start: time.Now()}
	if u.report == nil && s.log != nil {
		u.report = logProgress(s.log)
	}
	unlock, err := u.lockFolder(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	if st, err = readState(ctx, s.db); err != nil { // another program may have done it meanwhile
		return err
	}
	back, err := u.tempFiles(ctx, s.db)
	if err != nil {
		return err
	}
	defer back()
	if st.version < len(migrations) {
		if err := migrate(ctx, s.db, u); err != nil {
			return err
		}
		if st, err = readState(ctx, s.db); err != nil {
			return err
		}
	}
	if !st.rewrite {
		return nil
	}
	if err := u.rewrite(ctx, s.db); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if s.log != nil {
			reason := err.Error()
			if noRoom := (*NoRoomError)(nil); errors.As(err, &noRoom) {
				reason = fmt.Sprintf("it needs about %s of free disk space and %s is free", gigabytes(noRoom.Need), gigabytes(noRoom.Free))
			}
			s.log.Warn("the store is upgraded and complete, but its file could not be made smaller; the next start tries again", zap.String("reason", reason))
		}
	}
	return nil
}

// lockFolder locks the store's folder for the upgrade. The system ends the lock with the
// process, so a stop leaves nothing. It is the folder and not the database file: SQLite has
// its own locks on that, and they end when any handle of the file is closed.
func (u *upgrade) lockFolder(ctx context.Context) (unlock func(), err error) {
	f, err := os.Open(u.dir)
	if err != nil {
		return nil, err
	}
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return func() { _ = f.Close() }, nil
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			// A file system without locks: the write lock of step 1 still lets one in at a time.
			_ = f.Close()
			return func() {}, nil
		}
		u.say(UpgradeWait, 0, 0)
		if err := sleep(ctx, progressEvery); err != nil {
			_ = f.Close()
			return nil, err
		}
	}
}

// folderLocked says that an upgrade of the store in dir is going on.
func folderLocked(dir string) bool {
	f, err := os.Open(dir)
	if err != nil {
		return false
	}
	defer func() { _ = f.Close() }()
	return errors.Is(syscall.Flock(int(f.Fd()), syscall.LOCK_SH|syscall.LOCK_NB), syscall.EWOULDBLOCK)
}

// tempDirMu: SQLite has one folder for temporary files in the whole process.
var tempDirMu sync.Mutex

// sqliteTempPrefix starts the name of each temporary file SQLite makes.
const sqliteTempPrefix = "etilqs_"

// tempFiles makes SQLite keep its temporary files in the store's folder while the upgrade runs,
// and removes what a stopped one left there. They are as large as the database, and the folder
// SQLite takes by itself, /var/tmp or /tmp, can be in memory or on a small disk.
func (u *upgrade) tempFiles(ctx context.Context, db *sql.DB) (back func(), err error) {
	old, err := filepath.Glob(filepath.Join(globLiteral(u.dir), sqliteTempPrefix+"*"))
	if err != nil {
		return nil, err
	}
	for _, f := range old {
		if err := os.Remove(f); err != nil && u.log != nil {
			u.log.Warn("a leftover temporary file could not be removed", zap.String("path", f), zap.Error(err))
		}
	}
	tempDirMu.Lock()
	// temp_store = FILE: with MEMORY the rewritten database would be in memory.
	set := `PRAGMA temp_store = FILE; PRAGMA temp_store_directory = '` + strings.ReplaceAll(u.dir, `'`, `''`) + `'`
	if _, err := db.ExecContext(ctx, set); err != nil {
		tempDirMu.Unlock()
		return nil, fmt.Errorf("set the folder for temporary files: %w", err)
	}
	return func() {
		_, _ = db.ExecContext(context.Background(), `PRAGMA temp_store_directory = ''`)
		tempDirMu.Unlock()
	}, nil
}

// globLiteral escapes path for use in a pattern.
func globLiteral(path string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(path)
}

// need fails when dir's disk has less free space than an upgrade step wants.
func (u *upgrade) need(bytes int64) error {
	free, err := freeSpace(u.dir)
	if err != nil {
		return nil // not known: a full disk stops the step without harm
	}
	if want := uint64(max(bytes, 0)); free < want {
		return &NoRoomError{Dir: u.dir, Need: want, Free: free}
	}
	return nil
}

// usedBytes is the size of the database without its free pages.
func usedBytes(ctx context.Context, q rowQuerier) (n int64, err error) {
	err = q.QueryRowContext(ctx, `SELECT ((SELECT page_count FROM pragma_page_count) - (SELECT freelist_count FROM pragma_freelist_count))
		* (SELECT page_size FROM pragma_page_size)`).Scan(&n)
	return n, err
}

// createEventsSQL is the events table of migration 1, without its index; shareOldLists makes
// the table again with it.
const createEventsSQL = `
CREATE TABLE events (
  request_id     TEXT NOT NULL REFERENCES exchanges(request_id),
  seq            INTEGER NOT NULL,
  kind           TEXT NOT NULL,
  schema_version INTEGER NOT NULL,
  principal_id   TEXT NOT NULL,
  source         TEXT,
  partial        INTEGER NOT NULL,
  content_hash   TEXT REFERENCES content(hash),
  tool_call_id   TEXT,
  payload        TEXT NOT NULL,
  PRIMARY KEY (request_id, seq)
) WITHOUT ROWID;
`

// keepSharedSQL refuses to delete a row another call shares, whoever asks: a gateway from
// before the upgrade that still runs knows nothing of shares.
const keepSharedSQL = `
CREATE TRIGGER events_shared BEFORE DELETE ON events
WHEN EXISTS (SELECT 1 FROM event_shares WHERE source = OLD.request_id AND OLD.seq BETWEEN 1 AND up_to)
BEGIN SELECT RAISE(ABORT, 'another call shares this row'); END;
`

type rowsQuerier interface {
	rowQuerier
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
}

// oldCall is one call of the store as it was.
type oldCall struct {
	id   string
	rows int64
}

// shareOldLists is step 1, inside the migration's transaction: it stores the rows of every call
// again, in a new events table, by the rules recording uses; compares; and drops the old table.
func (u *upgrade) shareOldLists(ctx context.Context, conn *sql.Conn) error {
	u.say(UpgradeShare, 0, 0)
	calls, total, need, err := oldCalls(ctx, conn)
	if err != nil || total == 0 {
		return err
	}
	if err := u.need(need); err != nil {
		return err
	}
	// Foreign keys stay on, and the work is one call at a time, so it can be stopped between two.
	for _, q := range []string{`ALTER TABLE events RENAME TO events_old`, createEventsSQL} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("make the new table: %w", err)
		}
	}
	// The digests of this run only: the store records nothing yet.
	s := &Store{lists: &bodyCache{limit: listCacheBytes}}
	if err := u.copyLists(ctx, conn, s, calls, total); err != nil {
		return err
	}
	if err := atStep("shared", conn); err != nil {
		return err
	}
	if err := u.compareLists(ctx, conn, calls, total); err != nil {
		return err
	}
	if err := atStep("compared", conn); err != nil {
		return err
	}
	defer u.ticking(UpgradeFinish)()
	for _, q := range []string{
		`DROP TABLE events_old`,
		`CREATE INDEX events_content ON events(content_hash)`,
		`UPDATE prune_state SET rewrite = 1 WHERE id = 1`,
	} {
		if _, err := conn.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("replace the old table: %w", err)
		}
	}
	return atStep("replaced", conn)
}

// oldCalls lists every call, session by session in time order, with its number of rows, and
// guesses the free space the upgrade needs.
func oldCalls(ctx context.Context, conn rowsQuerier) (calls []oldCall, total, need int64, err error) {
	var any bool
	if err := conn.QueryRowContext(ctx, `SELECT EXISTS (SELECT 1 FROM events)`).Scan(&any); err != nil || !any {
		return nil, 0, 0, err
	}
	rows, err := conn.QueryContext(ctx, `SELECT e.request_id, COALESCE(e.principal_id || char(0) || e.client || char(0) || e.session_key, ''),
		COALESCE((SELECT MAX(seq) + 1 FROM events WHERE request_id = e.request_id), 0)
		FROM exchanges e ORDER BY e.principal_id, e.client, e.session_key, e.started_at, e.rowid`)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("list the calls: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var own estimate
	for rows.Next() {
		var c oldCall
		var session string
		if err := rows.Scan(&c.id, &session, &c.rows); err != nil {
			return nil, 0, 0, fmt.Errorf("list the calls: %w", err)
		}
		if c.rows == 0 {
			continue
		}
		calls = append(calls, c)
		total += c.rows
		own.add(session, c.rows)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, 0, fmt.Errorf("list the calls: %w", err)
	}
	need, err = own.space(ctx, conn, total)
	if err != nil {
		return nil, 0, 0, fmt.Errorf("estimate the space: %w", err)
	}
	return calls, total, need, nil
}

// estimate guesses how many rows stay after step 1, from the lengths of the lists alone.
type estimate struct {
	session string
	full    int64 // the length of the present full list
	own     int64 // rows of their own of the calls since
	rows    int64
}

func (e *estimate) add(session string, n int64) {
	const edited = 4 // the request, and the last messages, which a client marks anew each time
	if session == "" || session != e.session || n < e.full/2 || e.own >= e.full || max(n-e.full, 0)+edited > n/2 {
		e.session, e.full, e.own = session, n, 0
		e.rows += n
		return
	}
	add := min(n, max(n-e.full, 0)+edited)
	e.own += add
	e.rows += add
}

// space is the free space the upgrade needs: the log of step 1, which holds the new rows, and
// twice the new database, for the rewritten copy and the log it is put in place with. An
// average row's size comes from a sample. A wrong guess costs a run that stops with the store
// unchanged, never a row.
func (e *estimate) space(ctx context.Context, conn rowsQuerier, total int64) (int64, error) {
	used, err := usedBytes(ctx, conn)
	if err != nil {
		return 0, err
	}
	var row sql.NullFloat64
	// 64 characters of hash and 36 of request id are in the index as well.
	if err := conn.QueryRowContext(ctx, `SELECT AVG(length(payload) + 2 * length(request_id) + 2 * COALESCE(length(content_hash), 0)
		+ length(principal_id) + COALESCE(length(tool_call_id), 0) + 40) FROM (SELECT * FROM events LIMIT 20000)`).Scan(&row); err != nil {
		return 0, err
	}
	old := min(int64(row.Float64*float64(total)), used)
	rows := int64(float64(old) * float64(e.rows) / float64(total) * 1.25)
	return rows + rewriteNeed(used-old+rows), nil
}

// copyLists stores every call's rows in the new table.
func (u *upgrade) copyLists(ctx context.Context, conn *sql.Conn, s *Store, calls []oldCall, total int64) error {
	read, err := conn.PrepareContext(ctx, `SELECT `+eventColumns+` FROM events_old WHERE request_id = ? ORDER BY seq`)
	if err != nil {
		return fmt.Errorf("share the lists: %w", err)
	}
	defer func() { _ = read.Close() }()
	write, err := conn.PrepareContext(ctx, `INSERT INTO events (request_id, `+eventColumns+`)
		SELECT request_id, `+eventColumns+` FROM events_old WHERE request_id = ?1 AND NOT seq BETWEEN 1 AND ?2`)
	if err != nil {
		return fmt.Errorf("share the lists: %w", err)
	}
	defer func() { _ = write.Close() }()
	var done int64
	for i, c := range calls {
		if err := ctx.Err(); err != nil {
			return err
		}
		list, err := readList(read, c.id, c.rows)
		if err != nil {
			return fmt.Errorf("read the rows of call %s: %w", c.id, err)
		}
		digests := shareable(list)
		shared, err := s.shareList(context.Background(), conn, c.id, len(list), digests)
		if err != nil {
			return err
		}
		if _, err := write.Exec(c.id, shared.upTo); err != nil {
			return fmt.Errorf("store the rows of call %s: %w", c.id, err)
		}
		if shared.source == "" && len(digests) > 0 {
			s.lists.put(c.id, digests)
		}
		done += c.rows
		u.say(UpgradeShare, done, total)
		if i == len(calls)/2 {
			if err := atStep("sharing", conn); err != nil {
				return err
			}
		}
	}
	return nil
}

func readList(read *sql.Stmt, id string, size int64) ([]listRow, error) {
	rows, err := read.Query(id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]listRow, 0, min(size, 1<<16))
	for rows.Next() {
		out = append(out, listRow{})
		if err := scanListRow(rows, &out[len(out)-1]); err != nil {
			return nil, err
		}
	}
	return out, rows.Err()
}

// compareSQL counts, for call ?1: its old rows, the rows its new list has, and those of them
// that are equal to an old row in every column. The new list is read with the statement every
// reader uses. All three are the same number only when the lists are the same: seq is unique
// in the old rows, and no row of the call's own may have the seq of one it shares.
const compareSQL = `SELECT (SELECT COUNT(*) FROM events_old WHERE request_id = ?1), COUNT(*),
	COALESCE(SUM(o.request_id IS n.request_id AND o.seq IS n.seq AND o.kind IS n.kind
		AND o.schema_version IS n.schema_version AND o.principal_id IS n.principal_id AND o.source IS n.source
		AND o.partial IS n.partial AND o.content_hash IS n.content_hash AND o.tool_call_id IS n.tool_call_id
		AND o.payload IS n.payload), 0),
	EXISTS (SELECT 1 FROM event_shares s JOIN events e ON e.request_id = s.request_id AND e.seq BETWEEN 1 AND s.up_to
		WHERE s.request_id = ?1)
	FROM (` + listSQL + `) n LEFT JOIN events_old o ON o.request_id = ?1 AND o.seq = n.seq`

// compareLists compares the new list of every call with its old rows.
func (u *upgrade) compareLists(ctx context.Context, conn *sql.Conn, calls []oldCall, total int64) error {
	st, err := conn.PrepareContext(ctx, compareSQL)
	if err != nil {
		return fmt.Errorf("compare the lists: %w", err)
	}
	defer func() { _ = st.Close() }()
	u.say(UpgradeCompare, 0, total)
	var done, compared int64
	for _, c := range calls {
		if err := ctx.Err(); err != nil {
			return err
		}
		var was, is, equal int64
		var twice bool
		if err := st.QueryRow(c.id).Scan(&was, &is, &equal, &twice); err != nil {
			return fmt.Errorf("compare call %s: %w", c.id, err)
		}
		if was != is || was != equal || twice {
			return &UpgradeDifferError{fmt.Sprintf("the new list of call %s is not its old one (%d rows before, %d now, %d equal)", c.id, was, is, equal)}
		}
		compared += was
		done += c.rows
		u.say(UpgradeCompare, done, total)
	}
	// Every old row belongs to one of these calls.
	var all int64
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM events_old`).Scan(&all); err != nil {
		return fmt.Errorf("count the old rows: %w", err)
	}
	if all != compared {
		return &UpgradeDifferError{fmt.Sprintf("%d old rows were compared and there are %d", compared, all)}
	}
	return nil
}

// rewrite is step 2. VACUUM writes the database anew in a temporary file, then puts that in
// place in one transaction, so a stop at any moment leaves a whole database.
func (u *upgrade) rewrite(ctx context.Context, db *sql.DB) error {
	used, err := usedBytes(ctx, db)
	if err != nil {
		return fmt.Errorf("make the file smaller: %w", err)
	}
	// Empty the log of step 1 first: its space is counted as free below. A reader can keep it.
	_, _ = db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	if err := u.need(rewriteNeed(used)); err != nil {
		return err
	}
	if err := atStep("rewrite", db); err != nil {
		return err
	}
	stop := u.ticking(UpgradeRewrite)
	_, err = db.ExecContext(ctx, `VACUUM`)
	stop()
	if err != nil {
		return fmt.Errorf("make the file smaller: %w", err)
	}
	if err := atStep("rewritten", db); err != nil {
		return err
	}
	if _, err := db.ExecContext(ctx, `UPDATE prune_state SET rewrite = 0 WHERE id = 1`); err != nil {
		return fmt.Errorf("note that the file is smaller: %w", err)
	}
	_, _ = db.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	return nil
}

// FileToShrink is the free space it takes to make the file of an upgraded store smaller, which
// each start of the gateway tries; 0 when that is done.
func (c *CtxReader) FileToShrink() (uint64, error) {
	st, err := readState(c.ctx, c.r.db)
	if err != nil {
		return 0, fmt.Errorf("store %s: %w", c.r.path, err)
	}
	if !st.rewrite {
		return 0, nil
	}
	used, err := usedBytes(c.ctx, c.r.db)
	if err != nil {
		return 0, fmt.Errorf("store %s: %w", c.r.path, err)
	}
	return uint64(rewriteNeed(used)), nil
}

// rewriteNeed is the free space of the rewrite: the new copy, and the log it is put in place with.
func rewriteNeed(used int64) int64 { return 2*used + 16<<20 }

// Upgrading says that the store in dir is being upgraded at this moment, by any program.
func Upgrading(dir string) bool { return folderLocked(dir) }

// StartWrites says that the next start of a gateway on the store in dir first upgrades it or makes
// its file smaller, which takes the store away from every other program for that time. false when
// that cannot be said.
func StartWrites(ctx context.Context, dir string) bool {
	path := filepath.Join(dir, DBName)
	if _, err := os.Stat(path); err != nil {
		return false
	}
	db, err := sql.Open("sqlite", readerDSN(path))
	if err != nil {
		return false
	}
	defer func() { _ = db.Close() }()
	st, err := readState(ctx, db)
	return err == nil && st.version > 0 && (st.version < len(migrations) || st.version == len(migrations) && st.rewrite)
}

// UpgradeCheck is what an upgrade of a store would be.
type UpgradeCheck struct {
	Calls int    // the calls it goes through
	Need  uint64 // the free space it takes, a guess on the safe side
}

// CheckUpgrade looks at the store in dir, without writing it, and says whether an older gateway
// wrote it: nil when there is no store or nothing to upgrade. A file that is still to be made
// smaller is no upgrade (FileToShrink).
func CheckUpgrade(ctx context.Context, dir string) (*UpgradeCheck, error) {
	path := filepath.Join(dir, DBName)
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	db, err := sql.Open("sqlite", readerDSN(path))
	if err != nil {
		return nil, fmt.Errorf("open store %s: %w", path, err)
	}
	defer func() { _ = db.Close() }()
	st, err := readState(ctx, db)
	switch {
	case err != nil:
		return nil, fmt.Errorf("store %s: %w", path, err)
	case st.version > len(migrations):
		return nil, &NewSchemaError{Has: st.version, Knows: len(migrations)}
	case st.version == 0 || st.version == len(migrations):
		return nil, nil
	case folderLocked(dir):
		return nil, ErrUpgrading
	}
	calls, _, need, err := oldCalls(ctx, db)
	if err != nil {
		return nil, fmt.Errorf("store %s: %w", path, err)
	}
	return &UpgradeCheck{Calls: len(calls), Need: uint64(need)}, nil
}
