package effects

import (
	"context"
	"strconv"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/hooks"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// signalSession sends one hook event for the session named key.
func signalSession(t *testing.T, r *Runner, key string) store.SessionIdent {
	t.Helper()
	ev := core.HarnessEvent{Phase: core.PhasePostTool, SessionKey: key, WorkDir: t.TempDir()}
	r.OnStored(hooks.HookStored{Principal: testSession.Principal, Client: testSession.Client,
		SessionKey: key, At: time.Now(), Event: ev})
	return store.SessionIdent{Principal: testSession.Principal, Client: testSession.Client, Key: key}
}

func sessionRunning(r *Runner, id store.SessionIdent) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.sessions[id]
	return s != nil && s.running
}

// AC14: with more sessions than the cap signalling at once, no more than the cap's
// checkpoints run at the same time, and every session still gets its checkpoint.
func TestRunner_ScanLimitCapsConcurrentCheckpoints(t *testing.T) {
	const limit, total = 2, 6
	ts := openStore(t)
	synctest.Test(t, func(t *testing.T) {
		r := newTestRunner(t, ts.st)
		r.scanSlots = make(chan struct{}, limit)
		var cur, maxSeen, ran atomic.Int32
		release := make(chan struct{})
		var once sync.Once
		t.Cleanup(func() { once.Do(func() { close(release) }) }) // runs before the runner's Close
		r.check = func(ctx context.Context, s *session) error {
			n := cur.Add(1)
			for m := maxSeen.Load(); n > m && !maxSeen.CompareAndSwap(m, n); m = maxSeen.Load() {
			}
			<-release
			cur.Add(-1)
			ran.Add(1)
			return nil
		}
		ids := make([]store.SessionIdent, total)
		for i := range total {
			ids[i] = signalSession(t, r, "s"+strconv.Itoa(i))
		}
		synctest.Wait() // every loop is in a checkpoint or waiting for a slot
		if got := cur.Load(); got != limit {
			t.Fatalf("checkpoints in progress = %d, want %d", got, limit)
		}
		once.Do(func() { close(release) })
		synctest.Wait()
		if got := maxSeen.Load(); got != limit {
			t.Fatalf("max concurrent checkpoints = %d, want %d", got, limit)
		}
		if got := ran.Load(); got != total {
			t.Fatalf("checkpoints run = %d, want %d", got, total)
		}
		for _, id := range ids {
			if sessionRunning(r, id) {
				t.Fatalf("session %v is still running", id)
			}
		}
	})
}

// AC15: a session waiting for a slot returns when the runner stops, without the slots
// being freed.
func TestRunner_ScanLimitWaiterReturnsOnStop(t *testing.T) {
	const limit = 2
	ts := openStore(t)
	synctest.Test(t, func(t *testing.T) {
		r := newTestRunner(t, ts.st)
		r.scanSlots = make(chan struct{}, limit)
		var ran atomic.Int32
		release := make(chan struct{})
		t.Cleanup(func() { close(release) }) // runs before the runner's Close
		r.check = func(ctx context.Context, s *session) error {
			ran.Add(1)
			<-release // ignores ctx: the slot stays held
			return nil
		}
		for i := range limit {
			signalSession(t, r, "hold"+strconv.Itoa(i))
		}
		synctest.Wait() // both holders are in a checkpoint
		waiter := signalSession(t, r, "waiter")
		synctest.Wait() // the waiter is parked on the slot
		if !sessionRunning(r, waiter) {
			t.Fatal("waiter is not waiting for a slot")
		}
		r.cancel()
		synctest.Wait()
		if sessionRunning(r, waiter) {
			t.Fatal("waiting session did not return after stop")
		}
		if got := ran.Load(); got != limit {
			t.Fatalf("checkpoints started = %d, want %d (the waiter must not run)", got, limit)
		}
	})
}

// A checkpoint that panics still gives its slot back, so later sessions are scanned.
func TestRunner_ScanLimitPanicFreesSlot(t *testing.T) {
	const limit = 2
	ts := openStore(t)
	synctest.Test(t, func(t *testing.T) {
		r := newTestRunner(t, ts.st)
		r.scanSlots = make(chan struct{}, limit)
		var calls, ranOK atomic.Int32
		r.check = func(ctx context.Context, s *session) error {
			if calls.Add(1) <= limit {
				panic("scan blew up")
			}
			ranOK.Add(1)
			return nil
		}
		for i := range limit {
			signalSession(t, r, "boom"+strconv.Itoa(i))
		}
		synctest.Wait()
		third := signalSession(t, r, "third")
		synctest.Wait()
		if got := ranOK.Load(); got != 1 {
			t.Fatalf("checkpoints after the panics = %d, want 1", got)
		}
		if sessionRunning(r, third) {
			t.Fatal("third session is still running")
		}
	})
}

// AC17: a checkpoint that panics does not stop its session's checkpoints; the next hook
// event for that session starts a new one.
func TestRunner_PanickingCheckpointDoesNotStopSession(t *testing.T) {
	ts := openStore(t)
	synctest.Test(t, func(t *testing.T) {
		r := newTestRunner(t, ts.st)
		var calls atomic.Int32
		r.check = func(ctx context.Context, s *session) error {
			if calls.Add(1) == 1 {
				panic("odd file")
			}
			return nil
		}
		key := "panicky"
		dir := t.TempDir()
		send := func() {
			ev := core.HarnessEvent{Phase: core.PhasePostTool, SessionKey: key, WorkDir: dir}
			r.OnStored(hooks.HookStored{Principal: testSession.Principal, Client: testSession.Client,
				SessionKey: key, At: time.Now(), Event: ev})
		}
		id := store.SessionIdent{Principal: testSession.Principal, Client: testSession.Client, Key: key}
		send()
		synctest.Wait()
		if sessionRunning(r, id) {
			t.Fatal("session still marked running after its checkpoint panicked")
		}
		send()
		synctest.Wait()
		if got := calls.Load(); got != 2 {
			t.Fatalf("checkpoints started = %d, want 2 (the hook after the panic must start one)", got)
		}
	})
}
