package install

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode/appsession"
	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/recording"
)

// Recording the desktop app's sessions (spec 076 AC4-AC7).

func testAppClient() Client {
	c := testClient()
	c.App = &AppSessions{
		Explain:  claudecode.AppHooksExplain,
		Question: claudecode.AppHooksQuestion,
		File: func(e *Env) string {
			return claudecode.AppSettingsFile(e.Home, e.Getenv("CLAUDE_CONFIG_DIR"))
		},
		Command: claudecode.AppHookLine,
		Add:     claudecode.AddAppHooks,
		Remove:  claudecode.RemoveAppHooks,
		Has:     claudecode.HasAppHooks,
		Owned:   claudecode.AppHooksView,
		Lines:   claudecode.AppHooksSnippet,
		Check:   claudecode.CheckAppHooks,
	}
	c.AppVersions = func(string) (string, string) { return "", "2.1.358" }
	return c
}

const userSettings = "{\n\t\"env\": {\"API_KEY\": \"sk-do-not-print\"},\n\t\"apiKeyHelper\":   \"/x/secret-helper\"\n}\n"

const userFile = ".claude/settings.json"

func (f *fake) appInstall(o InstallOptions) int {
	f.out.Reset()
	f.env.reader = nil
	return Install(f.env, testAppClient(), o)
}

func (f *fake) appUninstall(o UninstallOptions) int {
	f.out.Reset()
	return Uninstall(f.env, testAppClient(), o)
}

func (f *fake) appState() *AppState {
	f.t.Helper()
	st, err := readState(f.paths().State)
	if err != nil || st == nil {
		f.t.Fatalf("state: %v %v", st, err)
	}
	return st.AppSessions
}

func (f *fake) there(rel string) bool {
	_, err := os.Lstat(filepath.Join(f.env.Home, rel))
	return err == nil
}

// bakFiles are the copies beside the user's settings file.
func (f *fake) bakFiles() []string {
	got, err := filepath.Glob(filepath.Join(f.env.Home, userFile+".bak*"))
	if err != nil {
		f.t.Fatal(err)
	}
	return got
}

func TestAppSessionsYesAloneLeavesThemOff(t *testing.T) {
	f := newFake(t, "linux")
	f.write(userFile, userSettings)
	if code := f.appInstall(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("%d\n%s", code, f.out)
	}
	if f.read(userFile) != userSettings || f.appState() != nil || len(f.bakFiles()) != 0 {
		t.Fatalf("touched: %q, state %+v", f.read(userFile), f.appState())
	}
	contains(t, f.out.String(), "gateway install --app-sessions")
	lacks(t, f.out.String(), claudecode.AppHooksQuestion)
}

func TestAppSessionsAskKeepRemove(t *testing.T) {
	f := newFake(t, "linux")
	path := f.write(userFile, userSettings)
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	f.answer("forever", "y", "y") // how long to keep data, the question, then Proceed
	if code := f.appInstall(InstallOptions{}); code != ExitOK {
		t.Fatalf("%d\n%s", code, f.out)
	}
	out := f.out.String()
	for _, want := range []string{claudecode.AppHooksQuestion, "settings file", "session files", "Cowork", "app-hook", "+"} {
		contains(t, out, want)
	}
	lacks(t, out, "sk-do-not-print")
	lacks(t, out, "secret-helper")
	with := f.read(userFile)
	p := f.paths()
	line := claudecode.AppHookLine(p.Binary, "http://127.0.0.1:7197", p.Token)
	if why := claudecode.CheckAppHooks([]byte(with), line); why != "" {
		t.Fatalf("%s\n%s", why, with)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o640 {
		t.Errorf("mode %v", st.Mode())
	}
	baks := f.bakFiles()
	if len(baks) != 1 {
		t.Fatalf("copies %v", baks)
	}
	if b, _ := os.ReadFile(baks[0]); string(b) != userSettings {
		t.Fatalf("copy %q", b)
	}
	if st := f.appState(); st == nil || !st.On || st.File != path {
		t.Fatalf("state %+v", st)
	}

	// a later install keeps the answer, asks nothing and changes nothing
	state := f.read(".config/llm-gateway/install-state.json")
	if code := f.appInstall(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("%d\n%s", code, f.out)
	}
	lacks(t, f.out.String(), claudecode.AppHooksQuestion)
	if f.read(userFile) != with || len(f.bakFiles()) != 1 || f.read(".config/llm-gateway/install-state.json") != state {
		t.Fatalf("the second install changed something\n%s", f.out)
	}

	if code := f.appUninstall(UninstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("%d\n%s", code, f.out)
	}
	if got := f.read(userFile); got != userSettings {
		t.Fatalf("not byte for byte:\n%q\n%q", userSettings, got)
	}
	contains(t, f.out.String(), "app hooks")
	contains(t, f.out.String(), "-")
	lacks(t, f.out.String(), "sk-do-not-print")
	// install's copy equals the file again and goes; the one of this change stays
	if baks := f.bakFiles(); len(baks) != 1 {
		t.Fatalf("copies %v", baks)
	} else if b, _ := os.ReadFile(baks[0]); string(b) != with {
		t.Fatalf("copy %q", b)
	}
}

func TestAppSessionsNoAndEndOfInput(t *testing.T) {
	f := newFake(t, "linux")
	f.write(userFile, userSettings)
	// the input ends at the question: not an answer
	f.env.In = strings.NewReader("")
	if code := f.appInstall(InstallOptions{}); code != ExitStopped {
		t.Fatalf("%d\n%s", code, f.out)
	}
	f.answer("forever", "n", "y")
	if code := f.appInstall(InstallOptions{}); code != ExitOK {
		t.Fatalf("%d\n%s", code, f.out)
	}
	if st := f.appState(); st == nil || st.On {
		t.Fatalf("state %+v", st)
	}
	f.answer("y")
	if code := f.appInstall(InstallOptions{}); code != ExitOK {
		t.Fatalf("%d\n%s", code, f.out)
	}
	lacks(t, f.out.String(), claudecode.AppHooksQuestion)
	if f.read(userFile) != userSettings {
		t.Fatal("touched")
	}
}

func TestAppSessionsFlags(t *testing.T) {
	f := newFake(t, "linux")
	f.write(userFile, userSettings)
	before := f.snapshot()
	for _, o := range []InstallOptions{{DryRun: true, AppSessions: true}, {Check: true, AppSessions: true}, {DryRun: true}, {Check: true}} {
		if code := f.appInstall(o); code != ExitOK {
			t.Fatalf("%+v: %d\n%s", o, code, f.out)
		}
		lacks(t, f.out.String(), "[y/N]")
		lacks(t, f.out.String(), "sk-do-not-print")
		if o.DryRun && o.AppSessions {
			contains(t, f.out.String(), "app-hook")
		}
		if got := f.snapshot(); !equalMaps(got, before) {
			t.Fatalf("%+v wrote something: %v", o, keys(got))
		}
	}
	if code := f.appInstall(InstallOptions{Yes: true, AppSessions: true}); code != ExitOK || !claudecode.HasAppHooks([]byte(f.read(userFile))) {
		t.Fatalf("%d\n%s", code, f.out)
	}
	if code := f.appInstall(InstallOptions{Yes: true, NoAppSessions: true}); code != ExitOK {
		t.Fatalf("%d\n%s", code, f.out)
	}
	if f.read(userFile) != userSettings {
		t.Fatalf("--no-app-sessions left %q", f.read(userFile))
	}
	if st := f.appState(); st == nil || st.On || st.File != "" || st.Made != nil {
		t.Fatalf("state %+v", st)
	}
}

func equalMaps(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func TestAppSessionsMissingFile(t *testing.T) {
	f := newFake(t, "linux")
	if code := f.appInstall(InstallOptions{Yes: true, AppSessions: true}); code != ExitOK {
		t.Fatalf("%d\n%s", code, f.out)
	}
	st, err := os.Stat(filepath.Join(f.env.Home, userFile))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", st, err)
	}
	f.appInstall(InstallOptions{Yes: true}) // the record that install made the file is kept
	if code := f.appUninstall(UninstallOptions{Yes: true}); code != ExitOK || f.there(userFile) {
		t.Fatalf("%d, file still there\n%s", code, f.out)
	}
}

func TestAppSessionsSymlink(t *testing.T) {
	f := newFake(t, "linux")
	real := f.write("dotfiles/claude.json", userSettings)
	link := filepath.Join(f.env.Home, userFile)
	if err := os.MkdirAll(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	stillLink := func() {
		t.Helper()
		if !pathIsLink(link) {
			t.Fatal("the link is gone")
		}
		if st, _ := os.Stat(real); st.Mode().Perm() != 0o600 {
			t.Fatalf("mode %v", st.Mode())
		}
	}
	if code := f.appInstall(InstallOptions{Yes: true, AppSessions: true}); code != ExitOK || !claudecode.HasAppHooks([]byte(f.read("dotfiles/claude.json"))) {
		t.Fatalf("%d\n%s", code, f.out)
	}
	stillLink()
	if code := f.appUninstall(UninstallOptions{Yes: true}); code != ExitOK || f.read("dotfiles/claude.json") != userSettings {
		t.Fatalf("%d %q\n%s", code, f.read("dotfiles/claude.json"), f.out)
	}
	stillLink()
}

// Spec 076 AC6: a file that cannot be edited safely is left alone and the lines are printed.
func TestAppSessionsBrokenFile(t *testing.T) {
	for name, content := range map[string]string{
		"not JSON":    "{ // mine\n}\n",
		"hooks list":  `{"hooks": []}`,
		"event":       `{"hooks": {"` + appsession.HookStop + `": "x"}}`,
		"double keys": `{"a": 1, "a": 2}`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newFake(t, "linux")
			f.write(userFile, content)
			for _, o := range []InstallOptions{{DryRun: true, AppSessions: true}, {Yes: true, AppSessions: true}} {
				if code := f.appInstall(o); code != ExitOK {
					t.Fatalf("%d\n%s", code, f.out)
				}
				if o.DryRun {
					contains(t, f.out.String(), "== lines to add to ~/.claude/settings.json")
				} else {
					contains(t, f.out.String(), "Do by hand")
					contains(t, f.out.String(), "Add these lines to")
				}
				contains(t, f.out.String(), `"`+appsession.HookPrompt+`"`)
			}
			if f.read(userFile) != content || len(f.bakFiles()) != 0 {
				t.Fatalf("changed: %q", f.read(userFile))
			}
			if code := f.appUninstall(UninstallOptions{Yes: true}); code != ExitOK || f.read(userFile) != content {
				t.Fatalf("%d %q\n%s", code, f.read(userFile), f.out)
			}
		})
	}
}

// Uninstall takes exactly ours out also with no state file.
func TestAppSessionsUninstallWithoutState(t *testing.T) {
	f := newFake(t, "linux")
	user := "{\n  \"hooks\": {\n    \"Stop\": [\n      {\"hooks\": [{\"type\": \"command\", \"command\": \"mine\"}]}\n    ]\n  }\n}\n"
	f.write(userFile, user)
	f.appInstall(InstallOptions{Yes: true, AppSessions: true})
	if err := os.Remove(f.paths().State); err != nil {
		t.Fatal(err)
	}
	if code := f.appUninstall(UninstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("%d\n%s", code, f.out)
	}
	got := f.read(userFile)
	if claudecode.HasAppHooks([]byte(got)) || !strings.Contains(got, `"command": "mine"`) {
		t.Fatalf("%s", got)
	}
}

// With no state but the hooks there, a later install keeps them without asking.
func TestAppSessionsStateLost(t *testing.T) {
	f := newFake(t, "linux")
	f.appInstall(InstallOptions{Yes: true, AppSessions: true})
	if err := os.Remove(f.paths().State); err != nil {
		t.Fatal(err)
	}
	f.appInstall(InstallOptions{Yes: true})
	if st := f.appState(); st == nil || !st.On {
		t.Fatalf("state %+v\n%s", st, f.out)
	}
}

// changingReader changes the file when the answer to "Proceed?" is read.
type changingReader struct {
	io.Reader
	change func()
}

func (r *changingReader) Read(p []byte) (int, error) {
	r.change()
	return r.Reader.Read(p)
}

func TestAppSessionsFileChangedSincePlan(t *testing.T) {
	f := newFake(t, "linux")
	f.write(userFile, userSettings)
	f.env.In = &changingReader{Reader: strings.NewReader("y\n"), change: func() { f.write(userFile, `{"new":1}`) }}
	code := f.appInstall(InstallOptions{AppSessions: true, KeepDays: new(int)}) // nothing else is asked first
	if code != ExitStopped || f.read(userFile) != `{"new":1}` || f.there(".local/bin/gateway") {
		t.Fatalf("%d %q\n%s", code, f.read(userFile), f.out)
	}
	contains(t, f.out.String(), "changed since the plan was made")

	f.env.In = strings.NewReader("")
	f.appInstall(InstallOptions{Yes: true, AppSessions: true})
	f.env.In = &changingReader{Reader: strings.NewReader("y\n"), change: func() { f.write(userFile, `{"newer":1}`) }}
	f.env.reader = nil
	if code := f.appUninstall(UninstallOptions{}); code != ExitStopped || f.read(userFile) != `{"newer":1}` {
		t.Fatalf("%d %q\n%s", code, f.read(userFile), f.out)
	}
	if !f.there(".config/llm-gateway/install-state.json") {
		t.Fatal("the state went although the hooks could not be taken out")
	}
}

func TestAppSessionsConfigDir(t *testing.T) {
	f := newFake(t, "linux")
	dir := filepath.Join(f.env.Home, "work")
	f.setEnv("CLAUDE_CONFIG_DIR", dir)
	f.appInstall(InstallOptions{Yes: true, AppSessions: true})
	if !f.there("work/settings.json") || f.there(userFile) {
		t.Fatalf("%s", f.out)
	}
	// a later install from a shell without it keeps the file the answer was about
	f.setEnv("CLAUDE_CONFIG_DIR", "")
	f.appInstall(InstallOptions{Yes: true})
	if !f.there("work/settings.json") || f.there(userFile) {
		t.Fatalf("%s", f.out)
	}
	// the flag asks again for this shell's file, and the old one is cleaned
	f.appInstall(InstallOptions{Yes: true, AppSessions: true})
	if f.there("work/settings.json") || !f.there(userFile) {
		t.Fatalf("%s", f.out)
	}
}

// Spec 076 AC7, and the version line.
func TestAppSessionsDoctor(t *testing.T) {
	f := newFake(t, "linux")
	check := func(c Client, id string) Result {
		t.Helper()
		for _, r := range Diagnose(f.env, c) {
			if r.ID == id {
				return r
			}
		}
		t.Fatalf("no check %s", id)
		return Result{}
	}
	f.appInstall(InstallOptions{Yes: true})
	if r := check(testAppClient(), "app-sessions"); r.Level != Pass || !strings.Contains(r.Detail, "off") {
		t.Fatalf("%+v", r)
	}
	if r := check(testAppClient(), "app-version"); r.Level != Pass || r.Detail != "none seen yet in an app session; last tested: 2.1.358" {
		t.Fatalf("%+v", r)
	}
	seen := testAppClient()
	seen.AppVersions = func(string) (string, string) { return "2.2.0", "2.1.358" }
	if r := check(seen, "app-version"); r.Level != Pass || r.Detail != "Claude Code 2.2.0 was seen last in an app session; last tested: 2.1.358" {
		t.Fatalf("%+v", r)
	}

	f.appInstall(InstallOptions{Yes: true, AppSessions: true})
	if r := check(testAppClient(), "app-sessions"); r.Level != Pass {
		t.Fatalf("%+v", r)
	}
	f.out.Reset()
	Doctor(f.env, testAppClient(), DoctorOptions{JSON: true})
	contains(t, f.out.String(), `"id": "app-sessions"`)

	if err := os.Remove(f.paths().Binary); err != nil {
		t.Fatal(err)
	}
	if r := check(testAppClient(), "app-sessions"); r.Level != Fail || r.Fix == "" || !strings.Contains(r.Detail, "not there") {
		t.Fatalf("%+v", r)
	}
	with := f.read(userFile)
	f.write(userFile, strings.Replace(with, `"`+appsession.HookStop+`": [`, `"Gone": [`, 1))
	if r := check(testAppClient(), "app-sessions"); r.Level != Fail || r.Fix == "" || !strings.Contains(r.Detail, appsession.HookStop) {
		t.Fatalf("%+v", r)
	}
	f.write(userFile, "{")
	if r := check(testAppClient(), "app-sessions"); r.Level != Fail {
		t.Fatalf("%+v", r)
	}
}

// A state file from before the question has no answer in it, which is not "no".
func TestAppSessionsOldState(t *testing.T) {
	f := newFake(t, "linux")
	p := f.paths()
	if err := os.MkdirAll(filepath.Dir(p.State), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p.State, []byte(`{"version":"1.2.0","files":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	f.answer("forever", "y", "y")
	f.appInstall(InstallOptions{})
	contains(t, f.out.String(), claudecode.AppHooksQuestion)
	if st := f.appState(); st == nil || !st.On {
		t.Fatalf("state %+v", st)
	}
}

// What a person reads when asked.
func TestGoldenAppSessionsQuestion(t *testing.T) {
	f := newFake(t, "linux")
	f.write(userFile, userSettings)
	f.answer("forever", "y", "n")
	f.appInstall(InstallOptions{})
	got := f.out.String()
	i := strings.Index(got, "Claude app sessions\n")
	j := strings.Index(got, "Plan\n")
	if i < 0 || j < i {
		t.Fatalf("%s", got)
	}
	golden(t, "install-app-question.txt", bytes.TrimRight([]byte(got[i:j]), "\n"))
}

// A run that is stopped between the state and the user's file leaves the record of what it was
// about to add, so a later install and uninstall give the file back as it was.
func TestAppSessionsStoppedBetweenTheWrites(t *testing.T) {
	f := newFake(t, "linux")
	f.write(userFile, userSettings)
	if code := f.appInstall(InstallOptions{Yes: true, AppSessions: true}); code != ExitOK {
		t.Fatalf("%d\n%s", code, f.out)
	}
	f.write(userFile, userSettings) // as if the second write never came
	for range 2 {
		if code := f.appInstall(InstallOptions{Yes: true}); code != ExitOK {
			t.Fatalf("%d\n%s", code, f.out)
		}
	}
	if code := f.appUninstall(UninstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("%d\n%s", code, f.out)
	}
	if got := f.read(userFile); got != userSettings {
		t.Fatalf("not byte for byte:\n%q", got)
	}
}

// Install writes the state before it adds hooks to the user's file, and after it takes them out.
func TestAppSessionsOrderOfWrites(t *testing.T) {
	f := newFake(t, "linux")
	f.write(userFile, userSettings)
	var pl plan
	pl.state.Backups = map[string]string{}
	planApp(f.env, testAppClient(), f.paths(), nil, InstallOptions{}, appChoice{answered: true, on: true, file: filepath.Join(f.env.Home, userFile)}, config.Defaults(), &pl)
	if len(pl.changes) != 1 || !pl.changes[0].afterState {
		t.Fatalf("adding: %+v", pl.changes)
	}
	pl.changes = nil
	f.write(userFile, string(mustAdd(t)))
	planApp(f.env, testAppClient(), f.paths(), nil, InstallOptions{}, appChoice{answered: true, file: filepath.Join(f.env.Home, userFile)}, config.Defaults(), &pl)
	if len(pl.changes) != 1 || pl.changes[0].afterState {
		t.Fatalf("removing: %+v", pl.changes)
	}
}

func mustAdd(t *testing.T) []byte {
	t.Helper()
	out, _, err := claudecode.AddAppHooks([]byte(userSettings), true, claudecode.AppHookLine("/b/gateway", "http://127.0.0.1:1", "/t"), nil)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// Turned off while the file cannot be edited: the record stays, doctor says that hooks are left,
// and the next run takes out all that install made.
func TestAppSessionsOffWhileBroken(t *testing.T) {
	f := newFake(t, "linux")
	f.write(userFile, userSettings)
	if code := f.appInstall(InstallOptions{Yes: true, AppSessions: true}); code != ExitOK {
		t.Fatalf("%d\n%s", code, f.out)
	}
	with := f.read(userFile)
	f.write(userFile, with+"oops")
	if code := f.appInstall(InstallOptions{Yes: true, NoAppSessions: true}); code != ExitOK {
		t.Fatalf("%d\n%s", code, f.out)
	}
	if st := f.appState(); st.On || st.File == "" || st.Made == nil {
		t.Fatalf("state %+v", st)
	}
	f.write(userFile, with)
	if code := f.appInstall(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("%d\n%s", code, f.out)
	}
	if got := f.read(userFile); got != userSettings {
		t.Fatalf("not byte for byte:\n%q", got)
	}
	if st := f.appState(); st.On || st.File != "" {
		t.Fatalf("state %+v", st)
	}
}

func (f *fake) recorded() *recording.Record {
	f.t.Helper()
	r, err := recording.Read(filepath.Join(filepath.Dir(f.paths().Token), recording.FileName))
	if err != nil {
		f.t.Fatal(err)
	}
	return r
}

// AC8 (D33): install records when recording was turned on or off, a second install moves
// nothing, and uninstall takes the record away.
func TestAppSessionsRecordsWhen(t *testing.T) {
	f := newFake(t, "linux")
	now := time.Date(2026, 12, 1, 8, 0, 0, 0, time.UTC)
	f.env.Now = func() time.Time { return now }
	run := func(o InstallOptions) {
		t.Helper()
		now = now.Add(24 * time.Hour)
		o.Yes = true
		if code := f.appInstall(o); code != ExitOK {
			t.Fatalf("%d\n%s", code, f.out)
		}
	}
	want := func(step string, on bool, day int) {
		t.Helper()
		r := f.recorded()
		if r == nil || r.On != on || r.Since.Day() != day || r.File != filepath.Join(f.env.Home, userFile) {
			t.Fatalf("%s: %+v, want on=%v since day %d", step, r, on, day)
		}
	}
	run(InstallOptions{}) // day 2
	want("not asked", false, 2)
	run(InstallOptions{NoAppSessions: true})
	want("answered no", false, 2)
	run(InstallOptions{AppSessions: true}) // day 4
	want("on", true, 4)
	run(InstallOptions{})
	run(InstallOptions{AppSessions: true})
	want("installed again", true, 4)
	run(InstallOptions{NoAppSessions: true}) // day 7
	want("off", false, 7)
	run(InstallOptions{})
	want("off, installed again", false, 7)
	run(InstallOptions{AppSessions: true}) // day 9
	want("on again", true, 9)

	// A settings file that is broken for a moment says nothing about the hooks.
	good := f.read(userFile)
	f.write(userFile, "{ broken")
	run(InstallOptions{}) // day 10
	want("while the file is broken", true, 9)
	run(InstallOptions{NoAppSessions: true}) // day 11: they cannot be taken out
	if r := f.recorded(); r == nil || r.On || !r.Left {
		t.Fatalf("off, with the hooks left in place: %+v", r)
	}
	f.write(userFile, good)
	run(InstallOptions{AppSessions: true}) // day 12
	want("on once more", true, 12)

	// The hooks were taken out by hand: it was off until this install put them back.
	f.write(userFile, "{}\n")
	run(InstallOptions{}) // day 13
	want("put back", true, 13)

	// The install state is lost: the hooks and the record are still there.
	if err := os.Remove(f.paths().State); err != nil {
		t.Fatal(err)
	}
	run(InstallOptions{})
	want("state lost", true, 13)

	if code := f.appUninstall(UninstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("%d\n%s", code, f.out)
	}
	if r := f.recorded(); r != nil {
		t.Fatalf("left after uninstall: %+v", r)
	}
	run(InstallOptions{}) // day 15: the old answer is gone, and so is what was recorded
	want("installed again without them", false, 15)
	if code := f.appUninstall(UninstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("%d\n%s", code, f.out)
	}
	f.write(userFile, "{ broken")
	run(InstallOptions{}) // day 16
	if r := f.recorded(); r == nil || r.On || r.Left {
		t.Fatalf("with a broken file that has no hooks: %+v", r)
	}
	f.write(userFile, string(mustAdd(t))+"{ broken")
	run(InstallOptions{}) // its old hooks turn nothing on when it is repaired
	if r := f.recorded(); r == nil || r.On || !r.Left {
		t.Fatalf("with a broken file that has hooks: %+v", r)
	}
	if code := f.appUninstall(UninstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("%d\n%s", code, f.out)
	}
	// Hooks by hand, and no record: nothing is claimed about the time.
	f.write(userFile, string(mustAdd(t)))
	run(InstallOptions{})
	if r := f.recorded(); r != nil {
		t.Fatalf("a time was made up: %+v", r)
	}
}

// Spec 076 D39: a user who was not asked about app sessions does not lose the install when "off"
// cannot be written; one who was, or who had them on, is told.
func TestAppSessionsOffCannotBeRecorded(t *testing.T) {
	f := newFake(t, "linux")
	if code := f.appInstall(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("%d\n%s", code, f.out)
	}
	path := filepath.Join(filepath.Dir(f.paths().Token), recording.FileName)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	p := f.paths()
	f.out.Reset()
	if err := recordUnasked(f.env, p, nil, filepath.Join(f.env.Home, userFile)); err != nil || !strings.Contains(f.out.String(), "warning: could not record") {
		t.Errorf("not asked: %v\n%s", err, f.out)
	}
	if err := recordApp(f.env, p, nil, false, false, "", false); err == nil {
		t.Error("answered no, and nothing said")
	}
}
