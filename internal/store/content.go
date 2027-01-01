package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"go.uber.org/zap"
)

// InlineMax is the largest content, in bytes, stored inline in the content table.
// Anything larger goes to a zstd-compressed blob file named by its hash.
const InlineMax = 4096

// blobDirName is the blob directory's name inside the capture directory.
const blobDirName = "blobs"

// content is one item to store by hash: a raw body (hashed as captured, still
// content-encoded) or a piece of canonical parsed content.
type content struct {
	hash string
	data []byte
	// owner is set on a request body only: it may be stored as a delta (delta.go).
	owner owner
}

// hashOf is the content key: sha256, lowercase hex.
func hashOf(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// dedup drops repeated hashes, keeping the first of each.
func dedup(items []content) []content {
	seen := make(map[string]bool, len(items))
	out := items[:0:0]
	for _, c := range items {
		if !seen[c.hash] {
			seen[c.hash] = true
			out = append(out, c)
		}
	}
	return out
}

// writeBlobs puts every item over InlineMax on disk before its row is inserted. An
// item whose row already exists is skipped when the files its row needs are there (for a
// delta, its full copy's too); if one is missing (an earlier write could not store it) the
// item is written whole, which heals it. A new request body may become a delta: bases holds
// the full copy of each that did.
// A blob that cannot be written is logged (hash only, never the data) and the write
// goes on: the content row is still inserted (the foreign keys need it), and reads the
// missing file as content unavailable (spec 045 D5). It returns the hashes whose blob
// failed; the caller counts them only if the write commits, since a failed write is
// counted once as a whole. A cancelled context or a failed lookup still fails the whole write.
func (s *Store) writeBlobs(ctx context.Context, items []content) (bases map[string]string, failed map[string]bool, err error) {
	bases, failed = map[string]string{}, map[string]bool{}
	batch := newDeltaBatch()
	for _, c := range items {
		if len(c.data) <= InlineMax {
			continue
		}
		if cerr := ctx.Err(); cerr != nil {
			return bases, failed, cerr
		}
		var werr error
		row, exists, err := rowBlob(ctx, s.db, c.hash)
		switch {
		case err != nil:
			return bases, failed, err
		case exists && s.haveBlob(row):
			continue
		case exists:
			werr = s.writeBlob(c)
		default:
			bases[c.hash], werr = s.writeNew(ctx, c, batch)
		}
		if cerr := ctx.Err(); cerr != nil {
			return bases, failed, cerr
		}
		if werr != nil {
			failed[c.hash] = true
			s.log.Warn("blob not stored", zap.String("hash", c.hash), zap.Error(werr))
		}
	}
	return bases, failed, nil
}

// rowBlob reads which blob file the row of hash names; exists is false when there is no row.
func rowBlob(ctx context.Context, q rowQuerier, hash string) (b blobRef, exists bool, err error) {
	var base sql.NullString
	err = q.QueryRowContext(ctx, `SELECT base FROM content WHERE hash = ?`, hash).Scan(&base)
	if errors.Is(err, sql.ErrNoRows) {
		return blobRef{}, false, nil
	}
	if err != nil {
		return blobRef{}, false, fmt.Errorf("look up content %s: %w", hash, err)
	}
	return blobRef{hash, base.String}, true, nil
}

// ensureBlobs runs inside the write's transaction, after the content rows are inserted, so
// it holds SQLite's write lock: no cleanup, in this process or another, can commit while it
// runs. A cleanup moves a blob file away only inside its own write transaction, after
// checking that nothing refers to the hash (spec 061, trap 1). So a blob that writeBlobs
// skipped because its row and file were there, and that a cleanup removed since, is
// missing here, and is written again before this write commits; and a delta whose full copy a
// cleanup removed since is stored whole. Items whose write already
// failed in writeBlobs are not tried twice. It returns how many blobs are missing at the
// end, failed ones included.
func (s *Store) ensureBlobs(ctx context.Context, tx *sql.Tx, items []content, failed map[string]bool) (int, error) {
	n := len(failed)
	for _, c := range items {
		if len(c.data) <= InlineMax || failed[c.hash] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return n, err
		}
		row, _, err := rowBlob(ctx, tx, c.hash)
		if err != nil {
			return n, err
		}
		if s.haveBlob(row) {
			continue
		}
		if gone(s.blobPath(c.hash)) {
			if werr := s.writeBlob(c); werr != nil {
				n++
				s.log.Warn("blob not stored", zap.String("hash", c.hash), zap.Error(werr))
				continue
			}
		}
		if row.base != "" {
			if err := makeWhole(ctx, tx, c.hash); err != nil {
				return n, err
			}
		}
	}
	return n, nil
}

// writeBlob writes the full copy of c, zstd-compressed, to <dir>/blobs/<hash[0:2]>/<hash[2:]>.
// A failed directory sync only weakens the durability of the rename, so it is logged and not
// returned (not a lost blob).
func (s *Store) writeBlob(c content) error {
	synced, err := s.writeFile(blobRef{hash: c.hash}, s.enc.EncodeAll(c.data, nil))
	if err == nil && synced != nil {
		s.warnNotSynced(c.hash, synced)
	}
	return err
}

func (s *Store) warnNotSynced(hash string, err error) {
	s.log.Warn("blob dir not synced", zap.String("hash", hash), zap.Error(err))
}

// tmpPrefix begins the name of a file still being written.
const tmpPrefix = ".tmp-"

// writeFile is placeFile, tried once more when the temp file was gone at the rename: the
// clock jumped, as after a suspend, and a sweep took it for a leftover.
func (s *Store) writeFile(b blobRef, data []byte) (notSynced, err error) {
	if notSynced, err = s.placeFile(b, data); errors.Is(err, fs.ErrNotExist) {
		return s.placeFile(b, data)
	}
	return notSynced, err
}

// placeFile puts data at b's place: a temp file in the target directory, fsync, rename, then an
// fsync of the directory so the rename is durable before the row that references it. Two
// workers writing the same file rename identical content over each other, which is
// harmless. notSynced is the error of that last fsync: the file is in place and readable.
func (s *Store) placeFile(b blobRef, data []byte) (notSynced, err error) {
	target := s.blobFile(b)
	parent := filepath.Dir(target)
	if s.fileFault != nil {
		if err := s.fileFault(); err != nil {
			return nil, fmt.Errorf("blob %s: %w", target, err)
		}
	}
	if err := mkdir0700(filepath.Dir(parent)); err != nil {
		return nil, err
	}
	if err := mkdir0700(parent); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(parent, tmpPrefix+"*") // 0600
	if err != nil {
		return nil, fmt.Errorf("blob %s: %w", target, err)
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	if _, err = f.Write(data); err != nil {
		return nil, fmt.Errorf("blob %s: %w", target, err)
	}
	if err = fsync(f); err != nil {
		return nil, fmt.Errorf("blob %s: sync: %w", target, err)
	}
	if err = f.Close(); err != nil {
		return nil, fmt.Errorf("blob %s: %w", target, err)
	}
	if err = os.Rename(tmp, target); err != nil {
		return nil, fmt.Errorf("blob %s: %w", target, err)
	}
	return syncDir(parent), nil
}

// blobPath is where the full copy of hash is.
func (s *Store) blobPath(hash string) string { return s.blobFile(blobRef{hash: hash}) }

// mkdir0700 creates dir if it is missing and gives a new one mode 0700, which the
// umask can narrow at creation.
func mkdir0700(dir string) error {
	err := os.Mkdir(dir, 0o700)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("blob dir %s: %w", dir, err)
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return fmt.Errorf("blob dir %s: %w", dir, err)
	}
	return nil
}

// fsync puts a file, or a folder's entries, on the disk. A variable so a test that runs
// thousands of writes, and never loses power, can leave it out.
var fsync = (*os.File).Sync

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = fsync(d)
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	return err
}

// insertContent writes the rows for items inside tx. A blob's file is already on
// disk, unless its write failed (writeBlobs); an existing row is left as it is. A delta's row
// gets its base only if that is still a full copy, read under the write lock by the insert
// itself; else the row says whole, and ensureBlobs writes the whole body. It is one statement
// because a transaction that reads before it writes can fail when another process wrote
// in between. A new request body that stays whole, and every full copy, is noted in whole_bodies.
func insertContent(ctx context.Context, tx *sql.Tx, items []content, bases map[string]string) error {
	for _, c := range items {
		if len(c.data) <= InlineMax {
			data := c.data
			if data == nil {
				data = []byte{} // inline rows need a non-NULL data
			}
			if _, err := tx.ExecContext(ctx,
				`INSERT OR IGNORE INTO content (hash, size, location, data) VALUES (?, ?, 'inline', ?)`,
				c.hash, len(data), data); err != nil {
				return fmt.Errorf("insert content %s: %w", c.hash, err)
			}
			continue
		}
		res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO content (hash, size, location, data, base)
			VALUES (?, ?, 'blob', NULL, (SELECT hash FROM content WHERE hash = ? AND location = 'blob' AND base IS NULL))`,
			c.hash, len(c.data), nullString(bases[c.hash]))
		if err != nil {
			return fmt.Errorf("insert content %s: %w", c.hash, err)
		}
		if c.owner == (owner{}) {
			continue
		}
		if n, err := res.RowsAffected(); err != nil {
			return fmt.Errorf("insert content %s: %w", c.hash, err)
		} else if n > 0 {
			if err := noteWhole(ctx, tx, c.hash); err != nil {
				return err
			}
		}
	}
	return nil
}

// noteWhole notes the full copy the row of hash leans on, or hash itself when it is whole, as a
// body that stays whole (D6).
func noteWhole(ctx context.Context, tx execer, hash string) error {
	if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO whole_bodies (hash)
		SELECT COALESCE(base, hash) FROM content WHERE hash = ? AND location = 'blob'`, hash); err != nil {
		return fmt.Errorf("note whole body %s: %w", hash, err)
	}
	return nil
}
