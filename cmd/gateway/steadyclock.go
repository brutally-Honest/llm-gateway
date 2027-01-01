package main

import "time"

// clockAhead is how far the wall clock may run ahead of the steady one before it counts as
// set by somebody; a time server moves it by less.
const clockAhead = 5 * time.Minute

// steadyNow is the time since the computer started, sleep included, from a clock nobody can
// set; ok is false when it cannot be read. A variable so a test can move it.
var steadyNow = sinceBoot

// clockGuard says whether the wall clock can be trusted with a deletion. A clock that jumps a
// year ahead makes every session look old, and the schedule would delete them all.
type clockGuard struct {
	began  time.Time     // with Go's monotonic clock, for a computer without a steady one
	offset time.Duration // wall clock minus steady clock, when they last agreed
	since  time.Duration // the steady time the wall clock was first seen ahead
	ahead  bool
}

func newClockGuard(wall time.Time) *clockGuard {
	g := &clockGuard{began: time.Now()}
	g.offset = g.minus(wall, g.steady())
	return g
}

// steady is steadyNow, or else the time this process was awake: sleep then looks like a jump,
// which only makes a cleanup wait.
func (g *clockGuard) steady() time.Duration {
	if d, ok := steadyNow(); ok {
		return d
	}
	return time.Since(g.began)
}

func (*clockGuard) minus(wall time.Time, steady time.Duration) time.Duration {
	return time.Duration(wall.UnixNano()) - steady
}

// wait is how long a cleanup due at wall must still wait, 0 when the clock is trusted. A clock
// that is ahead is believed after hold on the steady clock: it was wrong before, then.
func (g *clockGuard) wait(wall time.Time, hold time.Duration) time.Duration {
	steady := g.steady()
	offset := g.minus(wall, steady)
	if offset-g.offset <= clockAhead {
		g.offset, g.ahead = offset, false
		return 0
	}
	if !g.ahead {
		g.ahead, g.since = true, steady
	}
	if left := hold - (steady - g.since); left > 0 {
		return left
	}
	g.offset, g.ahead = offset, false
	return 0
}
