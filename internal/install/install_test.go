package install

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/config"
)

// Each required dependency missing stops the install before any gateway file is
// written, once its offer (if any) is declined (spec AC2).
func TestRequiredMissingStopsNothingWritten(t *testing.T) {
	cases := map[string]func(f *fake){
		"platform":        func(f *fake) { f.env.GOARCH = "386" },
		"client":          func(f *fake) { delete(f.path, "claude") },
		"service-manager": func(f *fake) { f.svc.ok = false },
		"ports":           func(f *fake) { f.busy[7197] = "nginx (pid 42)" },
	}
	for id, breakIt := range cases {
		t.Run(id, func(t *testing.T) {
			f := newFake(t, "linux")
			breakIt(f)
			f.answer("n", "n", "n")
			before := f.snapshot()
			if code := f.install(InstallOptions{}); code != ExitStopped {
				t.Fatalf("exit %d, want %d\n%s", code, ExitStopped, f.out)
			}
			contains(t, f.out.String(), "Stopped:")
			containsFlat(t, f.out.String(), "Nothing was written.")
			if after := f.snapshot(); !maps.Equal(before, after) {
				t.Fatalf("files changed: %v → %v", keys(before), keys(after))
			}
			if a := f.actions(); len(a) > 0 {
				t.Fatalf("ran %v", a)
			}
			if id == "ports" {
				contains(t, f.out.String(), "7197 held by nginx (pid 42)")
			}
		})
	}
}

// Each optional dependency missing lets the install go on, with the feature it serves
// reported off (spec AC3).
func TestOptionalMissingContinuesFeatureOff(t *testing.T) {
	cases := map[string]struct {
		breakIt func(f *fake)
		off     string
		cause   string // the Preflight row that says why, which the Off line does not repeat
	}{
		"git":      {func(f *fake) { delete(f.path, "git") }, "file diffs from git: git not found", "– git optional not found"},
		"bwrap":    {func(f *fake) { delete(f.path, "bwrap") }, "network effects, sandbox part: off", "– bwrap optional not found"},
		"socat":    {func(f *fake) { delete(f.path, "socat") }, "network effects, sandbox part: off", "– socat optional not found"},
		"docker":   {func(f *fake) { delete(f.path, "docker") }, "observability stack: Docker not found", "– docker optional not found"},
		"shell":    {func(f *fake) { f.setEnv("SHELL", "/usr/bin/fish") }, "claude function: fish is not zsh or bash", "– Shell optional fish"},
		"apparmor": {func(f *fake) { f.restrictUserns() }, "network effects, sandbox part: off", "– AppArmor (bwrap) optional unprivileged user namespaces restricted"},
	}
	for id, c := range cases {
		t.Run(id, func(t *testing.T) {
			f := newFake(t, "linux")
			c.breakIt(f)
			f.answer("n", "n", "n")
			if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
				t.Fatalf("exit %d\n%s", code, f.out)
			}
			containsFlat(t, f.out.String(), c.off)
			containsFlat(t, f.out.String(), c.cause)
			if id == "shell" { // no shell file edited, so no new terminal is needed
				lacks(t, f.out.String(), "Open a new terminal")
			} else {
				contains(t, f.out.String(), "Open a new terminal, then run claude.")
			}
		})
	}
}

func (f *fake) restrictUserns() {
	f.t.Helper()
	p := filepath.Join(f.t.TempDir(), "restrict")
	if err := os.WriteFile(p, []byte("1\n"), 0o600); err != nil {
		f.t.Fatal(err)
	}
	f.env.AppArmorRestrict = p
}

var shownCmd = regexp.MustCompile(`would run:\n    (.+)\n`)

// "y" runs exactly the command shown, then checks the dependency again (spec AC4).
func TestOfferYesRunsShownCommandAndRechecks(t *testing.T) {
	f := newFake(t, "linux")
	delete(f.path, "git")
	f.answer("y", "forever", "y")
	if code := f.install(InstallOptions{}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	m := shownCmd.FindStringSubmatch(f.out.String())
	if m == nil {
		t.Fatalf("no command shown:\n%s", f.out)
	}
	if m[1] != "sudo apt-get install -y git" || len(f.run.shells) != 1 || f.run.shells[0] != m[1] {
		t.Fatalf("shown %q, ran %v", m[1], f.run.shells)
	}
	contains(t, f.out.String(), "git now found")
	lacks(t, f.out.String(), "file diffs from git")
}

// "N" goes on for an optional dependency and stops for a required one (spec AC4).
func TestOfferNoOptionalContinuesRequiredStops(t *testing.T) {
	f := newFake(t, "linux")
	delete(f.path, "socat")
	f.answer("n", "forever", "y")
	if code := f.install(InstallOptions{}); code != ExitOK {
		t.Fatalf("optional: exit %d\n%s", code, f.out)
	}
	f = newFake(t, "linux")
	delete(f.path, "claude")
	f.answer("n")
	if code := f.install(InstallOptions{}); code != ExitStopped {
		t.Fatalf("required: exit %d\n%s", code, f.out)
	}
	if len(f.run.shells) != 0 {
		t.Fatalf("ran %v", f.run.shells)
	}
}

// --install-deps runs every offer without asking; --yes alone runs none (spec AC5).
func TestInstallDepsRunsAllYesRunsNone(t *testing.T) {
	missing := func(f *fake) {
		for _, c := range []string{"git", "bwrap", "socat", "claude"} {
			delete(f.path, c)
		}
	}
	f := newFake(t, "linux")
	missing(f)
	f.env.In = strings.NewReader("") // nothing to answer with: it must not ask
	if code := f.install(InstallOptions{InstallDeps: true, Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	want := []string{"curl -fsSL https://claude.ai/install.sh | bash", "sudo apt-get install -y git",
		"sudo apt-get install -y bubblewrap", "sudo apt-get install -y socat"}
	if strings.Join(f.run.shells, "|") != strings.Join(want, "|") {
		t.Fatalf("ran %q, want %q", f.run.shells, want)
	}
	contains(t, f.out.String(), "Logging in stays with you")

	f = newFake(t, "linux")
	delete(f.path, "git")
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	if len(f.run.shells) != 0 {
		t.Fatalf("--yes ran %v", f.run.shells)
	}
}

// sudo appears only inside a shown package-manager command: never in another command,
// a file install writes, or a command shown as root (spec AC5).
func TestSudoOnlyInShownPackageCommand(t *testing.T) {
	f := newFake(t, "linux")
	delete(f.path, "git")
	if code := f.install(InstallOptions{InstallDeps: true, Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	for _, o := range f.run.outputs {
		if strings.Contains(o, "sudo") {
			t.Fatalf("sudo in %q", o)
		}
	}
	for _, s := range f.run.shells {
		if !strings.HasPrefix(s, "sudo apt-get install -y ") {
			t.Fatalf("sudo outside a package command: %q", s)
		}
	}
	for rel := range f.snapshot() {
		if strings.Contains(f.read(rel), "sudo") && !strings.HasSuffix(rel, "gateway") {
			t.Fatalf("sudo in %s", rel)
		}
	}
	for line := range strings.SplitSeq(f.out.String(), "\n") {
		if strings.Contains(line, "sudo") && !strings.Contains(line, "sudo apt-get install -y git") {
			t.Fatalf("sudo in output line %q", line)
		}
	}

	r := newFake(t, "linux")
	r.env.Root = true
	delete(r.path, "git")
	r.install(InstallOptions{InstallDeps: true, Yes: true})
	if len(r.run.shells) != 1 || r.run.shells[0] != "apt-get install -y git" {
		t.Fatalf("as root ran %v", r.run.shells)
	}
}

func TestPackageManagerPerOS(t *testing.T) {
	cases := []struct {
		osRelease, cmd, want string
	}{
		{"ID=fedora\n", "dnf", "sudo dnf install -y git"},
		{"ID=arch\n", "pacman", "sudo pacman -S --needed --noconfirm git"},
		{"ID=linuxmint\nID_LIKE=\"ubuntu debian\"\n", "apt-get", "sudo apt-get install -y git"},
	}
	for _, c := range cases {
		f := newFake(t, "linux")
		delete(f.path, "apt-get")
		f.path[c.cmd] = true
		if err := os.WriteFile(f.env.OSRelease, []byte(c.osRelease), 0o600); err != nil {
			t.Fatal(err)
		}
		delete(f.path, "git")
		f.install(InstallOptions{InstallDeps: true, Yes: true})
		if len(f.run.shells) != 1 || f.run.shells[0] != c.want {
			t.Fatalf("%s: ran %v, want %q", c.cmd, f.run.shells, c.want)
		}
	}
	m := newFake(t, "darwin")
	delete(m.path, "git")
	m.install(InstallOptions{InstallDeps: true, Yes: true})
	if len(m.run.shells) != 1 || m.run.shells[0] != "brew install git" {
		t.Fatalf("darwin ran %v", m.run.shells)
	}
}

// No package manager: manual steps for each missing item, nothing run, no package
// manager installed (spec AC7).
func TestNoPackageManagerPrintsManualSteps(t *testing.T) {
	f := newFake(t, "darwin")
	delete(f.path, "brew")
	delete(f.path, "git")
	if code := f.install(InstallOptions{InstallDeps: true, Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	if len(f.run.shells) != 0 {
		t.Fatalf("ran %v", f.run.shells)
	}
	contains(t, f.out.String(), "Do by hand\n")
	containsFlat(t, f.out.String(), "install Homebrew (https://brew.sh), then `brew install git`; the installer never installs a package manager")

	// curl is no longer a dependency, so the linux case uses an optional package (socat):
	// a missing optional item gets manual steps and the install goes on.
	l := newFake(t, "linux")
	delete(l.path, "apt-get")
	delete(l.path, "socat")
	if code := l.install(InstallOptions{InstallDeps: true, Yes: true}); code != ExitOK {
		t.Fatalf("linux exit %d\n%s", code, l.out)
	}
	containsFlat(t, l.out.String(), "install the `socat` package with your distribution's package manager")
}

// --check and --dry-run write nothing and run nothing (spec AC9, AC10).
func TestCheckAndDryRunWriteAndRunNothing(t *testing.T) {
	for _, o := range []InstallOptions{{Check: true}, {DryRun: true}, {DryRun: true, InstallDeps: true, Yes: true}} {
		f := newFake(t, "linux")
		delete(f.path, "git")
		f.write(".zshrc", "claude() {\n  echo mine\n}\n")
		before := f.snapshot()
		if code := f.install(o); code != ExitOK {
			t.Fatalf("%+v: exit %d\n%s", o, code, f.out)
		}
		if after := f.snapshot(); !maps.Equal(before, after) {
			t.Fatalf("%+v: files changed", o)
		}
		if a := f.actions(); len(a) > 0 {
			t.Fatalf("%+v: ran %v", o, a)
		}
		lacks(t, f.out.String(), "Run it now?")
		if o.Check {
			// B10 (spec 024 AC7): install.sh adds where the archive went.
			contains(t, f.out.String(), "Ready to install. Nothing was installed.\n")
		}
		if o.DryRun {
			out := f.out.String()
			contains(t, out, "Dry run: nothing is written or run.")
			contains(t, out, "config.yaml (config): new file")
			contains(t, out, "   listen_addr: 127.0.0.1:7197")
			contains(t, out, "+# >>> llm-gateway >>>")
			contains(t, out, "-  echo mine")
			contains(t, out, "   fake-svc start")
		}
	}
}

// Installing twice gives byte-identical files; the second run says nothing changed and
// still restarts the service (spec AC17, research D20).
func TestInstallTwiceIdentical(t *testing.T) {
	f := newFake(t, "linux")
	f.write(".zshrc", "export A=1\n")
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	first := f.snapshot()
	f.run.outputs = nil
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("second exit %d\n%s", code, f.out)
	}
	if second := f.snapshot(); !maps.Equal(first, second) {
		t.Fatalf("second install changed files:\n%v\n%v", first, second)
	}
	out := f.out.String()
	containsFlat(t, out, "Version 1.2.3 (unchanged)")
	containsFlat(t, out, "settings unchanged")
	containsFlat(t, out, "shell unchanged")
	// Nothing the service reads changed and it runs: no service command (spec 053 AC4).
	if strings.Contains(strings.Join(f.run.outputs, "|"), "fake-svc") {
		t.Fatalf("service touched on a reinstall with nothing changed: %v", f.run.outputs)
	}
	if n := strings.Count(f.read(".zshrc"), markBegin); n != 1 {
		t.Fatalf("%d marker blocks", n)
	}
}

// An upgrade keeps an edited config and the data, and says what changed.
func TestUpgradeKeepsConfigAndData(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	cfg := f.read(".config/llm-gateway/config.yaml") + "log_level: debug\n"
	f.write(".config/llm-gateway/config.yaml", cfg)
	f.write(".local/share/llm-gateway/store.db", "data")
	f.env.Version = "1.3.0"
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	if f.read(".config/llm-gateway/config.yaml") != cfg || f.read(".local/share/llm-gateway/store.db") != "data" {
		t.Fatal("config or data changed")
	}
	containsFlat(t, f.out.String(), "Version 1.3.0 (was 1.2.3)")
	containsFlat(t, f.out.String(), "state updated")
}

// summarySection is the Installed section that closes an install's output (it took the
// facts of the old Summary section, spec 053 F): from its heading to the end.
func summarySection(t *testing.T, out string) string {
	t.Helper()
	_, rest, ok := strings.Cut(out, "\nInstalled\n")
	if !ok {
		t.Fatalf("no Installed heading:\n%s", out)
	}
	return rest
}

// AC21: the Installed section always has a Version row first: the version alone on a fresh install,
// "(unchanged)" on a same-version run, "(was …)" on an upgrade. No Upgrade row, no arrow.
func TestSummaryVersionRow(t *testing.T) {
	check := func(t *testing.T, out, want string) {
		t.Helper()
		sec := summarySection(t, out)
		first, _, _ := strings.Cut(sec, "\n")
		if squash(first) != "Version "+want {
			t.Fatalf("first Installed row = %q, want Version %q:\n%s", first, want, out)
		}
		lacks(t, out, "Upgrade")
		lacks(t, sec, "→")
	}

	t.Run("fresh", func(t *testing.T) {
		f := newFake(t, "linux")
		if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
			t.Fatalf("exit %d\n%s", code, f.out)
		}
		check(t, f.out.String(), "1.2.3")
	})

	t.Run("same version", func(t *testing.T) {
		f := newFake(t, "linux")
		f.install(InstallOptions{Yes: true})
		if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
			t.Fatalf("exit %d\n%s", code, f.out)
		}
		check(t, f.out.String(), "1.2.3 (unchanged)")
	})

	t.Run("upgrade", func(t *testing.T) {
		f := newFake(t, "linux")
		f.install(InstallOptions{Yes: true})
		f.env.Version = "1.2.4"
		if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
			t.Fatalf("exit %d\n%s", code, f.out)
		}
		check(t, f.out.String(), "1.2.4 (was 1.2.3)")
	})

	// 053 F2: a tag-style version (make dist VERSION=v1.2.3) shows with no leading v, as
	// install.sh prints it, in the banner and the box; v1.2.3 and 1.2.3 are the same version.
	t.Run("leading v", func(t *testing.T) {
		f := newFake(t, "linux")
		f.env.Version = "v1.2.3"
		if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
			t.Fatalf("exit %d\n%s", code, f.out)
		}
		contains(t, f.out.String(), "llm-gateway installer · 1.2.3\n")
		check(t, f.out.String(), "1.2.3")
		f.env.Version = "1.2.3"
		f.install(InstallOptions{Yes: true})
		check(t, f.out.String(), "1.2.3 (unchanged)")
		f.env.Version = "v1.2.4"
		f.install(InstallOptions{Yes: true})
		check(t, f.out.String(), "1.2.4 (was 1.2.3)")
		lacks(t, f.out.String(), "v1.2")
	})

	t.Run("unknown old version", func(t *testing.T) {
		f := newFake(t, "linux")
		f.install(InstallOptions{Yes: true})
		var st map[string]any
		if err := json.Unmarshal([]byte(f.read(brokenState)), &st); err != nil {
			t.Fatal(err)
		}
		st["version"] = ""
		data, err := json.Marshal(st)
		if err != nil {
			t.Fatal(err)
		}
		f.write(brokenState, string(data))
		f.env.Version = "1.2.4"
		if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
			t.Fatalf("exit %d\n%s", code, f.out)
		}
		check(t, f.out.String(), "1.2.4 (was unknown)")
	})
}

// Uninstall removes exactly what install added: everything but the kept config and
// binary is as it was (spec AC19).
func TestUninstallRemovesExactlyWhatInstallAdded(t *testing.T) {
	for _, rc := range []string{"export A=1\n", "export A=1\n# llm-gateway: mine\nclaude() {\n  echo mine\n}\nalias x=y\n", ""} {
		f := newFake(t, "linux")
		if rc != "" {
			f.write(".zshrc", rc)
		}
		before := f.snapshot()
		if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
			t.Fatalf("exit %d\n%s", code, f.out)
		}
		if code := f.uninstall(UninstallOptions{Yes: true}); code != ExitOK {
			t.Fatalf("uninstall exit %d\n%s", code, f.out)
		}
		after := f.snapshot()
		delete(after, ".config/llm-gateway/config.yaml")
		delete(after, ".local/bin/gateway")
		if !maps.Equal(before, after) {
			t.Fatalf("rc %q: before %v, after %v", rc, keys(before), keys(after))
		}
		if !strings.Contains(strings.Join(f.run.outputs, "|"), "fake-svc stop") {
			t.Fatal("service not stopped")
		}
		contains(t, f.out.String(), "captured data")
	}
}

// Uninstall puts the replaced function back where the block was, keeping edits made to
// the file since (spec E7).
func TestUninstallKeepsLaterEdits(t *testing.T) {
	f := newFake(t, "linux")
	f.write(".zshrc", "export A=1\nclaude() {\n  echo mine\n}\n")
	f.install(InstallOptions{Yes: true})
	f.write(".zshrc", f.read(".zshrc")+"export B=2\n")
	f.uninstall(UninstallOptions{Yes: true})
	if got, want := f.read(".zshrc"), "export A=1\nclaude() {\n  echo mine\n}\nexport B=2\n"; got != want {
		t.Fatalf("zshrc:\n%s\nwant:\n%s", got, want)
	}
	if _, err := os.Stat(filepath.Join(f.env.Home, ".zshrc.bak")); err == nil {
		containsFlat(t, f.out.String(), "it differs from today's file, so it was kept")
	}
}

// --purge asks once more, naming the data size, and deletes config and data.
func TestUninstallPurge(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	f.write(".local/share/llm-gateway/gateway.db", strings.Repeat("x", 2048))
	f.answer("y", "n")
	f.uninstall(UninstallOptions{Purge: true})
	containsFlat(t, f.out.String(), "Purge deletes 2.0 KiB of captured data")
	if _, err := os.Stat(filepath.Join(f.env.Home, ".local/share/llm-gateway/gateway.db")); err != nil {
		t.Fatal("data deleted after no")
	}
	f.install(InstallOptions{Yes: true})
	f.answer("y", "y")
	f.uninstall(UninstallOptions{Purge: true})
	for _, rel := range []string{".local/share/llm-gateway", ".config/llm-gateway"} {
		if _, err := os.Stat(filepath.Join(f.env.Home, rel)); err == nil {
			t.Fatalf("%s kept after purge", rel)
		}
	}
}

// --purge deletes the config folder, the folder capture.dir names and the state folder
// holding the startup-error and run records; none of them is listed as kept.
func TestUninstallPurgeListsWhatItKeeps(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	custom := filepath.Join(f.env.Home, "mydata")
	f.write("mydata/gateway.db", "gone")
	f.write(".local/share/llm-gateway/gateway.db", "keep me: not what the config names")
	rec := f.write(".local/state/llm-gateway/startup-error.json", "{}")
	runs := f.write(".local/state/llm-gateway/uncaptured-runs", "1700000000\n")
	f.env.LoadConfig = func(string) (config.Config, error) {
		cfg := config.Defaults()
		cfg.Capture.Dir = custom
		return cfg, nil
	}
	f.uninstall(UninstallOptions{Purge: true, Yes: true})
	out := f.out.String()
	// Spec 053 AC12: the state folder holds only gateway files, so purge deletes it with
	// the records in it and lists none of them as kept.
	lacks(t, keepSection(out), "startup-error.json")
	lacks(t, keepSection(out), "uncaptured-runs")
	contains(t, out, "Deleted ~/.config/llm-gateway and ~/mydata and ~/.local/state/llm-gateway.")
	for _, path := range []string{rec, runs} {
		if _, err := os.Stat(path); err == nil {
			t.Fatalf("%s kept by --purge", path)
		}
	}
	if _, err := os.Stat(filepath.Join(f.env.Home, ".local/share/llm-gateway/gateway.db")); err != nil {
		t.Fatalf("the data folder the config does not name was deleted: %v", err)
	}
	if _, err := os.Stat(filepath.Join(custom, "gateway.db")); err == nil {
		t.Fatal("the folder capture.dir names kept after purge")
	}
}

// A settings file the user made lives in the config folder, which --purge deletes: it is
// named on the deleted line, not listed as kept. Without --purge, or when purge is
// declined, it is still listed as kept.
func TestUninstallPurgeNamesUnownedSettingsAsDeleted(t *testing.T) {
	setup := func() *fake {
		f := newFake(t, "linux")
		f.install(InstallOptions{Yes: true})
		f.uninstall(UninstallOptions{Yes: true})
		f.write(".config/llm-gateway/claude-settings.json", `{"mine":true}`)
		f.write(".local/share/llm-gateway/gateway.db", "x")
		return f
	}
	const keepLine = "~/.config/llm-gateway/claude-settings.json (not made by install)"

	f := setup()
	f.uninstall(UninstallOptions{Purge: true, Yes: true})
	out := f.out.String()
	lacks(t, out, keepLine)
	containsFlat(t, out, "purge ~/.config/llm-gateway and ~/.local/share/llm-gateway (including your own claude-settings.json)")
	containsFlat(t, out, "Deleted ~/.config/llm-gateway and ~/.local/share/llm-gateway (including your own claude-settings.json).")
	if _, err := os.Stat(filepath.Join(f.env.Home, ".config/llm-gateway/claude-settings.json")); err == nil {
		t.Fatal("settings file kept after purge")
	}

	f = setup()
	f.uninstall(UninstallOptions{Yes: true})
	contains(t, f.out.String(), keepLine)

	f = setup()
	f.answer("y", "n")
	f.uninstall(UninstallOptions{Purge: true})
	out = f.out.String()
	contains(t, out, "Keeping the config and the data.")
	contains(t, out, keepLine)
	if _, err := os.Stat(filepath.Join(f.env.Home, ".config/llm-gateway/claude-settings.json")); err != nil {
		t.Fatalf("settings file deleted although purge was declined: %v", err)
	}
}

// A capture.dir inside the default data folder is deleted by --purge, so it is not
// listed as kept.
func TestUninstallPurgeDoesNotListCaptureDirInsideDataFolder(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	inside := filepath.Join(f.env.Home, ".local/share/llm-gateway/captures")
	f.write(".local/share/llm-gateway/captures/gateway.db", "gone")
	f.env.LoadConfig = func(string) (config.Config, error) {
		cfg := config.Defaults()
		cfg.Capture.Dir = inside
		return cfg, nil
	}
	f.uninstall(UninstallOptions{Purge: true, Yes: true})
	lacks(t, f.out.String(), "~/.local/share/llm-gateway/captures (capture.dir")
	if _, err := os.Stat(filepath.Join(inside, "gateway.db")); err == nil {
		t.Fatal("capture.dir inside the data folder kept after purge")
	}
}

func TestWithin(t *testing.T) {
	cases := []struct {
		name, dir, root string
		want            bool
	}{
		{"equal", "/a/llm-gateway", "/a/llm-gateway", true},
		{"equal with trailing slash", "/a/llm-gateway/", "/a/llm-gateway", true},
		{"child", "/a/llm-gateway/captures", "/a/llm-gateway", true},
		{"sibling with shared prefix", "/a/llm-gateway-2", "/a/llm-gateway", false},
		{"parent", "/a", "/a/llm-gateway", false},
		{"unrelated", "/b/captures", "/a/llm-gateway", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := within(c.dir, c.root); got != c.want {
				t.Fatalf("within(%q, %q) = %v, want %v", c.dir, c.root, got, c.want)
			}
		})
	}
}

// On macOS --purge also lists the service logs as kept.
func TestUninstallPurgeKeepsMacLogs(t *testing.T) {
	f, _ := launchdFake(t)
	f.install(InstallOptions{Yes: true})
	f.write("Library/Logs/llm-gateway/gateway.log", "x")
	f.uninstall(UninstallOptions{Purge: true, Yes: true})
	contains(t, f.out.String(), "~/Library/Logs/llm-gateway (the service logs)")
	if _, err := os.Stat(filepath.Join(f.env.Home, "Library/Logs/llm-gateway/gateway.log")); err != nil {
		t.Fatal("logs deleted by --purge")
	}
}

// A hand-written function is detected, shown and replaced only on yes, with a .bak;
// on no it is kept and no block is added, so there are never two (spec AC16).
func TestHandWrittenFunction(t *testing.T) {
	const mine = "# llm-gateway: load the gateway settings only when it answers\nclaude() {\n  echo mine\n}\n"
	f := newFake(t, "linux")
	f.write(".zshrc", "export A=1\n"+mine)
	f.answer("forever", "y", "y")
	if code := f.install(InstallOptions{}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	contains(t, f.out.String(), "Found a hand-written claude function in ~/.zshrc (line 2).")
	contains(t, f.out.String(), "  │   echo mine")
	rc := f.read(".zshrc")
	if strings.Contains(rc, "echo mine") || strings.Count(rc, "claude() {") != 1 {
		t.Fatalf("zshrc:\n%s", rc)
	}
	if f.read(".zshrc.bak") != "export A=1\n"+mine {
		t.Fatal("no .bak of the original")
	}

	n := newFake(t, "linux")
	n.write(".zshrc", mine)
	n.answer("forever", "n", "y")
	if code := n.install(InstallOptions{}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, n.out)
	}
	if n.read(".zshrc") != mine {
		t.Fatal("zshrc changed after no")
	}
	contains(t, n.out.String(), "managed claude function: you kept your own")
}

// A function in another shell's file is reported, not edited (spec E3).
func TestFunctionInOtherShellReported(t *testing.T) {
	f := newFake(t, "linux")
	f.write(".bashrc", "claude() {\n  echo bash\n}\n")
	f.install(InstallOptions{Yes: true})
	containsFlat(t, f.out.String(), "Also found a claude function in ~/.bashrc (another shell's file): left as it is.")
	if f.read(".bashrc") != "claude() {\n  echo bash\n}\n" {
		t.Fatal(".bashrc edited")
	}
}

// A unit not made by install is shown and replaced with a .bak on yes (spec AC16).
func TestHandMadeUnitReplaced(t *testing.T) {
	f := newFake(t, "linux")
	unit := "[Service]\nExecStart=/opt/gateway\n"
	f.write(".config/systemd/user/llm-gateway.service", unit)
	f.answer("forever", "y", "y")
	if code := f.install(InstallOptions{}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	contains(t, f.out.String(), "Found a systemd service file not made by install")
	if f.read(".config/systemd/user/llm-gateway.service.bak") != unit {
		t.Fatal("no .bak of the hand-made unit")
	}
	contains(t, f.read(".config/systemd/user/llm-gateway.service"), managedMark)
	f.uninstall(UninstallOptions{Yes: true})
	if f.read(".config/systemd/user/llm-gateway.service") != unit {
		t.Fatal("hand-made unit not put back")
	}
}

// An unsupported shell gets the lines printed with the file they belong in (AC15).
func TestUnsupportedShellPrintsLines(t *testing.T) {
	f := newFake(t, "linux")
	f.setEnv("SHELL", "/usr/bin/fish")
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	out := f.out.String()
	containsFlat(t, out, "! Add these lines to ~/.config/fish/config.fish")
	contains(t, out, "      "+markBegin)
	for _, rc := range []string{".zshrc", ".bashrc", ".bash_profile"} {
		if _, err := os.Stat(filepath.Join(f.env.Home, rc)); err == nil {
			t.Fatalf("%s written", rc)
		}
	}
}

// --no-service does everything but the service, and says it won't start at login (AC8);
// with no service manager install offers it.
func TestNoServicePath(t *testing.T) {
	f := newFake(t, "linux")
	if code := f.install(InstallOptions{Yes: true, NoService: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	if a := f.actions(); len(a) > 0 {
		t.Fatalf("ran %v", a)
	}
	if _, err := os.Stat(filepath.Join(f.env.Home, ".config/systemd/user/llm-gateway.service")); err == nil {
		t.Fatal("unit written")
	}
	contains(t, f.out.String(), "! Start the gateway (it won't start at login):")
	contains(t, f.out.String(), "      ~/.local/bin/gateway -config ~/.config/llm-gateway/config.yaml")

	n := newFake(t, "linux")
	n.svc.ok = false
	n.answer("y", "forever", "y")
	if code := n.install(InstallOptions{}); code != ExitOK {
		t.Fatalf("offered no-service: exit %d\n%s", code, n.out)
	}
	contains(t, n.out.String(), "no systemd user session (common in containers, WSL and minimal distros)")
	contains(t, n.out.String(), "Continue without the service (--no-service)?")
}

// Without a terminal, Proceed is not taken as yes (research D14).
func TestNoTerminalNeedsYes(t *testing.T) {
	f := newFake(t, "linux")
	f.env.Interactive = false
	before := f.snapshot()
	if code := f.install(InstallOptions{}); code != ExitStopped {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	contains(t, f.out.String(), "run again with --yes")
	if !maps.Equal(before, f.snapshot()) {
		t.Fatal("files written")
	}
}

// An existing config is never overwritten (only capture.dir is added, spec 052 AC4),
// and the settings come from it.
func TestExistingConfigKept(t *testing.T) {
	f := newFake(t, "linux")
	cfg := "listen_addr: 127.0.0.1:8197\n"
	f.write(".config/llm-gateway/config.yaml", cfg)
	f.install(InstallOptions{Yes: true})
	want := cfg + "\n# Where captures are stored, written by `gateway install` (docs/install.md).\n" +
		"capture:\n  dir: \"" + filepath.Join(f.env.Home, ".local/share/llm-gateway") + "\"\n"
	if got := f.read(".config/llm-gateway/config.yaml"); got != want {
		t.Fatalf("config:\n%s\nwant:\n%s", got, want)
	}
	contains(t, f.read(".config/llm-gateway/claude-settings.json"), "127.0.0.1:8197")
	contains(t, f.read(".zshrc"), "probe -url http://127.0.0.1:8197 ")
}

// The sandbox goes in the settings only when its prerequisites passed (AC13).
func TestSandboxOnlyWithPrerequisites(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	contains(t, f.read(".config/llm-gateway/claude-settings.json"), `"sandbox": true`)
	contains(t, f.read(".config/llm-gateway/config.yaml"), "sandbox: true")

	n := newFake(t, "linux")
	delete(n.path, "socat")
	n.install(InstallOptions{Yes: true})
	contains(t, n.read(".config/llm-gateway/claude-settings.json"), `"sandbox": false`)
	contains(t, n.read(".config/llm-gateway/config.yaml"), "sandbox: false")
}

// The upgrade path: the running gateway's own ports are not busy (spec E2).
func TestRunningGatewayPortsFree(t *testing.T) {
	f := newFake(t, "linux")
	f.busy[7197] = "gateway (pid 7)"
	f.svc.mainPID = 7
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	containsFlat(t, f.out.String(), "7195, 7198, 7199 free on 127.0.0.1; 7197 held by the running gateway (pid 7), reused")
}

// The summary's UI line is the address alone: the UI serves as soon as it binds (spec 030),
// so no start-up warm-up is claimed.
func TestSummaryUILineHasNoWarmupClaim(t *testing.T) {
	f := newFake(t, "linux")
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	var ui string
	for line := range strings.SplitSeq(f.out.String(), "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "UI ") {
			ui = line
		}
	}
	if squash(ui) != "UI http://127.0.0.1:7199" {
		t.Fatalf("UI line = %q\n%s", ui, f.out)
	}
	lacks(t, ui, "warm-up")
	lacks(t, ui, "30 s")
}

// A gateway that never answers /healthz fails the install with the log hint.
func TestUnhealthyAfterInstall(t *testing.T) {
	f := newFake(t, "linux")
	f.healthy = false
	if code := f.install(InstallOptions{Yes: true}); code != ExitStopped {
		t.Fatalf("exit %d", code)
	}
	contains(t, f.out.String(), "did not answer /healthz")
	containsFlat(t, f.out.String(), "journalctl --user -u llm-gateway.service -f")
}

// A client just installed into ~/.local/bin, not yet on PATH, is found (spec E5).
func TestClientFoundInLocalBin(t *testing.T) {
	f := newFake(t, "linux")
	delete(f.path, "claude")
	f.write(".local/bin/claude", "#!/bin/sh\n")
	f.install(InstallOptions{Check: true})
	contains(t, f.out.String(), "~/.local/bin/claude")
	lacks(t, f.out.String(), "✗")
}

// A settings file the user made, already identical to install's, is taken over with a
// .bak, so uninstall puts the user's file back instead of deleting it (AC19).
func TestIdenticalUnmanagedSettingsRestoredOnUninstall(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	settings := f.read(".config/llm-gateway/claude-settings.json")
	f.uninstall(UninstallOptions{Yes: true})
	f.write(".config/llm-gateway/claude-settings.json", settings) // the user's own, same bytes
	before := f.snapshot()

	f.out.Reset()
	f.install(InstallOptions{DryRun: true})
	contains(t, f.out.String(), "unchanged, not made by install; a copy is kept as ~/.config/llm-gateway/claude-settings.json.bak")
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	containsFlat(t, f.out.String(), "original kept as ~/.config/llm-gateway/claude-settings.json.bak")
	f.uninstall(UninstallOptions{Yes: true})
	if after := f.snapshot(); !maps.Equal(before, after) {
		t.Fatalf("before %v\nafter %v", keys(before), keys(after))
	}
}

// With --purge, a settings file that install took over from the user (a .bak of their own
// is restored on uninstall) is deleted along with the config folder, so the deleted line
// names it as the user's own.
func TestUninstallPurgeNamesRestoredSettingsAsDeleted(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	f.uninstall(UninstallOptions{Yes: true})
	f.write(".config/llm-gateway/claude-settings.json", `{"mine":true}`) // differs from install's
	f.write(".local/share/llm-gateway/gateway.db", "x")
	f.out.Reset()
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	contains(t, f.out.String(), "claude-settings.json.bak")

	f.out.Reset()
	f.uninstall(UninstallOptions{Purge: true, Yes: true})
	out := f.out.String()
	containsFlat(t, out, "purge ~/.config/llm-gateway and ~/.local/share/llm-gateway (including your own claude-settings.json)")
	containsFlat(t, out, "Deleted ~/.config/llm-gateway and ~/.local/share/llm-gateway (including your own claude-settings.json).")
	if _, err := os.Stat(filepath.Join(f.env.Home, ".config/llm-gateway/claude-settings.json")); err == nil {
		t.Fatal("settings file kept after purge")
	}
}

// B5: with network effects on, the summary says which Node versions get them (spec 024
// AC3); with them off it says nothing about Node.
func TestSummaryNamesNodeVersions(t *testing.T) {
	f := newFake(t, "linux")
	c := testClient()
	c.NetworkNote = "Node programs are seen from Node 22.21 or 24.0"
	f.out.Reset()
	if code := Install(f.env, c, InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	containsFlat(t, f.out.String(), "– Node programs are seen from Node 22.21 or 24.0")

	off := newFake(t, "linux")
	off.write(".config/llm-gateway/config.yaml", "effects:\n  network:\n    enabled: false\n")
	off.out.Reset()
	if code := Install(off.env, c, InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("network off: exit %d\n%s", code, off.out)
	}
	lacks(t, off.out.String(), "Node programs")
}

// 053 F3: bwrap, socat and AppArmor each give only their own cause; the consequence (no
// sandbox, what is not seen) is said once, and not at all when they all pass.
func TestSandboxConsequenceSaidOnce(t *testing.T) {
	f := newFake(t, "linux")
	delete(f.path, "bwrap")
	delete(f.path, "socat")
	f.restrictUserns()
	if code := f.install(InstallOptions{Check: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	out := squash(f.out.String())
	for _, s := range []string{"unsandboxed", "HTTPS_PROXY is not seen"} {
		if n := strings.Count(out, s); n != 1 {
			t.Errorf("%q said %d times:\n%s", s, n, f.out)
		}
	}
	lacks(t, out, "no sandbox")
	for _, s := range []string{"Claude Code's Bash sandbox runs commands in it",
		"Claude Code's Bash sandbox relays its network through it",
		"the restriction stops bwrap until it has a profile"} {
		contains(t, out, s)
	}

	ok := newFake(t, "linux")
	ok.install(InstallOptions{Check: true})
	lacks(t, ok.out.String(), "unsandboxed")
}

// 053 F8: the closing line names what blocks: a busy port, a missing dependency or both,
// and mentions the offers only when a missing dependency can be offered.
func TestClosingLineNamesWhatBlocks(t *testing.T) {
	cases := []struct {
		name  string
		setup func(f *fake)
		check string
		stop  string
	}{
		{"busy port", func(f *fake) { f.busy[7198] = "python3 (pid 77)" },
			"Not ready: a port the gateway needs is busy.",
			"Stopped: a port the gateway needs is busy. Nothing was written."},
		{"client missing", func(f *fake) { delete(f.path, "claude") },
			"Not ready: a required dependency is missing (Claude Code). `gateway install` offers to install Claude Code.",
			"Stopped: a required dependency is missing (Claude Code). Nothing was written."},
		{"service manager missing", func(f *fake) { f.svc.ok = false },
			"Not ready: a required dependency is missing (Service manager).",
			"Stopped: a required dependency is missing (Service manager). Nothing was written."},
		{"both", func(f *fake) { f.busy[7198] = "python3 (pid 77)"; delete(f.path, "claude") },
			"Not ready: a port the gateway needs is busy and a required dependency is missing (Claude Code). `gateway install` offers to install Claude Code.",
			"Stopped: a port the gateway needs is busy and a required dependency is missing (Claude Code). Nothing was written."},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFake(t, "linux")
			c.setup(f)
			if code := f.install(InstallOptions{Check: true}); code != ExitStopped {
				t.Fatalf("check exit %d\n%s", code, f.out)
			}
			out := squash(f.out.String())
			if !strings.HasSuffix(out, squash(c.check)) {
				t.Fatalf("--check ends\n%s\nwant %q", f.out, c.check)
			}
			if c.name == "busy port" || c.name == "service manager missing" {
				lacks(t, out, "offers")
			}
			f.answer("n", "n")
			if code := f.install(InstallOptions{}); code != ExitStopped {
				t.Fatalf("install exit %d\n%s", code, f.out)
			}
			if !strings.HasSuffix(squash(f.out.String()), squash(c.stop)) {
				t.Fatalf("install ends\n%s\nwant %q", f.out, c.stop)
			}
		})
	}
}
