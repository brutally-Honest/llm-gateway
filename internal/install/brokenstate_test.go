package install

import (
	"maps"
	"os"
	"path/filepath"
	"testing"
	"time"
)

const brokenState = ".config/llm-gateway/install-state.json"

func brokenCopies(t *testing.T, f *fake) []string {
	t.Helper()
	m, err := filepath.Glob(filepath.Join(f.env.Home, brokenState+".broken-*"))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// An unreadable state file is moved aside, the state rebuilt, and a later uninstall
// removes what install made (spec 052 AC11).
func TestInstallMovesBrokenStateAside(t *testing.T) {
	f := newFake(t, "linux")
	f.env.Now = func() time.Time { return time.Date(2026, 12, 5, 7, 8, 9, 0, time.UTC) }
	// What a normal install then uninstall leaves (the config and binary are kept).
	f.install(InstallOptions{Yes: true})
	f.uninstall(UninstallOptions{Yes: true})
	before := f.snapshot()
	f.install(InstallOptions{Yes: true})
	const junk = "{not json"
	f.write(brokenState, junk)
	if err := os.Chmod(filepath.Join(f.env.Home, brokenState), 0o644); err != nil {
		t.Fatal(err)
	}

	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	contains(t, f.out.String(), "install-state.json.broken-20261205T070809Z")
	moved := brokenCopies(t, f)
	if len(moved) != 1 {
		t.Fatalf("broken copies: %v", moved)
	}
	if b, _ := os.ReadFile(moved[0]); string(b) != junk {
		t.Fatalf("moved copy changed: %q", b)
	}
	if st, _ := os.Stat(moved[0]); st.Mode().Perm() != 0o600 {
		t.Fatalf("moved copy mode %v", st.Mode().Perm())
	}
	st := f.state() // valid JSON again
	if len(st.Files) == 0 || st.Service == nil || st.Shell == nil {
		t.Fatalf("rebuilt state does not own what install wrote: %+v", st)
	}
	if code := f.uninstall(UninstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("uninstall exit %d\n%s", code, f.out)
	}
	after := f.snapshot()
	delete(after, brokenState+".broken-20261205T070809Z")
	if !maps.Equal(before, after) {
		t.Fatalf("before %v\nafter %v", keys(before), keys(after))
	}
}

// The state file is 0600 on a plain fresh install too.
func TestInstallStateFileIs0600(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	st, err := os.Stat(filepath.Join(f.env.Home, brokenState))
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("state mode %v", st.Mode().Perm())
	}
}

// Dry run and --check say the file will be moved and do not move it (AC11).
func TestBrokenStateDryRunAndCheckDoNotMove(t *testing.T) {
	for _, o := range []InstallOptions{{DryRun: true}, {Check: true}} {
		f := newFake(t, "linux")
		f.write(brokenState, "{not json")
		before := f.snapshot()
		if code := f.install(o); code != ExitOK {
			t.Fatalf("%+v exit %d\n%s", o, code, f.out)
		}
		containsFlat(t, f.out.String(), "moves it aside")
		contains(t, f.out.String(), "install-state.json.broken-")
		if !maps.Equal(before, f.snapshot()) {
			t.Fatalf("%+v wrote something", o)
		}
	}
}

// Doctor's fix describes exactly what install does (AC11).
func TestDoctorBrokenStateFixText(t *testing.T) {
	f := newFake(t, "linux")
	f.write(brokenState, "{not json")
	f.out.Reset()
	Doctor(f.env, testClient(), DoctorOptions{})
	containsFlat(t, f.out.String(), "run gateway install: it moves the broken file aside and rebuilds it")
}

// Uninstall still refuses on a broken state file and names the fix (E13).
func TestUninstallBrokenStateRefusesAndNamesFix(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	f.write(brokenState, "{not json")
	before := f.snapshot()
	if code := f.uninstall(UninstallOptions{Yes: true}); code != ExitStopped {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	contains(t, f.out.String(), "cannot read")
	contains(t, f.out.String(), "gateway install")
	contains(t, f.out.String(), "moves the broken file aside and rebuilds it")
	if !maps.Equal(before, f.snapshot()) {
		t.Fatal("uninstall changed something")
	}
}
