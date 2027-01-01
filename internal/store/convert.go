package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/klauspost/compress/zstd"
	"go.uber.org/zap"
)

// The conversion of old request bodies (spec 078): a background job that turns the bodies
// stored whole before step 10 into deltas, by the rules recording uses (delta.go). The rows
// say what is left: a request body in a file with no base and no row in whole_bodies. So it
// goes on where it stopped, and a body it could not make smaller is not tried again.
//
// For each body: the old file is read and its hash checked; the delta is written under its own
// name and synced; both files are read back from the disk, the body is rebuilt and its hash
// checked; one short transaction, synced, switches the row; only then the old file goes, in a
// transaction that looks at the row again. A stop anywhere leaves a row whose files are there,
// and at most a file no row uses, which the sweep removes.

var (
	// convertQuiet is how long nothing must have been recorded before a body is converted.
	convertQuiet = 200 * time.Millisecond
	// convertPauseMin and convertPauseMax bound the pause after each body, which is as long as
	// the body took: the job works at most half the time.
	convertPauseMin = 10 * time.Millisecond
	convertPauseMax = time.Second
	// convertRetry is how long it waits for space before it looks again.
	convertRetry = time.Minute
	// convertMinFree is the free space below which it waits.
	convertMinFree = uint64(1 << 30)
	// freeSpace is how many bytes of dir's disk the gateway may still use.
	freeSpace = func(dir string) (uint64, error) {
		var st syscall.Statfs_t
		if err := syscall.Statfs(dir, &st); err != nil {
			return 0, err
		}
		return uint64(st.Bavail) * uint64(st.Bsize), nil //nolint:unconvert // narrower off Linux
	}
)

// What the conversion waits for.
const (
	WaitRecording = "recording" // a call is being recorded
	WaitCleanup   = "cleanup"   // a cleanup runs
	WaitDisk      = "disk"      // too little free space
)

// ConvertProgress is where the conversion is. Done and Total count the request bodies kept in
// files; they are zero before its first look at the store.
type ConvertProgress struct {
	Running     bool
	Done, Total int
	Waiting     string // one of the Wait constants; "" while it works
}

// converter is the conversion's part of a Store.
type converter struct {
	convertMu sync.Mutex // one conversion at a time
	progress  atomic.Pointer[ConvertProgress]
	writes    atomic.Int64 // writes going on
	lastWrite atomic.Int64 // when the last one ended, unix nanoseconds
	cleaning  atomic.Bool  // a cleanup runs in this process
}

// ConvertProgress reads the progress from memory: it never waits for the store.
func (s *Store) ConvertProgress() ConvertProgress {
	if p := s.progress.Load(); p != nil {
		return *p
	}
	return ConvertProgress{}
}

// processStart is what lastWrite counts from, so a clock that is set back changes nothing.
var processStart = time.Now()

// recording notes that a write goes on; call the returned func when it ended.
func (s *Store) recording() func() {
	s.writes.Add(1)
	return func() {
		s.lastWrite.Store(int64(time.Since(processStart)))
		s.writes.Add(-1)
	}
}

// ConvertResult is what a conversion did.
type ConvertResult struct {
	Converted int   // bodies that are deltas now
	Whole     int   // bodies that stay whole
	Skipped   int   // bodies left for the next start: a read failed, or the row changed meanwhile
	Before    int64 // stored bytes of the converted bodies, before and after
	After     int64
	Duration  time.Duration
}

// unsettled is the condition that the content row c is a body the conversion has not looked at.
const unsettled = `c.location = 'blob' AND c.base IS NULL AND NOT EXISTS (SELECT 1 FROM whole_bodies w WHERE w.hash = c.hash)`

// bodyCountsSQL counts the request bodies kept in files, and those not looked at yet.
const bodyCountsSQL = `SELECT COUNT(*), COALESCE(SUM(` + unsettled + `), 0) FROM
	(SELECT DISTINCT request_body AS hash FROM exchanges WHERE request_body IS NOT NULL) b
	JOIN content c ON c.hash = b.hash WHERE c.location = 'blob'`

func bodyCounts(ctx context.Context, q rowQuerier) (done, total int, err error) {
	var left int
	if err := q.QueryRowContext(ctx, bodyCountsSQL).Scan(&total, &left); err != nil {
		return 0, 0, fmt.Errorf("count request bodies: %w", err)
	}
	return total - left, total, nil
}

// BodyCounts reads how many of the request bodies kept in files the conversion is done with,
// and how many there are: the progress as the store itself says it, with or without a running
// gateway.
func (c *CtxReader) BodyCounts() (done, total int, err error) {
	if done, total, err = bodyCounts(c.ctx, c.r.db); err != nil {
		err = fmt.Errorf("store %s: %w", c.r.path, err)
	}
	return done, total, err
}

// conversion is one run.
type conversion struct {
	s      *Store
	db     *sql.DB // read-only
	dec    *zstd.Decoder
	cache  *bodyCache
	res    ConvertResult
	p      ConvertProgress
	warned bool // the wait for space it is in is in the log

	left    map[string]bool // bodies it skipped: two sessions can hold one
	failed  error           // the last write that failed
	failing int             // how many failed in a row
}

// ConvertBodies converts the old request bodies, newest sessions first and each session by
// time, until none is left or ctx ends. It is safe beside recording, cleanups and another process.
func (s *Store) ConvertBodies(ctx context.Context) (res ConvertResult, err error) {
	if !s.convertMu.TryLock() {
		return res, errors.New("a conversion is already running")
	}
	defer s.convertMu.Unlock()
	start := time.Now()
	// What a stop left: one look at the folder, also when nothing is left to convert.
	if err := s.sweepOrphanBlobs(ctx, &PruneResult{}); err != nil {
		if ctx.Err() != nil {
			return res, err
		}
		s.log.Warn("leftover files could not be removed", zap.Error(err)) // the bodies can still be converted
	}
	db, err := s.openRead()
	if err != nil {
		return res, err
	}
	defer func() { _ = db.Close() }()
	c := &conversion{s: s, db: db, dec: s.dec, cache: &bodyCache{limit: convertCacheBytes}, left: map[string]bool{}}
	if c.p.Done, c.p.Total, err = bodyCounts(ctx, db); err != nil {
		return res, fmt.Errorf("store %s: %w", s.path, err)
	}
	c.p.Running = c.p.Done < c.p.Total
	c.publish()
	defer func() {
		c.p.Running, c.p.Waiting = false, ""
		c.publish()
		c.res.Duration = time.Since(start)
		res = c.res
	}()
	if !c.p.Running {
		return res, nil
	}
	return res, c.run(ctx)
}

func (c *conversion) publish() { p := c.p; c.s.progress.Store(&p) }

func (c *conversion) run(ctx context.Context) error {
	var sessions []owner
	rows, err := c.db.QueryContext(ctx, `SELECT e.principal_id, e.client, e.session_key FROM exchanges e
		JOIN content c ON c.hash = e.request_body WHERE e.session_key IS NOT NULL AND `+unsettled+`
		GROUP BY e.principal_id, e.client, e.session_key ORDER BY MAX(e.started_at) DESC`)
	if err != nil {
		return fmt.Errorf("store %s: sessions to convert: %w", c.s.path, err)
	}
	for rows.Next() {
		var o owner
		if err := rows.Scan(&o.principal, &o.client, &o.key); err != nil {
			_ = rows.Close()
			return fmt.Errorf("store %s: sessions to convert: %w", c.s.path, err)
		}
		sessions = append(sessions, o)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return fmt.Errorf("store %s: sessions to convert: %w", c.s.path, err)
	}
	for _, o := range sessions {
		if err := c.session(ctx, o); err != nil {
			return err
		}
	}
	if err := c.loose(ctx); err != nil {
		return err
	}
	return c.failed // what it left because of it is tried again later
}

// notWritten leaves a body because of a write that failed, and goes on: one folder that
// cannot be written must not keep all other bodies as they are. Three in a row end the run.
func (c *conversion) notWritten(b oldBody, err error) error {
	err = fmt.Errorf("store %s: convert: %w", c.s.path, err)
	c.skip(b, err)
	c.failed = err
	if c.failing++; c.failing >= 3 {
		return err
	}
	return nil
}

// oldBody is a request body of a session, as its row was when the session was listed.
type oldBody struct {
	fullCopy
	base  string
	whole bool
}

func (c *conversion) session(ctx context.Context, o owner) error {
	rows, err := c.db.QueryContext(ctx, `SELECT c.hash, c.size, COALESCE(c.base, ''),
		EXISTS (SELECT 1 FROM whole_bodies w WHERE w.hash = c.hash)
		FROM exchanges e JOIN content c ON c.hash = e.request_body
		WHERE e.principal_id = ? AND e.client = ? AND e.session_key = ? AND c.location = 'blob'
		ORDER BY e.started_at, e.rowid`, o.principal, o.client, o.key)
	if err != nil {
		return fmt.Errorf("store %s: bodies of a session: %w", c.s.path, err)
	}
	var bodies []oldBody
	seen := map[string]bool{}
	for rows.Next() {
		var b oldBody
		if err := rows.Scan(&b.hash, &b.size, &b.base, &b.whole); err != nil {
			_ = rows.Close()
			return fmt.Errorf("store %s: bodies of a session: %w", c.s.path, err)
		}
		if !seen[b.hash] && validHash(b.hash) {
			seen[b.hash] = true
			bodies = append(bodies, b)
		}
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return fmt.Errorf("store %s: bodies of a session: %w", c.s.path, err)
	}
	var fulls []fullCopy // the session's last full copies so far, newest first
	for _, b := range bodies {
		whole := b.whole
		if b.base == "" && !whole {
			again := c.left[b.hash]
			if whole, err = c.body(ctx, b, fulls); err != nil {
				return err
			}
			if !again {
				c.p.Done = min(c.p.Done+1, c.p.Total)
				c.publish()
			}
		}
		if whole {
			fulls = append([]fullCopy{b.fullCopy}, fulls[:min(len(fulls), deltaCandidates-1)]...)
		}
	}
	return nil
}

// errNoRoom reports a write that failed for lack of space, of a file or of the database.
func errNoRoom(err error) bool {
	const sqliteFull = 13
	var db interface{ Code() int }
	return errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EDQUOT) ||
		errors.As(err, &db) && db.Code()&0xff == sqliteFull
}

// body converts one body, waiting first for its turn, and again after a write with no space. It
// reports whether the body stays whole.
func (c *conversion) body(ctx context.Context, b oldBody, fulls []fullCopy) (whole bool, err error) {
	for {
		if err := c.turn(ctx); err != nil {
			return false, err
		}
		start := time.Now()
		whole, err = c.convert(ctx, b, fulls)
		if errNoRoom(err) {
			if err := c.noRoom(ctx); err != nil {
				return false, err
			}
			continue
		}
		if err != nil {
			return false, err
		}
		c.warned = false
		return whole, sleep(ctx, min(max(time.Since(start), convertPauseMin), convertPauseMax))
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return ctx.Err()
	}
}

// turn waits until nothing is being recorded, no cleanup runs and the disk has room.
func (c *conversion) turn(ctx context.Context) error {
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		why := ""
		if free, err := freeSpace(c.s.dir); err == nil && free < convertMinFree {
			if err := c.noRoom(ctx); err != nil {
				return err
			}
			continue
		}
		switch {
		case c.s.cleaning.Load():
			why = WaitCleanup
		case c.s.writes.Load() > 0 || time.Since(processStart)-time.Duration(c.s.lastWrite.Load()) < convertQuiet:
			why = WaitRecording
		}
		if c.p.Waiting != why {
			c.p.Waiting = why
			c.publish()
		}
		if why == "" {
			return nil
		}
		if err := sleep(ctx, convertQuiet/4); err != nil {
			return err
		}
	}
}

// noRoom waits for space, and says so once in the log for as long as it lasts.
func (c *conversion) noRoom(ctx context.Context) error {
	if c.p.Waiting != WaitDisk {
		c.p.Waiting = WaitDisk
		c.publish()
	}
	if !c.warned && c.s.log != nil {
		c.s.log.Warn("making older calls smaller waits: the disk is almost full",
			zap.Int("done", c.p.Done), zap.Int("total", c.p.Total))
	}
	c.warned = true
	return sleep(ctx, convertRetry)
}

// convert makes one body a delta, or notes that it stays whole.
func (c *conversion) convert(ctx context.Context, b oldBody, fulls []fullCopy) (whole bool, err error) {
	s := c.s
	old := s.blobPath(b.hash)
	body, err := readVerified(s.dir, c.dec, b.hash, b.size)
	if errors.Is(err, ErrContentUnavailable) {
		return c.keep(ctx, b) // missing or damaged: it is left as it is
	}
	if err != nil {
		c.skip(b, err)
		return false, nil
	}
	fi, err := os.Stat(old)
	if err != nil {
		c.skip(b, err)
		return false, nil
	}
	base, full, err := s.chooseFull(ctx, c.db, fulls, body, c.cache, newDeltaBatch())
	if err != nil {
		return false, fmt.Errorf("store %s: convert: %w", s.path, err)
	}
	if base == "" {
		if whole, err = c.keep(ctx, b); whole {
			c.cache.put(b.hash, body)
		}
		return whole, err
	}
	delta, err := encodeDelta(full, body)
	if err != nil {
		return false, fmt.Errorf("store %s: convert: %w", s.path, err)
	}
	if int64(len(delta)) >= fi.Size() {
		return c.keep(ctx, b)
	}
	blob := blobRef{b.hash, base}
	notSynced, err := s.writeFile(blob, delta)
	if err == nil {
		err = notSynced // the old file goes because this one is safe
	}
	if errNoRoom(err) {
		return false, err
	}
	if err != nil {
		return false, c.notWritten(b, err)
	}
	c.failing = 0
	if err := s.step("convert-written"); err != nil {
		return false, err
	}
	// The proof: both files as the disk has them, not what is in memory.
	var baseSize int64
	for _, f := range fulls {
		if f.hash == base {
			baseSize = f.size
		}
	}
	if _, err := readDelta(s.dir, c.dec, blob, b.size, baseSize); err != nil {
		c.cache.drop(base) // its file may have been damaged since: the next body looks again
		if rerr := c.drop(ctx, blob); rerr != nil {
			return false, rerr
		}
		c.skip(b, err)
		return false, nil
	}
	if err := s.step("convert-proved"); err != nil {
		return false, err
	}
	switched := false
	if _, err := s.lockedTx(ctx, "convert", true, func(t pruneConn) error {
		var err error
		switched, err = s.switchRow(ctx, t, blob)
		return err
	}); err != nil {
		return false, err
	}
	if !switched {
		if err := c.drop(ctx, blob); err != nil {
			return false, err
		}
		c.skip(b, errors.New("its row changed meanwhile"))
		return false, nil
	}
	if err := s.step("convert-commit"); err != nil {
		return false, err
	}
	if _, err := s.pruneTx(ctx, "convert-unlink", func(t pruneConn) error {
		_, err := s.removeUnused(ctx, t, blobRef{hash: b.hash}, true)
		return err
	}); err != nil {
		return false, err
	}
	c.res.Converted++
	c.res.Before += fi.Size()
	c.res.After += int64(len(delta))
	return false, nil
}

// switchRow makes the row of b.hash a delta against b.base, under the write lock. It refuses
// when the row is not a full copy any more, when a delta leans on it, or when b.base is not a
// full copy with its file.
func (s *Store) switchRow(ctx context.Context, t pruneConn, b blobRef) (bool, error) {
	if b.hash == b.base || !s.haveBlob(b) {
		return false, nil
	}
	n, err := t.exec(ctx, `UPDATE content SET base = ?2 WHERE hash = ?1 AND location = 'blob' AND base IS NULL
		AND NOT EXISTS (SELECT 1 FROM content d WHERE d.base = ?1)
		AND EXISTS (SELECT 1 FROM content f WHERE f.hash = ?2 AND f.location = 'blob' AND f.base IS NULL)`, b.hash, b.base)
	if err != nil {
		return false, fmt.Errorf("switch %s: %w", b.hash, err)
	}
	if n == 0 {
		return false, nil
	}
	return true, noteWhole(ctx, t, b.hash)
}

// removeUnused removes the file b if its row, read under the write lock, needs another one
// and has it, or if it has no row. It reports whether the file is gone. Unless the caller has
// proved it, the row's body is read from the files it needs first: b can be the only good copy.
func (s *Store) removeUnused(ctx context.Context, t pruneConn, b blobRef, proved bool) (bool, error) {
	row, exists, err := rowBlob(ctx, t, b.hash)
	if err != nil {
		return false, err
	}
	if exists && (row == b || !s.haveBlob(row)) {
		return false, nil
	}
	if exists && !proved {
		if err := s.readRow(ctx, t, row); err != nil {
			if cerr := ctx.Err(); cerr != nil {
				return false, cerr
			}
			s.log.Warn("a file no row uses is kept: the one in use cannot be read", zap.String("hash", b.hash), zap.Error(err))
			return false, nil
		}
	}
	if err := os.Remove(s.blobFile(b)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("remove %s: %w", s.blobFile(b), err)
	}
	return true, nil
}

// readRow checks that the body of row can be read from its files, and is the right one.
func (s *Store) readRow(ctx context.Context, q rowQuerier, row blobRef) error {
	var size int64
	var baseSize sql.NullInt64
	if err := q.QueryRowContext(ctx, `SELECT c.size, f.size FROM content c LEFT JOIN content f ON f.hash = c.base
		WHERE c.hash = ?`, row.hash).Scan(&size, &baseSize); err != nil {
		return err
	}
	var err error
	if row.base == "" {
		_, err = readVerified(s.dir, s.dec, row.hash, size)
	} else {
		_, err = readDelta(s.dir, s.dec, row, size, baseSize.Int64)
	}
	return err
}

// drop removes a delta file that is not going to be used.
func (c *conversion) drop(ctx context.Context, b blobRef) error {
	_, err := c.s.pruneTx(ctx, "convert-drop", func(t pruneConn) error {
		_, err := c.s.removeUnused(ctx, t, b, true)
		return err
	})
	return err
}

// keep notes that b stays whole, so it is not looked at again.
func (c *conversion) keep(ctx context.Context, b oldBody) (bool, error) {
	if _, err := c.s.pruneTx(ctx, "convert-keep", func(t pruneConn) error { return noteWhole(ctx, t, b.hash) }); err != nil {
		return false, err
	}
	c.res.Whole++
	return true, nil
}

// skip leaves b as it is, for the next run.
func (c *conversion) skip(b oldBody, err error) {
	if c.left[b.hash] {
		return
	}
	c.left[b.hash] = true
	c.res.Skipped++
	if c.s.log != nil {
		c.s.log.Info("a stored call is left as it is for now", zap.String("hash", b.hash), zap.Error(err))
	}
}

// loose notes the bodies of calls with no session: they stay whole.
func (c *conversion) loose(ctx context.Context) error {
	for {
		if err := c.turn(ctx); err != nil {
			return err
		}
		n := 0
		held, err := c.s.pruneTx(ctx, "convert-keep", func(t pruneConn) error {
			var err error
			n, err = t.exec(ctx, `INSERT OR IGNORE INTO whole_bodies (hash) SELECT DISTINCT c.hash FROM exchanges e
				JOIN content c ON c.hash = e.request_body WHERE e.session_key IS NULL AND `+unsettled+` LIMIT ?`, pruneContentBatch)
			return err
		})
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		c.res.Whole += n
		c.p.Done = min(c.p.Done+n, c.p.Total)
		c.publish()
		if err := c.s.yield(ctx, held); err != nil {
			return err
		}
	}
}
