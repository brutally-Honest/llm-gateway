package store

import (
	"context"
	"database/sql"
	"os"
	"time"
)

// WriteInlineForTest stores one inline content row through the store's write path:
// the file check, then one transaction on the writer connection.
func (s *Store) WriteInlineForTest(ctx context.Context, hash string, data []byte) error {
	return s.write(ctx, nil, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			`INSERT OR IGNORE INTO content (hash, size, location, data) VALUES (?, ?, 'inline', ?)`,
			hash, len(data), data)
		return err
	})
}

// SetBeforeRowsHookForTest sets a hook that runs after a write's blobs are on disk
// and before its rows are written; an error from it fails the write there. nil
// removes it.
func (s *Store) SetBeforeRowsHookForTest(fn func() error) {
	s.beforeRows = fn
}

// PragmasForTest reads the writer connection's pragmas.
func (s *Store) PragmasForTest(ctx context.Context) map[string]string {
	out := map[string]string{}
	for _, p := range []string{"journal_mode", "busy_timeout", "synchronous", "foreign_keys", "wal_autocheckpoint"} {
		var v string
		if err := s.db.QueryRowContext(ctx, "PRAGMA "+p).Scan(&v); err == nil {
			out[p] = v
		}
	}
	return out
}

// MaxOpenConnsForTest reports the writer pool's connection limit.
func (s *Store) MaxOpenConnsForTest() int {
	return s.db.Stats().MaxOpenConnections
}

// MigrationCountForTest is the number of migration steps this binary knows.
func MigrationCountForTest() int { return len(migrations) }

// MigrationForTest is the text of migration step n (1-based).
func MigrationForTest(n int) string { return migrations[n-1] }

// ExecForTest runs a statement through the reader's connection.
func (r *Reader) ExecForTest(q string) error {
	_, err := r.db.Exec(q)
	return err
}

// SetPruneStepForTest sets a hook that runs at each named step of a cleanup; an error
// stops the run there as a crash would. nil removes it.
func (s *Store) SetPruneStepForTest(fn func(step string) error) { s.pruneStep = fn }

// SetSpoilDeltaForTest sets a change to every delta made while recording; nil removes it.
func (s *Store) SetSpoilDeltaForTest(fn func([]byte) []byte) { s.spoilDelta = fn }

// SetFileFaultForTest sets an error for every blob file written from now on; nil removes it.
func (s *Store) SetFileFaultForTest(fn func() error) { s.fileFault = fn }

// SetAfterRowForTest sets a hook between the read of a content row and that of its file.
func (r *Reader) SetAfterRowForTest(fn func()) { r.afterRow = fn }

// DeltaPathForTest is the file of hash's delta against base in the store at dir.
func DeltaPathForTest(dir, hash, base string) string { return blobRef{hash, base}.path(dir) }

// DeltaTrashPathForTest is that file's name in the trash folder.
func (s *Store) DeltaTrashPathForTest(hash, base string) string {
	return s.trashFile(blobRef{hash, base})
}

// SetDeltaLimitsForTest sets the largest pair, the calls in a group and how many full copies are
// looked at (0: every body is stored whole, as before step 10), and returns a func that restores
// them.
func SetDeltaLimitsForTest(pair, group, candidates int) (restore func()) {
	a, b, c := deltaMaxPair, deltaGroup, deltaCandidates
	deltaMaxPair, deltaGroup, deltaCandidates = pair, group, candidates
	return func() { deltaMaxPair, deltaGroup, deltaCandidates = a, b, c }
}

// SetConvertPaceForTest sets the quiet time, the longest pause and the wait for space of the
// conversion, and returns a func that restores them.
func SetConvertPaceForTest(quiet, pause, retry time.Duration) (restore func()) {
	a, b, c, d := convertQuiet, convertPauseMin, convertPauseMax, convertRetry
	convertQuiet, convertPauseMin, convertPauseMax, convertRetry = quiet, min(pause, b), pause, retry
	return func() { convertQuiet, convertPauseMin, convertPauseMax, convertRetry = a, b, c, d }
}

// StepPragmaForTest reads a pragma of the transaction that runs a prune step hook.
func (s *Store) StepPragmaForTest(ctx context.Context, name string) (v string) {
	_ = s.stepConn.QueryRowContext(ctx, "PRAGMA "+name).Scan(&v)
	return v
}

// EncodeDeltaForTest makes a delta of body against full.
func EncodeDeltaForTest(full, body []byte) ([]byte, error) { return encodeDelta(full, body) }

// SetFsyncForTest replaces the fsync of blob files and folders.
func SetFsyncForTest(fn func(*os.File) error) (restore func()) {
	old := fsync
	fsync = fn
	return func() { fsync = old }
}

// SkipFsyncForTest leaves out every fsync of a blob file or folder.
func SkipFsyncForTest() (restore func()) {
	old := fsync
	fsync = func(*os.File) error { return nil }
	return func() { fsync = old }
}

// SetFreeSpaceForTest replaces the look at the disk's free space.
func SetFreeSpaceForTest(fn func(string) (uint64, error)) (restore func()) {
	old := freeSpace
	freeSpace = fn
	return func() { freeSpace = old }
}

// SetPruneBatchesForTest sets the cleanup's batch sizes and returns a func that restores
// them.
func SetPruneBatchesForTest(sessionRows, loose, content int) (restore func()) {
	a, b, c := pruneSessionRows, pruneLooseBatch, pruneContentBatch
	pruneSessionRows, pruneLooseBatch, pruneContentBatch = sessionRows, loose, content
	return func() { pruneSessionRows, pruneLooseBatch, pruneContentBatch = a, b, c }
}

// SetPrunePauseForTest sets the shortest and longest pause between two cleanup transactions
// and returns a func that restores them.
func SetPrunePauseForTest(shortest, longest time.Duration) (restore func()) {
	a, b := pruneMinYield, pruneMaxYield
	pruneMinYield, pruneMaxYield = shortest, longest
	return func() { pruneMinYield, pruneMaxYield = a, b }
}

// PendingForTest counts the cleanup queue's rows.
func (s *Store) PendingForTest(ctx context.Context) int {
	var n int
	_ = s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM prune_pending`).Scan(&n)
	return n
}

// TrashPathForTest is where a blob waits between its content transaction and its unlink.
func (s *Store) TrashPathForTest(hash string) string { return s.trashPath(hash) }

// SetOrphanMinAgeForTest sets how old an orphan blob file must be before a cleanup removes
// it, and returns a func that restores it.
func SetOrphanMinAgeForTest(d time.Duration) (restore func()) {
	old := orphanMinAge
	orphanMinAge = d
	return func() { orphanMinAge = old }
}

// IndexLegacyForTest is IndexLegacy with its transactions and longest lock.
func (s *Store) IndexLegacyForTest(ctx context.Context) (int, PruneResult, error) {
	var res PruneResult
	n, err := s.indexLegacy(ctx, &res)
	return n, res, err
}

// CheckpointedForTest is how many WAL frames the background checkpointer has copied.
func (s *Store) CheckpointedForTest() int64 { return s.ckptCopied.Load() }

// CheckpointPassesForTest is how many passes the background checkpointer has made.
func (s *Store) CheckpointPassesForTest() int64 { return s.ckptPasses.Load() }

// WALShrinksForTest is how many times the checkpointer emptied the WAL file, and the longest
// of those TRUNCATE checkpoints.
func (s *Store) WALShrinksForTest() (int64, time.Duration) {
	return s.ckptShrinks.Load(), time.Duration(s.ckptShrinkMax.Load())
}

// SetShrinkRetryForTest shortens the wait between two tries to empty the WAL.
func SetShrinkRetryForTest(d time.Duration) func() {
	old := shrinkRetry
	shrinkRetry = d
	return func() { shrinkRetry = old }
}

// UpgradeQuerierForTest runs statements in the transaction of an upgrade.
type UpgradeQuerierForTest = upgradeQuerier

// SetUpgradeStepForTest sets a hook that runs at each named point of an upgrade; an error stops
// it there.
func SetUpgradeStepForTest(fn func(name string, q UpgradeQuerierForTest) error) (restore func()) {
	old := upgradeStep
	upgradeStep = fn
	return func() { upgradeStep = old }
}

// SetProgressEveryForTest sets how often an upgrade says how far it is.
func SetProgressEveryForTest(d time.Duration) (restore func()) {
	old := progressEvery
	progressEvery = d
	return func() { progressEvery = old }
}

// ListSQLForTest reads a call's whole list.
const ListSQLForTest = listSQL

// ForgetListsForTest empties the memory of recent full lists, as a start does.
func (s *Store) ForgetListsForTest() { s.lists = &bodyCache{limit: listCacheBytes} }

// InsertShareSQLForTest stores a share, with its guards.
var InsertShareSQLForTest = insertShareSQL
