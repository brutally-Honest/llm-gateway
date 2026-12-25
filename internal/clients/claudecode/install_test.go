package claudecode

import (
	"encoding/json"
	"strings"
	"testing"
)

const (
	addr = "127.0.0.1:7197"
	base = "http://127.0.0.1:7197/anthropic"
)

// With network effects off the settings still point Claude Code at the gateway (023 D7).
func TestInstallSettingsAlwaysHasBaseURL(t *testing.T) {
	var doc struct {
		Env   map[string]string `json:"env"`
		Hooks map[string]any    `json:"hooks"`
	}
	if err := json.Unmarshal(InstallSettings(addr, base, nil), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Env["ANTHROPIC_BASE_URL"] != base || len(doc.Env) != 2 || len(doc.Hooks) == 0 {
		t.Fatalf("env %v, %d hooks", doc.Env, len(doc.Hooks))
	}
	if doc.Env[HintHeadersKey] != "1" {
		t.Fatalf("env %v lacks %s=1", doc.Env, HintHeadersKey)
	}
	net := &NetSettings{BaseURL: base, HTTPProxyAddr: "127.0.0.1:7198", HTTPProxyPort: 7198}
	if string(InstallSettings(addr, base, net)) != string(SettingsDoc(addr, net)) {
		t.Fatal("with network on it is not the printed settings document")
	}
}

func TestCheckSettings(t *testing.T) {
	good := InstallSettings(addr, base, nil)
	if why := CheckSettings(good, good, addr, base); why != "" {
		t.Fatalf("good settings: %s", why)
	}
	cases := map[string][]byte{
		"not valid JSON":                         []byte("{"),
		"no env.ANTHROPIC_BASE_URL":              []byte(`{"hooks":{}}`),
		"env.ANTHROPIC_BASE_URL is http:/":       InstallSettings(addr, "http://127.0.0.1:9/anthropic", nil),
		"a hook points at http://127.0.0.1:8197": []byte(strings.ReplaceAll(string(good), "7197/_gateway", "8197/_gateway")),
		"sandbox.network.allowedDomains has no " + addr + ", so a sandbox of your own stops": []byte(strings.Replace(string(good), "\""+addr+"\"", "\"127.0.0.1:1\"", 1)),
		"no hooks": []byte(`{"env":{"ANTHROPIC_BASE_URL":"` + base + `"}}`),
	}
	for want, data := range cases {
		if why := CheckSettings(data, good, addr, base); !strings.HasPrefix(why, want) {
			t.Errorf("want %q, got %q", want, why)
		}
	}
}

// A file written for another config differs from what the current config produces, in the
// proxy variables, the sandbox or any other part, and is named in a short form; the same
// content reordered or re-indented does not (spec 052 AC6, E8).
func TestCheckSettingsAgainstCurrentConfig(t *testing.T) {
	net := &NetSettings{BaseURL: base, HTTPProxyAddr: "127.0.0.1:7198", HTTPProxyPort: 7198, SocksProxyPort: 7199, Sandbox: true}
	withNet := InstallSettings(addr, base, net)
	noNet := InstallSettings(addr, base, nil)
	moved := *net
	moved.HTTPProxyAddr, moved.HTTPProxyPort = "127.0.0.1:7298", 7298
	noSandbox := *net
	noSandbox.Sandbox = false
	cases := []struct{ name, got, want, why string }{
		{"proxy moved", string(withNet), string(InstallSettings(addr, base, &moved)), "HTTPS_PROXY is http://127.0.0.1:7198, the config gives http://127.0.0.1:7298"},
		{"network off", string(withNet), string(noNet), "HTTPS_PROXY is http://127.0.0.1:7198, the config gives none"},
		{"network on later", string(noNet), string(withNet), "HTTPS_PROXY is not set, the config gives http://127.0.0.1:7198"},
		{"sandbox off", string(withNet), string(InstallSettings(addr, base, &noSandbox)), "sandbox is set up for the gateway's proxy, the config gives none"},
	}
	for _, c := range cases {
		if why := CheckSettings([]byte(c.got), []byte(c.want), addr, base); !strings.HasPrefix(why, c.why) {
			t.Errorf("%s: got %q, want prefix %q", c.name, why, c.why)
		}
	}
	var doc map[string]any
	if err := json.Unmarshal(withNet, &doc); err != nil {
		t.Fatal(err)
	}
	compact, _ := json.Marshal(doc) // keys sorted, no whitespace
	if why := CheckSettings(compact, withNet, addr, base); why != "" {
		t.Errorf("reordered and compacted: %s", why)
	}
	if why := CheckSettings(withNet, withNet, addr, base); why != "" {
		t.Errorf("same: %s", why)
	}
}

// Keys the user added (the allowAllUnixSockets workaround of docs/clients/claude-code.md,
// a permission, an extra env variable) never fail the check; a credential in the file is
// never echoed, whatever else differs.
func TestCheckSettingsIgnoresUserKeys(t *testing.T) {
	net := &NetSettings{BaseURL: base, HTTPProxyAddr: "127.0.0.1:7198", HTTPProxyPort: 7198, Sandbox: true}
	want := InstallSettings(addr, base, net)
	var doc map[string]any
	if err := json.Unmarshal(want, &doc); err != nil {
		t.Fatal(err)
	}
	doc["env"].(map[string]any)["MY_VAR"] = "x"
	doc["env"].(map[string]any)["ANTHROPIC_API_KEY"] = "sk-secret-1"
	doc["permissions"] = map[string]any{"allow": []any{"Bash(ls)"}}
	doc["sandbox"].(map[string]any)["network"].(map[string]any)["allowAllUnixSockets"] = true
	mine, _ := json.Marshal(doc)
	if why := CheckSettings(mine, want, addr, base); why != "" {
		t.Fatalf("user keys fail: %s", why)
	}
	// Stale proxy variables still fail with network off, and the secret stays out.
	stale := InstallSettings(addr, base, nil)
	why := CheckSettings(mine, stale, addr, base)
	if !strings.HasPrefix(why, "HTTPS_PROXY is http://127.0.0.1:7198, the config gives none") || strings.Contains(why, "sk-secret-1") {
		t.Fatalf("got %q", why)
	}
	// A user's own secret that differs is named without its value elsewhere too.
	for _, w := range [][]byte{want, stale} {
		if why := CheckSettings(mine, w, addr, base); strings.Contains(why, "sk-secret-1") {
			t.Fatalf("secret in %q", why)
		}
	}
}

// The function is the one docs/clients/claude-code.md §6 shows.
func TestShellFunc(t *testing.T) {
	got := ShellFunc("http://127.0.0.1:7197", "$HOME/.config/llm-gateway/claude-settings.json", "/home/u/.local/state/llm-gateway/uncaptured-runs", "$HOME/.local/bin/gateway", "/home/u/.local/state/llm-gateway/gateway-token", "/home/u/.local/state/llm-gateway/launches")
	want := `claude() {
  local why
  if [ ! -x "$HOME/.local/bin/gateway" ]; then
    why="gateway binary missing"
  elif why=$("$HOME/.local/bin/gateway" probe -url 'http://127.0.0.1:7197' -token-file '/home/u/.local/state/llm-gateway/gateway-token' 2>&1 >/dev/null); then
    (
      file=$(exec "$HOME/.local/bin/gateway" launch-settings -dir '/home/u/.local/state/llm-gateway/launches' -settings "$HOME/.config/llm-gateway/claude-settings.json") ||
        { [ $? -eq 1 ] || echo "llm-gateway: this launch is not tagged; run gateway doctor" >&2; file="$HOME/.config/llm-gateway/claude-settings.json"; }
      exec env claude --settings "$file" "$@"
    )
    local code=$?
    "$HOME/.local/bin/gateway" launch-settings -dir '/home/u/.local/state/llm-gateway/launches' -sweep >/dev/null 2>&1 || :
    return $code
  fi
  echo "llm-gateway: ${why:-identity check failed}, starting plain Claude Code; run gateway doctor" >&2
  ( umask 077; mkdir -p '/home/u/.local/state/llm-gateway' && date +%s >>'/home/u/.local/state/llm-gateway/uncaptured-runs' ) 2>/dev/null || :
  command claude "$@"
}
`
	if got != want {
		t.Fatalf("got:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "curl") {
		t.Fatalf("the function still runs curl:\n%s", got)
	}
	if HooksPath() != "/_gateway/hooks/claude-code" {
		t.Fatal(HooksPath())
	}
}

// A session is routed through the gateway when ANTHROPIC_BASE_URL is its base URL, as
// Claude Code exports it from the gateway's settings file (023 D27).
func TestRouted(t *testing.T) {
	env := func(m map[string]string) func(string) string { return func(k string) string { return m[k] } }
	if got := Routed(env(map[string]string{"ANTHROPIC_BASE_URL": base + "/", "CLAUDECODE": "1"}), base); got != "ANTHROPIC_BASE_URL is "+base+": this command runs inside a Claude Code session" {
		t.Fatal(got)
	}
	if got := Routed(env(map[string]string{"ANTHROPIC_BASE_URL": base}), base); got != "ANTHROPIC_BASE_URL is "+base {
		t.Fatal(got)
	}
	for _, v := range []string{"", "https://api.anthropic.com", "http://127.0.0.1:9/anthropic"} {
		if got := Routed(env(map[string]string{"ANTHROPIC_BASE_URL": v, "CLAUDECODE": "1"}), base); got != "" {
			t.Fatalf("%q: %s", v, got)
		}
	}
}

// B5: the env block makes Node (22.21+, 24+) use HTTPS_PROXY, so its fetch reaches the
// gateway's proxy with the sandbox on or off (spec 024 AC3).
func TestSettingsDocSetsNodeUseEnvProxy(t *testing.T) {
	for _, sandbox := range []bool{false, true} {
		net := &NetSettings{BaseURL: base, HTTPProxyAddr: "127.0.0.1:7198", HTTPProxyPort: 7198, Sandbox: sandbox}
		var doc struct {
			Env map[string]string `json:"env"`
		}
		if err := json.Unmarshal(SettingsDoc(addr, net), &doc); err != nil {
			t.Fatal(err)
		}
		if doc.Env["NODE_USE_ENV_PROXY"] != "1" {
			t.Fatalf("sandbox %v: env %v lacks NODE_USE_ENV_PROXY=1", sandbox, doc.Env)
		}
	}
	if !strings.Contains(NodeNote, "22.21") || !strings.Contains(NodeNote, "24") {
		t.Fatalf("NodeNote %q does not name the Node versions", NodeNote)
	}
}
