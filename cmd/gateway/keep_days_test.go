package main

import (
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/store"
	"go.uber.org/zap"
)

// AC17: with capture.keep_days set, the gateway cleans up by itself after the first delay.
func TestRun_KeepDaysCleansUp(t *testing.T) {
	old1, old2 := pruneFirstDelay, pruneEvery
	pruneFirstDelay, pruneEvery = 50*time.Millisecond, time.Hour
	t.Cleanup(func() { pruneFirstDelay, pruneEvery = old1, old2 })

	dir := t.TempDir()
	seedPrune(t, dir)
	g, _ := startCapturing(t, captureEnv(dir, jsonUpstream(t), map[string]string{"GATEWAY_CAPTURE_KEEP_DAYS": "30"}), nil)
	line := g.waitLine("scheduled cleanup done")
	if got, _ := line["sessions"].(float64); got != 1 {
		t.Errorf("logged sessions = %v, want 1", line["sessions"])
	}
	if got, _ := line["calls"].(float64); got != 3 {
		t.Errorf("logged calls = %v, want 3", line["calls"])
	}
	if code := g.stop(); code != exitOK {
		t.Fatalf("exit = %d", code)
	}
	if n := countExchanges(t, dir); n != 2 {
		t.Errorf("exchanges = %d, want 2", n)
	}
}

// AC17: keep_days unset is off: nothing is deleted, however long the gateway runs.
func TestRun_KeepDaysOffDeletesNothing(t *testing.T) {
	old1, old2 := pruneFirstDelay, pruneEvery
	pruneFirstDelay, pruneEvery = 20*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { pruneFirstDelay, pruneEvery = old1, old2 })

	dir := t.TempDir()
	seedPrune(t, dir)
	g, _ := startCapturing(t, captureEnv(dir, jsonUpstream(t), nil), nil)
	time.Sleep(300 * time.Millisecond)
	if code := g.stop(); code != exitOK {
		t.Fatalf("exit = %d", code)
	}
	if n := countExchanges(t, dir); n != 5 {
		t.Errorf("exchanges = %d, want 5", n)
	}
}

// AC17: a stop while the schedule waits ends it before the store closes.
func TestRun_KeepDaysStopsAtShutdown(t *testing.T) {
	dir := t.TempDir()
	seedPrune(t, dir)
	g, _ := startCapturing(t, captureEnv(dir, jsonUpstream(t), map[string]string{"GATEWAY_CAPTURE_KEEP_DAYS": "30"}), nil)
	if code := g.stop(); code != exitOK { // the default first delay is a minute: the schedule is still waiting
		t.Fatalf("exit = %d", code)
	}
	if n := countExchanges(t, dir); n != 5 {
		t.Errorf("exchanges = %d, want 5 (nothing ran yet)", n)
	}
}

// D27: calls parsed before the upgrade are indexed in the background after start, not in
// the migration: the gateway starts and serves first, then logs the indexing.
func TestRun_IndexesLegacyCallsAfterStart(t *testing.T) {
	old := indexDelay
	indexDelay = 20 * time.Millisecond
	t.Cleanup(func() { indexDelay = old })

	dir := t.TempDir()
	seedLegacy(t, dir)
	g, _ := startCapturing(t, captureEnv(dir, jsonUpstream(t), nil), nil)
	line := g.waitLine("store indexed the calls stored before the upgrade")
	if got, _ := line["calls"].(float64); got != 2 {
		t.Errorf("logged calls = %v, want 2", line["calls"])
	}
	if code := g.stop(); code != exitOK {
		t.Fatalf("exit = %d", code)
	}
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if n, err := s.Unindexed(t.Context()); err != nil || n != 0 {
		t.Errorf("Unindexed = %d, %v; want 0", n, err)
	}
}
