package install

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/config"
)

// A listener off loopback is never probed, even when the loader let it through.
func TestListenerProbesSkipNonLoopback(t *testing.T) {
	cfg := config.Defaults()
	cfg.Effects.Network.HTTPProxyAddr = "0.0.0.0:7298"
	for _, q := range listenerProbes(cfg) {
		if q.host == "0.0.0.0" {
			t.Errorf("probed %v", q)
		}
	}
}

// portsCheck runs install --check with the given config file (empty: none) and the given
// ports busy, and returns the fake and its output.
func portsCheck(t *testing.T, cfg string, busy ...int) (*fake, string) {
	t.Helper()
	f := newFake(t, "linux")
	if cfg != "" {
		f.write(".config/llm-gateway/config.yaml", cfg)
	}
	for _, p := range busy {
		f.busy[p] = "nginx (pid 42)"
	}
	f.install(InstallOptions{Check: true})
	return f, f.out.String()
}

var defaultProbes = []string{"127.0.0.1:7195", "127.0.0.1:7197", "127.0.0.1:7198", "127.0.0.1:7199"}

const movedProxy = "effects:\n  network:\n    http_proxy_addr: 127.0.0.1:7298\n"

// Spec 052 AC8: a moved listener is probed at its new address; the old one is no longer
// checked, so a busy 7198 does not stop the install.
func TestPortsFollowMovedListener(t *testing.T) {
	f, out := portsCheck(t, movedProxy, 7198)
	containsFlat(t, out, "7195, 7197, 7199, 7298 free on")
	lacks(t, out, "7198")
	if !slices.Contains(f.probed, "127.0.0.1:7298") || slices.Contains(f.probed, "127.0.0.1:7198") {
		t.Errorf("probed %v", f.probed)
	}
}

// Spec 052 AC8: the moved address busy is named.
func TestPortsMovedListenerBusyNamed(t *testing.T) {
	_, out := portsCheck(t, movedProxy, 7298)
	contains(t, out, "7298 held by nginx (pid 42)")
}

// Spec 052 E9: no config yet, the defaults are probed, and 7196 never is.
func TestPortsNoConfigProbesDefaults(t *testing.T) {
	f, out := portsCheck(t, "")
	containsFlat(t, out, "7195, 7197, 7198, 7199 free on")
	if !slices.Equal(f.probed, defaultProbes) {
		t.Errorf("probed %v, want %v", f.probed, defaultProbes)
	}
}

// Spec 052 E10: a config that cannot be read probes the defaults, and the config error is
// reported once, by the plan.
func TestPortsInvalidConfigProbesDefaults(t *testing.T) {
	f := newFake(t, "linux")
	f.write(".config/llm-gateway/config.yaml", "listen_addr: [not a string\n")
	f.install(InstallOptions{Yes: true})
	out := f.out.String()
	if !slices.Equal(f.probed, defaultProbes) {
		t.Errorf("probed %v, want %v", f.probed, defaultProbes)
	}
	if n := strings.Count(out, "is not valid"); n != 1 {
		t.Errorf("config error reported %d times\n%s", n, out)
	}
	containsFlat(t, out, "7195, 7197, 7198, 7199 free on")
}

// Spec 052 #6: with capture off only the API listens, so only its port is probed.
func TestPortsCaptureOffProbesAPIOnly(t *testing.T) {
	f, out := portsCheck(t, "capture:\n  enabled: false\n", 7198, 7199)
	containsFlat(t, out, "7197 free on")
	if want := []string{"127.0.0.1:7197"}; !slices.Equal(f.probed, want) {
		t.Errorf("probed %v, want %v", f.probed, want)
	}
}

// Spec 052 #6: a listener on another loopback host is probed on that host.
func TestPortsProbeConfiguredHost(t *testing.T) {
	f, out := portsCheck(t, "effects:\n  network:\n    http_proxy_addr: \"[::1]:7298\"\n")
	if !slices.Contains(f.probed, "[::1]:7298") {
		t.Errorf("probed %v", f.probed)
	}
	contains(t, out, "[::1]:7298")
}

// Spec 052 #6: preflight recognises its own gateway on moved ports through the configured
// API address.
func TestPortsOwnGatewayOnMovedPorts(t *testing.T) {
	f := newFake(t, "linux")
	f.write(".config/llm-gateway/config.yaml", "listen_addr: 127.0.0.1:7297\n")
	f.busy[7297] = unknownHolder
	f.env.Fetch = func(url string) (string, error) {
		if url == "http://127.0.0.1:7297/healthz" {
			return realAPIBody(t, nil), nil
		}
		return "", os.ErrDeadlineExceeded
	}
	if code := f.install(InstallOptions{Check: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	containsFlat(t, f.out.String(), "7297 held by the running gateway")
}
