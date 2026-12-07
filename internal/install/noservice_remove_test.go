package install

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const unitRel = ".config/systemd/user/llm-gateway.service"

func (f *fake) exists(rel string) bool {
	_, err := os.Stat(filepath.Join(f.env.Home, rel))
	return err == nil
}

// installedService is a machine where install made the service.
func installedService(t *testing.T) *fake {
	t.Helper()
	f := newFake(t, "linux")
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("install exit %d\n%s", code, f.out)
	}
	f.run.outputs = nil
	return f
}

// spec 053 #13 AC1: --no-service over a service install stops, disables and removes the
// service, lists that in the Plan and the summary, and writes the state without it.
func TestNoServiceRemovesTheInstalledService(t *testing.T) {
	f := installedService(t)
	if code := f.install(InstallOptions{Yes: true, NoService: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	out := f.out.String()
	containsFlat(t, out, "service run fake-svc stop")
	containsFlat(t, out, "service remove ~/.config/systemd/user/llm-gateway.service")
	containsFlat(t, out, "service removed ~/.config/systemd/user/llm-gateway.service")
	if !strings.Contains(strings.Join(f.run.outputs, "|"), "fake-svc stop") {
		t.Fatalf("stop command not run: %v", f.run.outputs)
	}
	if f.exists(unitRel) {
		t.Fatal("unit still on disk")
	}
	st := f.state()
	if st.Service != nil {
		t.Fatalf("state still has the service: %+v", st.Service)
	}
	if slices.ContainsFunc(st.Files, func(s string) bool { return strings.HasSuffix(s, "llm-gateway.service") }) {
		t.Fatalf("state files list the unit: %v", st.Files)
	}
	contains(t, out, "Start the gateway (it won't start at login):")
}

// AC2: a user's own unit that install replaced is put back and its prior state restored.
func TestNoServiceRestoresTheUsersOwnUnit(t *testing.T) {
	f := installOverHandUnit(t, true, true)
	f.run.outputs = nil
	if code := f.install(InstallOptions{Yes: true, NoService: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	if f.read(unitRel) != handUnit {
		t.Fatal("hand-made unit not put back")
	}
	ran := strings.Join(f.run.outputs, "|")
	stop := strings.Index(ran, "fake-svc stop")
	restore := strings.Index(ran, "systemctl --user enable --now llm-gateway.service")
	if stop < 0 || restore < stop {
		t.Fatalf("ran %q", ran)
	}
	if f.state().Service != nil || f.state().Backups[filepath.Join(f.env.Home, unitRel)] != "" {
		t.Fatalf("state keeps the service or its backup: %+v", f.state())
	}
	if f.exists(unitRel + ".bak") {
		t.Fatal("backup left behind")
	}
}

// E1: run from a session routed through the gateway, install asks first, even with
// --yes; "no" changes nothing; no terminal counts as no.
func TestNoServiceAsksWhenRouted(t *testing.T) {
	routed := func(t *testing.T) *fake {
		f := installedService(t)
		f.setEnv("ANTHROPIC_BASE_URL", "http://127.0.0.1:7197/anthropic")
		return f
	}
	f := routed(t)
	before := f.snapshot()
	f.answer("n")
	if code := f.install(InstallOptions{Yes: true, NoService: true}); code != ExitStopped {
		t.Fatalf("no: exit %d\n%s", code, f.out)
	}
	contains(t, f.out.String(), "Stop the service anyway? [y/N]")
	contains(t, f.out.String(), "Stopped. Nothing was changed.")
	if !maps.Equal(before, f.snapshot()) || len(f.actions()) > 0 {
		t.Fatalf("changed something after no: %v", f.actions())
	}

	f = routed(t)
	f.answer("y")
	if code := f.install(InstallOptions{Yes: true, NoService: true}); code != ExitOK {
		t.Fatalf("yes: exit %d\n%s", code, f.out)
	}
	if f.exists(unitRel) {
		t.Fatal("unit kept after yes")
	}

	f = routed(t)
	f.env.Interactive = false
	if code := f.install(InstallOptions{Yes: true, NoService: true}); code != ExitStopped {
		t.Fatalf("no terminal: exit %d\n%s", code, f.out)
	}
	if !f.exists(unitRel) {
		t.Fatal("unit removed with no terminal")
	}

	// Not routed, or no service to stop: no question.
	n := installedService(t)
	n.install(InstallOptions{Yes: true, NoService: true})
	lacks(t, n.out.String(), "Stop the service anyway?")
}

// E2: the unit is already gone: no run or remove row, the state still drops it.
func TestNoServiceUnitAlreadyGone(t *testing.T) {
	f := installedService(t)
	if err := os.Remove(filepath.Join(f.env.Home, unitRel)); err != nil {
		t.Fatal(err)
	}
	if code := f.install(InstallOptions{Yes: true, NoService: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	lacks(t, f.out.String(), "fake-svc stop")
	lacks(t, f.out.String(), "remove ")
	if len(f.actions()) > 0 {
		t.Fatalf("ran %v", f.actions())
	}
	if f.state().Service != nil {
		t.Fatal("state keeps the service")
	}
}

// The dry run lists the commands and the removal and changes nothing.
func TestNoServiceDryRunListsRemoval(t *testing.T) {
	f := installedService(t)
	before := f.snapshot()
	if code := f.install(InstallOptions{DryRun: true, NoService: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	out := f.out.String()
	contains(t, out, "== commands\n   fake-svc stop")
	contains(t, out, "== ~/.config/systemd/user/llm-gateway.service (service): removed")
	if !maps.Equal(before, f.snapshot()) || len(f.actions()) > 0 {
		t.Fatal("dry run changed something")
	}
}

// #14 AC3: the dry run prints the hand-start command the real run prints, also with no
// service manager at all.
func TestDryRunPrintsHandStart(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true, NoService: true})
	real := f.out.String()
	g := newFake(t, "linux")
	g.install(InstallOptions{DryRun: true, NoService: true})
	dry := g.out.String()
	for _, want := range []string{"Do by hand", "! Start the gateway (it won't start at login):", "      ~/.local/bin/gateway -config ~/.config/llm-gateway/config.yaml"} {
		contains(t, real, want)
		contains(t, dry, want)
	}
	n := newFake(t, "linux")
	n.svc.ok = false
	n.install(InstallOptions{DryRun: true, NoService: true})
	contains(t, n.out.String(), "Start the gateway (it won't start at login):")
}
