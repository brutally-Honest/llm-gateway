package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"math/bits"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"

	"github.com/klauspost/compress/zstd"
)

// Request bodies as deltas (spec 078). Each call sends the whole conversation again, so a
// request body over InlineMax is stored as a full copy or as a delta against ONE full copy of
// its session: zstd with the full copy as raw dictionary. content.base names the full copy;
// NULL is a full copy. A delta never leans on a delta: that is checked inside every
// transaction that sets base. content.hash stays the sha256 of the whole body, and every
// rebuilt body is checked against it, so a wrong body is never returned.
//
// The file of a delta names both hashes, so what is in it is fixed by its name: two writers
// that choose different full copies for one body never write over each other (D5).

// deltaExt ends the name of a delta file.
const deltaExt = ".delta"

// deltaDictID is the dictionary id in every delta's frame. The decoder needs one; which full
// copy it stands for is in the row.
const deltaDictID = 1

var (
	// deltaMaxPair is the most bytes a full copy and a body may have together to be paired. The
	// encoder's window must reach over both, and its memory grows with it: about 24 MB for one
	// encode at this size. Above it the match table forgets most of the full copy anyway (D2).
	deltaMaxPair = 16 << 20
	// deltaGroup is the most calls one full copy serves, itself included.
	deltaGroup = 25
	// deltaCandidates is how many of a session's last full copies are looked at. A subagent
	// shares its session's key, so this is also how many conversations can run side by side.
	deltaCandidates = 8
	// deltaWriters is how many deltas are made at once.
	deltaWriters = 2
	// recordCacheBytes and convertCacheBytes bound the full copies kept in memory: for
	// recording, and while old bodies are converted.
	recordCacheBytes  = 64 << 20
	convertCacheBytes = 32 << 20
)

// owner is the session a request body belongs to.
type owner struct{ principal, client, key string }

// blobRef names one blob file: the full copy of hash, or its delta against base.
type blobRef struct{ hash, base string }

// path is the file's place under dir.
func (b blobRef) path(dir string) string {
	return filepath.Join(dir, blobDirName, b.hash[:2], b.name()[2:])
}

// name is the file's name with the hash whole, as the trash folder uses it.
func (b blobRef) name() string {
	if b.base == "" {
		return b.hash
	}
	return b.hash + "." + b.base + deltaExt
}

// parseBlobName reads a name back; ok is false for a name that is not a blob's.
func parseBlobName(name string) (b blobRef, ok bool) {
	if s, isDelta := strings.CutSuffix(name, deltaExt); isDelta {
		hash, base, found := strings.Cut(s, ".")
		return blobRef{hash, base}, found && validHash(hash) && validHash(base)
	}
	return blobRef{hash: name}, validHash(name)
}

func (s *Store) blobFile(b blobRef) string { return b.path(s.dir) }

// gone reports whether path certainly does not exist. A file that cannot be looked at is not gone.
func gone(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// haveBlob reports whether the files a row needs are there: for a delta its own and its full
// copy's.
func (s *Store) haveBlob(b blobRef) bool {
	return !gone(s.blobFile(b)) && (b.base == "" || !gone(s.blobPath(b.base)))
}

// tinyPair and smallPair are the sizes of a full copy and a body together up to which the match
// tables of the fastest and of the default level still reach over the full copy. Their deltas are
// as small there, in a fraction of the time (D1).
const (
	tinyPair  = 256 << 10
	smallPair = 1 << 20
)

func encodeDelta(full, body []byte) ([]byte, error) {
	level := zstd.SpeedBetterCompression
	switch n := len(full) + len(body); {
	case n <= tinyPair:
		level = zstd.SpeedFastest
	case n <= smallPair:
		level = zstd.SpeedDefault
	}
	window := max(zstd.MinWindowSize, 1<<bits.Len(uint(len(full)+len(body)-1)))
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderLevel(level),
		zstd.WithWindowSize(window), zstd.WithEncoderConcurrency(1), zstd.WithLowerEncoderMem(true),
		zstd.WithEncoderDictRaw(deltaDictID, full))
	if err != nil {
		return nil, fmt.Errorf("delta: %w", err)
	}
	defer func() { _ = enc.Close() }()
	return enc.EncodeAll(body, nil), nil
}

// decodeDelta rebuilds the body hash from its delta and full copy. It returns the body only
// when its size and hash are right.
func decodeDelta(full, delta []byte, hash string, size int64) ([]byte, error) {
	dec, err := zstd.NewReader(nil, zstd.WithDecoderDictRaw(deltaDictID, full), zstd.WithDecoderConcurrency(1),
		zstd.WithDecoderLowmem(true), zstd.WithDecodeAllCapLimit(true))
	if err != nil {
		return nil, err
	}
	defer dec.Close()
	out, err := dec.DecodeAll(delta, make([]byte, 0, size))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrContentUnavailable, err)
	}
	if int64(len(out)) != size || hashOf(out) != hash {
		return nil, fmt.Errorf("%w: the rebuilt body is not the one that was stored", ErrContentUnavailable)
	}
	return out, nil
}

// readBlobFile reads a blob file. Permanent means a retry cannot succeed: the blob is not
// there, permission is denied, or the on-disk layout is wrong (ENOTDIR: a file where the
// blobs/xx directory should be; EISDIR: a directory at the blob path). Those are
// ErrContentUnavailable. Anything else (EIO, EMFILE, ELOOP ...) is a failed read that may pass:
// it stays a plain error, is retried and is cached nowhere.
func readBlobFile(path string) ([]byte, error) {
	b, err := os.ReadFile(path)
	if err == nil {
		return b, nil
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, fs.ErrPermission) ||
		errors.Is(err, syscall.ENOTDIR) || errors.Is(err, syscall.EISDIR) {
		return nil, fmt.Errorf("blob %s: %w: %w", path, ErrContentUnavailable, err)
	}
	return nil, fmt.Errorf("blob %s: %w", path, err)
}

// readFull reads the full copy of hash under dir.
func readFull(dir string, dec *zstd.Decoder, hash string, size int64) ([]byte, error) {
	path := blobRef{hash: hash}.path(dir)
	compressed, err := readBlobFile(path)
	if err != nil {
		return nil, err
	}
	out, err := dec.DecodeAll(compressed, make([]byte, 0, size))
	if err != nil {
		return nil, fmt.Errorf("blob %s: %w: %w", path, ErrContentUnavailable, err)
	}
	if int64(len(out)) != size {
		return nil, fmt.Errorf("blob %s: %w: %d bytes, the row says %d", path, ErrContentUnavailable, len(out), size)
	}
	return out, nil
}

// readVerified is readFull with the hash checked too: for a body something is about to be
// built on.
func readVerified(dir string, dec *zstd.Decoder, hash string, size int64) ([]byte, error) {
	out, err := readFull(dir, dec, hash, size)
	if err == nil && hashOf(out) != hash {
		return nil, fmt.Errorf("blob %s: %w: its hash is wrong", hash, ErrContentUnavailable)
	}
	return out, err
}

// readDelta rebuilds the body b from the files under dir.
func readDelta(dir string, dec *zstd.Decoder, b blobRef, size, baseSize int64) ([]byte, error) {
	path := b.path(dir)
	delta, err := readBlobFile(path)
	if err != nil {
		return nil, err
	}
	full, err := readFull(dir, dec, b.base, baseSize)
	if err != nil {
		return nil, fmt.Errorf("blob %s: its full copy: %w", path, err)
	}
	out, err := decodeDelta(full, delta, b.hash, size)
	if err != nil {
		return nil, fmt.Errorf("blob %s: %w", path, err)
	}
	return out, nil
}

// bodyCache keeps the bytes of recently used full copies, at most limit bytes in all. What it
// holds is never changed. It is safe for concurrent use.
type bodyCache struct {
	mu    sync.Mutex
	limit int
	held  int
	items []content // most recently used first
}

func (c *bodyCache) get(hash string) []byte {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, it := range c.items {
		if it.hash == hash {
			copy(c.items[1:i+1], c.items[:i])
			c.items[0] = it
			return it.data
		}
	}
	return nil
}

func (c *bodyCache) drop(hash string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, it := range c.items {
		if it.hash == hash {
			c.held -= len(it.data)
			c.items = append(c.items[:i:i], c.items[i+1:]...)
			return
		}
	}
}

func (c *bodyCache) clear() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.held, c.items = 0, nil
}

func (c *bodyCache) put(hash string, data []byte) {
	if len(data) > deltaMaxPair || c.get(hash) != nil {
		return // never paired, or there already
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.items = append([]content{{hash: hash, data: data}}, c.items...)
	c.held += len(data)
	for c.held > c.limit && len(c.items) > 0 {
		last := len(c.items) - 1
		c.held -= len(c.items[last].data)
		c.items[last] = content{}
		c.items = c.items[:last]
	}
}

// commonStart is how many bytes a and b share from their start.
func commonStart(a, b []byte) int {
	n, i := min(len(a), len(b)), 0
	for ; i+4096 <= n && bytes.Equal(a[i:i+4096], b[i:i+4096]); i += 4096 {
	}
	for ; i+8 <= n; i += 8 {
		if x := binary.LittleEndian.Uint64(a[i:]) ^ binary.LittleEndian.Uint64(b[i:]); x != 0 {
			return i + bits.TrailingZeros64(x)/8
		}
	}
	for i < n && a[i] == b[i] {
		i++
	}
	return i
}

// commonEnd is how many bytes a and b share from their end.
func commonEnd(a, b []byte) int {
	n, i := min(len(a), len(b)), 0
	for ; i+4096 <= n && bytes.Equal(a[len(a)-i-4096:len(a)-i], b[len(b)-i-4096:len(b)-i]); i += 4096 {
	}
	for i < n && a[len(a)-1-i] == b[len(b)-1-i] {
		i++
	}
	return i
}

// fullCopy is a full copy a body can be stored against.
type fullCopy struct {
	hash string
	size int64
}

// deltaBatch is what one write put on disk before any of its rows is there: many calls of a
// session that is read from its file come in one write, and they lean on each other too.
type deltaBatch struct {
	fulls map[owner][]fullCopy // newest first
	calls map[string]int       // deltas by their full copy
	bytes map[string]int64
	most  map[string]int64 // the largest of them
}

func newDeltaBatch() *deltaBatch {
	return &deltaBatch{map[owner][]fullCopy{}, map[string]int{}, map[string]int64{}, map[string]int64{}}
}

func (b *deltaBatch) addFull(o owner, f fullCopy) { b.fulls[o] = append([]fullCopy{f}, b.fulls[o]...) }

func (b *deltaBatch) addDelta(base string, size int64) {
	b.calls[base]++
	b.bytes[base] += size
	b.most[base] = max(b.most[base], size)
}

// chooseFull picks the full copy for body among candidates, newest first: the usable one with
// the longest common start, the newest of equals; one that is nearly whole in body ends the
// search (D12). Usable means that it can be read, the two
// fit in the window, and their common start and end cover half of the shorter one (D4). When
// the group of the one it picks is closed there is none: body starts a new group. "" is none.
func (s *Store) chooseFull(ctx context.Context, q queryer, candidates []fullCopy, body []byte, cache *bodyCache, batch *deltaBatch) (hash string, full []byte, err error) {
	longest := -1
	for _, c := range candidates {
		if c.size+int64(len(body)) > int64(deltaMaxPair) {
			continue
		}
		b := cache.get(c.hash)
		if b == nil {
			if b, err = readVerified(s.dir, s.dec, c.hash, c.size); err != nil {
				continue // it cannot be built on; another one, or none
			}
			cache.put(c.hash, b)
		}
		start := commonStart(b, body)
		if start <= longest {
			continue
		}
		same := start + commonEnd(b[start:], body[start:])
		if 2*same < min(len(b), len(body)) {
			continue
		}
		longest, hash, full = start, c.hash, b
		if 10*same >= 9*len(b) {
			break // nearly all of it is in body: an older one has no more, and costs a read
		}
	}
	if hash == "" {
		return "", nil, nil
	}
	open, err := s.groupOpen(ctx, q, hash, batch)
	if err != nil || !open {
		return "", nil, err
	}
	return hash, full, nil
}

// groupOpen reports whether another delta may be stored against the full copy hash: fewer than
// deltaGroup calls lean on it, their deltas add up to less than its stored size, and none is
// half that size or more (D3, D9). batch adds those that have no row yet.
func (s *Store) groupOpen(ctx context.Context, q queryer, hash string, batch *deltaBatch) (bool, error) {
	fi, err := os.Stat(s.blobPath(hash))
	if err != nil {
		return false, nil
	}
	rows, err := q.QueryContext(ctx, `SELECT hash FROM content WHERE base = ?`, hash)
	if err != nil {
		return false, fmt.Errorf("deltas of %s: %w", hash, err)
	}
	defer func() { _ = rows.Close() }()
	calls, sum := 1+batch.calls[hash], batch.bytes[hash]
	if calls >= deltaGroup || sum >= fi.Size() || 2*batch.most[hash] >= fi.Size() {
		return false, nil
	}
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			return false, fmt.Errorf("deltas of %s: %w", hash, err)
		}
		calls++
		if d, err := os.Stat(s.blobFile(blobRef{h, hash})); err == nil {
			if sum += d.Size(); 2*d.Size() >= fi.Size() {
				return false, nil
			}
		}
		if calls >= deltaGroup || sum >= fi.Size() {
			return false, nil
		}
	}
	return true, rows.Err()
}

// lastFullCopies lists the last full copies of a session's request bodies, newest first.
func lastFullCopies(ctx context.Context, q queryer, o owner) ([]fullCopy, error) {
	// A body can be sent more than once, so more rows than wanted are read.
	rows, err := q.QueryContext(ctx, `SELECT c.hash, c.size FROM exchanges e JOIN content c ON c.hash = e.request_body
		WHERE e.principal_id = ? AND e.client = ? AND e.session_key = ? AND c.location = 'blob' AND c.base IS NULL
		ORDER BY e.started_at DESC LIMIT ?`, o.principal, o.client, o.key, 4*deltaCandidates)
	if err != nil {
		return nil, fmt.Errorf("full copies of the session: %w", err)
	}
	defer func() { _ = rows.Close() }()
	var out []fullCopy
	seen := map[string]bool{}
	for rows.Next() && len(out) < deltaCandidates {
		var c fullCopy
		if err := rows.Scan(&c.hash, &c.size); err != nil {
			return nil, fmt.Errorf("full copies of the session: %w", err)
		}
		if !seen[c.hash] && validHash(c.hash) {
			seen[c.hash] = true
			out = append(out, c)
		}
	}
	return out, rows.Err()
}

// writeNew puts a body no row names yet on disk, as a delta when its session has a full copy
// for it, else whole. It returns the full copy's hash, "" when it is stored whole. Anything
// that goes wrong on the way to a delta ends in a whole copy.
func (s *Store) writeNew(ctx context.Context, c content, batch *deltaBatch) (base string, err error) {
	if c.owner.key != "" {
		if base, err = s.writeDelta(ctx, c, batch); err == nil && base != "" {
			return base, nil
		}
		if cerr := ctx.Err(); cerr != nil {
			return "", cerr
		}
	}
	if err := s.writeBlob(c); err != nil {
		return "", err
	}
	if c.owner.key != "" {
		s.fulls.put(c.hash, c.data) // the next calls of its session lean on it
		batch.addFull(c.owner, fullCopy{c.hash, int64(len(c.data))})
	}
	return "", nil
}

func (s *Store) writeDelta(ctx context.Context, c content, batch *deltaBatch) (base string, err error) {
	candidates, err := lastFullCopies(ctx, s.db, c.owner)
	if err != nil {
		return "", err
	}
	candidates = append(slices.Clone(batch.fulls[c.owner]), candidates...)
	if len(candidates) == 0 {
		return "", nil
	}
	candidates = candidates[:min(len(candidates), deltaCandidates)]
	// A few at a time: it bounds the memory, and a worker waits only for another worker.
	s.deltaSlots <- struct{}{}
	defer func() { <-s.deltaSlots }()
	base, full, err := s.chooseFull(ctx, s.db, candidates, c.data, s.fulls, batch)
	if err != nil || base == "" {
		return "", err
	}
	delta, err := encodeDelta(full, c.data)
	if err != nil {
		return "", err
	}
	if s.spoilDelta != nil {
		delta = s.spoilDelta(delta)
	}
	blob := blobRef{c.hash, base}
	synced, err := s.writeFile(blob, delta)
	if err != nil {
		return "", err
	}
	// The proof, from both files as they are on the disk: the full copy may have been damaged since
	// it was read into the cache. Without it the body is stored whole, while it is still here (D17).
	if _, err := readDelta(s.dir, s.dec, blob, int64(len(c.data)), int64(len(full))); err != nil {
		s.fulls.drop(base)
		return "", err
	}
	if synced != nil {
		s.warnNotSynced(c.hash, synced)
	}
	batch.addDelta(base, int64(len(delta)))
	return base, nil
}

// makeWhole turns the row of c into a full copy inside tx: its delta or its full copy is
// missing (D10). The full copy it no longer needs is queued for the next cleanup. The caller
// has put the whole body on disk.
func makeWhole(ctx context.Context, tx *sql.Tx, hash string) error {
	if _, err := tx.ExecContext(ctx, `INSERT INTO prune_pending (hash) SELECT h FROM (
		SELECT base AS h FROM content WHERE hash = ?)`+queueTail, hash); err != nil {
		return fmt.Errorf("queue the full copy of %s: %w", hash, err)
	}
	if _, err := tx.ExecContext(ctx, `UPDATE content SET base = NULL WHERE hash = ?`, hash); err != nil {
		return fmt.Errorf("store %s whole: %w", hash, err)
	}
	return noteWhole(ctx, tx, hash)
}
