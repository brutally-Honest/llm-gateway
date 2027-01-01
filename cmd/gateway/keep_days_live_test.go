package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode/appsession"
	"github.com/brutally-honest/llm-gateway/internal/keepdays"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// fastSchedule makes the first cleanup due after first, then every, and the file looked at
// all the time.
func fastSchedule(t *testing.T, first, every time.Duration) {
	t.Helper()
	a, b, c, d := pruneFirstDelay, pruneEvery, keepPoll, keepRest
	pruneFirstDelay, pruneEvery, keepPoll, keepRest = first, every, 5*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { pruneFirstDelay, pruneEvery, keepPoll, keepRest = a, b, c, d })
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

// E7: the calls of an app session that the schedule deleted do not come back from its session
// file, also when the person goes on with that session: only the new call is stored.
func TestKeepLive_AppSessionStaysDeleted(t *testing.T) {
	const days40 = 40 * 24 * time.Hour
	const key = "33333333-3333-4333-8333-333333333333"
	dir, client := t.TempDir(), t.TempDir()
	path := filepath.Join(client, "projects", "shop", key+".jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	env := captureEnv(dir, jsonUpstream(t), map[string]string{"GATEWAY_UI_LISTEN_ADDR": "127.0.0.1:0", claudecode.ConfigDirEnv: client})
	session := func(start time.Time) *appsession.File {
		f := appsession.New(key, "", start)
		f.Prompt("one")
		f.Call(appsession.Call{ID: "msg_1", Text: "Done one", Usage: appsession.Usage{Input: 5, Output: 5}})
		return f
	}
	put := func(f *appsession.File) {
		if err := os.WriteFile(path, f.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	hooks := func(api, prompt string) {
		for _, name := range []string{appsession.HookPrompt, appsession.HookStop} {
			postAppHook(t, api, map[string]any{"hook_event_name": name, "session_id": key, "transcript_path": path, "prompt": prompt, "last_assistant_message": "Done " + prompt})
		}
	}
	waitCalls := func(want int) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); countExchanges(t, dir) != want; time.Sleep(20 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("%d calls, want %d", countExchanges(t, dir), want)
			}
		}
	}
	g, api := startCapturing(t, env, nil)
	put(session(time.Now().Add(10 * time.Millisecond)))
	hooks(api, "one")
	waitCalls(1)
	g.stop()

	// 40 days go by: the store and the file's own times are 40 days old.
	db, err := sql.Open("sqlite", filepath.Join(dir, store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	for table, cols := range map[string][]string{"exchanges": {"started_at", "ended_at"}, "hook_events": {"received_at"}, "session_sources": {"first_at", "since", "seen_at"}} {
		for _, c := range cols {
			if _, err := db.Exec("UPDATE "+table+" SET "+c+" = "+c+" - ?", int64(days40)); err != nil {
				t.Fatal(err)
			}
		}
	}
	_ = db.Close()
	f := session(time.Now().Add(-days40 + time.Second))
	put(f)

	fastSchedule(t, 20*time.Millisecond, 50*time.Millisecond)
	env[keepdays.EnvName] = "30"
	g, api = startCapturing(t, env, nil)
	defer g.stop()
	waitCalls(0)
	f.At = time.Now().Add(10 * time.Millisecond)
	f.Prompt("two")
	f.Call(appsession.Call{ID: "msg_2", Text: "Done two", Usage: appsession.Usage{Input: 5, Output: 5}})
	put(f)
	hooks(api, "two")
	waitCalls(1)
	time.Sleep(300 * time.Millisecond) // more reads of the file, more cleanups
	waitCalls(1)
}
