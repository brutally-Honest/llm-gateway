package store_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// oldStore is a store as 1.3.0 left it: sessions of calls, every body whole.
type oldStore struct {
	dir    string
	bodies [][]byte
	n      int
}

// seedOld writes sessions × calls growing bodies of per bytes a message, whole, at schema 9.
func seedOld(t *testing.T, sessions, calls, per int) *oldStore {
	t.Helper()
	o := &oldStore{dir: t.TempDir()}
	s, _ := open(t, o.dir)
	// With no session a body is stored whole; its session is written in below.
	for k := range sessions {
		c := newChat(fmt.Sprintf("s%d", k), uint64(100+k), per).grown(5)
		for i := range calls {
			b := c.next()
			o.bodies = append(o.bodies, b)
			send(t, s, fmt.Sprintf("o%d-%d", k, i), "", pruneNow.Add(time.Duration(k*1000+i)*time.Second), b)
			o.n++
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	toSchema9(t, o.dir)
	db := rawDB(t, o.dir)
	if _, err := db.Exec(`UPDATE exchanges SET session_key = 's' || substr(request_id, 2, instr(request_id, '-') - 2)`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	return o
}

func convert(t *testing.T, s *store.Store) store.ConvertResult {
	t.Helper()
	res, err := s.ConvertBodies(t.Context())
	if err != nil {
		t.Fatalf("ConvertBodies: %v", err)
	}
	return res
}

// fast takes out every wait, and the fsyncs: these tests stop a run, or a process, but never cut
// the power.
func fast(t *testing.T) {
	t.Helper()
	// Parallel tests share these settings: the first one sets them and the last one puts them back.
	fastMu.Lock()
	defer fastMu.Unlock()
	t.Cleanup(func() {
		fastMu.Lock()
		defer fastMu.Unlock()
		if fastUsers--; fastUsers == 0 {
			for _, restore := range fastRestore {
				restore()
			}
		}
	})
	if fastUsers++; fastUsers > 1 {
		return
	}
	fastRestore = []func(){store.SkipFsyncForTest(), store.SetConvertPaceForTest(0, 0, time.Millisecond),
		store.SetOrphanMinAgeForTest(-time.Hour), store.SetPrunePauseForTest(0, 0)}
}

var (
	fastMu      sync.Mutex
	fastUsers   int
	fastRestore []func()
)

// AC9, AC10: every old body reads the same after the conversion, most are deltas, nothing is
// left over, and a second run finds nothing to do.
func TestConvert_OldBodiesBecomeDeltas(t *testing.T) {
	t.Parallel()
	fast(t)
	o := seedOld(t, 2, 28, 1000)
	s, _ := open(t, o.dir)
	db := rawDB(t, o.dir)
	wantBodies(t, o.dir, o.bodies...)
	res := convert(t, s)
	if res.Converted+res.Whole != o.n || res.Converted < o.n*3/4 || res.Skipped != 0 || res.After*4 > res.Before {
		t.Errorf("result %+v for %d bodies", res, o.n)
	}
	wantBodies(t, o.dir, o.bodies...)
	assertConsistent(t, o.dir, db)
	assertNoTrash(t, o.dir, db)
	if p := s.ConvertProgress(); p != (store.ConvertProgress{Done: o.n, Total: o.n}) {
		t.Errorf("progress %+v, want all of %d done and not running", p, o.n)
	}
	done, total, err := openReader(t, o.dir).WithContext(t.Context()).BodyCounts()
	if err != nil || done != o.n || total != o.n {
		t.Errorf("BodyCounts = %d of %d, %v; want %d", done, total, err, o.n)
	}
	again := convert(t, s)
	if again.Converted+again.Whole+again.Skipped != 0 {
		t.Errorf("a second run did something: %+v", again)
	}
}

// AC9: the newest session is converted first, and inside it by time.
func TestConvert_NewestSessionFirst(t *testing.T) {
	t.Parallel()
	fast(t)
	o := seedOld(t, 2, 6, 3000)
	s, _ := open(t, o.dir)
	db := rawDB(t, o.dir)
	stop := errors.New("stop")
	s.SetPruneStepForTest(func(step string) error {
		if step == "convert-unlink-commit" {
			return stop
		}
		if step == "convert-commit" && count(t, db, `SELECT COUNT(*) FROM content WHERE base IS NOT NULL`) == 3 {
			return stop
		}
		return nil
	})
	if _, err := s.ConvertBodies(t.Context()); !errors.Is(err, stop) {
		t.Fatalf("ConvertBodies = %v", err)
	}
	for i, b := range o.bodies {
		if want := i >= 7 && i <= 9; (baseOf(db, sum(b)) != "") != want {
			t.Errorf("body %d: delta = %v, want %v", i, !want, want)
		}
	}
}

// Rule 2 (R2): the old file goes only after the delta was read back from the disk and rebuilt
// and the row was switched. At every step before that the old file is there; a delta file, or a
// full copy, damaged before the proof keeps it there for good.
func TestRule2_OldFileGoesLast(t *testing.T) {
	t.Parallel()
	fast(t)
	o := seedOld(t, 1, 3, 4000)
	s, _ := open(t, o.dir)
	db := rawDB(t, o.dir)
	first, second := sum(o.bodies[0]), sum(o.bodies[1])
	seen := map[string]bool{}
	s.SetPruneStepForTest(func(step string) error {
		if seen[step] || !strings.HasPrefix(step, "convert") || step == "convert-keep-begin" || step == "convert-keep-tx" {
			return nil
		}
		seen[step] = true
		if _, err := os.Stat(blobPath(o.dir, second)); err != nil && step != "convert-unlink-tx" {
			t.Errorf("at %s the old file is gone", step)
		}
		if switched := baseOf(db, second) != ""; switched != (step == "convert-commit" || strings.HasPrefix(step, "convert-unlink")) {
			t.Errorf("at %s switched = %v", step, switched)
		}
		return nil
	})
	convert(t, s)
	for _, step := range []string{"convert-written", "convert-proved", "convert-begin", "convert-tx", "convert-commit", "convert-unlink-begin", "convert-unlink-tx"} {
		if !seen[step] {
			t.Errorf("step %s never ran", step)
		}
	}
	wantBodies(t, o.dir, o.bodies...)

	for name, path := range map[string]func(dir string) string{
		"delta":     func(dir string) string { return store.DeltaPathForTest(dir, second, first) },
		"full copy": func(dir string) string { return blobPath(dir, first) },
	} {
		t.Run(name+" damaged before the proof", func(t *testing.T) {
			o := seedOld(t, 1, 2, 4000) // the same bodies: fixed seeds
			s, _ := open(t, o.dir)
			s.SetPruneStepForTest(func(step string) error {
				if step == "convert-written" {
					flip(t, path(o.dir))
				}
				return nil
			})
			if res := convert(t, s); res.Converted != 0 || res.Skipped != 1 {
				t.Errorf("result %+v, want the body left alone", res)
			}
			wantBodies(t, o.dir, o.bodies[1])
			if _, err := os.Stat(store.DeltaPathForTest(o.dir, second, first)); err == nil {
				t.Error("the bad delta was left")
			}
		})
	}
}

// Rule 4 (R4): a stop at any step of a conversion loses nothing; the next start goes on and
// leaves no file over.
func TestRule4_StopAtEveryStepOfAConversion(t *testing.T) {
	t.Parallel()
	fast(t)
	stop := errors.New("stopped here")
	for _, step := range []string{"convert-written", "convert-proved", "convert-begin", "convert-tx", "convert-commit",
		"convert-unlink-begin", "convert-unlink-tx", "convert-keep-begin", "convert-keep-tx"} {
		t.Run(step, func(t *testing.T) {
			o := seedOld(t, 1, 4, 1500)
			for at := 1; ; at++ { // the step's first time, then its second, ...
				s, _ := open(t, o.dir)
				n := 0
				s.SetPruneStepForTest(func(got string) error {
					if got == step {
						if n++; n == at {
							return stop
						}
					}
					return nil
				})
				_, err := s.ConvertBodies(t.Context())
				wantBodies(t, o.dir, o.bodies...)
				_ = s.Close()
				if err == nil {
					break // it finished before the step came that often
				}
				if !errors.Is(err, stop) {
					t.Fatal(err)
				}
			}
			s, _ := open(t, o.dir)
			convert(t, s)
			db := rawDB(t, o.dir)
			wantBodies(t, o.dir, o.bodies...)
			assertConsistent(t, o.dir, db)
			assertNoTrash(t, o.dir, db)
			if n := count(t, db, `SELECT COUNT(*) FROM content WHERE base IS NOT NULL`); n != 3 {
				t.Errorf("%d deltas, want 3", n)
			}
		})
	}
}

// Rule 4 (R4), a cleanup of a store with deltas: a stop at each step, then the next run.
func TestRule4_StopAtEveryStepOfACleanup(t *testing.T) {
	t.Parallel()
	fast(t)
	stop := errors.New("stopped here")
	for _, step := range []string{"mark-tx", "mark-commit", "session-tx", "session-commit", "content-tx", "content-commit", "unlink", "repair-tx"} {
		t.Run(step, func(t *testing.T) {
			dir := t.TempDir()
			s, _ := open(t, dir)
			old, kept := newChat("old", 1, 1500).grown(3), newChat("kept", 2, 1500).grown(3)
			shared := old.next()
			send(t, s, "o0", "old", daysAgo(50), shared)
			for i := range 6 {
				send(t, s, fmt.Sprintf("o%d", i+1), "old", daysAgo(49), old.next())
			}
			keep := [][]byte{shared, old.next()} // a kept session leans on the old one's full copy
			for range 4 {
				keep = append(keep, kept.next())
			}
			for i, b := range keep {
				send(t, s, fmt.Sprintf("k%d", i), "kept", pruneNow.Add(time.Duration(i)*time.Second), b)
			}
			for at := 1; at < 4; at++ {
				n := 0
				s.SetPruneStepForTest(func(got string) error {
					if got == step {
						if n++; n == at {
							return stop
						}
					}
					return nil
				})
				_, err := s.Prune(t.Context(), cutoff(t, 30), store.PruneOptions{})
				_ = s.Close()
				s, _ = open(t, dir)
				wantBodies(t, dir, keep...)
				if err == nil {
					break
				}
			}
			prune(t, s, 30)
			db := rawDB(t, dir)
			wantBodies(t, dir, keep...)
			assertConsistent(t, dir, db)
			assertNoTrash(t, dir, db)
			if n := count(t, db, `SELECT COUNT(*) FROM exchanges WHERE session_key = 'old'`); n != 0 {
				t.Errorf("%d old calls left", n)
			}
		})
	}
}

// AC10: a missing or damaged old body, and one that a delta does not make smaller, is left as it
// is and not looked at again.
func TestConvert_LeavesWhatItCannotUse(t *testing.T) {
	t.Parallel()
	fast(t)
	o := seedOld(t, 1, 8, 3000)
	gone, damaged := o.bodies[2], o.bodies[4]
	if err := os.Remove(blobPath(o.dir, sum(gone))); err != nil {
		t.Fatal(err)
	}
	flip(t, blobPath(o.dir, sum(damaged)))
	kept, err := os.ReadFile(blobPath(o.dir, sum(damaged)))
	if err != nil {
		t.Fatal(err)
	}
	s, _ := open(t, o.dir)
	db := rawDB(t, o.dir)
	if res := convert(t, s); res.Whole < 3 || res.Skipped != 0 || res.Converted < 4 {
		t.Errorf("result %+v", res)
	}
	if now, err := os.ReadFile(blobPath(o.dir, sum(damaged))); err != nil || string(now) != string(kept) {
		t.Errorf("the damaged file was touched: %v", err)
	}
	for i, b := range o.bodies {
		if i != 2 && i != 4 {
			wantBodies(t, o.dir, b)
		}
	}
	_ = s.Close()
	s, _ = open(t, o.dir)
	s.SetPruneStepForTest(func(step string) error {
		if strings.HasPrefix(step, "convert") {
			t.Errorf("step %s at the second start", step)
		}
		return nil
	})
	convert(t, s)
	// Sent again, the missing one is healed.
	send(t, s, "heal", "s0", pruneNow.Add(time.Hour), gone)
	wantBodies(t, o.dir, gone)
	assertEveryBlobRowHasFile(t, o.dir, db)
}

// AC11: with little space, and when a write finds no space, it waits, says so once, and goes on.
func TestConvert_WaitsForSpace(t *testing.T) {
	fast(t)
	o := seedOld(t, 1, 6, 3000)
	s, log := open(t, o.dir)
	var mu sync.Mutex
	looks, faults := 0, 0
	sawWait := false
	defer store.SetFreeSpaceForTest(func(string) (uint64, error) {
		mu.Lock()
		defer mu.Unlock()
		looks++
		if s.ConvertProgress().Waiting == store.WaitDisk {
			sawWait = true
		}
		if looks < 10 {
			return 1<<30 - 1, nil
		}
		return 1 << 40, nil
	})()
	convert(t, s)
	if !sawWait {
		t.Error("the progress never said that it waits for space")
	}
	if n := strings.Count(fmt.Sprint(log.lines(t)), "the disk is almost full"); n != 1 {
		t.Errorf("%d log lines about the wait, want 1", n)
	}
	wantBodies(t, o.dir, o.bodies...)

	o = seedOld(t, 1, 6, 3000)
	s, log = open(t, o.dir)
	s.SetFileFaultForTest(func() error {
		if faults++; faults < 8 {
			return fmt.Errorf("write: %w", syscall.ENOSPC)
		}
		return nil
	})
	if res := convert(t, s); res.Converted+res.Whole != 6 || res.Converted < 4 {
		t.Errorf("result %+v, want all 6 looked at after the wait", res)
	}
	if n := strings.Count(fmt.Sprint(log.lines(t)), "the disk is almost full"); n != 1 {
		t.Errorf("%d log lines about the wait, want 1", n)
	}
	wantBodies(t, o.dir, o.bodies...)
}

// A folder that cannot be written stops the run with an error and loses nothing.
func TestConvert_ReadOnlyFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to a read-only folder")
	}
	fast(t)
	o := seedOld(t, 1, 4, 3000)
	s, _ := open(t, o.dir)
	var dirs []string
	for _, b := range o.bodies {
		dirs = append(dirs, filepath.Dir(blobPath(o.dir, sum(b))))
	}
	for _, d := range dirs {
		if err := os.Chmod(d, 0o500); err != nil {
			t.Fatal(err)
		}
	}
	_, err := s.ConvertBodies(t.Context())
	for _, d := range dirs {
		_ = os.Chmod(d, 0o700)
	}
	if !errors.Is(err, os.ErrPermission) {
		t.Errorf("ConvertBodies = %v, want a permission error", err)
	}
	wantBodies(t, o.dir, o.bodies...)
	convert(t, s)
	wantBodies(t, o.dir, o.bodies...)
}

// AC9, R5: it stands still while a call is being recorded and while a cleanup runs, and stops
// at once when its context ends.
func TestConvert_StandsStill(t *testing.T) {
	fast(t)
	o := seedOld(t, 1, 4, 3000)
	s, _ := open(t, o.dir)
	db := rawDB(t, o.dir)
	waitFor := func(why string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); s.ConvertProgress().Waiting != why; time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("progress %+v, want it to wait for %q", s.ConvertProgress(), why)
			}
		}
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	s.SetBeforeRowsHookForTest(func() error { // a call is half way
		go func() { _, err := s.ConvertBodies(ctx); done <- err }()
		waitFor(store.WaitRecording)
		if n := count(t, db, `SELECT COUNT(*) FROM whole_bodies`); n != 0 {
			t.Errorf("%d bodies looked at while a call is recorded", n)
		}
		stop()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Errorf("ConvertBodies = %v, want it cancelled", err)
		}
		return nil
	})
	send(t, s, "live", "other", pruneNow.Add(time.Hour), newChat("live", 1, 3000).next())
	s.SetBeforeRowsHookForTest(nil)

	started := make(chan struct{})
	s.SetPruneStepForTest(func(step string) error {
		if step == "content-commit" {
			go func() { close(started); _, err := s.ConvertBodies(t.Context()); done <- err }()
			<-started
			waitFor(store.WaitCleanup)
			s.SetPruneStepForTest(nil)
		}
		return nil
	})
	prune(t, s, 30)
	if err := <-done; err != nil {
		t.Errorf("ConvertBodies after the cleanup: %v", err)
	}
	wantBodies(t, o.dir, o.bodies...)
}

// A call recorded while the conversion looks at the same session keeps every rule: the body it
// leans on is never turned into a delta, and one that was is not leaned on.
func TestConvert_BesideRecording(t *testing.T) {
	t.Parallel()
	fast(t)
	for _, step := range []string{"convert-written", "convert-proved", "convert-commit"} {
		t.Run(step, func(t *testing.T) {
			o := seedOld(t, 1, 5, 3000)
			s, _ := open(t, o.dir)
			live, _ := open(t, o.dir)
			db := rawDB(t, o.dir)
			c := newChat("s0", 100, 3000).grown(10)
			var sent [][]byte
			s.SetPruneStepForTest(func(got string) error {
				if got == step {
					b := c.next()
					sent = append(sent, b)
					send(t, live, fmt.Sprintf("live%d", len(sent)), "s0", pruneNow.Add(time.Duration(len(sent))*time.Hour), b)
				}
				return nil
			})
			convert(t, s)
			if len(sent) == 0 {
				t.Fatal("nothing was recorded meanwhile")
			}
			wantBodies(t, o.dir, append(sent, o.bodies...)...)
			assertEveryBlobRowHasFile(t, o.dir, db)
		})
	}
}

// Rule 5 (R5): a conversion or a cleanup that is stopped at any instant, as at a shutdown,
// leaves no transaction open: the calls still to be recorded are stored.
func TestRule5_StoppedRunLeavesTheStoreFree(t *testing.T) {
	t.Parallel()
	fast(t)
	o := seedOld(t, 1, 6, 1500)
	s, _ := open(t, o.dir)
	for i := range 160 {
		ctx, stop := context.WithTimeout(t.Context(), time.Duration(i%80)*25*time.Microsecond)
		if i%2 == 0 {
			_, _ = s.ConvertBodies(ctx)
		} else {
			_, _ = s.Prune(ctx, cutoff(t, 30), store.PruneOptions{})
		}
		stop()
		if err := trySend(t, s, fmt.Sprintf("after%d", i), "after", pruneNow, []byte("x")); err != nil {
			t.Fatalf("after stop %d: %v", i, err)
		}
	}
	wantBodies(t, o.dir, o.bodies...)
}
