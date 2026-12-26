package install

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/config"
)

// stateRel is the gateway's state folder under the fake home, where today's rules put it.
const stateRel = ".local/state/llm-gateway"

// keepSection is the "Will keep" part of the plan.
func keepSection(out string) string {
	i := strings.Index(out, "  Will keep\n")
	if i < 0 {
		return ""
	}
	rest := out[i:]
	if j := strings.Index(rest, "\n\n"); j >= 0 {
		rest = rest[:j]
	}
	return rest
}

// Spec 053 AC11: a plain uninstall removes the gateway-token file and keeps the record of
// runs that missed the gateway and the startup-error record, listed after the config and
// the data.
func TestUninstallRemovesTokenKeepsRecords(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	tok := f.write(stateRel+"/gateway-token", "secret")
	runs := f.write(stateRel+"/uncaptured-runs", "1700000000\n")
	rec := f.write(stateRel+"/startup-error.json", "{}")
	if code := f.uninstall(UninstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	out := f.out.String()
	containsFlat(t, out, "token ~/.local/state/llm-gateway/gateway-token")
	if exists(tok) {
		t.Fatal("token file kept by plain uninstall")
	}
	for _, p := range []string{runs, rec} {
		if !exists(p) {
			t.Fatalf("%s removed by plain uninstall", p)
		}
	}
	keep := keepSection(out)
	containsFlat(t, keep, "~/.local/state/llm-gateway/uncaptured-runs (the record of runs that missed the gateway)")
	containsFlat(t, keep, "~/.local/state/llm-gateway/startup-error.json (the last startup error record)")
	if c, u := strings.Index(keep, "(your config)"), strings.Index(keep, "uncaptured-runs"); c < 0 || u < c {
		t.Fatalf("records not listed after the config:\n%s", keep)
	}
}

// Spec 070 AC19: the settings file install made carries the hint variable, and uninstall
// removes that file, the variable with it.
func TestUninstallRemovesHintHeaders(t *testing.T) {
	f := newFake(t, "linux")
	c := testClient()
	c.Settings = func(cfg config.Config, sandbox bool) []byte {
		out, _ := json.MarshalIndent(map[string]any{
			"env":     map[string]string{"ANTHROPIC_BASE_URL": "http://" + cfg.ListenAddr + "/anthropic", "CLAUDE_CODE_GATEWAY_HINT_HEADERS": "1"},
			"sandbox": sandbox,
		}, "", "  ")
		return append(out, '\n')
	}
	if code := Install(f.env, c, InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("install exit %d\n%s", code, f.out)
	}
	settings := filepath.Join(f.env.Home, ".config/llm-gateway/claude-settings.json")
	if data, err := os.ReadFile(settings); err != nil || !strings.Contains(string(data), `"CLAUDE_CODE_GATEWAY_HINT_HEADERS": "1"`) {
		t.Fatalf("install did not write the hint variable: %v\n%s", err, data)
	}
	if code := Uninstall(f.env, c, UninstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("uninstall exit %d\n%s", code, f.out)
	}
	if exists(settings) {
		t.Fatal("uninstall kept the settings file with the hint variable")
	}
}

// Spec 053 AC12: --purge deletes the whole state folder, names it on the purge line, and
// lists none of its files under Will keep.
func TestUninstallPurgeDeletesStateFolder(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	dir := filepath.Join(f.env.Home, stateRel)
	f.write(stateRel+"/gateway-token", "secret")
	f.write(stateRel+"/uncaptured-runs", "1\n")
	f.write(stateRel+"/startup-error.json", "{}")
	f.write(stateRel+"/.gateway-token-123", "tmp")
	if code := f.uninstall(UninstallOptions{Purge: true, Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	out := f.out.String()
	if exists(dir) {
		t.Fatal("state folder kept by purge")
	}
	containsFlat(t, out, "Deleted ~/.config/llm-gateway and ~/.local/state/llm-gateway.")
	keep := keepSection(out)
	lacks(t, keep, "~/.local/state/llm-gateway")
	lacks(t, keep, "uncaptured-runs")
	lacks(t, keep, "startup-error.json")
}

// Spec 053 E9: a file the gateway did not make keeps the state folder, which is listed
// under Will keep with the reason; the token file is still removed.
func TestUninstallPurgeKeepsStateFolderWithForeignFile(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	dir := filepath.Join(f.env.Home, stateRel)
	tok := f.write(stateRel+"/gateway-token", "secret")
	other := f.write(stateRel+"/notes.txt", "mine")
	if code := f.uninstall(UninstallOptions{Purge: true, Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	containsFlat(t, keepSection(f.out.String()), "~/.local/state/llm-gateway (holds files the gateway did not make; delete it by hand)")
	if exists(tok) {
		t.Fatal("token file kept by purge")
	}
	for _, p := range []string{dir, other} {
		if !exists(p) {
			t.Fatalf("%s deleted", p)
		}
	}
}

// Spec 053 AC12, E9: a state folder that is a symlink is neither followed nor deleted,
// with or without --purge; the folder it points to keeps every file.
func TestUninstallStateSymlinkNotFollowed(t *testing.T) {
	for _, purge := range []bool{false, true} {
		f := newFake(t, "linux")
		f.install(InstallOptions{Yes: true})
		target := filepath.Join(f.env.Home, "elsewhere")
		tok := f.write("elsewhere/gateway-token", "secret")
		runs := f.write("elsewhere/uncaptured-runs", "1\n")
		link := filepath.Join(f.env.Home, stateRel)
		if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		if code := f.uninstall(UninstallOptions{Purge: purge, Yes: true}); code != ExitOK {
			t.Fatalf("purge %v: exit %d\n%s", purge, code, f.out)
		}
		if !exists(tok) || !exists(runs) {
			t.Fatalf("purge %v: files behind the link were followed or deleted", purge)
		}
		if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("purge %v: the state link was removed: %v", purge, err)
		}
		if purge {
			containsFlat(t, keepSection(f.out.String()), "~/.local/state/llm-gateway (a symlink; not deleted)")
		}
	}
}

// Spec 053 E10: the state folder install recorded (under XDG_STATE_HOME) wins over the
// folder today's environment names, so uninstall acts on the recorded one only.
func TestUninstallUsesStateFolderRecordedAtInstall(t *testing.T) {
	f := newFake(t, "linux")
	xdg := filepath.Join(f.env.Home, "xdg-state")
	f.setEnv("XDG_STATE_HOME", xdg)
	f.install(InstallOptions{Yes: true})
	if got := f.state().Token; got != filepath.Join(xdg, "llm-gateway", "gateway-token") {
		t.Fatalf("install recorded token %q", got)
	}
	f.setEnv("XDG_STATE_HOME", "")
	recorded := filepath.Join(xdg, "llm-gateway")
	tok := f.write("xdg-state/llm-gateway/gateway-token", "secret")
	f.write("xdg-state/llm-gateway/uncaptured-runs", "1\n")
	today := f.write(stateRel+"/gateway-token", "other")
	if code := f.uninstall(UninstallOptions{Purge: true, Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	containsFlat(t, f.out.String(), "token ~/xdg-state/llm-gateway/gateway-token")
	if exists(tok) || exists(recorded) {
		t.Fatal("the folder recorded at install was not removed")
	}
	if !exists(today) {
		t.Fatal("the folder of today's environment was touched")
	}
}

const handUnit = "[Service]\nExecStart=/opt/gateway\n"

// installOverHandUnit installs over a hand-made unit whose service was enabled and/or
// running, as the fake service manager reports it.
func installOverHandUnit(t *testing.T, enabled, running bool) *fake {
	t.Helper()
	f := newFake(t, "linux")
	f.write(".config/systemd/user/llm-gateway.service", handUnit)
	f.svc.enabled, f.svc.running = enabled, running
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("install exit %d\n%s", code, f.out)
	}
	return f
}

func (f *fake) state() State {
	f.t.Helper()
	var s State
	if err := json.Unmarshal([]byte(f.read(".config/llm-gateway/install-state.json")), &s); err != nil {
		f.t.Fatal(err)
	}
	return s
}

// install-state.json records whether the unit install replaced was enabled and running
// (user request after the real-machine check, D25).
func TestInstallRecordsPriorServiceState(t *testing.T) {
	for _, c := range []struct{ enabled, running bool }{{true, true}, {true, false}, {false, true}, {false, false}} {
		f := installOverHandUnit(t, c.enabled, c.running)
		p := f.state().Service.Prior
		if p == nil || p.Enabled != c.enabled || p.Running != c.running {
			t.Fatalf("%+v: prior %+v", c, p)
		}
		contains(t, f.out.String(), "("+priorWords(PriorService{c.enabled, c.running})+")")
		// An upgrade keeps it: it is the state before the first install.
		f.svc.enabled, f.svc.running = true, true
		f.install(InstallOptions{Yes: true})
		if p2 := f.state().Service.Prior; p2 == nil || *p2 != *p {
			t.Fatalf("%+v: prior after upgrade %+v", c, p2)
		}
	}
	// A fresh install, with no unit to replace, records none.
	n := newFake(t, "linux")
	n.install(InstallOptions{Yes: true})
	if n.state().Service.Prior != nil {
		t.Fatal("prior recorded with no unit replaced")
	}
}

// Uninstall puts the user's own unit back and restores its state: enabled and started if
// it was, nothing run if it was neither, and prints what it did with the command to stop
// it (D25).
func TestUninstallRestoresPriorServiceState(t *testing.T) {
	cases := []struct {
		enabled, running bool
		want             string // the restore command, "" for none
	}{
		{true, true, "systemctl --user enable --now llm-gateway.service"},
		{true, false, "systemctl --user enable llm-gateway.service"},
		{false, true, "systemctl --user start llm-gateway.service"},
		{false, false, ""},
	}
	for _, c := range cases {
		f := installOverHandUnit(t, c.enabled, c.running)
		f.run.outputs = nil
		if code := f.uninstall(UninstallOptions{Yes: true}); code != ExitOK {
			t.Fatalf("%+v: exit %d\n%s", c, code, f.out)
		}
		if f.read(".config/systemd/user/llm-gateway.service") != handUnit {
			t.Fatalf("%+v: hand-made unit not put back", c)
		}
		ran := strings.Join(f.run.outputs, "|")
		// Order: stop the managed service, reload, then restore the user's.
		stop, reload := strings.Index(ran, "fake-svc stop"), strings.Index(ran, "systemctl --user daemon-reload")
		if stop < 0 || reload < stop {
			t.Fatalf("%+v: ran %q", c, ran)
		}
		out := f.out.String()
		containsFlat(t, out, "Your own service file is back as it was before install ("+priorWords(PriorService{c.enabled, c.running})+")")
		if c.want == "" {
			for _, cmd := range []string{"enable", "start"} {
				if strings.Contains(ran, "systemctl --user "+cmd) {
					t.Fatalf("%+v: ran %q", c, ran)
				}
			}
			lacks(t, out, "To stop it:")
			continue
		}
		if at := strings.Index(ran, c.want); at < reload {
			t.Fatalf("%+v: want %q after the reload, ran %q", c, c.want, ran)
		}
		contains(t, out, "    run      "+c.want) // shown in the plan before it runs (label column 8 wide, for "settings")
		contains(t, out, "To stop it: systemctl --user disable --now llm-gateway.service")
	}
}

// launchd's restore loads the plist into gui/$UID and enables it.
func TestLaunchdRestoreCommands(t *testing.T) {
	e, p := goldenEnv("darwin")
	l := &launchd{env: e}
	got := l.RestoreCommands(p, true, true)
	if len(got) != 2 || strings.Join(got[0], " ") != "launchctl enable gui/501/dev.llm-gateway" ||
		strings.Join(got[1], " ") != "launchctl bootstrap gui/501 /Users/u/Library/LaunchAgents/dev.llm-gateway.plist" {
		t.Fatalf("%q", got)
	}
	if l.RestoreCommands(p, false, false) != nil || l.StopHint(p) != "launchctl bootout gui/501/dev.llm-gateway" {
		t.Fatal("launchd restore or stop hint")
	}
}

// Run from a session routed through the gateway, uninstall warns that stopping the
// service cuts the session off and asks, even with --yes; "no" changes nothing; --force
// skips the question; a session not routed through it is not asked (D27).
func TestUninstallWarnsBeforeCuttingOffItsSession(t *testing.T) {
	routed := func(t *testing.T) *fake {
		f := newFake(t, "linux")
		f.install(InstallOptions{Yes: true})
		f.setEnv("ANTHROPIC_BASE_URL", "http://127.0.0.1:7197/anthropic")
		f.run.outputs = nil
		return f
	}

	f := routed(t)
	before := f.snapshot()
	f.answer("n")
	if code := f.uninstall(UninstallOptions{Yes: true}); code != ExitStopped {
		t.Fatalf("no: exit %d\n%s", code, f.out)
	}
	out := f.out.String()
	containsFlat(t, out, "Warning: this command runs in a session routed through this gateway (ANTHROPIC_BASE_URL is http://127.0.0.1:7197/anthropic).")
	contains(t, out, "Stopping the service cuts that session off")
	contains(t, out, "Stop the service anyway? [y/N]")
	contains(t, out, "Stopped. Nothing was changed.")
	if !maps.Equal(before, f.snapshot()) || len(f.actions()) > 0 {
		t.Fatalf("changed something after no: %v", f.actions())
	}

	f = routed(t)
	f.answer("y")
	if code := f.uninstall(UninstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("yes: exit %d\n%s", code, f.out)
	}
	if !strings.Contains(strings.Join(f.run.outputs, "|"), "fake-svc stop") {
		t.Fatal("service not stopped after yes")
	}

	f = routed(t)
	if code := f.uninstall(UninstallOptions{Yes: true, Force: true}); code != ExitOK {
		t.Fatalf("force: exit %d\n%s", code, f.out)
	}
	lacks(t, f.out.String(), "Stop the service anyway?")

	// Without a terminal the question answers no: --yes alone never cuts the session off.
	f = routed(t)
	f.env.Interactive = false
	if code := f.uninstall(UninstallOptions{Yes: true}); code != ExitStopped {
		t.Fatalf("no terminal: exit %d\n%s", code, f.out)
	}

	n := newFake(t, "linux")
	n.install(InstallOptions{Yes: true})
	n.setEnv("ANTHROPIC_BASE_URL", "http://127.0.0.1:9999/anthropic") // another gateway
	if code := n.uninstall(UninstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("not routed: exit %d\n%s", code, n.out)
	}
	lacks(t, n.out.String(), "Warning:")
}

// B11 (spec 024 AC8): the keep list names only this OS's dependencies.
func TestUninstallKeepListPerOS(t *testing.T) {
	for goos, want := range map[string]string{
		"linux":  "dependencies found: Claude Code, git, bubblewrap, socat, Docker",
		"darwin": "dependencies found: Claude Code, git, Docker",
	} {
		f := newFake(t, goos)
		if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
			t.Fatalf("%s: install exit %d\n%s", goos, code, f.out)
		}
		f.uninstall(UninstallOptions{Yes: true})
		containsFlat(t, f.out.String(), want)
		if goos == "darwin" {
			lacks(t, f.out.String(), "bubblewrap")
		}
	}
}

// Item #20 (spec AC13): the keep list names only dependencies that are installed. With
// Docker and socat off PATH, they are not named as found.
func TestUninstallKeepListNamesOnlyFoundDeps(t *testing.T) {
	f := newFake(t, "linux")
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("install exit %d\n%s", code, f.out)
	}
	delete(f.path, "docker")
	delete(f.path, "socat")
	f.out.Reset()
	f.uninstall(UninstallOptions{Yes: true})
	containsFlat(t, f.out.String(), "dependencies found: Claude Code, git, bubblewrap")
	lacks(t, keepDepsLine(t, f.out.String()), "Docker")
	lacks(t, keepDepsLine(t, f.out.String()), "socat")
}

// Item #20 (spec AC13): with no dependency found, the keep list has no dependency line.
func TestUninstallKeepListNoDepsFound(t *testing.T) {
	f := newFake(t, "linux")
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("install exit %d\n%s", code, f.out)
	}
	for _, cmd := range []string{"claude", "git", "bwrap", "socat", "docker"} {
		delete(f.path, cmd)
	}
	f.out.Reset()
	f.uninstall(UninstallOptions{Yes: true})
	lacks(t, f.out.String(), "dependencies found")
	lacks(t, f.out.String(), "every dependency")
}

// keepDepsLine returns the squashed text from "dependencies found" to the end of its line.
func keepDepsLine(t *testing.T, out string) string {
	t.Helper()
	i := strings.Index(out, "dependencies found")
	if i < 0 {
		return ""
	}
	rest := out[i:]
	if j := strings.Index(rest, "\n\n"); j >= 0 {
		rest = rest[:j]
	}
	return squash(rest)
}

// Item #19 (spec AC24): in "Will remove", the detail of every row (run, service,
// settings, shell, state, purge) and of every line that continues a row starts in one
// column, whatever the label's length: "settings" is 8 characters.
func TestUninstallWillRemoveDetailsAlign(t *testing.T) {
	f := installOverHandUnit(t, true, true)
	f.run.outputs = nil
	if code := f.uninstall(UninstallOptions{Purge: true, Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	out := f.out.String()
	start, end := strings.Index(out, "  Will remove\n"), strings.Index(out, "  Will keep\n")
	if start < 0 || end < start {
		t.Fatalf("no Will remove section:\n%s", out)
	}
	section := out[start:end]
	rowRE := regexp.MustCompile(`^    ([a-z]+) +`)
	rows := map[string]int{}
	cols := map[int]bool{}
	for _, line := range strings.Split(section, "\n") {
		if m := rowRE.FindStringSubmatchIndex(line); m != nil {
			rows[line[m[2]:m[3]]] = m[1]
			cols[m[1]] = true
		}
		if trimmed := strings.TrimLeft(line, " "); strings.HasPrefix(trimmed, "and put back") || strings.HasPrefix(trimmed, "as it was before install") {
			cols[len(line)-len(trimmed)] = true
		}
	}
	for _, label := range []string{"run", "service", "settings", "shell", "state", "purge"} {
		if _, ok := rows[label]; !ok {
			t.Fatalf("no %s row in:\n%s", label, section)
		}
	}
	if len(cols) != 1 {
		t.Fatalf("detail columns %v, want one:\n%s", cols, section)
	}
}

// 053 F4: uninstall's shell row is one row with the block's length, as install's, and one
// dim line with the command that shows the lines; the block itself is not printed.
func TestUninstallShellRowShowsNoDiff(t *testing.T) {
	f := newFake(t, "linux")
	f.write(".zshrc", "export A=1\n")
	f.install(InstallOptions{Yes: true})
	rc := f.read(".zshrc")
	begin := strings.Index(rc, "# >>> llm-gateway >>>")
	end := strings.Index(rc, "# <<< llm-gateway <<<")
	if begin < 0 || end < 0 {
		t.Fatalf("no block in\n%s", rc)
	}
	n := strings.Count(rc[begin:end], "\n") + 1
	f.answer("n")
	if code := f.uninstall(UninstallOptions{}); code != ExitStopped {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	out := f.out.String()
	containsFlat(t, out, "shell ~/.zshrc: removes the claude function ("+strconv.Itoa(n)+" lines)")
	containsFlat(t, out, "see the lines: sed -n '/>>> llm-gateway/,/<<< llm-gateway/p' ~/.zshrc")
	lacks(t, out, "# >>> llm-gateway >>>\n")
	lacks(t, out, "@@")
	lacks(t, out, "-# >>>")
	if s := strings.Count(out, "see the lines"); s != 1 {
		t.Fatalf("see the lines said %d times\n%s", s, out)
	}
}

func TestShellArgQuotesOnlyWhenNeeded(t *testing.T) {
	for in, want := range map[string]string{
		"~/.zshrc":         "~/.zshrc",
		"/etc/zsh/zshrc":   "/etc/zsh/zshrc",
		"~/my rc/.zshrc":   `"$HOME"/'my rc/.zshrc'`,
		"/tmp/it's/.zshrc": `'/tmp/it'\''s/.zshrc'`,
	} {
		if got := shellArg(in); got != want {
			t.Errorf("shellArg(%q) = %s, want %s", in, got, want)
		}
	}
}

// 053 F5: purge's confirmation wraps within 80 columns, with the question alone on the
// last line.
func TestPurgeQuestionWrapsWithQuestionLast(t *testing.T) {
	for _, yes := range []bool{false, true} {
		f := newFake(t, "linux")
		f.install(InstallOptions{Yes: true})
		f.write(".local/state/llm-gateway/uncaptured-runs", "x\n")
		f.write(".local/share/llm-gateway/gateway.db", "x")
		f.answer("y", "n")
		f.uninstall(UninstallOptions{Purge: true, Yes: yes})
		out := f.out.String()
		start := strings.Index(out, "Purge deletes")
		if start < 0 {
			t.Fatalf("yes=%v: no purge question\n%s", yes, out)
		}
		lines := strings.Split(out[start:], "\n")
		var q []string
		for _, l := range lines {
			q = append(q, l)
			if strings.HasPrefix(l, "Delete them?") {
				break
			}
		}
		last := q[len(q)-1]
		if !strings.HasPrefix(last, "Delete them?") {
			t.Fatalf("yes=%v: question not on its own line:\n%s", yes, strings.Join(q, "\n"))
		}
		if len(q) < 3 {
			t.Fatalf("yes=%v: not wrapped:\n%s", yes, strings.Join(q, "\n"))
		}
		for _, l := range q[:len(q)-1] {
			if n := len([]rune(l)); n > 80 {
				t.Errorf("yes=%v: %d columns: %q", yes, n, l)
			}
		}
		containsFlat(t, strings.Join(q, "\n"), "of captured data in ~/.local/share/llm-gateway, the config in ~/.config/llm-gateway and the state in ~/.local/state/llm-gateway. This cannot be undone.")
	}
}
