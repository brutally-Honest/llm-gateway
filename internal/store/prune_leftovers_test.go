package store_test

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// fillLeftovers queues n hashes the way normal use does (a snapshot row replaced or dropped
// queues its copy): unchecked queue rows, no trash file, no mark.
func fillLeftovers(t *testing.T, dir string, n int) {
	t.Helper()
	db := rawDB(t, dir)
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	st, err := tx.Prepare(`INSERT INTO prune_pending (hash) VALUES (?)`)
	if err != nil {
		t.Fatal(err)
	}
	for i := range n {
		h := sha256.Sum256(fmt.Appendf(nil, "leftover %d", i))
		if _, err := st.Exec(hex.EncodeToString(h[:])); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
}

// The gateway's start with many normal leftovers queued, timed (review 2, item 2). Run with
// LLMGW_LEFTOVERS_BENCH=1; it only reports.
func TestPrune_StartTimeWithLeftovers(t *testing.T) {
	if os.Getenv("LLMGW_LEFTOVERS_BENCH") == "" {
		t.Skip("set LLMGW_LEFTOVERS_BENCH=1 to time the start with 100,000 leftovers")
	}
	for _, n := range []int{0, 100_000} {
		dir := t.TempDir()
		s, err := store.Open(dir, zap.NewNop())
		if err != nil {
			t.Fatal(err)
		}
		_ = s.Close()
		fillLeftovers(t, dir, n)
		best := time.Duration(1 << 62)
		for range 3 {
			t0 := time.Now()
			s, err := store.Open(dir, zap.NewNop())
			if err != nil {
				t.Fatal(err)
			}
			best = min(best, time.Since(t0))
			_ = s.Close()
		}
		t.Logf("Open with %d leftovers: %v (best of 3)", n, best)
	}
}

// plan30 is the plan of a 30-day cleanup.
func plan30(t *testing.T, s *store.Store) store.PrunePlan {
	t.Helper()
	p, err := s.PlanPrune(t.Context(), cutoff(t, 30))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// Review 2, item 2: the gateway's start does not grow with what normal use queues. Before,
// Open walked the whole queue (1.4 s with 100,000 rows); it now reads only the trash folder
// and the rows a stopped cleanup can leave. The limit is far above what Open takes with an
// empty queue (under a millisecond) and far below the old walk.
func TestPrune_StartDoesNotWalkNormalLeftovers(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	_ = s.Close()
	fillLeftovers(t, dir, 100_000)
	t0 := time.Now()
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	took := time.Since(t0)
	t.Cleanup(func() { _ = s.Close() })
	if took > 100*time.Millisecond {
		t.Errorf("Open with 100,000 normal leftovers took %v", took)
	}
	if p := plan30(t, s); p.Interrupted || p.Pending != 100_000 {
		t.Errorf("plan: interrupted %v, %d pending; want false, 100000", p.Interrupted, p.Pending)
	}
	if n := count(t, rawDB(t, dir), `SELECT COUNT(*) FROM prune_pending`); n != 100_000 {
		t.Errorf("%d still queued, want all 100000 left for the next cleanup", n)
	}
}

// A cleanup stopped among many normal leftovers is still repaired at start: a blob its
// rolled-back transaction had moved to the trash comes back, and a trash file whose
// transaction committed goes. Until then the plan says a cleanup was interrupted.
func TestPrune_StartRepairsAStoppedCleanupAmongLeftovers(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	f := newFx(t, s)
	keep, gone := big(71), big(72)
	f.call("live", daysAgo(1), keep, []byte("m1"))
	_ = s.Close()
	fillLeftovers(t, dir, 100_000)

	blob := func(b []byte) string {
		h := store.ContentHash(b)
		return filepath.Join(dir, "blobs", h[:2], h[2:])
	}
	trash := func(b []byte) string { return s.TrashPathForTest(store.ContentHash(b)) }
	if err := os.MkdirAll(filepath.Dir(trash(keep)), 0o700); err != nil {
		t.Fatal(err)
	}
	// Rolled back: the blob of a row still there sits in the trash, its queue row unchecked.
	if err := os.Rename(blob(keep), trash(keep)); err != nil {
		t.Fatal(err)
	}
	// Committed: the content row is gone, its queue row trashed, its file still in the trash.
	if err := os.WriteFile(trash(gone), gone, 0o600); err != nil {
		t.Fatal(err)
	}
	db := rawDB(t, dir)
	if _, err := db.Exec(`INSERT INTO prune_pending (hash) VALUES (?) ON CONFLICT DO NOTHING`, store.ContentHash(keep)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO prune_pending (hash, trashed) VALUES (?, 1)`, store.ContentHash(gone)); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := os.Stat(blob(keep)); err != nil {
		t.Errorf("the kept row's blob was not put back: %v", err)
	}
	for _, b := range [][]byte{keep, gone} {
		if _, err := os.Stat(trash(b)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("trash file left: %v", err)
		}
	}
	if n := count(t, rawDB(t, dir), `SELECT COUNT(*) FROM prune_pending WHERE trashed = 1`); n != 0 {
		t.Errorf("%d trashed queue rows left", n)
	}
	if p := plan30(t, s); p.Interrupted {
		t.Error("after the repair the plan still says a cleanup was interrupted")
	}
}

// Before the repair, the plan says so: a stopped cleanup's trash file, or a session still
// marked, is an interrupted cleanup; normal leftovers are not.
func TestPrune_PlanSaysInterruptedOnlyForAStoppedCleanup(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	_ = s.Close()
	fillLeftovers(t, dir, 10)
	h := store.ContentHash(big(73))
	db := rawDB(t, dir)
	s2, _ := open(t, dir)
	if p := plan30(t, s2); p.Interrupted {
		t.Fatal("normal leftovers alone read as an interrupted cleanup")
	}
	for _, step := range []struct {
		name string
		do   func()
	}{
		{"a file in the trash", func() {
			if err := os.MkdirAll(filepath.Dir(s2.TrashPathForTest(h)), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(s2.TrashPathForTest(h), []byte("x"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
		{"a session still marked", func() {
			if err := os.Remove(s2.TrashPathForTest(h)); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`INSERT INTO prune_marks VALUES ('local', 'client-a', 'k', 1)`); err != nil {
				t.Fatal(err)
			}
		}},
		{"a queue row trashed", func() {
			if _, err := db.Exec(`DELETE FROM prune_marks`); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec(`INSERT INTO prune_pending (hash, trashed) VALUES (?, 1)`, h); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		step.do()
		if p := plan30(t, s2); !p.Interrupted {
			t.Errorf("%s: the plan does not say a cleanup was interrupted", step.name)
		}
	}
}
