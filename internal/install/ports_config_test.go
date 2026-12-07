package install

import (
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

// Spec 052 #6, AC15: preflight recognises its own gateway on moved ports: the holder of
// the configured API port is the service's main process.
func TestPortsOwnGatewayOnMovedPorts(t *testing.T) {
	f := newFake(t, "linux")
	f.write(".config/llm-gateway/config.yaml", "listen_addr: 127.0.0.1:7297\n")
	f.busy[7297] = "gateway (pid 4242)"
	f.svc.mainPID = 4242
	if code := f.install(InstallOptions{Check: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	containsFlat(t, f.out.String(), "7195, 7198, 7199 free on 127.0.0.1; 7297 held by the running gateway (pid 4242), reused")
}

// portsRow is the Ports row of the check output: its first line and the lines that wrap
// under it (a continuation line starts with spaces).
func portsRow(out string) string {
	i := strings.Index(out, "Ports ")
	if i < 0 {
		return ""
	}
	lines := strings.Split(out[i:], "\n")
	row := lines[0]
	for _, l := range lines[1:] {
		if !strings.HasPrefix(l, " ") {
			break
		}
		row += "\n" + l
	}
	return row
}

// Item 17 (spec AC22): when every probed port is the running gateway's, the row says it
// once, with the pid, and never calls a port free.
func TestPortsAllHeldByRunningGatewayWording(t *testing.T) {
	f := newFake(t, "linux")
	for _, p := range []int{7195, 7197, 7198, 7199} {
		f.busy[p] = "gateway (pid 4242)"
	}
	f.svc.mainPID = 4242
	if code := f.install(InstallOptions{Check: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	out := f.out.String()
	containsFlat(t, out, "7195, 7197, 7198, 7199 on 127.0.0.1: held by the running gateway (pid 4242), reused")
	if row := portsRow(out); strings.Contains(row, "free") {
		t.Errorf("Ports row calls a held port free:\n%s", row)
	}
}

// Item 17 (spec AC22): a mixed row lists the free ports and the held ports each once, and
// no port number appears in both parts.
func TestPortsMixedRowNeverCallsAPortFreeAndHeld(t *testing.T) {
	f := newFake(t, "linux")
	f.busy[7197] = "gateway (pid 4242)"
	f.svc.mainPID = 4242
	if code := f.install(InstallOptions{Check: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	out := f.out.String()
	containsFlat(t, out, "7195, 7198, 7199 free on 127.0.0.1; 7197 held by the running gateway (pid 4242), reused")
	row := portsRow(out)
	for _, p := range []string{"7195", "7197", "7198", "7199"} {
		if n := strings.Count(row, p); n != 1 {
			t.Errorf("port %s appears %d times in the Ports row:\n%s", p, n, row)
		}
	}
}

// Item 17 (spec AC22): a gateway credited by the identity check, with no pid, says so.
func TestPortsIdentityCreditedWording(t *testing.T) {
	f := newFake(t, "linux")
	for _, p := range []int{7195, 7197, 7198, 7199} {
		f.busy[p] = ""
	}
	f.identityErr = nil
	if code := f.install(InstallOptions{Check: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	containsFlat(t, f.out.String(), "7195, 7197, 7198, 7199 on 127.0.0.1: held by the running gateway (its identity answered), reused")
}
