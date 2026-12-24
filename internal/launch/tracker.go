package launch

import (
	"sync"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

const (
	// maxLaunches is how many launches the Tracker remembers; the one unused longest goes
	// first. A forgotten one is known again with its next hook event.
	maxLaunches = 256
	// maxWaiting is how many ended connections may wait for their launch's first hook event.
	maxWaiting = 1024
	// Wait is how long an ended connection waits for that event before it is given up on.
	Wait = 5 * time.Minute
)

// Tracker knows which session each launch is in now. It lives in memory: after a restart of
// the gateway it learns each launch again from the next hook event. Safe for concurrent use.
type Tracker struct {
	wait time.Duration

	mu       sync.Mutex
	closed   bool
	uses     int64 // counts up with each use, to order the launches by last use
	launches map[string]*state
	waiting  int
}

type state struct {
	session store.SessionIdent
	known   bool
	at      time.Time // when the hook event that set session arrived
	used    int64
	early   map[*Conn]struct{} // opened before the first hook event, session still unknown
}

// NewTracker returns an empty Tracker. wait is how long an ended connection may wait for its
// launch's first hook event.
func NewTracker(wait time.Duration) *Tracker {
	return &Tracker{wait: wait, launches: map[string]*state{}}
}

// Seen notes that a hook event of the launch id, received at, belongs to session. Events may
// come out of order; the newest one counts. Connections opened before the launch's first
// event get this session.
func (t *Tracker) Seen(id string, session store.SessionIdent, at time.Time) {
	if !Valid(id) || session.Key == "" {
		return
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return
	}
	s, dropped := t.launch(id)
	if !s.known || !at.Before(s.at) {
		s.session, s.known, s.at = session, true, at
	}
	calls := t.settle(s, s.session, true)
	t.mu.Unlock()
	run(append(dropped, calls...))
}

// Conn is one open connection of a launch.
type Conn struct {
	t       *Tracker
	of      *state
	session store.SessionIdent
	done    func(store.SessionIdent, bool) // set when it ended and still waits
	timer   *time.Timer
	settled bool // session is final: known, or given up on
	known   bool
}

// Open notes a connection that opened now with the proxy user name user. It returns nil when
// user is not a launch id. The connection belongs to the session its launch is in now, also
// when the launch moves on to another one before the connection ends.
func (t *Tracker) Open(user string) *Conn {
	if !Valid(user) {
		return nil
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil
	}
	s, dropped := t.launch(user)
	c := &Conn{t: t, of: s}
	if s.known {
		c.session, c.known, c.settled = s.session, true, true
	} else {
		s.early[c] = struct{}{}
	}
	t.mu.Unlock()
	run(dropped)
	return c
}

// End is called once, when the connection ends. It calls done exactly once with the
// connection's session: now, or when the launch's first hook event comes. done gets false
// when that event does not come in time, when too many connections wait, or at Close.
func (c *Conn) End(done func(store.SessionIdent, bool)) {
	t := c.t
	t.mu.Lock()
	if !c.settled && (t.closed || t.waiting >= maxWaiting) {
		c.settled = true
		delete(c.of.early, c)
	}
	if c.settled {
		t.mu.Unlock()
		done(c.session, c.known)
		return
	}
	c.done = done
	t.waiting++
	c.timer = time.AfterFunc(t.wait, c.expire)
	t.mu.Unlock()
}

func (c *Conn) expire() {
	c.t.mu.Lock()
	if c.settled {
		c.t.mu.Unlock()
		return
	}
	c.settled = true
	delete(c.of.early, c)
	c.t.waiting--
	c.t.mu.Unlock()
	c.done(store.SessionIdent{}, false)
}

// Close gives up on every waiting connection and takes no more hook events.
func (t *Tracker) Close() {
	t.mu.Lock()
	t.closed = true
	var calls []func()
	for _, s := range t.launches {
		calls = append(calls, t.settle(s, store.SessionIdent{}, false)...)
	}
	t.launches = map[string]*state{}
	t.mu.Unlock()
	run(calls)
}

// launch is the state of id, made when missing, and marks it used. Making one may drop the
// launch unused longest; its waiting connections are given up on by the calls returned,
// which the caller runs after unlocking.
func (t *Tracker) launch(id string) (*state, []func()) {
	t.uses++
	if s := t.launches[id]; s != nil {
		s.used = t.uses
		return s, nil
	}
	var dropped []func()
	if len(t.launches) >= maxLaunches {
		oldest, at := "", int64(0)
		for k, s := range t.launches {
			if oldest == "" || s.used < at {
				oldest, at = k, s.used
			}
		}
		dropped = t.settle(t.launches[oldest], store.SessionIdent{}, false)
		delete(t.launches, oldest)
	}
	s := &state{used: t.uses, early: map[*Conn]struct{}{}}
	t.launches[id] = s
	return s, dropped
}

// settle gives s's early connections their answer and returns the calls that report it for
// the ones that already ended. The caller holds mu and runs them after unlocking.
func (t *Tracker) settle(s *state, session store.SessionIdent, known bool) []func() {
	var calls []func()
	for c := range s.early {
		c.session, c.known, c.settled = session, known, true
		if c.done != nil {
			c.timer.Stop()
			t.waiting--
			done := c.done
			calls = append(calls, func() { done(session, known) })
		}
		delete(s.early, c)
	}
	return calls
}

func run(calls []func()) {
	for _, f := range calls {
		f()
	}
}
