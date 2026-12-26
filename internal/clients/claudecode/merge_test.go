package claudecode

import (
	"encoding/json"
	"strings"
	"testing"
)

func settingsWith(net *NetSettings) []byte { return InstallSettings(addr, base, net) }

func netOn(sandbox bool) *NetSettings {
	return &NetSettings{BaseURL: base, HTTPProxyAddr: "127.0.0.1:7198", HTTPProxyPort: 7198, SocksProxyPort: 7199, Sandbox: sandbox}
}

func mergeOK(t *testing.T, old string, want []byte) (map[string]any, bool) {
	t.Helper()
	out, reordered, err := MergeSettings([]byte(old), want)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatalf("merged is not JSON: %v\n%s", err, out)
	}
	return doc, reordered
}

func dig(doc map[string]any, path ...string) any {
	var cur any = doc
	for _, k := range path {
		m, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = m[k]
	}
	return cur
}

func TestMergeKeepsUserEnvKey(t *testing.T) {
	doc, _ := mergeOK(t, `{"env":{"FOO":"bar","HTTPS_PROXY":"http://old:1"}}`, settingsWith(netOn(false)))
	if dig(doc, "env", "FOO") != "bar" {
		t.Fatalf("env.FOO lost: %v", doc["env"])
	}
	if dig(doc, "env", "HTTPS_PROXY") != "http://127.0.0.1:7198" {
		t.Fatalf("owned key not rewritten: %v", doc["env"])
	}
}

func TestMergeKeepsAllowAllUnixSocketsSandboxOnAndOff(t *testing.T) {
	old := `{"sandbox":{"enabled":true,"network":{"httpProxyPort":1,"allowAllUnixSockets":true}},"model":"x"}`
	doc, _ := mergeOK(t, old, settingsWith(netOn(true)))
	if dig(doc, "sandbox", "network", "allowAllUnixSockets") != true || dig(doc, "model") != "x" {
		t.Fatalf("user keys lost with the sandbox on: %v", doc)
	}
	if dig(doc, "sandbox", "network", "httpProxyPort") != float64(7198) {
		t.Fatalf("httpProxyPort not rewritten: %v", doc["sandbox"])
	}
	doc, _ = mergeOK(t, old, settingsWith(netOn(false)))
	if dig(doc, "sandbox", "network", "allowAllUnixSockets") != true {
		t.Fatalf("user key lost with the sandbox off: %v", doc)
	}
	if dig(doc, "sandbox", "enabled") != nil || dig(doc, "sandbox", "network", "httpProxyPort") != nil {
		t.Fatalf("owned sandbox leaves kept after the sandbox went off: %v", doc["sandbox"])
	}
}

func TestMergeDropsEmptiedSandbox(t *testing.T) {
	doc, _ := mergeOK(t, `{"sandbox":{"enabled":true,"network":{"httpProxyPort":1,"socksProxyPort":2}}}`, settingsWith(netOn(false)))
	if got, _ := json.Marshal(doc["sandbox"]); string(got) != `{"network":{"allowedDomains":["`+addr+`"]}}` {
		t.Fatalf("sandbox %s, want only the hooks' address", got)
	}
}

// Spec 065 AC15: the hooks' address is the gateway's own entry among the hosts the sandbox
// lets through. A new address takes the place of the old one, the user's hosts stay, and only
// the gateway's entry is shown.
func TestMergeAllowsTheHooksAddress(t *testing.T) {
	const moved = "127.0.0.1:7297"
	old := `{"sandbox":{"network":{"allowedDomains":["github.com"]}}}`
	first, _, err := MergeSettings([]byte(old), settingsWith(netOn(false)))
	if err != nil {
		t.Fatal(err)
	}
	hosts := func(data []byte) string {
		var doc map[string]any
		_ = json.Unmarshal(data, &doc)
		out, _ := json.Marshal(allowed(doc))
		return string(out)
	}
	if got := hosts(first); got != `["github.com","`+addr+`"]` {
		t.Fatalf("allowed hosts %s", got)
	}
	again, _, _ := MergeSettings(first, settingsWith(netOn(false)))
	if string(again) != string(first) {
		t.Fatalf("a second install changes the file:\n%s", again)
	}
	next, _, _ := MergeSettings(first, InstallSettings(moved, "http://"+moved+"/anthropic", nil))
	if got := hosts(next); got != `["github.com","`+moved+`"]` {
		t.Fatalf("after listen_addr moved: %s", got)
	}
	if own := string(OwnedSettings(first)); strings.Contains(own, "github.com") || !strings.Contains(own, `"allowedDomains": [`) {
		t.Fatalf("the part install shows:\n%s", own)
	}
	kept, _, _ := MergeSettings([]byte(`{"sandbox":{"network":{"allowedDomains":[]}},"hooks":{}}`), []byte(`{}`))
	if !strings.Contains(string(kept), `"allowedDomains": []`) {
		t.Fatalf("the user's empty list is gone:\n%s", kept)
	}
}

func hookCmds(doc map[string]any, event string) []string {
	var out []string
	entries, _ := dig(doc, "hooks", event).([]any)
	for _, e := range entries {
		hs, _ := e.(map[string]any)["hooks"].([]any)
		for _, h := range hs {
			hm, _ := h.(map[string]any)
			if u, _ := hm["url"].(string); u != "" {
				out = append(out, u)
			} else {
				c, _ := hm["command"].(string)
				out = append(out, c)
			}
		}
	}
	return out
}

func TestMergeKeepsUserHookAndReplacesGatewayHookAtOldAddress(t *testing.T) {
	old := `{"hooks":{
	  "PreToolUse":[
	    {"matcher":"Bash","hooks":[{"type":"command","command":"mine.sh"}]},
	    {"hooks":[{"type":"http","url":"http://127.0.0.1:9999/_gateway/hooks/claude-code"}]},
	    {"matcher":"Edit","hooks":[{"type":"command","command":"mixed.sh"},{"type":"http","url":"http://10.0.0.5:1/_gateway/hooks/claude-code"}]}
	  ],
	  "Notification":[{"hooks":[{"type":"http","url":"http://127.0.0.1:9999/_gateway/hooks/claude-code"}]}],
	  "Stop":[{"hooks":[{"type":"command","command":"stop.sh"}]}]
	}}`
	doc, _ := mergeOK(t, old, settingsWith(nil))
	got := hookCmds(doc, "PreToolUse")
	want := []string{"mine.sh", "mixed.sh", "http://" + addr + "/_gateway/hooks/claude-code"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("PreToolUse hooks %v, want %v", got, want)
	}
	if got := hookCmds(doc, "Notification"); len(got) != 1 || strings.Contains(got[0], "9999") {
		t.Fatalf("old-address hook duplicated or kept: %v", got)
	}
	if got := hookCmds(doc, "Stop"); len(got) != 2 || got[0] != "stop.sh" {
		t.Fatalf("user hook not first in Stop: %v", got)
	}
}

func TestMergeOwnedKeyChangedByUserInstallWins(t *testing.T) {
	doc, _ := mergeOK(t, `{"env":{"ANTHROPIC_BASE_URL":"http://elsewhere"}}`, settingsWith(nil))
	if dig(doc, "env", "ANTHROPIC_BASE_URL") != base {
		t.Fatalf("user value won: %v", doc["env"])
	}
}

func TestMergeRemovesProxyVarsWhenOff(t *testing.T) {
	first, _, err := MergeSettings([]byte(`{"env":{"FOO":"1"}}`), settingsWith(netOn(false)))
	if err != nil {
		t.Fatal(err)
	}
	doc, _ := mergeOK(t, string(first), settingsWith(nil))
	for _, k := range ownedEnv {
		if k == HintHeadersKey {
			continue // written with or without network effects, so it stays
		}
		if dig(doc, "env", k) != nil {
			t.Fatalf("%s kept after network effects went off", k)
		}
	}
	if dig(doc, "env", "FOO") != "1" || dig(doc, "env", "ANTHROPIC_BASE_URL") != base {
		t.Fatalf("env %v", doc["env"])
	}
	if dig(doc, "env", HintHeadersKey) != "1" {
		t.Fatalf("%s is %v, want 1", HintHeadersKey, dig(doc, "env", HintHeadersKey))
	}
}

// The hint variable is written in both forms of the settings: with network effects and
// without. A printed document with network effects carries it too; without them the
// printed document has no env block, as before (spec 070 AC19).
func TestHintHeadersWritten(t *testing.T) {
	for name, doc := range map[string][]byte{
		"install without network": settingsWith(nil),
		"install with network":    settingsWith(netOn(true)),
		"printed with network":    SettingsDoc(addr, netOn(false)),
	} {
		var d struct {
			Env map[string]string `json:"env"`
		}
		if err := json.Unmarshal(doc, &d); err != nil {
			t.Fatal(err)
		}
		if d.Env[HintHeadersKey] != "1" {
			t.Errorf("%s: env %v lacks %s=1", name, d.Env, HintHeadersKey)
		}
	}
	var printed struct {
		Env map[string]string `json:"env"`
	}
	if err := json.Unmarshal(SettingsDoc(addr, nil), &printed); err != nil || printed.Env != nil {
		t.Fatalf("printed without network: env %v, err %v", printed.Env, err)
	}
}

// A file the released version wrote has no hint variable. Install adds it and changes
// nothing else: the decoded document is the old one plus that one value, and a second
// install changes nothing.
func TestMergeUpgradesReleasedFile(t *testing.T) {
	// The file the released version wrote: today's document without the hint variable,
	// plus the user's own keys.
	var released map[string]any
	if err := json.Unmarshal(settingsWith(netOn(true)), &released); err != nil {
		t.Fatal(err)
	}
	delete(released["env"].(map[string]any), HintHeadersKey)
	released["model"] = "x"
	released["env"].(map[string]any)["FOO"] = "bar"
	released["sandbox"].(map[string]any)["network"].(map[string]any)["allowAllUnixSockets"] = true
	old, err := encodeSettings(released)
	if err != nil {
		t.Fatal(err)
	}

	merged, _, err := MergeSettings(old, settingsWith(netOn(true)))
	if err != nil {
		t.Fatal(err)
	}
	var after map[string]any
	if err := json.Unmarshal(merged, &after); err != nil {
		t.Fatal(err)
	}
	if dig(after, "env", HintHeadersKey) != "1" {
		t.Fatalf("%s not added: %v", HintHeadersKey, after["env"])
	}
	delete(after["env"].(map[string]any), HintHeadersKey)
	if !jsonEqual(released, after) {
		t.Fatalf("more than the hint variable changed:\nbefore %v\nafter  %v", released, after)
	}
	again, reordered, err := MergeSettings(merged, settingsWith(netOn(true)))
	if err != nil || reordered || string(again) != string(merged) {
		t.Fatalf("second install changed the file (reordered %v, err %v)", reordered, err)
	}
}

// A user value for the hint variable is an owned value: install's wins, as for any owned key.
func TestMergeHintUserValueInstallWins(t *testing.T) {
	doc, _ := mergeOK(t, `{"env":{"CLAUDE_CODE_GATEWAY_HINT_HEADERS":"0"}}`, settingsWith(nil))
	if dig(doc, "env", HintHeadersKey) != "1" {
		t.Fatalf("user value won: %v", doc["env"])
	}
}

// OwnedSettings, the part the Plan diffs, shows the hint variable, so an upgrade's diff
// names it.
func TestOwnedSettingsShowsHint(t *testing.T) {
	var doc map[string]any
	if err := json.Unmarshal(OwnedSettings(settingsWith(nil)), &doc); err != nil {
		t.Fatal(err)
	}
	if dig(doc, "env", HintHeadersKey) != "1" {
		t.Fatalf("owned view lacks %s: %v", HintHeadersKey, doc)
	}
}

// HintAdvice names a gap in the hint variable and is silent on the gateway's own file.
func TestHintAdvice(t *testing.T) {
	cases := map[string]struct {
		data []byte
		want string
	}{
		"written":  {settingsWith(nil), ""},
		"missing":  {[]byte(`{"env":{"ANTHROPIC_BASE_URL":"` + base + `"}}`), "CLAUDE_CODE_GATEWAY_HINT_HEADERS is not set, the config gives 1"},
		"set to 0": {[]byte(`{"env":{"CLAUDE_CODE_GATEWAY_HINT_HEADERS":"0"}}`), "CLAUDE_CODE_GATEWAY_HINT_HEADERS is 0, the config gives 1"},
		"not JSON": {[]byte("{"), ""},
		"no env":   {[]byte(`{}`), "CLAUDE_CODE_GATEWAY_HINT_HEADERS is not set, the config gives 1"},
		"set to 1": {[]byte(`{"env":{"CLAUDE_CODE_GATEWAY_HINT_HEADERS":"1"}}`), ""},
	}
	for name, c := range cases {
		if got := HintAdvice(c.data); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

// A file without the hint variable is not a failure of CheckSettings: doctor reports the gap
// through HintAdvice. Any other difference still fails.
func TestCheckSettingsHintIsNotAFailure(t *testing.T) {
	good := InstallSettings(addr, base, nil)
	released := []byte(strings.Replace(string(good), `"CLAUDE_CODE_GATEWAY_HINT_HEADERS": "1"`, `"FOO": "bar"`, 1))
	if why := CheckSettings(released, good, addr, base); why != "" {
		t.Fatalf("a file without the hint variable fails: %s", why)
	}
	if HintAdvice(released) == "" {
		t.Fatal("the gap is not reported")
	}
	moved := []byte(strings.Replace(string(released), addr, "127.0.0.1:1", 1))
	if why := CheckSettings(moved, good, addr, base); why == "" {
		t.Fatal("another difference passes")
	}
}

func jsonEqual(a, b any) bool {
	x, _ := json.Marshal(a)
	y, _ := json.Marshal(b)
	return string(x) == string(y)
}

func TestMergeInvalidJSON(t *testing.T) {
	for _, old := range []string{"", "{", "[1]", "null", `{"a":1} x`} {
		if _, _, err := MergeSettings([]byte(old), settingsWith(nil)); err == nil {
			t.Errorf("%q: no error", old)
		}
	}
}

func TestMergeReordered(t *testing.T) {
	if _, reordered := mergeOK(t, `{"z":1,"a":2}`, settingsWith(nil)); !reordered {
		t.Fatal("unsorted file not reported")
	}
	canon, _, err := MergeSettings([]byte(`{"z":1,"a":2}`), settingsWith(nil))
	if err != nil {
		t.Fatal(err)
	}
	again, reordered, err := MergeSettings(canon, settingsWith(nil))
	if err != nil || reordered {
		t.Fatalf("an already canonical file: reordered %v, err %v", reordered, err)
	}
	if string(again) != string(canon) {
		t.Fatalf("merge is not stable:\n%s\n%s", canon, again)
	}
}

// A merged file with the user's keys passes the doctor's settings check.
func TestMergedSettingsWithUserKeysPassCheckSettings(t *testing.T) {
	want := settingsWith(netOn(true))
	old := `{"env":{"FOO":"bar"},"permissions":{"allow":["Bash(ls)"]},"sandbox":{"network":{"allowAllUnixSockets":true}},"hooks":{"Stop":[{"hooks":[{"type":"command","command":"x"}]}]}}`
	out, _, err := MergeSettings([]byte(old), want)
	if err != nil {
		t.Fatal(err)
	}
	if why := CheckSettings(out, want, addr, base); why != "" {
		t.Fatalf("%s\n%s", why, out)
	}
}
