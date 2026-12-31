package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode/appsession"
	"github.com/brutally-honest/llm-gateway/internal/install"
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

// Spec 076 D39: uninstall takes the record away. A gateway that still runs then has it off.
func TestAppRecording_RecordRemovedWhileRunning(t *testing.T) {
	for _, on := range []bool{true, false} {
		dir := t.TempDir()
		path, settings := filepath.Join(dir, recording.FileName), filepath.Join(dir, "settings.json")
		if err := recording.Write(path, recording.Record{On: on, Since: time.Now(), File: settings}); err != nil {
			t.Fatal(err)
		}
		a := newAppRecording(filepath.Join(dir, "gateway-token"), zap.NewNop())
		if a.now().Off == on {
			t.Fatalf("on=%v: %+v", on, a.now())
		}
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if _, w := a.wanted(); w || !a.now().Off {
			t.Errorf("on=%v: recorded after the record was removed", on)
		}
		if err := recording.Write(path, recording.Record{On: true, Since: time.Now(), File: settings}); err != nil {
			t.Fatal(err)
		}
		if a.now().Off {
			t.Errorf("on=%v: a new install did not turn it on", on)
		}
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

// noPrograms is a machine on which install finds Claude Code and can run nothing else.
type noPrograms struct{}

func (noPrograms) Output(name string, _ ...string) (string, error) {
	if filepath.Base(name) == claudecode.Binary {
		return "2.1.358 (Claude Code)\n", nil
	}
	return "", errors.New("no such program")
}

func (noPrograms) Shell(string, io.Writer) error { return errors.New("no such program") }

// Spec 076 AC26: after an install that leaves app recording off, no session file is read, whatever
// was there before; hooks added by hand after it turn it on from their first event.
func TestRun_InstallWithoutAppSessionsAfterUninstall(t *testing.T) {
	home := t.TempDir()
	config := filepath.Join(home, ".claude")
	exe := filepath.Join(home, "build", "gateway")
	writeTo(t, exe, []byte("#!/bin/sh\n"))
	if err := os.Chmod(exe, 0o700); err != nil {
		t.Fatal(err)
	}
	lookup := func(k string) (string, bool) {
		v, ok := map[string]string{"HOME": home, "SHELL": "/bin/zsh", "PATH": "/usr/bin"}[k]
		return v, ok
	}
	command := func(args ...string) {
		t.Helper()
		var out bytes.Buffer
		e := install.RealEnv("1.2.3", bytes.NewReader(nil), &out, loadInstallConfig(lookup))
		e.GOOS, e.Home, e.Exe, e.Dir, e.System, e.Run = "linux", home, exe, home, filepath.Join(home, "system"), noPrograms{}
		e.Getenv = func(k string) string { v, _ := lookup(k); return v }
		e.LookPath = func(name string) (string, error) { return "/usr/bin/" + name, nil }
		e.Ports = func(string, int) (bool, string, int) { return true, "", 0 }
		e.OpenTTY, e.Interactive = nil, false
		d := deps{args: args, stdin: bytes.NewReader(nil), stdout: &out, lookupEnv: lookup, installEnv: e}
		code := runInstall
		if args[0] == "uninstall" {
			code = runUninstall
		}
		if c := code(d); c != exitOK {
			t.Fatalf("%v: exit %d\n%s", args, c, &out)
		}
	}
	token := filepath.Join(home, ".local", "state", "llm-gateway", "gateway-token")
	recorded := func() *recording.Record {
		t.Helper()
		r, err := recording.Read(filepath.Join(filepath.Dir(token), recording.FileName))
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	env := captureEnv(t.TempDir(), jsonUpstream(t), map[string]string{"GATEWAY_LISTEN_ADDR": "127.0.0.1:0",
		"GATEWAY_UI_LISTEN_ADDR": "127.0.0.1:0", claudecode.ConfigDirEnv: config, "GATEWAY_LOG_LEVEL": "debug"})
	inTempDir(t, nil)
	run := func() (g *gateway, api, page string) {
		g = startGateway(t, options{args: []string{"-token-file", token}, env: env, realListen: true})
		addr, _ := g.waitLine("gateway started")["addr"].(string)
		return g, "http://" + addr, "http://" + uiAddr(g)
	}
	files, turns := map[string]*appsession.File{}, 0
	// turn adds a turn of two calls, made now, to the session key; its hooks reach the gateway at
	// api, if any.
	turn := func(key, api string) {
		t.Helper()
		path := filepath.Join(config, "projects", "shop", key+".jsonl")
		f := files[key]
		if f == nil {
			f = appsession.New(key, "", time.Now())
			files[key] = f
		}
		turns++
		n := strconv.Itoa(turns)
		f.At = time.Now()
		f.Prompt("Ask")
		f.Call(appsession.Call{ID: "msg_a" + n, Tools: []appsession.Tool{{ID: "tu" + n, Name: "Bash", Input: map[string]any{"command": "ls"}, Result: "ok"}}})
		f.Call(appsession.Call{ID: "msg_b" + n, Text: "Reply", Usage: appsession.Usage{Input: 5, Output: 5}})
		writeTo(t, path, f.Bytes())
		if api != "" {
			postAppHook(t, api, map[string]any{"hook_event_name": appsession.HookPrompt, "session_id": key, "transcript_path": path, "prompt": "Ask"})
			postAppHook(t, api, map[string]any{"hook_event_name": appsession.HookStop, "session_id": key, "transcript_path": path, "last_assistant_message": "Reply"})
		}
	}
	// calls waits for the calls of the session key, or, with want 0, gives them time to appear.
	calls := func(page, key string, want int) {
		t.Helper()
		got, limit := 0, 10*time.Second
		if want == 0 {
			limit = 500 * time.Millisecond
		}
		for deadline := time.Now().Add(limit); time.Now().Before(deadline) && (want == 0 || got < want); time.Sleep(20 * time.Millisecond) {
			var list struct {
				Items []struct{ ID string }
			}
			fetch(t, page+"/api/sessions", &list)
			for _, s := range list.Items {
				if id, err := base64.RawURLEncoding.DecodeString(s.ID); err == nil && strings.Contains(string(id), key) {
					var v sessionView
					fetch(t, page+"/api/sessions/"+url.PathEscape(s.ID)+"/view", &v)
					got = v.Overview.Calls
				}
			}
		}
		if got != want {
			t.Errorf("session %s: %d calls, want %d", key[:1], got, want)
		}
	}
	const one, two, three = "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222", "33333333-3333-4333-8333-333333333333"

	command("install", "--yes", "--no-service", "--no-shell", "--app-sessions")
	if r := recorded(); r == nil || !r.On {
		t.Fatalf("installed with app sessions: %+v", r)
	}
	g, api, page := run()
	turn(one, api)
	calls(page, one, 2)
	if code := g.stop(); code != exitOK {
		t.Fatalf("exit %d", code)
	}

	command("uninstall", "--yes")
	if r := recorded(); r != nil {
		t.Fatalf("after uninstall: %+v", r)
	}
	command("install", "--yes", "--no-service", "--no-shell")
	turn(one, "") // a session the store knows, so a start would look at its file
	turn(two, "")
	g, api, page = run()
	defer g.stop()
	calls(page, two, 0) // waits, so what a start reads would be there
	calls(page, one, 2)
	if r := recorded(); r == nil || r.On {
		t.Errorf("installed without app sessions: %+v", r)
	}

	writeTo(t, filepath.Join(config, "settings.json"), hookedSettings(t))
	time.Sleep(20 * time.Millisecond)
	turn(three, api)
	calls(page, three, 2)
	calls(page, two, 0)
	calls(page, one, 2)
}
