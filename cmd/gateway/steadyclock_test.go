package main

import (
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// The steady clock can be read here and goes forward with the time that passes.
func TestSinceBoot(t *testing.T) {
	a, ok := sinceBoot()
	if !ok {
		t.Fatal("no steady clock on this system")
	}
	time.Sleep(200 * time.Millisecond)
	b, ok := sinceBoot()
	if d := b - a; !ok || d < 100*time.Millisecond || d > 30*time.Second {
		t.Errorf("went from %v to %v in 200ms", a, b)
	}
}

func TestClockGuard(t *testing.T) {
	real := steadyNow
	t.Cleanup(func() { steadyNow = real })
	steady := time.Hour
	steadyNow = func() (time.Duration, bool) { return steady, true }
	wall := time.Unix(1_800_000_000, 0)
	const day = 24 * time.Hour
	g := newClockGuard(wall)
	step := func(what string, wallBy, steadyBy, want time.Duration) {
		t.Helper()
		wall, steady = wall.Add(wallBy), steady+steadyBy
		if got := g.wait(wall, day); got != want {
			t.Errorf("%s: wait %v, want %v", what, got, want)
		}
	}
	step("time passes", 12*time.Hour, 12*time.Hour, 0)
	step("a time server moves it", 2*time.Minute, 0, 0)
	step("a night asleep", 9*time.Hour, 9*time.Hour, 0)
	step("a year ahead", 365*day, time.Second, day)
	step("still ahead", time.Hour, time.Hour, 23*time.Hour)
	step("set back again", -365*day, time.Second, 0)
	step("ahead again", 365*day, 0, day)
	step("ahead for a whole day, so it is right", day, day, 0)
	step("and stays right", day, day, 0)
	step("set back a year", -365*day, 0, 0)
}

// A clock set a year ahead makes every session look old: the schedule deletes nothing then.
func TestKeepLive_ClockAheadDeletesNothing(t *testing.T) {
	fastSchedule(t, 200*time.Millisecond, time.Hour)
	var ahead atomic.Int64
	wasWall := wallNow
	wallNow = func() time.Time { return time.Now().Round(0).Add(time.Duration(ahead.Load())) }
	t.Cleanup(func() { wallNow = wasWall })
	dir, path := t.TempDir(), filepath.Join(t.TempDir(), "config.yaml")
	seedPrune(t, dir)
	keepConfig(t, path, config130+"  keep_days: 3650\n")
	g := startWithConfig(t, dir, path)
	ahead.Store(int64(11 * 365 * 24 * time.Hour))
	g.waitLine("scheduled cleanup waits: the computer's clock jumped ahead")
	time.Sleep(200 * time.Millisecond)
	g.stop()
	if n := countExchanges(t, dir); n != 5 {
		t.Errorf("exchanges = %d, want 5", n)
	}
}
