package store

import (
	"context"
	"database/sql"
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
