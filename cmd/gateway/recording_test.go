package main

import (
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode/appsession"
	"github.com/brutally-honest/llm-gateway/internal/recording"
)

func hookedSettings(t *testing.T) []byte {
	t.Helper()
	b, _, err := claudecode.AddAppHooks(nil, false, claudecode.AppHookLine("/x/gateway", "http://127.0.0.1:1", "/x/token"), nil)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func writeTo(t *testing.T, path string, b []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

// Spec 076 AC8 (D33): what the gateway makes of the record and of the settings file.
func TestAppRecording(t *testing.T) {
	long := time.Now().Add(-48 * time.Hour).UTC()
	for name, c := range map[string]struct {
		record    *recording.Record
		raw       string
		hooks     bool
		broken    bool // the settings file is no JSON
		wantOff   bool // after the start
		wantSince string
		wanted    bool // a delivery is kept
	}{
		"no record":                  {wantSince: "none", wanted: true},
		"no record, hooks by hand":   {hooks: true, wantSince: "none", wanted: true},
		"on":                         {record: &recording.Record{On: true, Since: long}, hooks: true, wantSince: "kept", wanted: true},
		"off":                        {record: &recording.Record{Since: long}, wantOff: true},
		"on, hooks taken out":        {record: &recording.Record{On: true, Since: long}, wantOff: true},
		"off, hooks added by hand":   {record: &recording.Record{Since: long}, hooks: true, wantSince: "now", wanted: true},
		"on, settings not readable":  {record: &recording.Record{On: true, Since: long}, broken: true, wantSince: "kept", wanted: true},
		"off, settings not readable": {record: &recording.Record{Since: long}, broken: true, wantOff: true},
		"off, hooks left in place":   {record: &recording.Record{Since: long, Left: true}, hooks: true, wantOff: true},
		"broken record":              {raw: "{", hooks: true, wantOff: true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			settings := filepath.Join(dir, "settings.json")
			switch {
			case c.hooks:
				writeTo(t, settings, hookedSettings(t))
			case c.broken:
				writeTo(t, settings, []byte("{"))
			}
			token := filepath.Join(dir, "gateway-token")
			if c.record != nil {
				c.record.File = settings
				if err := recording.Write(filepath.Join(dir, recording.FileName), *c.record); err != nil {
					t.Fatal(err)
				}
			}
			if c.raw != "" {
				writeTo(t, filepath.Join(dir, recording.FileName), []byte(c.raw))
			}
			before := time.Now()
			a := newAppRecording(token, zap.NewNop())
			a.start()
			got := a.now()
			if got.Off != c.wantOff {
				t.Fatalf("after the start: %+v", got)
			}
			if _, w := a.wanted(); w != c.wanted {
				t.Errorf("wanted = %v", w)
			}
			switch c.wantSince {
			case "none":
				if !got.Since.IsZero() {
					t.Errorf("since = %v", got.Since)
				}
			case "kept":
				if !got.Since.Equal(long) {
					t.Errorf("since = %v", got.Since)
				}
			case "now":
				if got.Since.Before(before.Add(-time.Millisecond)) {
					t.Errorf("since = %v", got.Since)
				}
			}
		})
	}
	if a := newAppRecording("", zap.NewNop()); a.now().Off {
		t.Error("without a token file, app sessions are not recorded")
	} else if _, ok := a.wanted(); !ok {
		t.Error("without a token file, a delivery is dropped")
	}
}

// Spec 076 AC8 (D33) through the running gateway: turned off and on again while it runs, it takes
// only what was made while it was on, also after a restart; while off it keeps nothing.
func TestRun_AppRecordingOffAndOn(t *testing.T) {
	config, state := t.TempDir(), t.TempDir()
	record, settings := filepath.Join(state, recording.FileName), filepath.Join(config, "settings.json")
	set := func(on bool, since time.Time) {
		t.Helper()
		if on {
			writeTo(t, settings, hookedSettings(t))
		} else {
			writeTo(t, settings, []byte("{}\n"))
		}
		if err := recording.Write(record, recording.Record{On: on, Since: since, File: settings}); err != nil {
			t.Fatal(err)
		}
	}
	env := captureEnv(t.TempDir(), jsonUpstream(t), map[string]string{"GATEWAY_LISTEN_ADDR": "127.0.0.1:0",
		"GATEWAY_UI_LISTEN_ADDR": "127.0.0.1:0", claudecode.ConfigDirEnv: config, "GATEWAY_LOG_LEVEL": "debug"})
	const key = "33333333-3333-4333-8333-333333333333"
	path := filepath.Join(config, "projects", "shop", key+".jsonl")
	f := appsession.New(key, "", time.Now())
	turn := func(at time.Time, id string) {
		f.At = at
		f.Prompt("Ask " + id)
		f.Call(appsession.Call{ID: id, Text: "Reply " + id, Usage: appsession.Usage{Input: 5, Output: 5}})
		writeTo(t, path, f.Bytes())
	}
	inTempDir(t, nil)
	run := func() (*gateway, string) {
		g := startGateway(t, options{args: []string{"-token-file", filepath.Join(state, "gateway-token")}, env: env, realListen: true})
		addr, _ := g.waitLine("gateway started")["addr"].(string)
		return g, "http://" + addr
	}
	stop := func(api, id string) {
		postAppHook(t, api, map[string]any{"hook_event_name": appsession.HookPrompt, "session_id": key, "transcript_path": path, "prompt": "Ask " + id})
		postAppHook(t, api, map[string]any{"hook_event_name": appsession.HookStop, "session_id": key, "transcript_path": path, "last_assistant_message": "Reply " + id})
	}
	calls := func(g *gateway, want int) {
		t.Helper()
		page := "http://" + uiAddr(g)
		var v sessionView
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			v = sessionView{}
			if fetch(t, page+"/api/sessions/"+url.PathEscape(sessionIDOf(t, page, key))+"/view", &v); v.Overview.Calls >= want {
				break
			}
		}
		if v.Overview.Calls != want {
			t.Fatalf("%d calls, want %d", v.Overview.Calls, want)
		}
	}
	now := time.Now()
	set(true, now.Add(-5*time.Hour))
	g, api := run()
	turn(now.Add(-4*time.Hour), "msg_1")
	stop(api, "msg_1")
	calls(g, 1)

	set(false, now.Add(-3*time.Hour))
	turn(now.Add(-2*time.Hour), "msg_2")
	stop(api, "msg_2")

	set(true, now.Add(-time.Hour)) // on again
	turn(now.Add(-30*time.Minute), "msg_3")
	stop(api, "msg_3")
	calls(g, 2)
	if code := g.stop(); code != exitOK {
		t.Fatalf("exit %d", code)
	}

	turn(now.Add(-20*time.Minute), "msg_4") // while the gateway is stopped, with recording on
	g, _ = run()
	calls(g, 3)
	if code := g.stop(); code != exitOK {
		t.Fatalf("exit %d", code)
	}

	set(false, now.Add(-10*time.Minute))
	turn(now.Add(-5*time.Minute), "msg_5")
	g, _ = run()
	defer g.stop()
	time.Sleep(300 * time.Millisecond)
	calls(g, 3)
	if b, err := os.ReadFile(record); err != nil || len(b) == 0 {
		t.Errorf("record = %q, %v", b, err)
	}
}
