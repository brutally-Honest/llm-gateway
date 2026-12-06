package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/config"
)

func runText(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out bytes.Buffer
	code := run(context.Background(), deps{args: args, lookupEnv: func(string) (string, bool) { return "", false }, stdout: &out})
	return code, out.String()
}

// gateway help and each command's --help print text for a person (spec 023 AC28).
func TestHelpTexts(t *testing.T) {
	code, out := runText(t, "help")
	if code != exitOK || !strings.Contains(out, "gateway install [flags]") || !strings.Contains(out, "gateway doctor [--json]") {
		t.Fatalf("help: %d\n%s", code, out)
	}
	for cmd, want := range map[string]string{
		"install":   "--install-deps  answer yes to every offer",
		"uninstall": "--purge  also delete the config folder (~/.config/llm-gateway) and the data folder",
		"doctor":    "--json  print the checks as one JSON document",
	} {
		for _, flag := range []string{"--help", "-h"} {
			code, out := runText(t, cmd, flag)
			if code != exitOK || !strings.Contains(out, want) || !strings.Contains(out, "Usage: gateway "+cmd) {
				t.Fatalf("%s %s: %d\n%s", cmd, flag, code, out)
			}
		}
	}
}

func TestInstallBadFlag(t *testing.T) {
	code, out := runText(t, "install", "--nope")
	if code != 2 || !strings.Contains(out, "Usage: gateway install") {
		t.Fatalf("%d\n%s", code, out)
	}
	code, _ = runText(t, "doctor", "extra")
	if code != 2 {
		t.Fatalf("positional argument: %d", code)
	}
}

// The real client's settings pass its own check, and the sandbox goes in only when both
// the config and preflight allow it.
func TestClaudeClientSettings(t *testing.T) {
	c := claudeClient()
	cfg := config.Defaults()
	if why := c.CheckSettings(c.Settings(cfg, true), c.Settings(cfg, true), cfg); why != "" {
		t.Fatal(why)
	}
	if bytes.Contains(c.Settings(cfg, true), []byte(`"sandbox"`)) {
		t.Fatal("sandbox with effects.network.sandbox false")
	}
	cfg.Effects.Network.Sandbox = true
	if !bytes.Contains(c.Settings(cfg, true), []byte(`"sandbox"`)) || bytes.Contains(c.Settings(cfg, false), []byte(`"sandbox"`)) {
		t.Fatal("sandbox not gated on preflight")
	}
}

// Spec 052 AC6, E8: the real client's check compares the file with what the current config
// gives, as JSON values: a file written before the proxy moved, or before network effects
// or capture went off, fails; the same content reordered or re-indented passes.
func TestClaudeClientSettingsStale(t *testing.T) {
	c := claudeClient()
	on := config.Defaults()
	on.Effects.Network.Enabled = true
	if !config.ProxiesServed(on) {
		t.Fatal("test config serves no proxy")
	}
	written := c.Settings(on, true) // what install wrote
	check := func(cfg config.Config, data []byte) string { return c.CheckSettings(data, c.Settings(cfg, true), cfg) }
	if why := check(on, written); why != "" {
		t.Fatalf("freshly installed: %s", why)
	}
	var doc map[string]any
	if err := json.Unmarshal(written, &doc); err != nil {
		t.Fatal(err)
	}
	compact, _ := json.Marshal(doc) // keys sorted, no whitespace
	tabbed, _ := json.MarshalIndent(doc, "", "\t")
	for _, data := range [][]byte{compact, tabbed} {
		if why := check(on, data); why != "" {
			t.Errorf("reordered or re-indented: %s", why)
		}
	}
	moved := on
	moved.Effects.Network.HTTPProxyAddr = "127.0.0.1:7298"
	if why := check(moved, written); !strings.HasPrefix(why, "HTTPS_PROXY is http://127.0.0.1:7198") {
		t.Errorf("proxy moved: %q", why)
	}
	off := on
	off.Effects.Network.Enabled = false
	if why := check(off, written); !strings.Contains(why, "the config gives none") {
		t.Errorf("network disabled: %q", why)
	}
	noCapture := on
	noCapture.Capture.Enabled = false
	if why := check(noCapture, written); !strings.Contains(why, "the config gives none") {
		t.Errorf("capture off: %q", why)
	}
}

// The config the installer loads ignores this shell's GATEWAY_* overrides: the service
// never sees them.
func TestInstallConfigIgnoresEnvOverrides(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("listen_addr: 127.0.0.1:8197\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := func(k string) (string, bool) {
		switch k {
		case "GATEWAY_LISTEN_ADDR":
			return "127.0.0.1:9", true
		case "HOME":
			return dir, true
		case "XDG_DATA_HOME":
			return filepath.Join(dir, "shell-xdg"), true // the shell's, never the service's
		}
		return "", false
	}
	cfg, err := loadInstallConfig(env)(path)
	// capture.dir stays unset: the installer resolves it from the service (spec 052 #3).
	if err != nil || cfg.ListenAddr != "127.0.0.1:8197" || cfg.Capture.Dir != "" {
		t.Fatalf("%v %+v", err, cfg.Capture)
	}
	if err := os.WriteFile(path, []byte("listen_addr: nope\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadInstallConfig(env)(path); err == nil || !strings.Contains(err.Error(), "listen_addr") {
		t.Fatalf("bad config: %v", err)
	}
}
