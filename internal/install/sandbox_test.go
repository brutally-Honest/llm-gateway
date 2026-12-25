package install

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// sandboxClient is the test client on a machine whose user turned the sandbox on in files.
func sandboxClient(files ...UserSetting) Client {
	c := testClient()
	c.SandboxOn = func(*Env) []UserSetting { return files }
	return c
}

const sandboxWarning = "but the gateway's sandbox setting is off, so commands' network traffic is blocked or not seen"

// Spec 065 AC16: doctor warns when a settings file of the user's turns the sandbox on while
// the gateway's config leaves it off, names each file, and says what to set. The config on
// and the user's files silent is no conflict, nor is anything while network effects are off.
func TestDoctorUserSandbox(t *testing.T) {
	const conf = ".config/llm-gateway/config.yaml"
	const off, on = "effects:\n  network:\n    sandbox: false\n", "effects:\n  network:\n    sandbox: true\n"
	run := func(t *testing.T, config string, c Client) (Result, bool) {
		t.Helper()
		f := installed(t)
		f.write(conf, config)
		for _, r := range Diagnose(f.env, c) {
			if r.ID == "user-sandbox" {
				return r, true
			}
		}
		return Result{}, false
	}
	user := func(home string) []UserSetting {
		return []UserSetting{
			{Path: filepath.Join(home, ".claude", "settings.json")},
			{Path: filepath.Join(home, "p", ".claude", "settings.local.json"), Dir: filepath.Join(home, "p")},
		}
	}
	t.Run("the user's sandbox on, the gateway's off", func(t *testing.T) {
		f := installed(t)
		f.write(conf, off)
		c := sandboxClient(user(f.env.Home)...)
		var r Result
		for _, x := range Diagnose(f.env, c) {
			if x.ID == "user-sandbox" {
				r = x
			}
		}
		want := "the sandbox is on in ~/.claude/settings.json and in ~/p/.claude/settings.local.json (for sessions started in ~/p), " + sandboxWarning
		if r.Level != Warn || r.Detail != want || !strings.HasPrefix(r.Fix, "set effects.network.sandbox: true in ~/.config/llm-gateway/config.yaml and run gateway install") {
			t.Fatalf("got %+v\nwant %s", r, want)
		}
		f.out.Reset()
		if code := Doctor(f.env, c, DoctorOptions{JSON: true}); code != ExitOK {
			t.Fatalf("exit %d: a warning is no failure\n%s", code, f.out)
		}
		var out struct{ Checks []Result }
		if err := json.Unmarshal(f.out.Bytes(), &out); err != nil || !slices.Contains(out.Checks, r) {
			t.Fatalf("not in the JSON: %v\n%s", err, f.out)
		}
	})
	t.Run("the gateway's on", func(t *testing.T) {
		for _, c := range []Client{sandboxClient(), sandboxClient(user("/h")...)} {
			if r, _ := run(t, on, c); r.Level != Pass || r.Fix != "" {
				t.Fatalf("got %+v", r)
			}
		}
	})
	t.Run("both off", func(t *testing.T) {
		if r, _ := run(t, off, sandboxClient()); r.Level != Pass {
			t.Fatalf("got %+v", r)
		}
	})
	t.Run("network effects off", func(t *testing.T) {
		if r, found := run(t, "effects:\n  network:\n    enabled: false\n", sandboxClient(user("/h")...)); found {
			t.Fatalf("got %+v; nothing of a command's traffic is expected", r)
		}
	})
}

// Spec 065 AC16: install says the same in its plan and its dry run, and says nothing when
// there is no conflict.
func TestInstallWarnsOfUserSandbox(t *testing.T) {
	for _, dry := range []bool{false, true} {
		for _, gatewayOn := range []bool{false, true} {
			f := newFake(t, "darwin")
			body := "effects:\n  network:\n    sandbox: false\n"
			if gatewayOn {
				body = strings.Replace(body, "false", "true", 1)
			}
			f.write(".config/llm-gateway/config.yaml", body)
			c := sandboxClient(UserSetting{Path: filepath.Join(f.env.Home, ".claude", "settings.json")})
			if code := Install(f.env, c, InstallOptions{Yes: true, DryRun: dry}); code != ExitOK {
				t.Fatalf("exit %d\n%s", code, f.out)
			}
			got := strings.Contains(squash(f.out.String()), squash("Warning: the sandbox is on in ~/.claude/settings.json, "+sandboxWarning+". To fix it, set effects.network.sandbox: true"))
			if got == gatewayOn {
				t.Fatalf("dry run %v, gateway's sandbox %v: warned %v\n%s", dry, gatewayOn, got, f.out)
			}
		}
	}
}
