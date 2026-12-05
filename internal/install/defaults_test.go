package install

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/config"
)

// TestStarterConfigMatchesDefaults parses the starter config install writes with the real
// loader and compares each address it sets with config.Defaults() (spec 052 AC7, research
// D7). A copy of a default that drifts from config.Defaults() fails here.
func TestStarterConfigMatchesDefaults(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, defaultConfig(false, dir), 0o600); err != nil {
		t.Fatal(err)
	}
	noEnv := func(string) (string, bool) { return "", false }
	got, _, err := config.Load(config.Options{Path: path, LookupEnv: noEnv})
	if err != nil {
		t.Fatalf("the starter config does not load: %v", err)
	}
	want := config.Defaults()
	pairs := []struct {
		key       string
		got, want string
	}{
		{"listen_addr", got.ListenAddr, want.ListenAddr},
		{"ui.listen_addr", got.UI.ListenAddr, want.UI.ListenAddr},
		{"effects.network.http_proxy_addr", got.Effects.Network.HTTPProxyAddr, want.Effects.Network.HTTPProxyAddr},
		{"effects.network.socks_proxy_addr", got.Effects.Network.SocksProxyAddr, want.Effects.Network.SocksProxyAddr},
	}
	for _, p := range pairs {
		if p.got != p.want {
			t.Errorf("%s: starter config has %q, config.Defaults() has %q", p.key, p.got, p.want)
		}
	}
}

// TestPreflightFollowsDefaults checks that preflight's ports and health URLs come from the
// same defaults as the starter config: every default listener port is probed, and each
// health URL is the default address of its listener (spec 052 AC7, research D7).
func TestPreflightFollowsDefaults(t *testing.T) {
	d := config.Defaults()
	for _, l := range config.Listeners(d) {
		if !slices.Contains(gatewayPorts, portOf(l.Addr)) {
			t.Errorf("%s = %s is not probed by preflight (gatewayPorts %v)", l.Key, l.Addr, gatewayPorts)
		}
	}
	if apiHealthURL != "http://"+d.ListenAddr+"/healthz" {
		t.Errorf("apiHealthURL %q is not the API's default address", apiHealthURL)
	}
	if uiHealthURL != "http://"+d.UI.ListenAddr+"/api/health" {
		t.Errorf("uiHealthURL %q is not the UI's default address", uiHealthURL)
	}
}
