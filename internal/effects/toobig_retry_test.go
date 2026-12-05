package effects

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/config"
)

// tryCheckpoint is checkpointIn that returns the checkpoint's error.
func tryCheckpoint(t *testing.T, r *Runner, dir string) error {
	t.Helper()
	r.mu.Lock()
	s := r.sessions[testSession]
	if s == nil {
		s = &session{ident: testSession, tops: map[string]string{}, workDir: dir}
		r.sessions[testSession] = s
	}
	r.mu.Unlock()
	return r.runCheckpoint(t.Context(), s)
}

func batchRunner(t *testing.T, bs *batchStore, batch int) *Runner {
	t.Helper()
	r := NewRunner(config.Defaults().Effects, bs, nil, nil, zap.NewNop())
	r.temps, r.home = nil, ""
	t.Cleanup(func() { r.Close(context.Background()) })
	r.batch = batch
	return r
}

// A folder with a complete snapshot that then goes past the cap loses its rows in one
// ClearRoots, not one Delete per row; no effect is stored for it, and a fresh runner
// afterwards reports nothing.
func TestCheckpoint_SnapshotedFolderGoingTooBigIsDroppedInOneDelete(t *testing.T) {
	dir := resolve(t.TempDir())
	fileTree(t, dir, 6)
	ts := openStore(t)
	bs := &batchStore{Store: ts.st}
	r := batchRunner(t, bs, 2000)
	checkpointIn(t, r, dir)
	if n := snapshotRows(t, ts.st); n != 7 {
		t.Fatalf("snapshot rows = %d, want 7", n)
	}
	r.maxFiles = 5
	write(t, filepath.Join(dir, "more.txt"), "new\n")
	checkpointIn(t, r, dir)
	if got := r.Unwatched(testSession); !slices.Equal(got, []string{dir}) {
		t.Fatalf("Unwatched = %v", got)
	}
	if n := snapshotRows(t, ts.st); n != 0 {
		t.Fatalf("snapshot rows = %d, want the folder's rows dropped", n)
	}
	if bs.deletes != 0 {
		t.Fatalf("%d per-row deletes, want the folder dropped by ClearRoots", bs.deletes)
	}
	if rows := ts.effects(t); len(rows) != 0 {
		t.Fatalf("%d effects stored for a folder too big to watch", len(rows))
	}
	r2 := newTestRunner(t, ts.st)
	checkpointIn(t, r2, dir)
	if rows := ts.effects(t); len(rows) != 0 {
		t.Fatalf("a fresh runner reported %d effects", len(rows))
	}
}

// The second batch fails: batch 1's rows stay without a marker, the same runner retries,
// ClearRoots wipes them, and the snapshot that results is whole (a file removed in between
// is not in it).
func TestCheckpoint_FailedBatchIsWipedByTheRetry(t *testing.T) {
	const files, batch = 25, 10
	dir := resolve(t.TempDir())
	fileTree(t, dir, files)
	ts := openStore(t)
	bs := &batchStore{Store: ts.st, failAt: 2}
	r := batchRunner(t, bs, batch)
	if err := tryCheckpoint(t, r, dir); err == nil {
		t.Fatal("checkpoint with a failing batch returned no error")
	}
	if n := snapshotRows(t, ts.st); n != batch {
		t.Fatalf("rows after the failed batch = %d, want the first batch's %d", n, batch)
	}
	if err := os.Remove(filepath.Join(dir, "d0", "f0.txt")); err != nil {
		t.Fatal(err)
	}
	if err := tryCheckpoint(t, r, dir); err != nil {
		t.Fatal(err)
	}
	rows, err := ts.st.LoadSnapshot(t.Context(), testSession)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != files { // 24 files and the marker
		t.Fatalf("snapshot rows = %d, want %d", len(rows), files)
	}
	for _, row := range rows {
		if row.Path == "d0/f0.txt" {
			t.Fatal("the removed file's row from the failed batch survived the retry")
		}
	}
	r2 := newTestRunner(t, ts.st)
	checkpointIn(t, r2, dir)
	if got := ts.effects(t); len(got) != 0 {
		t.Fatalf("a whole snapshot reported %d effects", len(got))
	}
}
