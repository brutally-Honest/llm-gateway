// Package store is the capture store: a SQLite index and event database in
// <dir>/gateway.db, in WAL mode, written through one writer connection. Nothing
// outside this package knows the engine.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/klauspost/compress/zstd"
	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/logging"

	// The pure-Go SQLite driver, registered as "sqlite" (ADR 0004).
	_ "modernc.org/sqlite"
)

// DBName is the database file's name inside the capture directory.
const DBName = "gateway.db"

// busyTimeoutMS is how long a write waits on a lock held by a reader.
const busyTimeoutMS = 5000

// errFileGone marks the store failed after its database file was deleted or
// replaced. The store never recreates or reopens it; a restart does.
var errFileGone = errors.New("store file deleted or replaced")

// Store is the writer side of the capture store. It is safe for concurrent use;
// writes are serialized on its single connection.
type Store struct {
	dir  string
	path string
	db   *sql.DB
	log  *zap.Logger
	id   fileID        // the database file's device and inode at open
	enc  *zstd.Encoder // blobs; EncodeAll is safe for concurrent use
	dec  *zstd.Decoder // full copies; DecodeAll is safe for concurrent use

	fulls      *bodyCache    // recent full copies, for recording
	lists      *bodyCache    // the row digests of recent full lists (lists.go)
	deltaSlots chan struct{} // one value for each delta being encoded for recording
	// stepConn is the connection of the transaction a pruneStep hook runs in (tests only).
	stepConn *sql.Conn
	// spoilDelta, when set (tests only), changes a delta after it was made.
	spoilDelta func([]byte) []byte
	converter

	// beforeRows, when set (tests only), runs after a write's blobs are on disk and
	// before its transaction; an error from it fails the write there.
	beforeRows func() error
	// pruneStep, when set (tests only), runs at each named step of a cleanup; an error
	// stops the run there, as a crash would.
	pruneStep func(step string) error
	// fileFault, when set (tests only), runs before a blob file is written; its error is that
	// write's error.
	fileFault func() error
	// pruneMu lets one cleanup run at a time in this process (ErrPruneRunning).
	pruneMu sync.Mutex

	blobWriteFailures atomic.Int64 // blobs left unwritten in committed writes
	writeFailures     atomic.Int64 // failed data writes (not maintenance deletes)

	mu     sync.Mutex
	failed bool // sticky: the file was deleted or replaced
	warned bool // the "unreadable" warning has been logged

	// ckptStop and ckptDone end the background checkpointer (ADR 0029).
	ckptStop chan struct{}
	ckptDone chan struct{}
	ckptOnce sync.Once
	// ckptCopied counts the WAL frames the checkpointer has copied into the database, and
	// ckptPasses its passes.
	ckptCopied atomic.Int64
	ckptPasses atomic.Int64
	// ckptDirty is set by every commit on the writer connection, and ckptWake wakes the
	// checkpointer from its sleep (buffered, one).
	ckptDirty atomic.Bool
	ckptWake  chan struct{}
	// ckptShrinks counts the times the checkpointer truncated the WAL to zero bytes, and
	// ckptShrinkMax is the longest of those TRUNCATE checkpoints, in nanoseconds.
	ckptShrinks   atomic.Int64
	ckptShrinkMax atomic.Int64
}

// Checkpoints (ADR 0029). SQLite's automatic checkpoint runs inside the commit that pushes
// the WAL past its limit, on the one writer connection, so that write (a capture, or a
// cleanup transaction capture then waits behind) paid the whole checkpoint: 150 ms and
// more on a store of gigabytes. A separate connection now checkpoints every
// checkpointEvery while writes go on, PASSIVE, which takes SQLite's checkpointer lock and
// not the writer's, so writes go on meanwhile. With no write since its last pass it sleeps
// until the next commit wakes it. The automatic checkpoint stays as a backstop at
// walBackstopPages, so the WAL stays bounded if this loop ever stalls.
//
// A PASSIVE checkpoint never makes the WAL file smaller: SQLite reuses the file from its
// start, so after a burst (a cleanup, a long session) it stayed at its largest, up to the
// backstop's 64 MiB, for as long as the gateway ran. So when the checkpointer goes to sleep it
// runs one TRUNCATE checkpoint, which empties the file once every frame is copied. It runs on
// a connection with no busy timeout: if a write holds the lock or a reader still uses the WAL
// it gives up at once instead of waiting, and holding the lock it has only the frames written
// since the last pass to copy (none, as a rule) and a truncate to do. Given up, it is tried
// again every shrinkRetry, at most shrinkTries times, until the next write.
const (
	checkpointEvery  = 250 * time.Millisecond
	walBackstopPages = 16384 // 64 MiB at 4 KiB pages
	shrinkTries      = 12
)

// shrinkRetry is the wait between two tries to empty the WAL; a var so tests can shorten it.
var shrinkRetry = 5 * time.Second

// wrote tells the checkpointer that a transaction committed on the writer connection.
func (s *Store) wrote() {
	s.ckptDirty.Store(true)
	select {
	case s.ckptWake <- struct{}{}:
	default:
	}
}

// checkpoint runs PASSIVE checkpoints on its own connection until Close: one every
// checkpointEvery for as long as each interval saw a write, then none until the next. Each
// time it goes to sleep it empties the WAL file (shrink), retrying a few times if refused.
func (s *Store) checkpoint(db *sql.DB) error {
	defer close(s.ckptDone)
	defer func() { _ = db.Close() }()
	t := time.NewTimer(checkpointEvery)
	t.Stop()
	retry := time.NewTimer(shrinkRetry)
	retry.Stop()
	left := 0 // shrink attempts still to make while asleep
	for {
		var again <-chan time.Time
		if left > 0 {
			retry.Reset(shrinkRetry)
			again = retry.C
		}
		select {
		case <-s.ckptStop:
			retry.Stop()
			return nil
		case <-again:
			left--
			if s.shrink(db) {
				left = 0
			}
			continue
		case <-s.ckptWake:
			retry.Stop()
		}
		for {
			t.Reset(checkpointEvery)
			select {
			case <-s.ckptStop:
				t.Stop()
				return nil
			case <-t.C:
			}
			// A wake already queued is for writes this pass covers; a write from here on
			// sets ckptDirty again and queues a new one.
			select {
			case <-s.ckptWake:
			default:
			}
			s.ckptDirty.Store(false)
			s.ckptPasses.Add(1)
			// A failure (the file gone, a busy checkpointer in another process) is left
			// to the next pass or to the backstop.
			var busy, log, copied int64
			if err := db.QueryRow(`PRAGMA wal_checkpoint(PASSIVE)`).Scan(&busy, &log, &copied); err == nil && copied > 0 {
				s.ckptCopied.Add(copied)
			}
			if !s.ckptDirty.Load() {
				break // no write during the pass: sleep until one
			}
		}
		left = 0
		if !s.shrink(db) {
			left = shrinkTries
		}
	}
}

// shrink runs a TRUNCATE checkpoint and reports whether it emptied the WAL file. A write
// since the last pass skips it (the checkpointer is about to wake again). With no busy
// timeout on db it never waits: a write holding the lock or a reader still on the WAL makes it
// answer busy at once, and the WAL keeps its size until a later try.
func (s *Store) shrink(db *sql.DB) bool {
	if s.ckptDirty.Load() {
		return true
	}
	start := time.Now()
	var busy, log, copied int64
	if err := db.QueryRow(`PRAGMA wal_checkpoint(TRUNCATE)`).Scan(&busy, &log, &copied); err != nil || busy != 0 {
		return false
	}
	took := time.Since(start).Nanoseconds()
	for {
		m := s.ckptShrinkMax.Load()
		if took <= m || s.ckptShrinkMax.CompareAndSwap(m, took) {
			break
		}
	}
	s.ckptShrinks.Add(1)
	return true
}

// Failures counts what went wrong in writes since the store opened.
type Failures struct {
	BlobWrites int64 // blobs that could not be written in writes that committed; blobs of a failed write count in Writes only
	Writes     int64 // data writes that failed (SaveExchange, SaveParse, SaveHook, SaveEffects, SaveCheckpoint)
}

// Failures returns the counters.
func (s *Store) Failures() Failures {
	return Failures{BlobWrites: s.blobWriteFailures.Load(), Writes: s.writeFailures.Load()}
}

// counted adds a failed data write to the counter and returns err unchanged.
func (s *Store) counted(err error) error {
	if err != nil {
		s.writeFailures.Add(1)
	}
	return err
}

// fileID is a file's identity: device and inode.
type fileID struct {
	dev, ino uint64
}

// Open creates dir (0700) and gateway.db (0600) if needed, opens the single writer
// connection and migrates the schema. Every error names the path it is about.
func Open(dir string, log *zap.Logger) (*Store, error) {
	return OpenWith(context.Background(), dir, log, OpenOptions{})
}

// OpenWith is Open with options. A store of an older gateway is upgraded first, which can take
// minutes (upgrade.go); the end of ctx stops that and leaves the store as it was.
func OpenWith(ctx context.Context, dir string, log *zap.Logger, o OpenOptions) (*Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("open store %s: %w", dir, err)
	}
	// The umask can narrow MkdirAll's mode but not widen it, and an existing
	// directory keeps its mode.
	if err := os.Chmod(dir, 0o700); err != nil {
		return nil, fmt.Errorf("open store %s: %w", dir, err)
	}
	path := filepath.Join(dir, DBName)
	// Created before the driver opens it: SQLite gives -wal and -shm the database
	// file's mode, so all three are 0600.
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open store %s: %w", path, err)
	}
	err = f.Chmod(0o600)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return nil, fmt.Errorf("open store %s: %w", path, err)
	}

	db, err := sql.Open("sqlite", writerDSN(path))
	if err != nil {
		return nil, fmt.Errorf("open store %s: %w", path, err)
	}
	db.SetMaxOpenConns(1)
	// The one connection stays open, so the file identity checked before each write
	// is the one the connection writes to.
	db.SetMaxIdleConns(1)
	db.SetConnMaxLifetime(0)
	db.SetConnMaxIdleTime(0)

	enc, err := zstd.NewWriter(nil)
	if err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("open store %s: %w", path, err)
	}
	dec, err := zstd.NewReader(nil)
	if err != nil {
		_ = enc.Close()
		_ = db.Close()
		return nil, fmt.Errorf("open store %s: %w", path, err)
	}
	s := &Store{dir: dir, path: path, db: db, log: log, enc: enc, dec: dec,
		fulls: &bodyCache{limit: recordCacheBytes}, lists: &bodyCache{limit: listCacheBytes}, deltaSlots: make(chan struct{}, deltaWriters), ckptWake: make(chan struct{}, 1)}
	if err := s.init(ctx, o); err != nil {
		_ = enc.Close()
		dec.Close()
		_ = db.Close()
		return nil, fmt.Errorf("open store %s: %w", path, err)
	}
	ckpt, err := sql.Open("sqlite", checkpointDSN(path))
	if err != nil {
		_ = enc.Close()
		dec.Close()
		_ = db.Close()
		return nil, fmt.Errorf("open store %s: %w", path, err)
	}
	ckpt.SetMaxOpenConns(1)
	s.ckptStop, s.ckptDone = make(chan struct{}), make(chan struct{})
	logging.Go(log, "store checkpoints", func() error { return s.checkpoint(ckpt) })
	return s, nil
}

// init opens the connection, records the file's identity and migrates.
func (s *Store) init(ctx context.Context, o OpenOptions) error {
	if err := s.db.PingContext(ctx); err != nil {
		return err
	}
	fi, err := os.Stat(s.path)
	if err != nil {
		return err
	}
	id, ok := identity(fi)
	if !ok {
		return errors.New("cannot read the file's device and inode")
	}
	s.id = id
	if err := s.upgrade(ctx, o); err != nil {
		return err
	}
	// A cleanup stopped by a crash may have left a blob under its trash name; put it right
	// (spec 061 AC22). Best effort: it must never keep the gateway from starting (a cleanup
	// in another process may hold the write lock), and nothing depends on it meanwhile: the
	// hashes concerned are referenced by no row, a writer that stores one again rewrites
	// its blob under the write lock (ensureBlobs), and every cleanup run repairs first.
	if err := s.repairPrune(ctx, nil); err != nil && s.log != nil {
		s.log.Warn("store: could not finish an interrupted cleanup's file moves; the next cleanup will", zap.Error(err))
	}
	return nil
}

// writerDSN is the writer connection's DSN. The path goes through url.URL so a
// '?', '#' or '%' in it can't be read as part of the query.
func writerDSN(path string) string { return dsn(path, busyTimeoutMS) }

// checkpointDSN is the checkpointer's: no busy timeout, so a TRUNCATE checkpoint that would
// have to wait for a writer or a reader gives up at once and never holds the write lock
// while it waits (shrink).
func checkpointDSN(path string) string { return dsn(path, 0) }

func dsn(path string, busyMS int) string {
	q := url.Values{}
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", fmt.Sprintf("busy_timeout(%d)", busyMS))
	q.Add("_pragma", "synchronous(NORMAL)")
	q.Add("_pragma", "foreign_keys(ON)")
	q.Add("_pragma", fmt.Sprintf("wal_autocheckpoint(%d)", walBackstopPages))
	u := url.URL{Scheme: "file", OmitHost: true, Path: path, RawQuery: q.Encode()}
	return u.String()
}

// Close stops the checkpointer and closes the writer connection.
func (s *Store) Close() error {
	if s.ckptStop != nil {
		s.ckptOnce.Do(func() { close(s.ckptStop) })
		<-s.ckptDone
	}
	_ = s.enc.Close()
	s.dec.Close()
	if err := s.db.Close(); err != nil {
		return fmt.Errorf("close store %s: %w", s.path, err)
	}
	return nil
}

// write stores items and runs fn in one transaction on the writer connection. It
// first checks that the database file is still the one the store opened (research
// Q10, Q11), then puts every blob on disk, and only then opens the transaction that
// inserts the content rows, checks again under the write lock that every blob is on disk
// (a cleanup may have removed one since: ensureBlobs) and runs fn. A blob that could not
// be written is logged,
// not fatal: its content row is still inserted, so the row points at a missing blob
// and reads as content unavailable (spec 045 D5). Such blobs are counted only once
// the transaction commits; if the write fails, only the write failure counts (the
// whole call is lost, its blob with it). A later write of the same hash writes the
// missing blob and heals it.
func (s *Store) write(ctx context.Context, items []content, fn func(*sql.Tx) error) (err error) {
	defer func() {
		if err != nil {
			s.lists.clear() // it may hold the digests of rows that were rolled back
		}
	}()
	defer s.recording()()
	if err := s.checkFile(); err != nil {
		return err
	}
	items = dedup(items)
	bases, failed, err := s.writeBlobs(ctx, items)
	if err != nil {
		return fmt.Errorf("store %s: %w", s.path, err)
	}
	if s.beforeRows != nil {
		if err := s.beforeRows(); err != nil {
			return fmt.Errorf("store %s: %w", s.path, err)
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store %s: begin: %w", s.path, err)
	}
	if err := insertContent(ctx, tx, items, bases); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("store %s: %w", s.path, err)
	}
	blobsFailed, err := s.ensureBlobs(ctx, tx, items, failed)
	if err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("store %s: %w", s.path, err)
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("store %s: %w", s.path, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store %s: commit: %w", s.path, err)
	}
	s.wrote()
	s.blobWriteFailures.Add(int64(blobsFailed))
	return nil
}

// checkFile compares the database file's identity with the one recorded at open.
// A missing file or a changed device or inode fails the store for the rest of the
// run, logged once. Any other stat error is warned about once and left to the
// write itself, which can still succeed through the open handles.
func (s *Store) checkFile() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.failed {
		return fmt.Errorf("store %s: %w", s.path, errFileGone)
	}
	fi, err := os.Stat(s.path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		if !s.warned {
			s.warned = true
			s.log.Warn("store file unreadable: "+err.Error(), zap.String("path", s.path))
		}
		return nil
	}
	if err == nil {
		if id, ok := identity(fi); ok && id == s.id {
			return nil
		}
	}
	s.failed = true
	s.log.Error("store file deleted or replaced; restart the gateway to resume capture",
		zap.String("path", s.path))
	return fmt.Errorf("store %s: %w", s.path, errFileGone)
}

// identity reads a file's device and inode.
func identity(fi fs.FileInfo) (fileID, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return fileID{}, false
	}
	// The conversions matter off Linux, where Dev is a narrower integer.
	return fileID{dev: uint64(st.Dev), ino: uint64(st.Ino)}, true
}
