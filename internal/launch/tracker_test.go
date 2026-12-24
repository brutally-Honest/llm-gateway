package launch

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

func ident(key string) store.SessionIdent {
	return store.SessionIdent{Principal: "local", Client: "client-a", Key: key}
}

const (
	launchA = "launch-00000000000000aa"
	launchB = "launch-00000000000000bb"
)

var t0 = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// answers collects what End reports.
type answers struct {
	mu  sync.Mutex
	got []string
}

func (a *answers) done(s store.SessionIdent, ok bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if !ok {
		a.got = append(a.got, "none")
		return
	}
	a.got = append(a.got, s.Key)
}

func (a *answers) want(t *testing.T, want ...string) {
	t.Helper()
	a.mu.Lock()
	defer a.mu.Unlock()
	if fmt.Sprint(a.got) != fmt.Sprint(want) {
		t.Fatalf("answers %v, want %v", a.got, want)
	}
}

// AC3: two launches at once each keep their own connections.
func TestTracker_TwoLaunches(t *testing.T) {
	tr := NewTracker(time.Hour)
	tr.Seen(launchA, ident("a"), t0)
	tr.Seen(launchB, ident("b"), t0)
	var got answers
	ca, cb := tr.Open(launchA), tr.Open(launchB)
	cb.End(got.done)
	ca.End(got.done)
	got.want(t, "b", "a")
}

// AC4: a connection stays with the session its launch was in when it opened (E3: a new
// session in the same launch), and an event that comes late does not move the launch back.
func TestTracker_SessionAtOpen(t *testing.T) {
	tr := NewTracker(time.Hour)
	tr.Seen(launchA, ident("one"), t0)
	first := tr.Open(launchA)
	tr.Seen(launchA, ident("two"), t0.Add(time.Minute))
	tr.Seen(launchA, ident("one"), t0.Add(30*time.Second))
	second := tr.Open(launchA)
	var got answers
	second.End(got.done)
	first.End(got.done)
	got.want(t, "two", "one")
}

// AC5: a connection opened before the launch's first hook event gets that event's session,
// whether it is still open then or ended before.
func TestTracker_BeforeFirstHook(t *testing.T) {
	tr := NewTracker(time.Hour)
	var got answers
	ended, open := tr.Open(launchA), tr.Open(launchA)
	ended.End(got.done)
	got.want(t)
	tr.Seen(launchA, ident("a"), t0)
	got.want(t, "a")
	tr.Seen(launchA, ident("later"), t0.Add(time.Second))
	open.End(got.done)
	got.want(t, "a", "a")
}

// AC5, AC6: the wait is bounded in time, in number and by Close; each gives "no session".
func TestTracker_WaitIsBounded(t *testing.T) {
	t.Run("time", func(t *testing.T) {
		tr := NewTracker(time.Millisecond)
		done := make(chan bool, 1)
		tr.Open(launchA).End(func(_ store.SessionIdent, ok bool) { done <- ok })
		select {
		case ok := <-done:
			if ok {
				t.Fatal("a launch with no hook event gave a session")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("the wait never ended")
		}
		if tr.waiting != 0 || len(tr.launches[launchA].early) != 0 {
			t.Fatalf("%d waiting, %d early after the wait", tr.waiting, len(tr.launches[launchA].early))
		}
	})
	t.Run("number", func(t *testing.T) {
		tr := NewTracker(time.Hour)
		var waiting, over answers
		for range maxWaiting {
			tr.Open(launchA).End(waiting.done)
		}
		tr.Open(launchA).End(over.done)
		waiting.want(t)
		over.want(t, "none")
		tr.Close()
		if len(waiting.got) != maxWaiting || waiting.got[0] != "none" {
			t.Fatalf("Close answered %d", len(waiting.got))
		}
	})
	t.Run("close", func(t *testing.T) {
		tr := NewTracker(time.Hour)
		tr.Seen(launchB, ident("b"), t0)
		var got answers
		open, known := tr.Open(launchA), tr.Open(launchB)
		tr.Close()
		open.End(got.done)
		known.End(got.done)
		got.want(t, "none", "b")
		if tr.Open(launchB) != nil {
			t.Fatal("a closed tracker still takes connections")
		}
	})
}

// E6: the launches remembered are bounded; the one unused longest is forgotten, and known
// again with its next hook event.
func TestTracker_LaunchesAreBounded(t *testing.T) {
	tr := NewTracker(time.Hour)
	var got answers
	tr.Open(launchA).End(got.done)
	for i := range maxLaunches {
		tr.Seen(fmt.Sprintf("launch-%016x", 1000+i), ident("x"), t0)
	}
	got.want(t, "none")
	if len(tr.launches) != maxLaunches || tr.launches[launchA] != nil {
		t.Fatalf("%d launches, A kept: %v", len(tr.launches), tr.launches[launchA] != nil)
	}
	tr.Seen(launchA, ident("a"), t0)
	tr.Open(launchA).End(got.done)
	got.want(t, "none", "a")
}

// AC6: a user name that is not a launch id is no claim, and an event without a session or
// with a malformed id teaches nothing.
func TestTracker_OnlyLaunchIDs(t *testing.T) {
	tr := NewTracker(time.Hour)
	for _, u := range []string{"", "alice", "launch-", "launch-00000000000000AA", launchA + "0", " " + launchA, launchA + "\n"} {
		if tr.Open(u) != nil {
			t.Errorf("user name %q taken for a launch", u)
		}
		tr.Seen(u, ident("a"), t0)
	}
	tr.Seen(launchA, ident(""), t0)
	if len(tr.launches) != 0 {
		t.Fatalf("launches %v", tr.launches)
	}
}

func TestNewID(t *testing.T) {
	a, err := NewID()
	b, err2 := NewID()
	if err != nil || err2 != nil || !Valid(a) || !Valid(b) || a == b {
		t.Fatalf("ids %q, %q (%v, %v)", a, b, err, err2)
	}
}

// Run with -race: hook events and connections of the same launches at the same time.
func TestTracker_Concurrent(t *testing.T) {
	tr := NewTracker(time.Hour)
	var wg sync.WaitGroup
	var got answers
	for i := range 8 {
		wg.Go(func() {
			for n := range 200 {
				id := fmt.Sprintf("launch-%016x", n%20)
				if i%2 == 0 {
					tr.Seen(id, ident("s"), t0.Add(time.Duration(n)))
				} else {
					tr.Open(id).End(got.done)
				}
			}
		})
	}
	wg.Wait()
	tr.Close()
	if len(got.got) != 800 || tr.waiting != 0 {
		t.Fatalf("%d answers, %d waiting", len(got.got), tr.waiting)
	}
}
