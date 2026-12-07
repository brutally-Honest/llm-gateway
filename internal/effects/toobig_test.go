package effects

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// fileTree writes n small files under dir.
func fileTree(t *testing.T, dir string, n int) {
	t.Helper()
	for i := range n {
		write(t, filepath.Join(dir, fmt.Sprintf("d%d", i/4), fmt.Sprintf("f%d.txt", i)), "x\n")
	}
}

// snapshotRows is how many snapshot rows the session has saved.
func snapshotRows(t *testing.T, st *store.Store) int {
	t.Helper()
	rows, err := st.LoadSnapshot(t.Context(), testSession)
	if err != nil {
		t.Fatal(err)
	}
	return len(rows)
}

// AC18, AC21: a scan-mode folder with more files than effects.files.max_files stops the
// checkpoint, is marked too big to watch, saves no snapshot, and is never scanned again
// for that session, however the limit or the folder changes.
func TestCheckpoint_TooManyFilesIsMarkedAndNeverRunsAgain(t *testing.T) {
	dir := resolve(t.TempDir())
	fileTree(t, dir, 6)
	ts := openStore(t)
	r := newTestRunner(t, ts.st)
	r.maxFiles = 5

	checkpointIn(t, r, dir)
	if got := r.Unwatched(testSession); !slices.Equal(got, []string{dir}) {
		t.Fatalf("Unwatched = %v, want [%s]", got, dir)
	}
	if n := snapshotRows(t, ts.st); n != 0 {
		t.Fatalf("a folder over the cap saved %d snapshot rows, want none", n)
	}

	r.maxFiles = 1000 // would fit now; the mark still holds for the session
	write(t, filepath.Join(dir, "later.txt"), "new\n")
	checkpointIn(t, r, dir)
	if n := snapshotRows(t, ts.st); n != 0 {
		t.Fatalf("a marked folder was scanned again: %d snapshot rows", n)
	}
	if rows := ts.effects(t); len(rows) != 0 {
		t.Fatalf("a marked folder produced %d effects", len(rows))
	}
	if got := r.Unwatched(testSession); len(got) != 1 {
		t.Fatalf("Unwatched after the second checkpoint = %v, want it kept", got)
	}
	if all := r.UnwatchedFolders(); all != 1 {
		t.Fatalf("UnwatchedFolders = %d, want 1", all)
	}
}

// AC29: marking a folder too big to watch publishes a view update for the session right
// away, though the marking checkpoint stores no effect. A root already marked does not
// publish again.
func TestCheckpoint_MarkingTooBigPublishesViewUpdate(t *testing.T) {
	dir := resolve(t.TempDir())
	fileTree(t, dir, 6)
	ts := openStore(t)
	r := newTestRunner(t, ts.st)
	r.maxFiles = 5
	var mu sync.Mutex
	var published []store.SessionIdent
	r.onSaved = func(principal, client, key string) {
		mu.Lock()
		defer mu.Unlock()
		published = append(published, store.SessionIdent{Principal: principal, Client: client, Key: key})
	}

	checkpointIn(t, r, dir)
	if rows := ts.effects(t); len(rows) != 0 {
		t.Fatalf("the marking checkpoint stored %d effects, want none", len(rows))
	}
	mu.Lock()
	got := slices.Clone(published)
	mu.Unlock()
	if !slices.Equal(got, []store.SessionIdent{testSession}) {
		t.Fatalf("view updates after marking = %v, want one for the session %v", got, testSession)
	}

	checkpointIn(t, r, dir)
	mu.Lock()
	again := len(published)
	mu.Unlock()
	if again != 1 {
		t.Fatalf("view updates = %d after a checkpoint over an already marked root, want still 1", again)
	}
}

// A folder exactly at the cap is still watched.
func TestCheckpoint_FolderAtTheCapIsWatched(t *testing.T) {
	dir := resolve(t.TempDir())
	fileTree(t, dir, 5)
	ts := openStore(t)
	r := newTestRunner(t, ts.st)
	r.maxFiles = 5

	checkpointIn(t, r, dir)
	if got := r.Unwatched(testSession); len(got) != 0 {
		t.Fatalf("Unwatched = %v, want none at the cap", got)
	}
	if n := snapshotRows(t, ts.st); n != 6 { // five files and the root marker
		t.Fatalf("snapshot rows = %d, want 6", n)
	}
}

// AC19: a checkpoint that runs past effects.files.scan_budget stops and marks the folder
// the same way.
func TestCheckpoint_TimeBudgetIsMarkedAndNeverRunsAgain(t *testing.T) {
	dir := resolve(t.TempDir())
	fileTree(t, dir, 8)
	ts := openStore(t)
	r := newTestRunner(t, ts.st)
	r.budget = time.Second
	clock := time.Now()
	var mu sync.Mutex
	r.now = func() time.Time { // every look at the clock costs 300 ms
		mu.Lock()
		defer mu.Unlock()
		clock = clock.Add(300 * time.Millisecond)
		return clock
	}

	checkpointIn(t, r, dir)
	if got := r.Unwatched(testSession); !slices.Equal(got, []string{dir}) {
		t.Fatalf("Unwatched = %v, want [%s]", got, dir)
	}
	if n := snapshotRows(t, ts.st); n != 0 {
		t.Fatalf("a folder over the budget saved %d snapshot rows, want none", n)
	}
	r.budget = time.Hour
	checkpointIn(t, r, dir)
	if n := snapshotRows(t, ts.st); n != 0 {
		t.Fatalf("a marked folder was scanned again: %d snapshot rows", n)
	}
}

// The mark is per session: another session in the same folder is watched.
func TestCheckpoint_MarkIsPerSession(t *testing.T) {
	dir := resolve(t.TempDir())
	fileTree(t, dir, 6)
	ts := openStore(t)
	r := newTestRunner(t, ts.st)
	r.maxFiles = 5
	checkpointIn(t, r, dir)
	other := store.SessionIdent{Principal: testSession.Principal, Client: testSession.Client, Key: "other"}
	if got := r.Unwatched(other); len(got) != 0 {
		t.Fatalf("another session is marked: %v", got)
	}
}

// batchStore records how many snapshot rows each transaction of the runner holds.
type batchStore struct {
	*store.Store
	mu      sync.Mutex
	sizes   []int
	deletes int // per-row Deletes seen in all transactions
	failAt  int // the call (1-based) that fails once without saving; 0 is none
	calls   int
}

func (b *batchStore) SaveCheckpoint(ctx context.Context, s store.SessionIdent, cp store.Checkpoint) error {
	b.mu.Lock()
	b.calls++
	if b.calls == b.failAt {
		b.mu.Unlock()
		return errors.New("disk full")
	}
	b.sizes = append(b.sizes, len(cp.Upserts)+len(cp.Deletes)+len(cp.Effects))
	b.deletes += len(cp.Deletes)
	b.mu.Unlock()
	return b.Store.SaveCheckpoint(ctx, s, cp)
}

// AC20: the first snapshot is written in batches: no transaction holds more rows than
// effects.files.batch_size, and the saved snapshot is whole, so the next checkpoint
// reports nothing.
func TestCheckpoint_FirstSnapshotIsWrittenInBatches(t *testing.T) {
	const files, batch = 25, 10
	dir := resolve(t.TempDir())
	fileTree(t, dir, files)
	ts := openStore(t)
	bs := &batchStore{Store: ts.st}
	r := NewRunner(config.Defaults().Effects, bs, nil, nil, zap.NewNop())
	r.temps, r.home = nil, ""
	t.Cleanup(func() { r.Close(context.Background()) })
	r.batch = batch

	checkpointIn(t, r, dir)
	if len(bs.sizes) < 2 {
		t.Fatalf("transactions = %v, want the snapshot split in several", bs.sizes)
	}
	for _, n := range bs.sizes {
		if n > batch {
			t.Fatalf("a transaction held %d rows, want at most %d (all: %v)", n, batch, bs.sizes)
		}
	}
	if n := snapshotRows(t, ts.st); n != files+1 {
		t.Fatalf("snapshot rows = %d, want %d", n, files+1)
	}
	// A new runner loads the saved snapshot and finds nothing changed.
	r2 := newTestRunner(t, ts.st)
	checkpointIn(t, r2, dir)
	if rows := ts.effects(t); len(rows) != 0 {
		t.Fatalf("a whole snapshot reported %d effects", len(rows))
	}
}

// A baseline that stopped before its root marker was written (a crash between batches)
// is not a snapshot: the next checkpoint starts a new baseline and reports no change.
func TestCheckpoint_SnapshotWithoutMarkerIsIgnored(t *testing.T) {
	dir := resolve(t.TempDir())
	fileTree(t, dir, 3)
	ts := openStore(t)
	err := ts.st.SaveCheckpoint(t.Context(), testSession, store.Checkpoint{Upserts: []store.SnapshotRow{
		{Root: dir, Path: "d0/f0.txt", Size: 2, Hash: "stale"},
		{Root: dir, Path: "gone.txt", Size: 2, Hash: "stale"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	r := newTestRunner(t, ts.st)
	checkpointIn(t, r, dir)
	if rows := ts.effects(t); len(rows) != 0 {
		t.Fatalf("partial rows reported %d effects", len(rows))
	}
	rows, err := ts.st.LoadSnapshot(t.Context(), testSession)
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range rows {
		if row.Path == "gone.txt" {
			t.Fatal("a stale row from the partial baseline stayed in the snapshot")
		}
	}
}

// E16: a git folder is unchanged by the limits; they apply to scan mode only.
func TestCheckpoint_GitFolderIgnoresScanLimits(t *testing.T) {
	dir := repo(t)
	fileTree(t, dir, 6)
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "init")
	ts := openStore(t)
	r := newTestRunner(t, ts.st)
	r.maxFiles = 1
	r.budget = time.Nanosecond

	checkpointIn(t, r, dir)
	write(t, filepath.Join(dir, "d0", "f0.txt"), "changed\n")
	checkpointIn(t, r, dir)
	if got := r.Unwatched(testSession); len(got) != 0 {
		t.Fatalf("a git folder was marked: %v", got)
	}
	if rows := ts.effects(t); len(rows) != 1 {
		t.Fatalf("effects = %d, want the one change", len(rows))
	}
}
