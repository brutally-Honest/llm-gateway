package install

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/config"
)

// layoutScenarios are the three install runs that have a golden file (spec 052 AC29).
var layoutScenarios = []struct {
	golden string
	run    func(f *fake)
}{
	{"install-fresh.txt", func(f *fake) {
		layoutInstall(f, InstallOptions{Yes: true}, false) // a fresh machine runs nothing
	}},
	{"install-upgrade.txt", func(f *fake) {
		layoutInstall(f, InstallOptions{Yes: true}, false)
		layoutInstall(f, InstallOptions{Yes: true}, true) // the first install started it
	}},
	{"install-newversion.txt", func(f *fake) { // spec 053 AC35: a real upgrade
		layoutInstall(f, InstallOptions{Yes: true}, false)
		f.env.Version = "1.2.4"
		if err := os.WriteFile(f.env.Exe, []byte("gateway 1.2.4"), 0o755); err != nil {
			f.t.Fatal(err)
		}
		layoutInstall(f, InstallOptions{Yes: true}, true)
	}},
	{"install-sandbox-off.txt", func(f *fake) {
		f.restrictUserns()
		layoutInstall(f, InstallOptions{Yes: true}, false)
	}},
}

// systemdLike is the fake service manager with the strings a systemd user session gives,
// for tests that need a fake whose output reads like systemd (the styled-output tests).
type systemdLike struct{ *fakeService }

func (systemdLike) Check() (bool, string) { return true, "systemd user session" }
func (s systemdLike) StartCommands(p Paths, why restartWhy) [][]string {
	return systemdCommands(s.Status(p), why)
}
func (s systemdLike) Start(p Paths, why restartWhy) error {
	return runCommands(s.env, s.StartCommands(p, why))
}

// realClient is the Claude Code client as cmd/gateway wires it (claudeClient): the real
// settings, shell function and network note, so the goldens, and the docs sample made
// from one, print what a real install prints. Network effects are on by default, so the
// settings are the full document.
func realClient() Client {
	baseURL := func(cfg config.Config) string { return "http://" + cfg.ListenAddr + "/anthropic" }
	c := testClientReal()
	c.Settings = func(cfg config.Config, sandbox bool) []byte {
		var n *claudecode.NetSettings
		if config.ProxiesServed(cfg) {
			en := cfg.Effects.Network
			n = &claudecode.NetSettings{
				BaseURL:        baseURL(cfg),
				HTTPProxyAddr:  en.HTTPProxyAddr,
				HTTPProxyPort:  config.ProxyPort(en.HTTPProxyAddr),
				SocksProxyPort: config.ProxyPort(en.SocksProxyAddr),
				Sandbox:        en.Sandbox && sandbox,
			}
		}
		return claudecode.InstallSettings(cfg.ListenAddr, baseURL(cfg), n)
	}
	c.CheckSettings = func(data, want []byte, cfg config.Config) string {
		return claudecode.CheckSettings(data, want, cfg.ListenAddr, baseURL(cfg))
	}
	c.MergeSettings = claudecode.MergeSettings
	c.OwnedSettings = claudecode.OwnedSettings
	c.NetworkNote = claudecode.NodeNote
	c.HooksPath = claudecode.HooksPath()
	return c
}

// layoutInstall runs install with the real client and the real systemd service manager,
// over the fake runner, which answers what systemctl and loginctl would: the unit is
// active and enabled when running, and lingering is off. Nothing runs for real.
func layoutInstall(f *fake, o InstallOptions, running bool) {
	f.env.Service = &systemd{env: f.env}
	f.env.User = "u"
	f.run.answers["loginctl show-user"] = "Linger=no\n"
	if running {
		f.run.answers["systemctl --user is-active"] = "active\n"
		f.run.answers["systemctl --user is-enabled"] = "enabled\n"
		f.run.answers["systemctl --user show -p LoadState"] = "loaded\n"
		// The running gateway holds its ports, as on a real machine (spec 053 sample 3).
		f.run.answers["systemctl --user show -p MainPID"] = "4242\n"
		for _, p := range []int{7195, 7197, 7198, 7199} {
			f.busy[p] = "gateway (pid 4242)"
		}
	} else {
		f.busy = map[int]string{}
	}
	f.out.Reset()
	Install(f.env, realClient(), o)
}

// layoutRun is the scenario's last output as printed.
func layoutRun(t *testing.T, run func(f *fake)) (string, *fake) {
	t.Helper()
	f := newFake(t, "linux")
	run(f)
	return f.out.String(), f
}

// layoutOutput is that output with the machine-dependent temp folders replaced by fixed
// names.
func layoutOutput(t *testing.T, run func(f *fake)) string {
	t.Helper()
	out, f := layoutRun(t, run)
	out = strings.ReplaceAll(out, filepath.Dir(f.env.Exe), "/build")
	return strings.ReplaceAll(out, f.env.Home, "/home/u")
}

// AC29, spec 053 AC35: the output of a fresh install, a reinstall with nothing changed, an
// upgrade to a new version and a run with an optional tool missing is the golden file's.
func TestInstallOutputGoldens(t *testing.T) {
	for _, s := range layoutScenarios {
		t.Run(s.golden, func(t *testing.T) {
			golden(t, s.golden, []byte(layoutOutput(t, s.run)))
		})
	}
}

// squash puts every run of white space to one space, so a phrase wrapped over two lines
// still counts.
func squash(s string) string { return strings.Join(strings.Fields(s), " ") }

// containsFlat is contains with every run of white space taken as one space, for text the
// printer wraps over lines.
func containsFlat(t *testing.T, s, want string) {
	t.Helper()
	if !strings.Contains(squash(s), squash(want)) {
		t.Fatalf("output lacks %q (wrapping ignored):\n%s", want, s)
	}
}

// AC30: with the sandbox off, the AppArmor problem and its fix are each said once, the
// service is one row, and Do by hand is one section holding every manual step once.
func TestInstallSaysEachFactOnce(t *testing.T) {
	out := squash(layoutOutput(t, layoutScenarios[3].run))
	for _, fact := range []string{
		"unprivileged user namespaces restricted, no bwrap profile", // the problem
		"Claude Code runs Bash unsandboxed",                         // what it means
		"add the bwrap AppArmor profile from",                       // the fix
	} {
		if n := strings.Count(out, fact); n != 1 {
			t.Errorf("%q appears %d times, want 1:\n%s", fact, n, out)
		}
	}
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	_, installed, _ := strings.Cut(f.out.String(), "\nChanges\n")
	installed = "\n" + installed
	if n := strings.Count(installed, "\n  ✓ service "); n != 1 {
		t.Errorf("service listed %d times under Installed:\n%s", n, installed)
	}

	// An unsupported shell: the fix, adding the lines, is said once, under one heading.
	fish := newFake(t, "linux")
	fish.setEnv("SHELL", "/usr/bin/fish")
	fish.install(InstallOptions{Yes: true})
	flat := squash(fish.out.String())
	if n := strings.Count(flat, "Add these lines to"); n != 1 {
		t.Errorf("the shell fix appears %d times:\n%s", n, fish.out)
	}
	if strings.Contains(flat, "add the lines gateway install prints") {
		t.Errorf("Preflight repeats the fix:\n%s", fish.out)
	}
	if n := strings.Count(fish.out.String(), "Do by hand\n"); n != 1 {
		t.Errorf("%d Do by hand headings:\n%s", n, fish.out)
	}

	// Sandbox off and no service: still one Do by hand, with both steps.
	both := newFake(t, "linux")
	both.restrictUserns()
	both.install(InstallOptions{Yes: true, NoService: true})
	if n := strings.Count(both.out.String(), "Do by hand\n"); n != 1 {
		t.Errorf("%d Do by hand headings:\n%s", n, both.out)
	}
	flat = squash(both.out.String())
	for _, step := range []string{"add the bwrap AppArmor profile from", "Start the gateway (it won't start at login):"} {
		if n := strings.Count(flat, step); n != 1 {
			t.Errorf("%q appears %d times:\n%s", step, n, both.out)
		}
	}
}

// A shell file that cannot be written says why before Proceed? and in the dry run, once;
// Off only says it is off, and Do by hand names where the lines go.
func TestUnwritableShellFileSaysWhyBeforeTheAnswer(t *testing.T) {
	const why = "is a link to a file that does not exist"
	link := func(f *fake) {
		if err := os.Symlink(filepath.Join(f.env.Home, "dotfiles", "missing"), filepath.Join(f.env.Home, ".zshrc")); err != nil {
			t.Fatal(err)
		}
	}
	f := newFake(t, "linux")
	link(f)
	f.answer("n")
	if code := f.install(InstallOptions{}); code != ExitStopped {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	out := squash(f.out.String())
	if n := strings.Count(out, why); n != 1 {
		t.Errorf("reason appears %d times in a declined run:\n%s", n, f.out)
	}
	if strings.Index(out, why) > strings.Index(out, "Proceed?") {
		t.Errorf("reason comes after the question:\n%s", f.out)
	}
	contains(t, f.out.String(), "Do by hand\n")
	containsFlat(t, f.out.String(), "Add these lines to the file ~/.zshrc points at")

	d := newFake(t, "linux")
	link(d)
	if code := d.install(InstallOptions{DryRun: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, d.out)
	}
	dry := squash(d.out.String())
	if n := strings.Count(dry, why); n != 1 || strings.Index(dry, why) > strings.Index(dry, "== lines to add to") {
		t.Errorf("dry run says it %d times, or after the lines:\n%s", n, d.out)
	}

	r := newFake(t, "linux")
	link(r)
	r.install(InstallOptions{Yes: true})
	if n := strings.Count(squash(r.out.String()), why); n != 1 {
		t.Errorf("reason appears %d times in a real run:\n%s", n, r.out)
	}
	containsFlat(t, r.out.String(), "– claude function: off")
}

// overLong lists the lines wider than 80 columns, counted in runes, that the printer did
// not mark as one it cannot break: a path, a command, a line of code or of a diff (E18).
// Prose is checked at every indent.
func overLong(out string, e *Env) []string {
	var bad []string
	for line := range strings.SplitSeq(out, "\n") {
		if utf8.RuneCountInString(line) > 80 && !e.verbatim[line] && len(strings.Fields(line)) > 1 {
			bad = append(bad, line)
		}
	}
	return bad
}

// AC31: no line passes 80 columns in the goldens, the offers, an unhealthy gateway,
// uninstall or doctor.
func TestOutputLinesFitEightyColumns(t *testing.T) {
	check := func(name string, f *fake) {
		t.Helper()
		if bad := overLong(f.out.String(), f.env); len(bad) > 0 {
			t.Errorf("%s: lines over 80 columns:\n%s", name, strings.Join(bad, "\n"))
		}
	}
	for _, s := range layoutScenarios {
		_, f := layoutRun(t, s.run)
		check(s.golden, f)
	}
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	f.out.Reset()
	Doctor(f.env, testClient(), DoctorOptions{})
	check("doctor", f)
	f.uninstall(UninstallOptions{Yes: true, Force: true})
	check("uninstall", f)

	offers := newFake(t, "linux")
	delete(offers.path, "socat")
	offers.answer("n", "forever", "y")
	offers.install(InstallOptions{})
	contains(t, offers.out.String(), "socat is missing")
	check("offers", offers)

	skipped := newFake(t, "linux")
	delete(skipped.path, "socat")
	delete(skipped.path, "bwrap")
	skipped.install(InstallOptions{Yes: true})
	contains(t, skipped.out.String(), "skipped (--yes)")
	check("offers skipped", skipped)

	down := newFake(t, "linux")
	down.healthy = false
	if code := down.install(InstallOptions{Yes: true}); code != ExitStopped {
		t.Fatalf("exit %d", code)
	}
	if n := strings.Count(squash(down.out.String()), "journalctl --user -u llm-gateway.service -f"); n != 1 {
		t.Errorf("the log command appears %d times:\n%s", n, down.out)
	}
	check("unhealthy", down)
}

// E18: a path or a command wider than the line is printed whole on its own line; nothing
// else is wider than the line.
func TestWrapKeepsALongPathWhole(t *testing.T) {
	long := "/very/long/" + strings.Repeat("folder/", 15) + "file"
	got := wrapText("log is at "+long+" and that is all", 40)
	if len(got) != 3 || got[0] != "log is at" || got[1] != long || got[2] != "and that is all" {
		t.Fatalf("wrapped to %q", got)
	}
	for _, l := range wrapText("alpha beta gamma delta", 12) {
		if utf8.RuneCountInString(l) > 12 {
			t.Fatalf("%q too wide", l)
		}
	}
}

// A command in backticks, after "run:" or "log:", or one of the gateway's own is one unit;
// "catalog:" is not "log:", and a unit stops where the sentence goes on.
func TestWrapKeepsCommandsWhole(t *testing.T) {
	got := wrapText("See the log: journalctl --user -u x.service -f. Then use `make observability-up` or rm ~/.local/bin/gateway and catalog: a b c", 30)
	want := []string{"See the log:", "journalctl --user -u x.service -f.", "Then use", "`make observability-up` or", "rm ~/.local/bin/gateway and", "catalog: a b c"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("wrapped to %q, want %q", got, want)
	}
}

// AC32: "Open a new terminal" only when the shell file changed, and last, in the Installed
// section (the Done line is gone, spec 053 F).
func TestNewTerminalOnlyWhenShellFileChanged(t *testing.T) {
	const line = "Open a new terminal"
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	contains(t, f.out.String(), line+", then run claude.")
	if !strings.HasSuffix(f.out.String(), "\nInstalled\n    Version           1.2.3\n    UI                http://127.0.0.1:7199\n    "+line+", then run claude.\n") {
		t.Errorf("the new-terminal line is not the end of Installed:\n%s", f.out)
	}
	f.install(InstallOptions{Yes: true})
	lacks(t, f.out.String(), line)
	if !strings.HasSuffix(f.out.String(), "(unchanged)\n    UI                http://127.0.0.1:7199\n") {
		t.Errorf("Installed does not end with the UI row:\n%s", f.out)
	}

	n := newFake(t, "linux")
	n.install(InstallOptions{Yes: true, NoShell: true})
	lacks(t, n.out.String(), line)
	n.uninstall(UninstallOptions{Yes: true, Force: true})
	lacks(t, n.out.String(), line)

	f.uninstall(UninstallOptions{Yes: true, Force: true})
	contains(t, f.out.String(), line)
}

var goldenBlock = regexp.MustCompile("(?s)<!-- golden: (\\S+) -->\n```[a-z]*\n(.*?)```\n<!-- /golden -->")

// AC33: each sample in docs/install.md between golden markers is the golden file.
func TestInstallDocSampleMatchesGolden(t *testing.T) {
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "install.md"))
	if err != nil {
		t.Fatal(err)
	}
	found := goldenBlock.FindAllStringSubmatch(string(doc), -1)
	if len(found) == 0 {
		t.Fatal("docs/install.md has no <!-- golden: NAME --> sample")
	}
	// A marker that does not match the fenced shape would otherwise go unchecked.
	if n := strings.Count(string(doc), "<!-- golden:"); n != len(found) {
		t.Fatalf("docs/install.md has %d golden markers but %d well-formed samples", n, len(found))
	}
	for _, m := range found {
		want, err := os.ReadFile(filepath.Join("testdata", m[1]))
		if err != nil {
			t.Fatal(err)
		}
		if m[2] != string(want) {
			t.Errorf("docs/install.md sample %s differs from the golden file:\n%s", m[1], unifiedDiff(m[1], string(want), m[2]))
		}
		// The sample is also the install rendered now, so a stale golden file fails here
		// too, not only in TestInstallOutputGoldens (spec 053 AC26).
		for _, s := range layoutScenarios {
			if s.golden != m[1] {
				continue
			}
			if got := layoutOutput(t, s.run); m[2] != got {
				t.Errorf("docs/install.md sample %s differs from the install rendered now:\n%s", m[1], unifiedDiff(m[1], got, m[2]))
			}
		}
	}
}

// With the real shell function, whose probe line is long, the diff in the plan and the
// by-hand block print it unbroken: every line over 80 is one the printer marked as
// code, and prose still fits.
func TestRealShellFunctionPrintsVerbatim(t *testing.T) {
	for _, shell := range []string{"/bin/zsh", "/usr/bin/fish"} {
		f := newFake(t, "linux")
		f.setEnv("SHELL", shell)
		f.out.Reset()
		Install(f.env, testClientReal(), InstallOptions{Yes: true})
		out := f.out.String()
		if bad := overLong(out, f.env); len(bad) > 0 {
			t.Errorf("%s: prose lines over 80 columns:\n%s", shell, strings.Join(bad, "\n"))
		}
		block := shellBlock(f.env, testClientReal(), paths(f.env, testClientReal()), "http://127.0.0.1:7197")
		var probe string
		for l := range strings.SplitSeq(block, "\n") {
			if strings.Contains(l, "probe -url") {
				probe = l
			}
		}
		if probe == "" || utf8.RuneCountInString(probe) <= 80 {
			t.Fatalf("the real block has no long probe line: %q", probe)
		}
		if shell == "/bin/zsh" {
			// The Plan no longer shows the block; the dry run does, as a new file's lines.
			lacks(t, out, probe)
			g := newFake(t, "linux")
			g.setEnv("SHELL", shell)
			g.out.Reset()
			Install(g.env, testClientReal(), InstallOptions{DryRun: true})
			gblock := shellBlock(g.env, testClientReal(), paths(g.env, testClientReal()), "http://127.0.0.1:7197")
			for l := range strings.SplitSeq(gblock, "\n") {
				if strings.Contains(l, "probe -url") {
					contains(t, g.out.String(), "   "+l+"\n")
				}
			}
		} else {
			contains(t, out, "      "+probe+"\n")
		}
	}
}
