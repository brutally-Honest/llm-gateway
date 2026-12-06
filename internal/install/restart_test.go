package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Spec 053 #15, ADR 0027: install acts on the service only for what the service reads.

func flat(cmds [][]string) string {
	var out []string
	for _, c := range cmds {
		out = append(out, strings.Join(c, " "))
	}
	return strings.Join(out, " | ")
}

const (
	sc = "systemctl --user "
	u  = "llm-gateway.service"
)

func TestSystemdStartCommandsFollowWhatChanged(t *testing.T) {
	e, p := goldenEnv("linux")
	for _, tc := range []struct {
		name            string
		why             restartWhy
		active, enabled string
		want            string
	}{
		{"unit changed, active", restartWhy{unit: true}, "active", "enabled", sc + "daemon-reload | " + sc + "enable " + u + " | " + sc + "restart " + u},
		{"unit new, not active", restartWhy{unit: true}, "inactive", "disabled", sc + "daemon-reload | " + sc + "enable " + u + " | " + sc + "start " + u},
		{"binary or config, active", restartWhy{inputs: true}, "active", "enabled", sc + "restart " + u},
		{"binary or config, not active", restartWhy{inputs: true}, "inactive", "enabled", sc + "start " + u},
		{"nothing, running", restartWhy{}, "active", "enabled", ""},
		{"nothing, not running", restartWhy{}, "inactive", "enabled", sc + "start " + u},
		{"not enabled, running, nothing", restartWhy{}, "active", "disabled", sc + "enable " + u},
		{"not enabled, binary changed", restartWhy{inputs: true}, "active", "disabled", sc + "enable " + u + " | " + sc + "restart " + u},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e.Run = &fakeRunner{answers: map[string]string{
				sc + "is-active": tc.active + "\n", sc + "is-enabled": tc.enabled + "\n",
			}}
			if got := flat((&systemd{env: e}).StartCommands(p, tc.why)); got != tc.want {
				t.Fatalf("got  %q\nwant %q", got, tc.want)
			}
		})
	}
}

func TestLaunchdStartCommandsFollowWhatChanged(t *testing.T) {
	_, p := goldenEnv("darwin")
	const tg = "gui/501/dev.llm-gateway"
	mk := "mkdir -p " + logDir(p)
	full := mk + " | launchctl enable " + tg + " | launchctl bootstrap gui/501 " + p.Home + "/Library/LaunchAgents/dev.llm-gateway.plist | launchctl kickstart " + tg
	for _, tc := range []struct {
		name                     string
		why                      restartWhy
		loaded, running, atLogin bool
		want                     string
	}{
		{"plist changed, running", restartWhy{unit: true}, true, true, true, mk + " | launchctl bootout " + tg + " | " + strings.TrimPrefix(full, mk+" | ")},
		{"plist new", restartWhy{unit: true}, false, false, false, full},
		{"binary or config, running", restartWhy{inputs: true}, true, true, true, mk + " | launchctl kickstart -k " + tg},
		{"nothing, running", restartWhy{}, true, true, true, ""},
		{"nothing, loaded, not running", restartWhy{}, true, false, true, mk + " | launchctl kickstart " + tg},
		{"nothing, not loaded", restartWhy{}, false, false, true, full},
		{"not enabled, running, nothing", restartWhy{}, true, true, false, "launchctl enable " + tg},
		{"not enabled, binary changed", restartWhy{inputs: true}, true, true, false, mk + " | launchctl enable " + tg + " | launchctl kickstart -k " + tg},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, _ := goldenEnv("darwin")
			dis := ""
			if !tc.atLogin {
				dis = `"dev.llm-gateway" => disabled`
			}
			r := &fakeRunner{answers: map[string]string{"launchctl print-disabled": dis}}
			e.Run = &fakeLaunchctl{fakeRunner: r, loaded: tc.loaded, running: tc.running}
			// A plist on disk makes the job "at login" unless launchd says it is disabled.
			e.Home = t.TempDir()
			pp := paths(e, testClientReal())
			l := &launchd{env: e}
			if err := os.MkdirAll(filepath.Dir(l.File(pp)), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(l.File(pp), []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			want := strings.ReplaceAll(tc.want, p.Home, e.Home)
			want = strings.ReplaceAll(want, logDir(p), logDir(pp))
			if got := flat(l.StartCommands(pp, tc.why)); got != want {
				t.Fatalf("got  %q\nwant %q", got, want)
			}
		})
	}
}

// realSystemd makes the fake machine's service the real systemd manager, answering the
// is-active and is-enabled probes, so the commands a reinstall runs are the real ones.
func realSystemd(f *fake, active, enabled string) {
	f.env.Service = &systemd{env: f.env}
	f.run.answers[sc+"is-active"] = active + "\n"
	f.run.answers[sc+"is-enabled"] = enabled + "\n"
	f.run.answers[sc+"show -p LoadState"] = "loaded\n"
}

// reinstalled installs once, then lets change edit the machine and installs again,
// returning the service commands the second run made and what it printed.
func reinstalled(t *testing.T, change func(f *fake)) (cmds []string, out string, f *fake) {
	t.Helper()
	f = newFake(t, "linux")
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("first install exit %d\n%s", code, f.out)
	}
	realSystemd(f, "active", "enabled")
	if change != nil {
		change(f)
	}
	f.run.outputs = nil
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("reinstall exit %d\n%s", code, f.out)
	}
	for _, o := range f.run.outputs {
		for _, verb := range []string{"daemon-reload", "enable", "restart", "start", "stop"} {
			if strings.HasPrefix(o, sc+verb) {
				cmds = append(cmds, o)
			}
		}
	}
	return cmds, f.out.String(), f
}

// AC4: nothing the service reads changed, and it is active and enabled: no service command.
func TestReinstallNothingChangedRunsNoServiceCommand(t *testing.T) {
	cmds, out, _ := reinstalled(t, nil)
	if len(cmds) != 0 {
		t.Fatalf("service commands ran: %v\n%s", cmds, out)
	}
	containsFlat(t, out, "running; nothing it reads changed, so it is not restarted")
	contains(t, out, "– binary")
	contains(t, out, "keep")
	lacks(t, out, "service  run")
}

// AC5: not active, nothing changed: only a start.
func TestReinstallNotActiveOnlyStarts(t *testing.T) {
	cmds, _, _ := reinstalled(t, func(f *fake) { realSystemd(f, "inactive", "enabled") })
	if flat2(cmds) != sc+"start "+u {
		t.Fatalf("got %v", cmds)
	}
}

func flat2(c []string) string { return strings.Join(c, " | ") }

// E3: the same bytes from another path are kept, not copied, and do not restart.
func TestReinstallIdenticalBinaryFromAnotherPathIsKept(t *testing.T) {
	cmds, out, _ := reinstalled(t, func(f *fake) {
		data, err := os.ReadFile(f.env.Exe)
		if err != nil {
			t.Fatal(err)
		}
		other := filepath.Join(t.TempDir(), "downloaded-gateway")
		if err := os.WriteFile(other, data, 0o700); err != nil {
			t.Fatal(err)
		}
		f.env.Exe = other
	})
	if len(cmds) != 0 {
		t.Fatalf("restarted for an identical binary: %v", cmds)
	}
	lacks(t, out, "copy")
	contains(t, out, "binary")
}

// AC6: a different binary restarts, without a daemon-reload.
func TestReinstallChangedBinaryRestartsWithoutReload(t *testing.T) {
	cmds, _, _ := reinstalled(t, func(f *fake) {
		if err := os.WriteFile(f.env.Exe, []byte("#!/bin/sh\necho newer\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	})
	if flat2(cmds) != sc+"restart "+u {
		t.Fatalf("got %v", cmds)
	}
}

// AC6: a changed config restarts; a changed unit reloads first.
func TestReinstallChangedConfigRestarts(t *testing.T) {
	cmds, _, _ := reinstalled(t, func(f *fake) {
		// install adds the missing capture.dir: the one way install changes a config's content
		f.write(".config/llm-gateway/config.yaml", "log_level: debug\n")
	})
	if flat2(cmds) != sc+"restart "+u {
		t.Fatalf("got %v", cmds)
	}
}

func TestReinstallChangedUnitReloadsBeforeRestart(t *testing.T) {
	cmds, _, _ := reinstalled(t, func(f *fake) {
		unit := (&systemd{env: f.env}).File(paths(f.env, testClient()))
		if err := os.WriteFile(unit, []byte("# "+managedMark+"\nold\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	if flat2(cmds) != sc+"daemon-reload | "+sc+"enable "+u+" | "+sc+"restart "+u {
		t.Fatalf("got %v", cmds)
	}
}

// E4: only the settings file changed: no restart.
func TestReinstallSettingsOnlyDoesNotRestart(t *testing.T) {
	cmds, out, _ := reinstalled(t, func(f *fake) {
		p := paths(f.env, testClient())
		if err := os.WriteFile(p.Settings, []byte("{}\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	if len(cmds) != 0 {
		t.Fatalf("restarted for a settings change: %v", cmds)
	}
	contains(t, out, "settings")
	contains(t, out, "update")
}

// E5: only the config's modes tightened: no restart.
func TestReinstallConfigModeOnlyDoesNotRestart(t *testing.T) {
	var cfg string
	cmds, out, _ := reinstalled(t, func(f *fake) {
		cfg = paths(f.env, testClient()).Config
		if err := os.Chmod(cfg, 0o644); err != nil {
			t.Fatal(err)
		}
	})
	if len(cmds) != 0 {
		t.Fatalf("restarted for a mode fix: %v", cmds)
	}
	contains(t, out, "update")
	if st, _ := os.Stat(cfg); st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode())
	}
}

// The service not enabled at login is enabled, and nothing else runs.
func TestReinstallNotEnabledOnlyEnables(t *testing.T) {
	cmds, _, _ := reinstalled(t, func(f *fake) { realSystemd(f, "active", "disabled") })
	if flat2(cmds) != sc+"enable "+u {
		t.Fatalf("got %v", cmds)
	}
}
