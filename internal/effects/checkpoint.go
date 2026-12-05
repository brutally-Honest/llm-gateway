package effects

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// headBytes is how much of a file is read to tell text from binary: a NUL byte in it
// makes the file binary (AC5).
const headBytes = 8 << 10

// tombstone is the size of a snapshot row for a tracked file that is deleted.
const tombstone = -1

// fileState is one file in a session's snapshot.
type fileState struct {
	size, mtimeNS  int64
	hash, copyHash string
}

// checkpoint compares s's watched folders with its snapshot and saves the effects and the
// changed rows in one transaction (AC2, AC3). A root with no saved marker is a baseline:
// its state is recorded and no effect is stored for it. The in-memory snapshot moves only
// once the save succeeded, so a failed or interrupted checkpoint is redone from the last
// saved one (E17).
func (r *Runner) checkpoint(ctx context.Context, s *session) error {
	now := r.now()
	failed := false
	cp := store.Checkpoint{}
	// next holds the rows of each root as they will be after this checkpoint.
	next := map[string]map[string]fileState{}
	baselines := map[string]bool{}
	for _, root := range s.roots.list() {
		if r.isUnwatched(s.ident, root) {
			continue // too big to watch for this session: never scanned again (spec 052 AC18)
		}
		rows, baseline := s.snap[root], false
		before := markOf(cp)
		if rows == nil {
			baseline = true
			baselines[root] = true
			rows = map[string]fileState{}
			cp.Upserts = append(cp.Upserts, store.SnapshotRow{Root: root})
		}
		out, err := r.checkRoot(ctx, s, root, rows, baseline, now, &cp)
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var big *tooBigError
			if errors.As(err, &big) {
				// Nothing of this folder is saved; its old rows go with the "no longer
				// watched" sweep below.
				cp = before.cut(cp)
				delete(baselines, root)
				r.markUnwatched(s.ident, root, big)
				continue
			}
			r.gitFailures.Add(1)
			failed = true
			r.log.Warn("effects: folder skipped for this checkpoint", zap.String("root", root), zap.Error(err))
			next[root] = s.snap[root]
			if baseline {
				cp.Upserts = cp.Upserts[:len(cp.Upserts)-1]
				delete(next, root)
			}
			continue
		}
		next[root] = out
	}
	// Roots no longer watched (folded into a wider one, or too big to watch) lose their
	// rows in one indexed delete, not one statement per row, so a big old snapshot never
	// holds the writer for long (spec 052 AC20).
	for root := range s.snap {
		if _, ok := next[root]; !ok {
			cp.ClearRoots = append(cp.ClearRoots, root)
		}
	}
	sort.Strings(cp.ClearRoots)
	// Each change happened after the previous checkpoint started looking and before this
	// one finished: that is its window (spec 015 AC1).
	end := r.now()
	for i := range cp.Effects {
		cp.Effects[i].Principal, cp.Effects[i].Client, cp.Effects[i].SessionKey = s.ident.Principal, s.ident.Client, s.ident.Key
		cp.Effects[i].WindowFrom, cp.Effects[i].WindowTo = s.prevStart, end
	}
	// A folder skipped for this checkpoint keeps its changes for a later one, so the next
	// window must still start at the last complete checkpoint.
	advance := func() {
		if !failed {
			s.prevStart = now
		}
	}
	if len(cp.Effects) == 0 && len(cp.Upserts) == 0 && len(cp.Deletes) == 0 && len(cp.ClearRoots) == 0 {
		advance()
		return nil
	}
	if err := r.saveCheckpoint(ctx, s.ident, cp, baselines); err != nil {
		return err
	}
	s.snap = map[string]map[string]fileState{}
	for root, rows := range next {
		if rows != nil {
			s.snap[root] = rows
		}
	}
	advance()
	r.effectsStored.Add(int64(len(cp.Effects)))
	if len(cp.Effects) > 0 && r.onSaved != nil {
		r.onSaved(s.ident.Principal, s.ident.Client, s.ident.Key)
	}
	return nil
}

// cpMark is how much of a checkpoint was built when a folder's turn began.
type cpMark struct{ upserts, deletes, effects, copies int }

func markOf(cp store.Checkpoint) cpMark {
	return cpMark{len(cp.Upserts), len(cp.Deletes), len(cp.Effects), len(cp.Copies)}
}

// cut drops what was added to cp since m.
func (m cpMark) cut(cp store.Checkpoint) store.Checkpoint {
	cp.Upserts, cp.Deletes, cp.Effects, cp.Copies = cp.Upserts[:m.upserts], cp.Deletes[:m.deletes], cp.Effects[:m.effects], cp.Copies[:m.copies]
	return cp
}

// saveCheckpoint saves cp. A baseline's rows are written first, batch rows to a
// transaction, so the one database writer is never held for a whole big folder (spec 052
// AC20). The folder's root marker goes last, in the final transaction with the effects:
// rows without a marker are not a snapshot (see runCheckpoint), so a stop between batches
// leaves nothing that is believed. baselines are the roots saved for the first time.
func (r *Runner) saveCheckpoint(ctx context.Context, id store.SessionIdent, cp store.Checkpoint, baselines map[string]bool) error {
	if len(baselines) == 0 {
		return r.store.SaveCheckpoint(ctx, id, cp)
	}
	roots := make([]string, 0, len(baselines))
	for root := range baselines {
		roots = append(roots, root)
	}
	sort.Strings(roots)
	if r.batch <= 0 || len(cp.Upserts)+len(cp.Deletes)+len(cp.Effects) <= r.batch {
		cp.ClearRoots = append(cp.ClearRoots, roots...)
		return r.store.SaveCheckpoint(ctx, id, cp)
	}
	var bulk, rest []store.SnapshotRow
	for _, row := range cp.Upserts {
		if baselines[row.Root] && row.Path != "" {
			bulk = append(bulk, row)
		} else {
			rest = append(rest, row)
		}
	}
	for i := 0; i < len(bulk); i += r.batch {
		part := store.Checkpoint{Upserts: bulk[i:min(i+r.batch, len(bulk))]}
		if i == 0 {
			part.ClearRoots = roots
		}
		if err := r.store.SaveCheckpoint(ctx, id, part); err != nil {
			return err
		}
	}
	if len(bulk) == 0 {
		cp.ClearRoots = append(cp.ClearRoots, roots...)
	}
	cp.Upserts = rest
	return r.store.SaveCheckpoint(ctx, id, cp)
}

// openDirRoot opens dir as a root. Anything that is not a directory is reported as
// fs.ErrNotExist: os.OpenRoot opens without O_NONBLOCK, so a FIFO swapped in for the
// folder (`mv proj x; mkfifo proj`) would block it forever. A FIFO swapped in between
// the Lstat and the OpenRoot can still block (research D37).
//
// Roots are symlink-free paths (resolve), so a symlink at dir means the folder was
// swapped for a link (`mv proj x; ln -s ~/.ssh proj`): it is reported as gone, never
// followed. dirIdentity refuses a link in any component, parents included (where it
// can); after the open, the root must be the very directory it identified, so a parent
// swapped after the walk lands on another inode and is reported as gone. A mismatch
// is checked once more against a fresh identity: an expired autofs mount point changes
// dev/ino when the open triggers the mount.
func openDirRoot(dir string) (*os.Root, error) {
	gone := &fs.PathError{Op: "open", Path: dir, Err: fs.ErrNotExist}
	fi, err := dirIdentity(dir)
	if err != nil {
		return nil, err
	}
	if !fi.IsDir() {
		return nil, gone
	}
	rt, err := os.OpenRoot(dir)
	if err != nil {
		return nil, err
	}
	opened, err := rt.Stat(".")
	if err == nil && !os.SameFile(fi, opened) {
		if again, aerr := dirIdentity(dir); aerr == nil && again.IsDir() && os.SameFile(again, opened) {
			return rt, nil
		}
	}
	if err != nil || !os.SameFile(fi, opened) {
		_ = rt.Close()
		return nil, gone
	}
	return rt, nil
}

// checkRoot checks one watched folder against its saved rows and returns its rows after
// this checkpoint; effects, copies and changed rows go into cp.
func (r *Runner) checkRoot(ctx context.Context, s *session, root string, saved map[string]fileState, baseline bool, now time.Time, cp *store.Checkpoint) (map[string]fileState, error) {
	// Every file is read through rt, which refuses a path that leaves root through a
	// symlink or "..": a tracked path below a link to ~/.ssh is never copied.
	rt, err := openDirRoot(root)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return saved, nil
		}
		return nil, err
	}
	defer func() { _ = rt.Close() }()
	top, isGit := s.top(ctx, r.git, root)
	mode := "scan"
	tracked := map[string]bool{}
	var candidates []string
	// Only a folder without git is limited (spec 052 E16): git lists its files itself.
	var lim scanLimit
	if !isGit {
		lim = scanLimit{max: r.maxFiles, now: r.now}
		if r.budget > 0 {
			lim.deadline = r.now().Add(r.budget)
		}
	}
	if isGit {
		mode = "git"
		entries, err := r.git.candidates(ctx, top)
		if err != nil {
			return nil, err
		}
		// Both sides resolved, so a root reached through a symlink still matches git's
		// resolved top level (spec 024 AC5). Roots are resolved when added; this keeps the
		// comparison right for any other caller.
		top, rroot := resolve(top), resolve(root)
		for _, e := range entries {
			abs := filepath.Join(top, filepath.FromSlash(e.path))
			if !within(abs, rroot) {
				continue
			}
			rel, err := filepath.Rel(rroot, abs)
			if err != nil {
				continue
			}
			candidates = append(candidates, rel)
			tracked[rel] = e.tracked
		}
		// Paths seen before are checked again even when git no longer lists them (E4).
		for p := range saved {
			candidates = append(candidates, p)
		}
	} else {
		var err error
		if candidates, err = scan(ctx, root, r.ignore, lim); err != nil {
			return nil, err
		}
		for p := range saved {
			candidates = append(candidates, p)
		}
	}

	out := make(map[string]fileState, len(saved))
	for p, st := range saved {
		out[p] = st
	}
	done := map[string]bool{}
	for _, rel := range candidates {
		if done[rel] || ignored(rel, r.ignore) {
			continue
		}
		done[rel] = true
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := lim.late(); err != nil {
			return nil, err
		}
		abs := filepath.Join(root, rel)
		prev, seen := saved[rel]
		fi, err := rt.Lstat(rel)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			if _, plain := os.Lstat(abs); plain == nil {
				// The path exists but leaves root through a symlink: it is not a regular
				// file here, like a symlink at the path itself.
				fi, err = nil, nil
			}
		}
		if err != nil || fi == nil || !fi.Mode().IsRegular() {
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				continue // unreadable now; checked again next time
			}
			// A tracked file git still lists as deleted keeps a tombstone row, so it is
			// reported once, not at every checkpoint.
			gitGone := isGit && tracked[rel]
			if (seen && prev.size < 0) || (!seen && !gitGone) {
				continue
			}
			if gitGone {
				out[rel] = fileState{size: tombstone}
				cp.Upserts = append(cp.Upserts, store.SnapshotRow{Root: root, Path: rel, Size: tombstone})
			} else {
				delete(out, rel)
				cp.Deletes = append(cp.Deletes, store.SnapshotRow{Root: root, Path: rel})
			}
			if !baseline {
				e := core.Effect{Kind: core.EffectFileChange, At: now, Root: root, Path: abs, Change: core.FileDeleted,
					Mode: mode, BeforeHash: prev.copyHash}
				if e.BeforeHash == "" && gitGone {
					e.BeforeHash = r.headVersion(ctx, top, root, rel, cp)
				}
				cp.Effects = append(cp.Effects, e)
			}
			continue
		}
		if seen && prev.size < 0 {
			seen, prev = false, fileState{} // back after a delete: a create
		}
		size, mtime := fi.Size(), fi.ModTime().UnixNano()
		if seen && prev.size == size && prev.mtimeNS == mtime {
			continue
		}
		hash, data, err := r.readFile(ctx, rt, rel, size)
		if err != nil {
			if ctx.Err() != nil {
				// Stopped mid-file: end the checkpoint unsaved so every file, this one
				// included, is judged again against the old rows next time.
				return nil, ctx.Err()
			}
			continue // unreadable now; checked again next time
		}
		st := fileState{size: size, mtimeNS: mtime, hash: hash}
		changed := !seen || prev.hash != hash
		if changed && !baseline && data != nil {
			st.copyHash = store.ContentHash(data)
			cp.Copies = append(cp.Copies, data)
		} else if !changed {
			st.copyHash = prev.copyHash
		}
		out[rel] = st
		cp.Upserts = append(cp.Upserts, store.SnapshotRow{Root: root, Path: rel, Size: size, MtimeNS: mtime, Hash: hash, CopyHash: st.copyHash})
		if !changed || baseline {
			continue
		}
		e := core.Effect{Kind: core.EffectFileChange, At: now, Root: root, Path: abs, Size: size, Mode: mode, AfterHash: st.copyHash}
		switch {
		case seen:
			e.Change = core.FileModified
			e.BeforeHash = prev.copyHash
		case isGit && tracked[rel]:
			e.Change = core.FileModified
		default:
			e.Change = core.FileCreated
		}
		if e.BeforeHash == "" && isGit && (seen || tracked[rel]) {
			e.BeforeHash = r.headVersion(ctx, top, root, rel, cp)
		}
		cp.Effects = append(cp.Effects, e)
	}
	return out, nil
}

// readFile hashes the file rel in rt. It is opened without blocking (a FIFO swapped in
// after the Lstat must not hang the open) and must still be a regular file. A text file (no NUL in its head) no larger than the
// copy limit is read whole and returned as its copy; anything else is hashed as a stream
// and has no copy (E3). The stream is hashed in chunks that stop when ctx ends (the ctx
// error is returned); a file that grows or shrinks while it is read is an error too, and
// both are tried again at the next checkpoint.
func (r *Runner) readFile(ctx context.Context, rt *os.Root, rel string, size int64) (string, []byte, error) {
	f, err := rt.OpenFile(rel, os.O_RDONLY|oNonblock, 0)
	if err != nil {
		return "", nil, err
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return "", nil, errors.New("not a regular file")
	}
	// stream hashes the rest of f, given how many bytes were already read from it.
	stream := func(h hash.Hash, done int64) error {
		if !hashChunks(ctx, h, f, st.Size()-done) {
			if err := ctx.Err(); err != nil {
				return err
			}
			return errors.New("file changed while it was read")
		}
		return nil
	}
	head := make([]byte, headBytes)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return "", nil, err
	}
	head = head[:n]
	text := !bytes.Contains(head, []byte{0})
	if text && size <= r.maxCopy {
		rest, err := io.ReadAll(io.LimitReader(f, r.maxCopy-int64(n)+1))
		if err != nil {
			return "", nil, err
		}
		data := append(head, rest...)
		if int64(len(data)) <= r.maxCopy {
			return store.ContentHash(data), data, nil
		}
		h := sha256.New()
		_, _ = h.Write(data)
		if err := stream(h, int64(len(data))); err != nil {
			return "", nil, err
		}
		return hex.EncodeToString(h.Sum(nil)), nil, nil
	}
	h := sha256.New()
	_, _ = h.Write(head)
	if err := stream(h, int64(len(head))); err != nil {
		return "", nil, err
	}
	return hex.EncodeToString(h.Sum(nil)), nil, nil
}

// headVersion stores the last committed version of a text file under the copy limit as
// the effect's before version, and returns its hash; "" when there is none (AC5).
func (r *Runner) headVersion(ctx context.Context, top, root, rel string, cp *store.Checkpoint) string {
	fromTop, err := filepath.Rel(top, filepath.Join(root, rel))
	if err != nil {
		return ""
	}
	data, ok := r.git.show(ctx, top, fromTop, r.maxCopy)
	if !ok || int64(len(data)) > r.maxCopy || bytes.Contains(data[:min(len(data), headBytes)], []byte{0}) {
		return ""
	}
	cp.Copies = append(cp.Copies, data)
	return store.ContentHash(data)
}
