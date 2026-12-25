package claudecode

import (
	"encoding/json"
	"testing"
)

// Spec 065 AC15: every document that carries the hooks lets them through a sandbox of the
// user's own, with the gateway's address and port alone, and only turns the sandbox on when
// asked to. Without the entry Claude Code's sandbox answers each hook with 403.
func TestSettings_AllowTheHooksThroughASandbox(t *testing.T) {
	on := &NetSettings{BaseURL: base, HTTPProxyAddr: "127.0.0.1:7198", HTTPProxyPort: 7198, SocksProxyPort: 7195, Sandbox: true}
	off := *on
	off.Sandbox = false
	const entry = `"network":{"allowedDomains":["` + addr + `"]`
	for name, c := range map[string]struct {
		doc  []byte
		want string
	}{
		"hooks alone":  {HookSnippet(addr), `{` + entry + `}}`},
		"network off":  {InstallSettings(addr, base, nil), `{` + entry + `}}`},
		"sandbox off":  {SettingsDoc(addr, &off), `{` + entry + `}}`},
		"sandbox on":   {SettingsDoc(addr, on), `{"enabled":true,` + entry + `,"httpProxyPort":7198,"socksProxyPort":7195}}`},
		"one launch's": {tagged(t, SettingsDoc(addr, &off)), `{` + entry + `}}`},
	} {
		var doc map[string]any
		if err := json.Unmarshal(c.doc, &doc); err != nil {
			t.Fatal(err)
		}
		if got, _ := json.Marshal(doc["sandbox"]); string(got) != c.want {
			t.Errorf("%s: sandbox %s, want %s", name, got, c.want)
		}
		if hosts := hookHosts(doc); len(hosts) != 1 || hosts[0] != allowed(doc)[0] {
			t.Errorf("%s: the hooks go to %v, allowed is %v", name, hosts, allowed(doc))
		}
	}
}

func tagged(t *testing.T, doc []byte) []byte {
	t.Helper()
	out, ok, err := TagSettings(doc, "launch-0123456789abcdef")
	if err != nil || !ok {
		t.Fatalf("not tagged: %v", err)
	}
	return out
}

func TestHookSnippet_NamesEveryPhase(t *testing.T) {
	var s struct {
		Hooks map[string]json.RawMessage `json:"hooks"`
	}
	if err := json.Unmarshal(HookSnippet("127.0.0.1:1"), &s); err != nil {
		t.Fatal(err)
	}
	if len(s.Hooks) != len(phases) {
		t.Errorf("got %d events, want %d", len(s.Hooks), len(phases))
	}
	for name := range phases {
		if _, ok := s.Hooks[name]; !ok {
			t.Errorf("event %s missing", name)
		}
	}
}
