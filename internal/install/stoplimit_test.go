package install

import (
	"fmt"
	"strings"
	"testing"
)

// installedWithShutdown installs on linux with shutdown_timeout set in the config first.
func installedWithShutdown(t *testing.T, timeout string) *fake {
	t.Helper()
	f := newFake(t, "linux")
	f.write(".config/llm-gateway/config.yaml", "shutdown_timeout: "+timeout+"\n")
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("install exit %d\n%s", code, f.out)
	}
	return f
}

// macInstalledWithShutdown installs on a Mac with shutdown_timeout set first.
func macInstalledWithShutdown(t *testing.T, timeout string) *fake {
	t.Helper()
	f, _ := launchdFake(t)
	f.write(".config/llm-gateway/config.yaml", "shutdown_timeout: "+timeout+"\n")
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("install exit %d\n%s", code, f.out)
	}
	return f
}

// Spec 052 AC1, E1: the stop limit written into the unit and the plist follows
// shutdown_timeout: max(30, ceil(2 x t) + 15).
func TestInstallStopLimitFollowsShutdownTimeout(t *testing.T) {
	cases := []struct {
		timeout string
		want    int
	}{{"20s", 55}, {"10s", 35}, {"1s", 30}, {"7.3s", 30}, {"12.6s", 41}}
	for _, c := range cases {
		unit := installedWithShutdown(t, c.timeout).read(".config/systemd/user/llm-gateway.service")
		if want := fmt.Sprintf("\nTimeoutStopSec=%d\n", c.want); !strings.Contains(unit, want) {
			t.Errorf("%s: unit lacks %q:\n%s", c.timeout, want, unit)
		}
		plist := macInstalledWithShutdown(t, c.timeout).read("Library/LaunchAgents/dev.llm-gateway.plist")
		if want := fmt.Sprintf("<key>ExitTimeOut</key><integer>%d</integer>", c.want); !strings.Contains(plist, want) {
			t.Errorf("%s: plist lacks %q:\n%s", c.timeout, want, plist)
		}
	}
}

// Spec 052 AC2, E2: doctor warns, naming the fix, when the installed limit is below what
// the config needs or cannot be read.
func TestDoctorStopLimit(t *testing.T) {
	f := installed(t)
	if r := results(f)["stop-limit"]; r.Level != Pass {
		t.Fatalf("fresh install: %+v", r)
	}
	// shutdown_timeout raised after install: the unit's 35 s is no longer enough.
	f.write(".config/llm-gateway/config.yaml", "shutdown_timeout: 20s\n")
	r := results(f)["stop-limit"]
	if r.Level != Warn || r.Fix != "run gateway install" || !strings.Contains(r.Detail, "35 s") || !strings.Contains(r.Detail, "55 s") {
		t.Fatalf("low limit: %+v", r)
	}
	// Reinstalling clears it.
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("reinstall exit %d\n%s", code, f.out)
	}
	if r := results(f)["stop-limit"]; r.Level != Pass {
		t.Fatalf("after reinstall: %+v", r)
	}
	// A hand-edited unit with no readable limit.
	f.write(".config/systemd/user/llm-gateway.service", "[Service]\nExecStart=x\n")
	r = results(f)["stop-limit"]
	if r.Level != Warn || r.Fix != "run gateway install" || !strings.Contains(r.Detail, "could not read") {
		t.Fatalf("unreadable: %+v", r)
	}
}

// A reinstall waits for the old job as long as its stop limit allows, not a fixed 35 s: the
// loaded job still runs under the old plist's ExitTimeOut (55 s here), also after
// shutdown_timeout is lowered, and the old plist is already overwritten when Start runs.
func TestLaunchdReinstallWaitsForOldStopLimit(t *testing.T) {
	f, lc := launchdFake(t)
	f.write(".config/llm-gateway/config.yaml", "shutdown_timeout: 20s\n")
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("install exit %d\n%s", code, f.out)
	}
	f.write(".config/llm-gateway/config.yaml", "shutdown_timeout: 10s\n")
	lc.goneAfter = 200 // 200 polls of 200 ms: the old job leaves after 40 s
	f.out.Reset()
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("reinstall exit %d\n%s", code, f.out)
	}
	if got := f.read("Library/LaunchAgents/dev.llm-gateway.plist"); !strings.Contains(got, "<integer>35</integer>") {
		t.Fatalf("plist not rewritten with 35:\n%s", got)
	}
}

// Spec 052 AC2 on macOS: doctor reads ExitTimeOut from the plist.
func TestDoctorStopLimitLaunchd(t *testing.T) {
	f := macInstalledWithShutdown(t, "10s")
	if r := results(f)["stop-limit"]; r.Level != Pass {
		t.Fatalf("fresh install: %+v", r)
	}
	f.write(".config/llm-gateway/config.yaml", "shutdown_timeout: 20s\n")
	r := results(f)["stop-limit"]
	if r.Level != Warn || r.Fix != "run gateway install" || !strings.Contains(r.Detail, "35 s") || !strings.Contains(r.Detail, "55 s") {
		t.Fatalf("low limit: %+v", r)
	}
	f.write("Library/LaunchAgents/dev.llm-gateway.plist", "<plist/>\n")
	if r := results(f)["stop-limit"]; r.Level != Warn || !strings.Contains(r.Detail, "could not read") {
		t.Fatalf("unreadable: %+v", r)
	}
}
