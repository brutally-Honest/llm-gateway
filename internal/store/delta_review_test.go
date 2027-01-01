package store_test

// What the review of spec 078 found, and the rules it could break with no test noticing.

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// A full copy damaged on the disk while its good bytes are still in memory: the next call does
// not lean on it, so it can be read.
func TestRule1_DamagedFullCopyStillInMemory(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	full, _ := deltaPair(t, s, db)
	flip(t, blobPath(dir, sum(full)))
	c := newChat("pair", 1, 8000).grown(2)
	for i := range 3 {
		b := c.next()
		send(t, s, fmt.Sprintf("later%d", i), "pair", pruneNow.Add(time.Duration(i+2)*time.Minute), b)
		wantBodies(t, dir, b)
	}
}

// The delta of another body, whole and of the right size: only the hash tells.
func TestRule1_DeltaOfAnotherBody(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	full, delta := deltaPair(t, s, rawDB(t, dir))
	other := []byte(strings.Replace(string(delta), "content", "CONTENT", 1))
	d, err := store.EncodeDeltaForTest(full, other)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(store.DeltaPathForTest(dir, sum(delta), sum(full)), d, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, err := openReader(t, dir).Content(sum(delta)); !errors.Is(err, store.ErrContentUnavailable) || got != nil {
		t.Errorf("Content = %d bytes, %v; want ErrContentUnavailable", len(got), err)
	}
}

// nearlySame is b with one byte changed close to its end, so it still looks like a good full copy.
func nearlySame(b []byte) []byte {
	b = bytes.Clone(b)
	b[len(b)-10] ^= 1
	return b
}

// A file that unpacks to another body of the same size is no full copy to build on, when a call
// is recorded and when an old body is converted, and an old body like that is left alone.
func TestRule1_OldFileOfAnotherBody(t *testing.T) {
	t.Parallel()
	fast(t)
	o := seedOld(t, 1, 3, 3000)
	wrong := zstdBytes(t, nearlySame(o.bodies[1]))
	path := blobPath(o.dir, sum(o.bodies[1]))
	if err := os.WriteFile(path, wrong, 0o600); err != nil {
		t.Fatal(err)
	}
	s, _ := open(t, o.dir)
	db := rawDB(t, o.dir)
	if res := convert(t, s); res.Skipped != 0 {
		t.Errorf("result %+v, want the damaged body settled, not tried at every start", res)
	}
	if baseOf(db, sum(o.bodies[1])) != "" {
		t.Error("a body whose file holds another one was converted")
	}
	if b, err := os.ReadFile(path); err != nil || string(b) != string(wrong) {
		t.Errorf("its file was touched: %v", err)
	}
	wantBodies(t, o.dir, o.bodies[0], o.bodies[2])

	_ = s.Close()
	s, _ = open(t, o.dir) // nothing in memory
	first := o.bodies[0]
	if err := os.WriteFile(blobPath(o.dir, sum(first)), zstdBytes(t, nearlySame(first)), 0o600); err != nil {
		t.Fatal(err)
	}
	next := newChat("s0", 100, 3000).grown(8).next()
	send(t, s, "next", "s0", pruneNow.Add(time.Hour), next)
	wantBodies(t, o.dir, next)
}

// A stop left the old file beside its delta, and then the delta or its full copy went bad, or
// cannot be looked at: the sweep keeps the old file, which is the only good copy.
func TestRule2_SweepKeepsTheOnlyGoodCopy(t *testing.T) {
	t.Parallel()
	for name, harm := range map[string]func(t *testing.T, full, delta string){
		"delta damaged": func(t *testing.T, _, delta string) { flip(t, delta) },
		"delta empty":   func(_ *testing.T, _, delta string) { _ = os.WriteFile(delta, nil, 0o600) },
		"full damaged":  func(t *testing.T, full, _ string) { flip(t, full) },
		"full cannot be looked at": func(t *testing.T, full, _ string) {
			_ = os.Remove(full)
			if err := os.Symlink(full, full); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			fast(t)
			o := seedOld(t, 1, 2, 3000)
			s, _ := open(t, o.dir)
			stop := errors.New("stop")
			s.SetPruneStepForTest(func(step string) error {
				if step == "convert-commit" {
					return stop
				}
				return nil
			})
			if _, err := s.ConvertBodies(t.Context()); !errors.Is(err, stop) {
				t.Fatal(err)
			}
			s.SetPruneStepForTest(nil)
			full, old := sum(o.bodies[0]), sum(o.bodies[1])
			harm(t, blobPath(o.dir, full), store.DeltaPathForTest(o.dir, old, full))
			prune(t, s, 36500)
			if _, err := os.Stat(blobPath(o.dir, old)); err != nil {
				t.Errorf("the only good copy was removed: %v", err)
			}
		})
	}
}

// A folder that cannot be fsynced: the old file stays, because the delta could be lost.
func TestRule2_OldFileStaysWhenTheFolderIsNotSynced(t *testing.T) {
	defer store.SetConvertPaceForTest(0, 0, 0)()
	o := seedOld(t, 1, 2, 3000)
	s, _ := open(t, o.dir)
	defer store.SetFsyncForTest(func(f *os.File) error {
		if fi, err := f.Stat(); err == nil && fi.IsDir() {
			return errors.New("no fsync here")
		}
		return nil
	})()
	if _, err := s.ConvertBodies(t.Context()); err == nil {
		t.Error("want an error, so that it is tried again")
	}
	if baseOf(rawDB(t, o.dir), sum(o.bodies[1])) != "" {
		t.Error("the row was switched")
	}
	if _, err := os.Stat(blobPath(o.dir, sum(o.bodies[1]))); err != nil {
		t.Error(err)
	}
}

// D7: the switch is on the disk before the old file goes.
func TestRule4_SwitchIsDurable(t *testing.T) {
	t.Parallel()
	fast(t)
	o := seedOld(t, 1, 2, 3000)
	s, _ := open(t, o.dir)
	seen := ""
	s.SetPruneStepForTest(func(step string) error {
		if step == "convert-tx" {
			seen = s.StepPragmaForTest(t.Context(), "synchronous")
		}
		return nil
	})
	convert(t, s)
	if seen != "2" {
		t.Errorf("synchronous = %q in the switch, want 2 (FULL)", seen)
	}
	if got := s.PragmasForTest(t.Context())["synchronous"]; got != "1" {
		t.Errorf("synchronous = %q after it, want 1 (NORMAL)", got)
	}
}

// AC1: between the proof and the switch the full copy is lost, or is a delta itself by now: the
// row is not switched.
func TestRule3_SwitchLooksAtTheFullCopyAgain(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(t *testing.T, o *oldStore) error{
		"lost": func(_ *testing.T, o *oldStore) error { return os.Remove(blobPath(o.dir, sum(o.bodies[0]))) },
		"a delta": func(t *testing.T, o *oldStore) error {
			_, err := rawDB(t, o.dir).Exec(`UPDATE content SET base = ? WHERE hash = ?`, sum(o.bodies[2]), sum(o.bodies[0]))
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			fast(t)
			o := seedOld(t, 1, 3, 3000)
			s, _ := open(t, o.dir)
			stop, seen := errors.New("stop"), 0
			s.SetPruneStepForTest(func(step string) error {
				switch step {
				case "convert-proved":
					if seen++; seen == 1 {
						return change(t, o)
					}
					return stop
				case "convert-commit":
					t.Error("the row was switched")
				}
				return nil
			})
			_, _ = s.ConvertBodies(t.Context())
			if seen == 0 {
				t.Fatal("no body was proved: the test proves nothing")
			}
			wantBodies(t, o.dir, o.bodies[1])
		})
	}
}

// AC1: the full copy that was chosen is a delta by the time the row is written.
func TestRule3_NoDeltaOnADelta(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	c := newChat("x", 31, 8000)
	first, other, next := c.next(), noise(9000, 5), c.next()
	send(t, s, "r1", "k", pruneNow, first)
	send(t, s, "r2", "elsewhere", pruneNow, other)
	s.SetBeforeRowsHookForTest(func() error {
		_, err := db.Exec(`UPDATE content SET base = ? WHERE hash = ?`, sum(other), sum(first))
		return err
	})
	send(t, s, "r3", "k", pruneNow.Add(time.Minute), next)
	s.SetBeforeRowsHookForTest(nil)
	if b := baseOf(db, sum(next)); b != "" {
		t.Errorf("the row leans on %s, which is a delta", b)
	}
	wantBodies(t, dir, next)
}

// D10: a body is sent again while its full copy is gone: it is stored whole, and the full copy
// it no longer needs is cleaned up when nothing else does.
func TestRule3_HealedBodyLetsItsFullCopyGo(t *testing.T) {
	t.Parallel()
	fast(t)
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	full, delta := deltaPair(t, s, db)
	keep, err := os.ReadFile(blobPath(dir, sum(full)))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(blobPath(dir, sum(full))); err != nil {
		t.Fatal(err)
	}
	send(t, s, "again", "pair", pruneNow.Add(time.Hour), delta)
	if b := baseOf(db, sum(delta)); b != "" {
		t.Errorf("the body still leans on %s", b)
	}
	wantBodies(t, dir, delta)
	if err := os.WriteFile(blobPath(dir, sum(full)), keep, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`DELETE FROM exchanges WHERE request_id = 'p1'`); err != nil {
		t.Fatal(err)
	}
	prune(t, s, 30)
	if _, err := os.Stat(blobPath(dir, sum(full))); err == nil {
		t.Error("the full copy nothing needs was left")
	}
	wantBodies(t, dir, delta)
}

// A stopped cleanup's trash holds the other form of a stored body: it is not brought back.
func TestRepair_TrashOfTheOtherForm(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	full, delta := deltaPair(t, s, rawDB(t, dir))
	trash := s.TrashPathForTest(sum(delta))
	if err := os.MkdirAll(filepath.Dir(trash), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(trash, zstdBytes(t, delta), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	_, _ = open(t, dir)
	if _, err := os.Stat(blobPath(dir, sum(delta))); err == nil {
		t.Error("the whole file was brought back beside the delta")
	}
	if _, err := os.Stat(trash); err == nil {
		t.Error("the trash was left")
	}
	wantBodies(t, dir, full, delta)
}

// AC4: the deltas of a group add up to its full copy's size before there are 25 of them.
func TestDelta_GroupEndsBySize(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	c := newChat("x", 33, 3000).grown(7)
	var sum1, full int64
	for i := range 20 {
		b := c.next()
		send(t, s, fmt.Sprintf("r%d", i), "k", pruneNow.Add(time.Duration(i)*time.Minute), b)
		fi, err := os.Stat(rowFile(dir, db, sum(b)))
		if err != nil {
			t.Fatal(err)
		}
		switch {
		case i == 0:
			full = fi.Size()
		case baseOf(db, sum(b)) != "":
			if sum1 >= full {
				t.Fatalf("call %d is a delta: the group had %d bytes already, its full copy %d", i, sum1, full)
			}
			sum1 += fi.Size()
		default:
			if sum1 < full || i < 3 {
				t.Errorf("the group ended at call %d with %d bytes of %d", i, sum1, full)
			}
			return
		}
	}
	t.Error("the group never ended")
}

// A session read from its file comes with many calls in one write: they lean on each other, and
// no group is larger than 25.
func TestDelta_ManyCallsInOneWrite(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	c := newChat("app", 34, 400).grown(60)
	if _, err := db.Exec(`INSERT INTO session_sources (principal_id, client, session_key, source, first_at, since, seen_at, rev)
		VALUES (?, 'client-a', 'app', 'app', 1, 0, 1, 1)`, core.PrincipalLocal); err != nil {
		t.Fatal(err)
	}
	var bodies [][]byte
	for batch := range 2 {
		read := store.FileRead{Session: store.SessionIdent{Principal: core.PrincipalLocal, Client: "client-a", Key: "app"}}
		for range 40 {
			n := len(bodies)
			bodies = append(bodies, c.next())
			ex := exchange(fmt.Sprintf("f%d", n), bodies[n], []byte("r"))
			ex.SessionKey, ex.Client, ex.Origin = "app", "client-a", core.OriginSessionFile
			ex.Start = pruneNow.Add(time.Duration(n) * time.Second)
			ex.End = ex.Start.Add(time.Second)
			read.Calls = append(read.Calls, store.FileCall{Exchange: ex, Status: core.ParseSkipped})
		}
		if saved, err := s.SaveFileRead(t.Context(), read); err != nil || len(saved) != 40 {
			t.Fatalf("batch %d: saved %d, %v", batch, len(saved), err)
		}
	}
	wantBodies(t, dir, bodies...)
	assertEveryBlobRowHasFile(t, dir, db)
	if n := count(t, db, `SELECT COUNT(*) FROM content WHERE base IS NOT NULL`); n < 70 {
		t.Errorf("%d of 80 bodies are deltas", n)
	}
	if n := count(t, db, `SELECT MAX(n) FROM (SELECT COUNT(*) + 1 AS n FROM content WHERE base IS NOT NULL GROUP BY base)`); n > 25 {
		t.Errorf("a group has %d calls, want 25 at most", n)
	}
}

// The clock jumps while a file is written, and a sweep takes its temp file for a leftover.
func TestDelta_TempFileSweptDuringTheWrite(t *testing.T) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	other, _ := open(t, dir)
	swept := false
	defer store.SetFsyncForTest(func(f *os.File) error {
		if !swept && strings.HasPrefix(filepath.Base(f.Name()), ".tmp-") {
			swept = true
			past := time.Now().Add(-time.Hour)
			if err := os.Chtimes(f.Name(), past, past); err != nil {
				t.Error(err)
			}
			prune(t, other, 36500)
			if _, err := os.Stat(f.Name()); err == nil {
				t.Error("the sweep left the file: the test proves nothing")
			}
		}
		return nil
	})()
	b := newChat("x", 35, 8000).next()
	send(t, s, "r", "k", pruneNow, b)
	wantBodies(t, dir, b)
}

// One folder that cannot be written keeps its own bodies as they are, not all others.
func TestConvert_OneBadFolder(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to a read-only folder")
	}
	t.Parallel()
	fast(t)
	o := seedOld(t, 3, 5, 2000)
	s, _ := open(t, o.dir)
	bad := filepath.Dir(blobPath(o.dir, sum(o.bodies[len(o.bodies)-2]))) // in the newest session
	if err := os.Chmod(bad, 0o500); err != nil {
		t.Fatal(err)
	}
	res, err := s.ConvertBodies(t.Context())
	_ = os.Chmod(bad, 0o700)
	if !errors.Is(err, os.ErrPermission) {
		t.Errorf("ConvertBodies = %v, want the error, so that it is tried again", err)
	}
	if res.Converted+res.Whole < len(o.bodies)-2 || res.Skipped == 0 {
		t.Errorf("result %+v of %d bodies", res, len(o.bodies))
	}
	convert(t, s)
	wantBodies(t, o.dir, o.bodies...)
}

// A body that is left and that two sessions hold counts once.
func TestConvert_ProgressStaysInItsTotal(t *testing.T) {
	t.Parallel()
	fast(t)
	o := seedOld(t, 1, 2, 3000)
	s, _ := open(t, o.dir)
	for i, b := range o.bodies {
		send(t, s, fmt.Sprintf("again%d", i), "other", pruneNow.Add(time.Duration(i+10)*time.Hour), b)
	}
	s.SetPruneStepForTest(func(step string) error {
		if step == "convert-written" {
			return os.WriteFile(store.DeltaPathForTest(o.dir, sum(o.bodies[1]), sum(o.bodies[0])), nil, 0o600)
		}
		return nil
	})
	convert(t, s)
	if p := s.ConvertProgress(); p.Done != 2 || p.Total != 2 {
		t.Errorf("progress %+v, want 2 of 2", p)
	}
}
