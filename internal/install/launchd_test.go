package install

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/identity"
)

// errEIO stands for `launchctl bootstrap` exiting 5 (Input/output error).
var errEIO = errors.New("exit status 5")

// fakeLaunchctl models the launchd job behind `launchctl`: bootout returns before the job
// is gone (it stays visible to `launchctl print` for goneAfter more prints), and bootstrap
// can fail with EIO a number of times first, as on the Mac (macos-v1.md B2).
type fakeLaunchctl struct {
	*fakeRunner
	loaded    bool
	running   bool
	goneAfter int  // prints that still show the job after a bootout
	neverGone bool // the job never goes away
	eio       int  // bootstraps that fail with EIO before one succeeds
	bootouts  int
}

func (l *fakeLaunchctl) Output(name string, args ...string) (string, error) {
	out, _ := l.fakeRunner.Output(name, args...) // recorded
	if name != "launchctl" || len(args) == 0 {
		return out, nil
	}
	switch args[0] {
	case "print":
		if len(args) > 1 && strings.Contains(args[1], "/"+launchdLabel) {
			if !l.loaded {
				return `Could not find service "dev.llm-gateway" in domain for user gui: 1000`, errors.New("exit status 113")
			}
			if l.bootouts > 0 && !l.neverGone {
				if l.goneAfter == 0 {
					l.loaded, l.running = false, false
					return `Could not find service "dev.llm-gateway" in domain for user gui: 1000`, errors.New("exit status 113")
				}
				l.goneAfter--
			}
			if l.running {
				return "state = running\n", nil
			}
			return "state = not running\n", nil
		}
		return "domain = gui/1000\n", nil
	case "bootout":
		if !l.loaded {
			return "Boot-out failed: 3: No such process", errors.New("exit status 3")
		}
		l.bootouts++
		l.running = false
	case "bootstrap":
		if l.loaded {
			return "Bootstrap failed: 5: Input/output error", errEIO
		}
		if l.eio > 0 {
			l.eio--
			return "Bootstrap failed: 5: Input/output error", errEIO
		}
		l.loaded, l.running, l.bootouts = true, true, 0
	case "kickstart":
		if !l.loaded {
			return `Could not find service "dev.llm-gateway"`, errors.New("exit status 113")
		}
		l.running = true
	}
	return out, nil
}

// launchdFake is a Mac whose service manager is the real launchd type over fakeLaunchctl.
func launchdFake(t *testing.T) (*fake, *fakeLaunchctl) {
	t.Helper()
	f := newFake(t, "darwin")
	lc := &fakeLaunchctl{fakeRunner: f.run}
	f.env.Run = lc
	f.env.Service = &launchd{env: f.env}
	return f, lc
}

// launchctlRan is every launchctl command run, in order, without the domain probe.
func launchctlRan(f *fake) []string {
	var out []string
	for _, o := range f.run.outputs {
		if strings.HasPrefix(o, "launchctl ") && o != "launchctl print gui/1000" && !strings.HasPrefix(o, "launchctl print-disabled") {
			out = append(out, o)
		}
	}
	return out
}

func (f *fake) plistPath() string {
	return filepath.Join(f.env.Home, "Library", "LaunchAgents", launchdLabel+".plist")
}

// B2, spec 053 AC4: a reinstall with the plist, binary and config unchanged leaves the
// running job alone; a changed binary restarts it with kickstart -k only.
func TestLaunchd_ReinstallUnchangedPlistKickstartsOnly(t *testing.T) {
	f, lc := launchdFake(t)
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("first install exit %d\n%s", code, f.out)
	}
	f.run.outputs = nil
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("reinstall exit %d\n%s", code, f.out)
	}
	for _, c := range launchctlRan(f) {
		if strings.HasPrefix(c, "launchctl bootout") || strings.HasPrefix(c, "launchctl bootstrap") ||
			strings.HasPrefix(c, "launchctl enable") || strings.HasPrefix(c, "launchctl kickstart") {
			t.Fatalf("launchctl command on a reinstall with nothing changed: %s", c)
		}
	}
	if err := os.WriteFile(f.env.Exe, []byte("#!/bin/sh\necho newer\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	f.run.outputs = nil
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("binary reinstall exit %d\n%s", code, f.out)
	}
	ran := strings.Join(launchctlRan(f), "\n")
	lacks(t, ran, "bootout")
	lacks(t, ran, "bootstrap")
	contains(t, ran, "launchctl kickstart -k gui/1000/dev.llm-gateway")
	if !lc.loaded || !lc.running {
		t.Fatalf("job loaded=%v running=%v after reinstall", lc.loaded, lc.running)
	}
}

// B2: a changed plist is booted out, the job is polled until launchd has removed it (the
// bootout returns before that), and only then bootstrapped.
func TestLaunchd_ChangedPlistWaitsForBootoutBeforeBootstrap(t *testing.T) {
	f, lc := launchdFake(t)
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("first install exit %d\n%s", code, f.out)
	}
	if err := os.WriteFile(f.plistPath(), []byte("<!-- "+managedMark+" -->\nold\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lc.goneAfter = 3
	f.run.outputs = nil
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("reinstall exit %d\n%s", code, f.out)
	}
	ran := launchctlRan(f)
	boot, gone, strap := -1, -1, -1
	for i, c := range ran {
		switch {
		case strings.HasPrefix(c, "launchctl bootout"):
			boot = i
		case strings.HasPrefix(c, "launchctl bootstrap") && strap < 0:
			strap = i
		}
	}
	// The print that found the job gone is the last print before the bootstrap.
	for i := strap - 1; i > boot; i-- {
		if strings.HasPrefix(ran[i], "launchctl print gui/1000/") {
			gone = i
			break
		}
	}
	prints := 0
	for _, c := range ran[boot+1 : strap] {
		if strings.HasPrefix(c, "launchctl print gui/1000/") {
			prints++
		}
	}
	if boot < 0 || strap < 0 || gone < 0 || prints != 4 {
		t.Fatalf("want bootout, 4 prints (3 still there, 1 gone), then bootstrap; ran:\n%s", strings.Join(ran, "\n"))
	}
	if strings.Count(strings.Join(ran, "\n"), "launchctl bootstrap") != 1 {
		t.Fatalf("bootstrap retried although the job was gone first:\n%s", strings.Join(ran, "\n"))
	}
	if !lc.loaded || !lc.running {
		t.Fatalf("job loaded=%v running=%v", lc.loaded, lc.running)
	}
}

// B2: bootstrap is retried on EIO with a backoff and then succeeds.
func TestLaunchd_BootstrapRetriesOnEIO(t *testing.T) {
	f, lc := launchdFake(t)
	lc.eio = 2
	var slept []time.Duration
	f.env.Sleep = func(d time.Duration) { slept = append(slept, d) }
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("install exit %d\n%s", code, f.out)
	}
	if len(slept) < 2 || slept[1] <= slept[0] {
		t.Fatalf("backoff sleeps %v, want growing waits between the retries", slept)
	}
	if n := strings.Count(strings.Join(launchctlRan(f), "\n"), "launchctl bootstrap"); n != 3 {
		t.Fatalf("bootstraps = %d, want 3 (2 EIO, then ok)", n)
	}
	if !lc.loaded || !lc.running {
		t.Fatalf("job loaded=%v running=%v", lc.loaded, lc.running)
	}
}

// B2: when bootstrap keeps failing, install says plainly that the gateway is not running
// and gives the exact command to run.
func TestLaunchd_BootstrapFailureSaysSoWithCommand(t *testing.T) {
	f, lc := launchdFake(t)
	lc.eio = 1000
	if code := f.install(InstallOptions{Yes: true}); code != ExitStopped {
		t.Fatalf("install exit %d, want %d\n%s", code, ExitStopped, f.out)
	}
	out := f.out.String()
	contains(t, out, "The gateway is not running")
	contains(t, out, "launchctl bootstrap gui/1000 "+f.plistPath())
}

// B2: a job that never leaves after bootout is waited for only so long, then reported
// with the command to run, and bootstrap is not tried over it.
func TestLaunchd_BootoutTimeoutIsBounded(t *testing.T) {
	f, lc := launchdFake(t)
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("first install exit %d\n%s", code, f.out)
	}
	if err := os.WriteFile(f.plistPath(), []byte("<!-- "+managedMark+" -->\nold\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lc.neverGone = true
	f.run.outputs = nil
	if code := f.install(InstallOptions{Yes: true}); code != ExitStopped {
		t.Fatalf("reinstall exit %d\n%s", code, f.out)
	}
	ran := strings.Join(launchctlRan(f), "\n")
	lacks(t, ran, "launchctl bootstrap")
	out := f.out.String()
	contains(t, out, "The gateway is not running")
	contains(t, out, "launchctl bootstrap gui/1000 "+f.plistPath())
}

// B3: doctor tells a launchd job that is not loaded, loaded but stopped, and running
// apart, each with its own exact command.
func TestDoctor_LaunchdServiceStates(t *testing.T) {
	f, lc := launchdFake(t)
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("install exit %d\n%s", code, f.out)
	}
	if r := results(f)["service"]; r.Level != Pass {
		t.Fatalf("running: %+v", r)
	}
	lc.running = false
	r := results(f)["service"]
	if r.Level != Fail || r.Detail != "loaded, not running" ||
		!strings.Contains(r.Fix, "launchctl kickstart -k gui/1000/dev.llm-gateway") {
		t.Fatalf("loaded, not running: %+v", r)
	}
	lc.loaded = false
	r = results(f)["service"]
	if r.Level != Fail || r.Detail != "installed, not loaded" ||
		!strings.Contains(r.Fix, "launchctl bootstrap gui/1000 "+f.plistPath()) || strings.Contains(r.Fix, "gateway install") {
		t.Fatalf("not loaded: %+v", r)
	}
}

// B3: the same three states on systemd.
func TestDoctor_SystemdServiceStates(t *testing.T) {
	f := installed(t)
	f.env.Service = &systemd{env: f.env}
	set := func(load, active string) {
		f.run.answers["systemctl --user show -p LoadState --value llm-gateway.service"] = load + "\n"
		f.run.answers["systemctl --user is-active llm-gateway.service"] = active + "\n"
		f.run.answers["systemctl --user is-enabled llm-gateway.service"] = "enabled\n"
	}
	set("loaded", "active")
	if r := results(f)["service"]; r.Level != Pass {
		t.Fatalf("running: %+v", r)
	}
	set("loaded", "inactive")
	r := results(f)["service"]
	if r.Level != Fail || r.Detail != "loaded, not running" ||
		!strings.Contains(r.Fix, "systemctl --user restart llm-gateway.service") {
		t.Fatalf("loaded, not running: %+v", r)
	}
	set("not-found", "inactive")
	r = results(f)["service"]
	if r.Level != Fail || r.Detail != "installed, not loaded" ||
		!strings.Contains(r.Fix, "systemctl --user daemon-reload && systemctl --user enable --now llm-gateway.service") {
		t.Fatalf("not loaded: %+v", r)
	}
}

// Spec 056 AC10-AC12: doctor's identity fix for a gateway that does not answer, or answers
// with the wrong token, fits the launchd job's state: bootstrap after a bootout (enable
// first when the job is disabled), kickstart -k for a loaded job, gateway install when the
// plist is gone. The service check gives the same load command.
func TestDoctor_LaunchdIdentityFixFollowsJobState(t *testing.T) {
	f, lc := launchdFake(t)
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("install exit %d\n%s", code, f.out)
	}
	bootstrap := "launchctl bootstrap gui/1000 " + f.plistPath()
	kickstart := "launchctl kickstart -k gui/1000/dev.llm-gateway"

	// launchctl bootout: launchd no longer knows the job.
	if _, err := lc.Output("launchctl", "bootout", "gui/1000/dev.llm-gateway"); err != nil {
		t.Fatal(err)
	}
	f.identityErr = identity.NotAnswering
	r := results(f)
	if fix := r["identity"].Fix; fix != "start the gateway: run "+bootstrap {
		t.Fatalf("not loaded: identity fix %q, want the bootstrap command", fix)
	}
	if !strings.Contains(r["service"].Fix, bootstrap) {
		t.Fatalf("not loaded: service fix %q", r["service"].Fix)
	}
	f.identityErr = identity.WrongAnswer
	if fix := results(f)["identity"].Fix; !strings.Contains(fix, "started by hand") || !strings.Contains(fix, bootstrap) || strings.Contains(fix, "kickstart") {
		t.Fatalf("not loaded, wrong answer: identity fix %q", fix)
	}

	// Disabled as well: bootstrap alone would be refused (E8).
	f.run.answers["launchctl print-disabled"] = "disabled services = {\n\t\"dev.llm-gateway\" => disabled\n}\n"
	enable := "launchctl enable gui/1000/dev.llm-gateway && " + bootstrap
	f.identityErr = identity.NotAnswering
	r = results(f)
	if fix := r["identity"].Fix; fix != "start the gateway: run "+enable {
		t.Fatalf("disabled: identity fix %q, want %q", fix, "start the gateway: run "+enable)
	}
	if !strings.Contains(r["service"].Fix, enable) {
		t.Fatalf("disabled: service fix %q", r["service"].Fix)
	}
	delete(f.run.answers, "launchctl print-disabled")

	// Loaded again, then stopped: kickstart -k, never bootstrap.
	if _, err := lc.Output("launchctl", "bootstrap", "gui/1000", f.plistPath()); err != nil {
		t.Fatal(err)
	}
	lc.running = false
	if fix := results(f)["identity"].Fix; fix != "start the gateway: "+kickstart {
		t.Fatalf("loaded, not running: identity fix %q", fix)
	}
	f.identityErr = identity.WrongAnswer
	if fix := results(f)["identity"].Fix; fix != "restart the gateway ("+kickstart+"); it writes a fresh private token" {
		t.Fatalf("loaded, wrong answer: identity fix %q", fix)
	}

	// The plist is gone.
	if err := os.Remove(f.plistPath()); err != nil {
		t.Fatal(err)
	}
	f.identityErr = identity.NotAnswering
	if fix := results(f)["identity"].Fix; fix != "start the gateway: run gateway install" {
		t.Fatalf("no plist: identity fix %q", fix)
	}
}
