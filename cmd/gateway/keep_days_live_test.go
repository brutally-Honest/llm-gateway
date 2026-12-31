package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// fastSchedule makes the first cleanup due after first, then every, and the file looked at
// all the time.
func fastSchedule(t *testing.T, first, every time.Duration) {
	t.Helper()
	a, b, c := pruneFirstDelay, pruneEvery, keepPoll
	pruneFirstDelay, pruneEvery, keepPoll = first, every, 5*time.Millisecond
	t.Cleanup(func() { pruneFirstDelay, pruneEvery, keepPoll = a, b, c })
}

// keepConfig writes a config file whose content is old enough to count.
func keepConfig(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
}

func startWithConfig(t *testing.T, dir, path string) *gateway {
	t.Helper()
	env := captureEnv(dir, jsonUpstream(t), map[string]string{"GATEWAY_LISTEN_ADDR": "127.0.0.1:0", "GATEWAY_LOG_LEVEL": "debug"})
	g := startGateway(t, options{args: []string{"-config", path}, env: env, realListen: true})
	g.waitLine("gateway started")
	return g
}

// The config 1.3.0's install wrote: no keep_days.
const config130 = "listen_addr: 127.0.0.1:7197\nui:\n  listen_addr: 127.0.0.1:0\ncapture:\n  workers: 1\n"

// R1: a 1.3.0 config without the key keeps everything through many scheduled times.
func TestKeepLive_UpgradeDeletesNothing(t *testing.T) {
	fastSchedule(t, 20*time.Millisecond, 20*time.Millisecond)
	dir, path := t.TempDir(), filepath.Join(t.TempDir(), "config.yaml")
	seedPrune(t, dir)
	keepConfig(t, path, config130)
	g := startWithConfig(t, dir, path)
	time.Sleep(300 * time.Millisecond)
	if code := g.stop(); code != exitOK {
		t.Fatalf("exit %d", code)
	}
	if n := countExchanges(t, dir); n != 5 {
		t.Errorf("exchanges = %d, want 5", n)
	}
}

// AC16: a number written into the file by hand is used by the running gateway, is in its log,
// and the schedule cleans up by it.
func TestKeepLive_HandChangeIsUsed(t *testing.T) {
	fastSchedule(t, 20*time.Millisecond, 20*time.Millisecond)
	dir, path := t.TempDir(), filepath.Join(t.TempDir(), "config.yaml")
	seedPrune(t, dir)
	keepConfig(t, path, config130)
	g := startWithConfig(t, dir, path)
	keepConfig(t, path, config130+"  keep_days: 30\n")
	line := g.waitLine("capture.keep_days changed in the config file: the next cleanup deletes more")
	if line["keep_days"] != float64(30) {
		t.Errorf("logged %v", line)
	}
	g.waitLine("scheduled cleanup done")
	g.stop()
	if n := countExchanges(t, dir); n != 2 {
		t.Errorf("exchanges = %d, want 2", n)
	}
}

// R2: the file goes missing, empty and broken while the gateway runs: with no number before,
// nothing is ever deleted.
func TestKeepLive_BrokenFileDeletesNothing(t *testing.T) {
	fastSchedule(t, 20*time.Millisecond, 20*time.Millisecond)
	dir, path := t.TempDir(), filepath.Join(t.TempDir(), "config.yaml")
	seedPrune(t, dir)
	keepConfig(t, path, config130)
	g := startWithConfig(t, dir, path)
	for _, text := range []string{"", "capture:\n  keep_days: [3", "capture:\n  keep_days: 0\n"} {
		keepConfig(t, path, text)
		time.Sleep(60 * time.Millisecond)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	time.Sleep(60 * time.Millisecond)
	g.waitLine("capture.keep_days stays as it was: the config file is empty")
	g.stop()
	if n := countExchanges(t, dir); n != 5 {
		t.Errorf("exchanges = %d, want 5", n)
	}
}

// AC17: "forever", written a moment before the cleanup is due, stops it: the watch has not
// seen it, the schedule's own last read has.
func TestKeepLive_ForeverJustBeforeTheRun(t *testing.T) {
	fastSchedule(t, 400*time.Millisecond, time.Hour)
	keepPoll = time.Hour
	dir, path := t.TempDir(), filepath.Join(t.TempDir(), "config.yaml")
	seedPrune(t, dir)
	keepConfig(t, path, config130+"  keep_days: 30\n")
	g := startWithConfig(t, dir, path)
	if err := os.WriteFile(path, []byte(config130), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(700 * time.Millisecond)
	g.stop()
	if n := countExchanges(t, dir); n != 5 {
		t.Errorf("exchanges = %d, want 5", n)
	}
}
