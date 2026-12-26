package claudecode

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/launch"
)

const testLaunch = "launch-0123456789abcdef"

func shells(t *testing.T, f func(t *testing.T, shell string, setE bool)) {
	for _, shell := range []string{"bash", "zsh"} {
		for _, setE := range []bool{false, true} {
			t.Run(shell+map[bool]string{true: "/set-e", false: ""}[setE], func(t *testing.T) {
				needShell(t, shell)
				f(t, shell, setE)
			})
		}
	}
}

// Spec 065 AC7: the function starts claude with the file the gateway made for this launch,
// sweeps once after it ends, and returns claude's status.
func TestShellFunc_LaunchFile(t *testing.T) {
	shells(t, func(t *testing.T, shell string, setE bool) {
		r := runFuncSays(t, shell, "", 0, setE, "", 0)
		data, err := os.ReadFile(r.marker)
		if err != nil || string(data) != "--settings "+r.tagged+" one two\n" {
			t.Fatalf("claude ran with %q (%v)", data, err)
		}
		if r.stderr != "" || r.status != 0 {
			t.Fatalf("status %d, stderr %q", r.status, r.stderr)
		}
		home := strings.TrimSuffix(r.tagged, "/tagged.json")
		want := []string{
			"launch-settings -dir " + r.launches + " -settings " + home + "/s.json",
			"launch-settings -dir " + r.launches + " -sweep",
		}
		if !reflect.DeepEqual(r.launchRuns, want) {
			t.Fatalf("the gateway ran with\n%q, want\n%q", r.launchRuns, want)
		}
	})
}

// Spec 065 AC9: no file for whatever reason starts claude as today, with the installed
// settings, and puts one line on stderr.
func TestShellFunc_NoLaunchFile(t *testing.T) {
	why := "llm-gateway: this launch is not tagged (its settings file could not be written: no space left on device); run gateway doctor\n"
	plain := "llm-gateway: this launch is not tagged; run gateway doctor\n"
	for name, c := range map[string]struct{ gateway, stderr string }{
		"write failed":                  {`printf '` + why + `' >&2; exit 1`, why},
		"a gateway without the command": {`echo "gateway: unexpected argument"; echo Usage; exit 2`, plain},
		"killed":                        {`kill -9 $$`, plain},
	} {
		t.Run(name, func(t *testing.T) {
			shells(t, func(t *testing.T, shell string, setE bool) {
				r := runFuncLaunch(t, shell, "", 0, setE, "", 0, c.gateway)
				data, err := os.ReadFile(r.marker)
				home := strings.TrimSuffix(r.tagged, "/tagged.json")
				if err != nil || string(data) != "--settings "+home+"/s.json one two\n" {
					t.Fatalf("claude ran with %q (%v)", data, err)
				}
				if r.stderr != c.stderr {
					t.Fatalf("stderr %q, want %q", r.stderr, c.stderr)
				}
			})
		})
	}
}

// A launch that misses the gateway asks for no file.
func TestShellFunc_PlainLaunchHasNoFile(t *testing.T) {
	shells(t, func(t *testing.T, shell string, setE bool) {
		if r := runFuncSays(t, shell, "", 1, setE, "gateway not answering", 0); r.launchRuns != nil {
			t.Fatalf("the gateway ran with %q", r.launchRuns)
		}
	})
}

func TestTagsLaunches(t *testing.T) {
	const s, bin, tok = "$HOME/s.json", "$HOME/gw", "/t"
	if !TagsLaunches(ShellFunc("http://x", s, "", bin, tok, "/launches")) {
		t.Error("today's function reads as one that does not tag")
	}
	if TagsLaunches(ShellFunc("http://x", s, "", bin, tok, "")) {
		t.Error("a function without a launches folder reads as one that tags")
	}
}

// Spec 065 AC1: the launch's settings are the installed ones plus the tag, and nothing of
// the user's is changed.
func TestTagSettings(t *testing.T) {
	doc := SettingsDoc("127.0.0.1:7197", &NetSettings{BaseURL: "http://127.0.0.1:7197/anthropic", HTTPProxyAddr: "127.0.0.1:7198", HTTPProxyPort: 7198, SocksProxyPort: 7195, Sandbox: true})
	mine := map[string]any{
		"env":         map[string]any{"MY_TOKEN": "a<b&c"},
		"permissions": map[string]any{"deny": []any{"Read(//x/**)"}},
		"big":         json.Number("12345678901234567890"),
		"hooks":       map[string]any{"Stop": []any{map[string]any{"hooks": []any{map[string]any{"type": "command", "command": "mine"}, map[string]any{"type": "http", "url": "http://127.0.0.1:9/mine"}}}}},
	}
	old, _ := json.Marshal(mine)
	merged, _, err := MergeSettings(old, doc)
	if err != nil {
		t.Fatal(err)
	}
	out, ok, err := TagSettings(merged, testLaunch)
	if err != nil || !ok {
		t.Fatalf("ok %v, err %v", ok, err)
	}
	var before, after map[string]any
	if err := json.Unmarshal(merged, &before); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(out, &after); err != nil {
		t.Fatal(err)
	}
	env := after["env"].(map[string]any)
	for _, k := range []string{"HTTPS_PROXY", "HTTP_PROXY"} {
		if env[k] != "http://"+testLaunch+":x@127.0.0.1:7198" {
			t.Errorf("%s = %v", k, env[k])
		}
		env[k] = "http://127.0.0.1:7198"
	}
	if env["GIT_HTTP_PROXY_AUTHMETHOD"] != "basic" {
		t.Errorf("git's method = %v", env["GIT_HTTP_PROXY_AUTHMETHOD"])
	}
	delete(env, "GIT_HTTP_PROXY_AUTHMETHOD")
	if env[HintHeadersKey] != "1" { // spec 070 AC19: a launch's settings carry the hint variable
		t.Errorf("%s = %v, want 1", HintHeadersKey, env[HintHeadersKey])
	}
	tagged := 0
	for _, entries := range after["hooks"].(map[string]any) {
		for _, e := range entries.([]any) {
			for _, h := range e.(map[string]any)["hooks"].([]any) {
				m := h.(map[string]any)
				if !isGatewayHook(h) {
					if m["headers"] != nil {
						t.Errorf("a hook of the user's got %v", m["headers"])
					}
					continue
				}
				if !reflect.DeepEqual(m["headers"], map[string]any{launch.Header: testLaunch}) {
					t.Errorf("headers %v", m["headers"])
				}
				delete(m, "headers")
				tagged++
			}
		}
	}
	if tagged != len(phases) {
		t.Errorf("%d hooks tagged, want %d", tagged, len(phases))
	}
	if !reflect.DeepEqual(before, after) {
		t.Errorf("more than the tag changed:\n%s\n%s", merged, out)
	}
	if !strings.Contains(string(out), "12345678901234567890") || !strings.Contains(string(out), "a<b&c") {
		t.Errorf("a value of the user's was rewritten:\n%s", out)
	}
}

// Spec 065 E1, E2: what is not the gateway's proxy, or already names a user, is left alone;
// with nothing to tag there is no copy.
func TestTagSettings_NothingToTag(t *testing.T) {
	for _, doc := range []string{
		`{}`, `{"env":{}}`, `{"env":{"HTTPS_PROXY":"http://proxy.example:8080"}}`,
		`{"env":{"HTTPS_PROXY":"http://me:pw@127.0.0.1:7198","HTTP_PROXY":""}}`, `{"env":{"HTTPS_PROXY":3}}`,
		string(HookSnippet("127.0.0.1:7197")),
	} {
		if out, ok, err := TagSettings([]byte(doc), testLaunch); ok || err != nil || out != nil {
			t.Errorf("%s: %s, %v, %v", doc, out, ok, err)
		}
	}
	for _, doc := range []string{``, `nonsense`, `[]`, `null`} {
		if _, ok, err := TagSettings([]byte(doc), testLaunch); ok || err == nil || strings.Contains(err.Error(), "nonsense") {
			t.Errorf("%q: ok %v, err %v", doc, ok, err)
		}
	}
	out, ok, err := TagSettings([]byte(`{"env":{"HTTP_PROXY":"http://localhost:1","GIT_HTTP_PROXY_AUTHMETHOD":"anyauth"}}`), testLaunch)
	if err != nil || !ok || !strings.Contains(string(out), testLaunch+":x@localhost:1") || !strings.Contains(string(out), "anyauth") {
		t.Errorf("%s, %v, %v", out, ok, err)
	}
}
