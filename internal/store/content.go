package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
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
// item whose row already exists is skipped when its blob file is there; if the file is
// missing (an earlier write could not store it) it is written again, which heals it.
// A blob that cannot be written is logged (hash only, never the data) and the write
// goes on: the content row is still inserted (the foreign keys need it), and reads the
// missing file as content unavailable (spec 045 D5). It returns the hashes whose blob
// failed; the caller counts them only if the write commits, since a failed write is
// counted once as a whole. A cancelled context or a failed lookup still fails the whole write.
func (s *Store) writeBlobs(ctx context.Context, items []content) (failed map[string]bool, err error) {
	for _, c := range items {
		if len(c.data) <= InlineMax {
			continue
		}
		if cerr := ctx.Err(); cerr != nil {
			return failed, cerr
		}
		var one int
		qerr := s.db.QueryRowContext(ctx, `SELECT 1 FROM content WHERE hash = ?`, c.hash).Scan(&one)
		if qerr == nil {
			if _, serr := os.Stat(s.blobPath(c.hash)); !errors.Is(serr, os.ErrNotExist) {
				continue
			}
		} else if !errors.Is(qerr, sql.ErrNoRows) {
			return failed, fmt.Errorf("look up content %s: %w", c.hash, qerr)
		}
		if werr := s.writeBlob(c); werr != nil {
			if failed == nil {
				failed = map[string]bool{}
			}
			failed[c.hash] = true
			s.log.Warn("blob not stored", zap.String("hash", c.hash), zap.Error(werr))
		}
	}
	return failed, nil
}

// ensureBlobs runs inside the write's transaction, after the content rows are inserted, so
// it holds SQLite's write lock: no cleanup, in this process or another, can commit while it
// runs. A cleanup moves a blob file away only inside its own write transaction, after
// checking that nothing refers to the hash (spec 061, trap 1). So a blob that writeBlobs
// skipped because its row and file were there, and that a cleanup removed since, is
// missing here, and is written again before this write commits. Items whose write already
// failed in writeBlobs are not tried twice. It returns how many blobs are missing at the
// end, failed ones included.
func (s *Store) ensureBlobs(ctx context.Context, items []content, failed map[string]bool) (int, error) {
	n := len(failed)
	for _, c := range items {
		if len(c.data) <= InlineMax || failed[c.hash] {
			continue
		}
		if err := ctx.Err(); err != nil {
			return n, err
		}
		if _, serr := os.Stat(s.blobPath(c.hash)); !errors.Is(serr, os.ErrNotExist) {
			continue
		}
		if werr := s.writeBlob(c); werr != nil {
			n++
			s.log.Warn("blob not stored", zap.String("hash", c.hash), zap.Error(werr))
		}
	}
	return n, nil
}

// writeBlob writes c zstd-compressed to <dir>/blobs/<hash[0:2]>/<hash[2:]>: a temp
// file in the target directory, fsync, rename, then an fsync of the directory so the
// rename is durable before the row that references it. Two workers writing the same
// blob rename identical bytes over each other, which is harmless.
func (s *Store) writeBlob(c content) (err error) {
	target := s.blobPath(c.hash)
	parent := filepath.Dir(target)
	if err := mkdir0700(filepath.Dir(parent)); err != nil {
		return err
	}
	if err := mkdir0700(parent); err != nil {
		return err
	}
	f, err := os.CreateTemp(parent, ".tmp-*") // 0600
	if err != nil {
		return fmt.Errorf("blob %s: %w", target, err)
	}
	tmp := f.Name()
	defer func() {
		if err != nil {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	if _, err = f.Write(s.enc.EncodeAll(c.data, nil)); err != nil {
		return fmt.Errorf("blob %s: %w", target, err)
	}
	if err = f.Sync(); err != nil {
		return fmt.Errorf("blob %s: sync: %w", target, err)
	}
	if err = f.Close(); err != nil {
		return fmt.Errorf("blob %s: %w", target, err)
	}
	if err = os.Rename(tmp, target); err != nil {
		return fmt.Errorf("blob %s: %w", target, err)
	}
	// The blob is in place and readable; a failed directory sync only weakens the
	// durability of the rename, so it is logged and not returned (not a lost blob).
	if serr := syncDir(parent); serr != nil {
		s.log.Warn("blob dir not synced", zap.String("hash", c.hash), zap.Error(serr))
	}
	return nil
}

func (s *Store) blobPath(hash string) string {
	return filepath.Join(s.dir, blobDirName, hash[:2], hash[2:])
}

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

func syncDir(dir string) error {
	d, err := os.Open(dir)
	if err != nil {
		return err
	}
	err = d.Sync()
	if cerr := d.Close(); err == nil {
		err = cerr
	}
	return err
}

// insertContent writes the rows for items inside tx. A blob's file is already on
// disk, unless its write failed (writeBlobs); an existing row is left as it is.
func insertContent(ctx context.Context, tx *sql.Tx, items []content) error {
	for _, c := range items {
		var err error
		if len(c.data) <= InlineMax {
			data := c.data
			if data == nil {
				data = []byte{} // inline rows need a non-NULL data
			}
			_, err = tx.ExecContext(ctx,
				`INSERT OR IGNORE INTO content (hash, size, location, data) VALUES (?, ?, 'inline', ?)`,
				c.hash, len(data), data)
		} else {
			_, err = tx.ExecContext(ctx,
				`INSERT OR IGNORE INTO content (hash, size, location, data) VALUES (?, ?, 'blob', NULL)`,
				c.hash, len(c.data))
		}
		if err != nil {
			return fmt.Errorf("insert content %s: %w", c.hash, err)
		}
	}
	return nil
}
