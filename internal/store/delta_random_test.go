package store_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// model is what must be in the store: every call that was stored and not cleaned up.
type model struct {
	rng      *rand.Rand
	sessions []*modelSession
	n        int
}

type modelSession struct {
	key   string
	chats []*chat // the main conversation and its subagents, all under one key
	last  time.Time
	calls []modelCall
}

type modelCall struct {
	id   string
	body []byte
}

// TestDelta_RandomOrder runs calls, subagents, retries, conversions, cleanups, lost files and
// stops in any order against a model of what must be there. The seed is fixed; set
// LLMGW_RANDOM_STEPS (and LLMGW_RANDOM_SEED) for a long run.
func TestDelta_RandomOrder(t *testing.T) {
	steps, seeds := 250, []uint64{1, 2, 3, 4, 5, 6, 7, 8}
	if v, err := strconv.Atoi(os.Getenv("LLMGW_RANDOM_STEPS")); err == nil {
		steps = v
		seeds = seeds[:1]
	}
	if v, err := strconv.ParseUint(os.Getenv("LLMGW_RANDOM_SEED"), 10, 64); err == nil {
		seeds = []uint64{v}
	}
	t.Parallel()
	fast(t)
	for _, seed := range seeds {
		t.Run(fmt.Sprintf("seed%d", seed), func(t *testing.T) {
			t.Parallel()
			randomRun(t, seed, steps)
		})
	}
}

func randomRun(t *testing.T, seed uint64, steps int) {
	dir := t.TempDir()
	s, _ := open(t, dir)
	db := rawDB(t, dir)
	m := &model{rng: rand.New(rand.NewPCG(seed, 780))}
	now := pruneNow.Add(-60 * 24 * time.Hour)
	stop := errors.New("stop")
	reopen := func() {
		s.SetPruneStepForTest(nil)
		_ = s.Close()
		s, _ = open(t, dir)
	}
	// stopAt makes the run that follows end at its nth step, as a crash would.
	stopAt := func() {
		if m.rng.IntN(2) == 0 {
			return
		}
		left := m.rng.IntN(30)
		s.SetPruneStepForTest(func(string) error {
			if left--; left < 0 {
				return stop
			}
			return nil
		})
	}
	store1 := func(ss *modelSession, b []byte) {
		m.n++
		id := fmt.Sprintf("c%d", m.n)
		ss.last = now
		send(t, s, id, ss.key, now, b)
		ss.calls = append(ss.calls, modelCall{id, b})
	}
	check := func(all bool) {
		r, err := store.OpenReader(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = r.Close() }()
		for _, ss := range m.sessions {
			for i, c := range ss.calls {
				if !all && i < len(ss.calls)-2 && m.rng.IntN(20) > 0 {
					continue
				}
				ex, err := r.Exchange(c.id)
				if err != nil {
					t.Fatalf("seed %d: call %s: %v", seed, c.id, err)
				}
				if got, err := r.Content(ex.RequestBody); err != nil || !bytes.Equal(got, c.body) {
					t.Fatalf("seed %d: call %s: %d bytes, %v; want %d", seed, c.id, len(got), err, len(c.body))
				}
			}
		}
	}
	for step := range steps {
		now = now.Add(time.Duration(m.rng.IntN(120)) * time.Minute)
		switch op := m.rng.IntN(100); {
		case op < 8 || len(m.sessions) == 0:
			m.sessions = append(m.sessions, &modelSession{key: fmt.Sprintf("s%d", step), last: now,
				chats: []*chat{newChat("main", uint64(step), 120+m.rng.IntN(250)).grown(30)}})
		case op < 70: // a call; now and then from a new subagent, or a shorter conversation
			ss := m.sessions[m.rng.IntN(len(m.sessions))]
			if m.rng.IntN(12) == 0 {
				ss.chats = append(ss.chats, newChat("sub", uint64(step), 300).grown(12))
			}
			c := ss.chats[m.rng.IntN(len(ss.chats))]
			if len(c.msgs) > 6 && m.rng.IntN(15) == 0 {
				c.msgs = c.msgs[:len(c.msgs)/2]
			}
			if m.rng.IntN(25) == 0 { // recorded whole, as an old version did
				key := ss.key
				ss.key = ""
				store1(ss, c.next())
				ss.key = key
				if _, err := db.Exec(`UPDATE exchanges SET session_key = ? WHERE session_key IS NULL`, key); err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec(`DELETE FROM whole_bodies WHERE hash = ?1 AND NOT EXISTS (SELECT 1 FROM content WHERE base = ?1)`,
					sum(ss.calls[len(ss.calls)-1].body)); err != nil {
					t.Fatal(err)
				}
				continue
			}
			store1(ss, c.next())
		case op < 78: // a retry, or the same body in another session
			from := m.sessions[m.rng.IntN(len(m.sessions))]
			to := m.sessions[m.rng.IntN(len(m.sessions))]
			if len(from.calls) > 0 {
				store1(to, from.calls[m.rng.IntN(len(from.calls))].body)
			}
		case op < 86:
			stopAt()
			if _, err := s.ConvertBodies(t.Context()); err != nil {
				if !errors.Is(err, stop) {
					t.Fatal(err)
				}
				reopen()
			}
		case op < 94:
			stopAt()
			cut := now.Add(-time.Duration(m.rng.IntN(20)) * 24 * time.Hour)
			_, err := s.Prune(t.Context(), cut, store.PruneOptions{})
			if err != nil && !errors.Is(err, stop) {
				t.Fatal(err)
			}
			if err != nil {
				reopen()
				if _, err := s.Prune(t.Context(), cut, store.PruneOptions{}); err != nil {
					t.Fatal(err)
				}
			}
			kept := m.sessions[:0]
			for _, ss := range m.sessions {
				if len(ss.calls) > 0 && ss.last.Add(time.Second).Before(cut) {
					continue
				}
				kept = append(kept, ss)
			}
			m.sessions = kept
		case op < 97: // a file is lost, and its body sent again
			ss := m.sessions[m.rng.IntN(len(m.sessions))]
			if len(ss.calls) == 0 {
				continue
			}
			c := ss.calls[m.rng.IntN(len(ss.calls))]
			_ = os.Remove(rowFile(dir, db, sum(c.body)))
			store1(ss, c.body)
		default:
			reopen()
		}
		s.SetPruneStepForTest(nil)
		if step%40 == 0 {
			check(false)
			assertEveryBlobRowHasFile(t, dir, db)
		}
	}
	check(true)
	convert(t, s)
	check(true)
	prune(t, s, 36500)
	check(true)
	assertConsistent(t, dir, db)
	assertNoTrash(t, dir, db)
}

// Recording, a conversion, cleanups from this process and another, and readers at once: every
// call is stored, every body reads the same at every moment, and nothing is left over.
func TestDelta_AllAtOnce(t *testing.T) {
	fast(t)
	o := seedOld(t, 4, 12, 3000)
	s, _ := open(t, o.dir)
	other, _ := open(t, o.dir)
	db := rawDB(t, o.dir)
	for i := range 12 { // something for the cleanups
		send(t, s, fmt.Sprintf("gone%d", i), fmt.Sprintf("gone%d", i%3), daysAgo(60), newChat("gone", uint64(i), 3000).next())
	}
	// A write is going on at any time here, so leftovers need their real age.
	sweepAll := store.SetOrphanMinAgeForTest(10 * time.Minute)
	ctx, stop := context.WithTimeout(t.Context(), 1000*time.Millisecond)
	defer stop()
	var mu sync.Mutex
	sent := append([][]byte(nil), o.bodies...)
	var wg sync.WaitGroup
	var calls atomic.Int64
	run := func(fn func(i int) error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; ctx.Err() == nil; i++ {
				if err := fn(i); err != nil && ctx.Err() == nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	for w := range 4 {
		c := newChat(fmt.Sprintf("s%d", w), uint64(100+w), 3000).grown(17)
		run(func(i int) error {
			b := c.next()
			ex := exchange(fmt.Sprintf("live%d-%d", w, i), b, []byte("r"))
			ex.SessionKey, ex.Client = fmt.Sprintf("s%d", w), "client-a"
			ex.Start = pruneNow.Add(time.Duration(i) * time.Hour)
			ex.End = ex.Start.Add(time.Second)
			if err := s.SaveExchange(context.Background(), ex); err != nil {
				return err
			}
			calls.Add(1)
			mu.Lock()
			sent = append(sent, b)
			mu.Unlock()
			time.Sleep(20 * time.Millisecond)
			return nil
		})
	}
	run(func(int) error { _, err := s.ConvertBodies(ctx); time.Sleep(time.Millisecond); return err })
	run(func(int) error {
		_, err := other.Prune(ctx, cutoff(t, 30), store.PruneOptions{})
		time.Sleep(50 * time.Millisecond)
		return err
	})
	for w := range 2 {
		r := openReader(t, o.dir)
		rng := rand.New(rand.NewPCG(uint64(w), 1))
		run(func(int) error {
			mu.Lock()
			b := sent[rng.IntN(len(sent))]
			mu.Unlock()
			if got, err := r.Content(sum(b)); err != nil || !bytes.Equal(got, b) {
				return fmt.Errorf("a reader got %d bytes, %w; want %d", len(got), err, len(b))
			}
			return nil
		})
	}
	wg.Wait()
	sweepAll()
	if calls.Load() == 0 || count(t, db, `SELECT COUNT(*) FROM exchanges WHERE request_id LIKE 'live%'`) != int(calls.Load()) {
		t.Errorf("%d calls were answered as stored, and the store has another number", calls.Load())
	}
	convert(t, s)
	prune(t, s, 30)
	wantBodies(t, o.dir, sent...)
	assertConsistent(t, o.dir, db)
	assertNoTrash(t, o.dir, db)
}
