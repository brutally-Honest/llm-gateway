package ui

import (
	"encoding/json"
	"net/url"
	"testing"
	"time"
	_ "time/tzdata" // the DST tests name a zone, so they must not depend on the machine's zoneinfo

	"github.com/brutally-honest/llm-gateway/internal/core"
)

func newYork(t *testing.T) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// rangeEnv fixes the zone and the clock the handler reads.
func (e *digestEnv) rangeEnv(loc *time.Location, now time.Time) {
	e.d.Loc = loc
	e.d.Now = func() time.Time { return now }
	e.h = Handler(e.d)
	waitBackground(e.t, e.d)
}

// callAt stores a parsed call of the model at a wall-clock time, in session k.
func (e *digestEnv) callAt(id string, at time.Time, model string, in int) {
	e.t.Helper()
	e.save(id, "k", "cc", int(at.Sub(baseTime)/time.Second))
	e.parse(id, model, `{"input_tokens":`+itoa(in)+`,"output_tokens":1}`)
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func (e *digestEnv) dailyToday(since time.Time) map[string]any {
	e.t.Helper()
	rec := e.get("/api/today?bucket=day&since=" + url.QueryEscape(since.Format(time.RFC3339)))
	if rec.Code != 200 {
		e.t.Fatalf("today = %d %s", rec.Code, rec.Body)
	}
	var m map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &m); err != nil {
		e.t.Fatal(err)
	}
	return m
}

func dailyOf(t *testing.T, m map[string]any) (starts []string, calls, sessions []float64, d map[string]any) {
	t.Helper()
	d, ok := m["daily"].(map[string]any)
	if !ok {
		t.Fatalf("no daily series in %v", m)
	}
	for _, v := range d["starts"].([]any) {
		starts = append(starts, v.(string))
	}
	f := func(k string) []float64 {
		var out []float64
		for _, v := range d[k].([]any) {
			out = append(out, v.(float64))
		}
		return out
	}
	return starts, f("calls"), f("sessions"), d
}

func eqStrs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// #22 AC11 and the DST edge: a range over the spring-forward day (23 h) gets one bucket per
// local day, each starting at local midnight in the gateway's zone, so the offset changes
// from -05:00 to -04:00 and the short day's calls land in its own bucket.
func TestTodayDaily_SpringForwardBucketsStartAtLocalMidnight(t *testing.T) {
	ny := newYork(t)
	at := func(d, h, m int) time.Time { return time.Date(2026, 3, d, h, m, 0, 0, ny) }
	e := withRules(t)
	e.callAt("a", at(6, 10, 0), "m1", 1)
	e.callAt("b", at(7, 23, 30), "m1", 2)
	e.callAt("c", at(8, 0, 30), "m1", 3)  // first minutes of the 23 h day
	e.callAt("d", at(8, 23, 30), "m1", 4) // last minutes of it (EDT)
	e.callAt("e", at(9, 0, 10), "m1", 5)
	e.callAt("f", at(10, 12, 0), "m1", 6)
	e.rangeEnv(ny, at(10, 15, 0))

	m := e.dailyToday(at(6, 0, 0))
	starts, calls, _, d := dailyOf(t, m)
	want := []string{"2026-03-06T00:00:00-05:00", "2026-03-07T00:00:00-05:00", "2026-03-08T00:00:00-05:00",
		"2026-03-09T00:00:00-04:00", "2026-03-10T00:00:00-04:00"}
	if !eqStrs(starts, want) || !eqInts(calls, []float64{1, 1, 2, 1, 1}) || d["peak_calls"] != float64(2) {
		t.Fatalf("daily = %v", d)
	}
	if d["start"] != want[0] {
		t.Fatalf("start = %v", d["start"])
	}
	// the short day really is 23 hours
	s8, _ := time.Parse(time.RFC3339, starts[2])
	s9, _ := time.Parse(time.RFC3339, starts[3])
	if s9.Sub(s8) != 23*time.Hour {
		t.Fatalf("day 8 lasts %v", s9.Sub(s8))
	}
	// AC11: the totals are the sum of the days
	if m["calls"] != float64(6) || counter(t, m, "input") != float64(21) {
		t.Fatalf("totals = %v", m)
	}
	if _, ok := m["hourly"]; ok {
		t.Fatalf("a daily request also carries hourly: %v", m["hourly"])
	}
}

// The fall-back day is 25 hours: a call at 23:30 still belongs to it, the next day starts
// at its own midnight.
func TestTodayDaily_FallBackDayHas25Hours(t *testing.T) {
	ny := newYork(t)
	at := func(d, h, m int) time.Time { return time.Date(2026, 11, d, h, m, 0, 0, ny) }
	e := withRules(t)
	e.callAt("a", at(1, 0, 30), "m1", 1)
	e.callAt("b", at(1, 23, 45), "m1", 1) // after the extra hour
	e.callAt("c", at(2, 0, 5), "m1", 1)
	e.rangeEnv(ny, at(2, 9, 0))
	starts, calls, _, _ := dailyOf(t, e.dailyToday(at(1, 0, 0)))
	if !eqStrs(starts, []string{"2026-11-01T00:00:00-04:00", "2026-11-02T00:00:00-05:00"}) || !eqInts(calls, []float64{2, 1}) {
		t.Fatalf("starts = %v calls = %v", starts, calls)
	}
	s1, _ := time.Parse(time.RFC3339, starts[0])
	s2, _ := time.Parse(time.RFC3339, starts[1])
	if s2.Sub(s1) != 25*time.Hour {
		t.Fatalf("day lasts %v", s2.Sub(s1))
	}
}

// Sessions per day come from calls and hooks, one session once per day.
func TestTodayDaily_SessionsFromCallsAndHooks(t *testing.T) {
	ny := newYork(t)
	at := func(d, h int) time.Time { return time.Date(2026, 3, d, h, 0, 0, 0, ny) }
	sec := func(t time.Time) int { return int(t.Sub(baseTime) / time.Second) }
	e := withRules(t)
	e.callAt("a", at(7, 9), "m1", 1)
	e.callAt("b", at(7, 10), "m1", 1) // same session, same day
	e.hook("hooks-only", core.HarnessEvent{Phase: core.PhasePrompt}, sec(at(8, 12)))
	e.hook("k", core.HarnessEvent{Phase: core.PhasePrompt}, sec(at(8, 13)))
	e.rangeEnv(ny, at(8, 20))
	_, calls, sessions, d := dailyOf(t, e.dailyToday(at(7, 0)))
	if !eqInts(calls, []float64{2, 0}) || !eqInts(sessions, []float64{1, 2}) || d["peak_sessions"] != float64(2) {
		t.Fatalf("daily = %v", d)
	}
}

// Without bucket=day the answer is as before: hourly, no daily.
func TestToday_DefaultStaysHourly(t *testing.T) {
	e := withRules(t)
	e.call("a", 10, 0, 1, "user:hi")
	m := e.today(sinceAt(0))
	if _, ok := m["daily"]; ok {
		t.Fatalf("daily present: %v", m["daily"])
	}
	if _, ok := m["hourly"].(map[string]any); !ok {
		t.Fatalf("no hourly: %v", m)
	}
	if rec := e.get("/api/today?bucket=hour&since=" + sinceAt(0)); rec.Code != 200 {
		t.Fatalf("bucket=hour = %d", rec.Code)
	}
	if rec := e.get("/api/today?bucket=week&since=" + sinceAt(0)); rec.Code != 400 {
		t.Fatalf("bucket=week = %d", rec.Code)
	}
}

func TestTodayDaily_CappedAndEmptyBeforeSince(t *testing.T) {
	loc := time.UTC
	e := withRules(t)
	e.rangeEnv(loc, time.Date(2027, 12, 1, 0, 0, 0, 0, loc))
	starts, _, _, _ := dailyOf(t, e.dailyToday(time.Date(2026, 1, 1, 0, 0, 0, 0, loc)))
	if len(starts) != 366 {
		t.Fatalf("len = %d, want the 366-day cap", len(starts))
	}
	e.rangeEnv(loc, time.Date(2026, 1, 1, 0, 0, 0, 0, loc))
	starts, _, _, _ = dailyOf(t, e.dailyToday(time.Date(2026, 1, 5, 0, 0, 0, 0, loc)))
	if len(starts) != 0 {
		t.Fatalf("now before since: %v", starts)
	}
}

// #22 AC13: a model with no price shows its cost as unknown (counted as left out), never
// as an error, and the priced calls are still summed.
func TestTodayDaily_UnpricedModelIsUnknownNotAnError(t *testing.T) {
	loc := time.UTC
	at := func(d, h int) time.Time { return time.Date(2026, 3, d, h, 0, 0, 0, loc) }
	e := withRules(t)
	e.callAt("a", at(1, 9), "m1", 10)
	e.callAt("b", at(2, 9), "mystery-model", 10)
	e.rangeEnv(loc, at(3, 9))
	m := e.dailyToday(at(1, 0))
	c := costOf(t, m)
	if c["priced"] != float64(1) || c["no_price"] != float64(1) || c["usd"] != "0.00006" {
		t.Fatalf("cost = %v", c)
	}
	if models, _ := c["no_price_models"].([]any); len(models) != 1 || models[0] != "mystery-model" {
		t.Fatalf("no_price_models = %v", c["no_price_models"])
	}
	// only unpriced calls: still 200, no priced call
	e2 := withRules(t)
	e2.callAt("a", at(1, 9), "mystery-model", 10)
	e2.rangeEnv(loc, at(3, 9))
	if c := costOf(t, e2.dailyToday(at(1, 0))); c["priced"] != float64(0) || c["no_price"] != float64(1) {
		t.Fatalf("cost = %v", c)
	}
}
