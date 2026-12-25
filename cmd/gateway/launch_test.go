package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/launch"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// aLaunch is what one launch learned from its settings file.
type aLaunch struct{ id, proxy, hooks string }

// readLaunch reads the settings file as the client does: the proxy from env, the hook's
// address and headers from the hooks.
func readLaunch(t *testing.T, doc []byte) aLaunch {
	t.Helper()
	var s struct {
		Env   map[string]string
		Hooks map[string][]struct {
			Hooks []struct {
				URL     string
				Headers map[string]string
			}
		}
	}
	if err := json.Unmarshal(doc, &s); err != nil {
		t.Fatalf("settings: %v\n%s", err, doc)
	}
	l := aLaunch{proxy: s.Env["HTTPS_PROXY"]}
	for _, entries := range s.Hooks {
		l.hooks, l.id = entries[0].Hooks[0].URL, entries[0].Hooks[0].Headers[launch.Header]
	}
	return l
}

// prompt sends a hook event of session, as the client does.
func (l aLaunch) prompt(t *testing.T, session string) {
	t.Helper()
	body := strings.Replace(hookBody, hookFixture.SessionID, session, 1)
	header := map[string]string{}
	if l.id != "" {
		header[launch.Header] = l.id
	}
	if code, err := do(t, http.MethodPost, l.hooks, header, body); err != nil || code != http.StatusOK {
		t.Fatalf("hook: %d, %v", code, err)
	}
}

// connect opens a tunnel to target through the launch's proxy URL and closes it.
func (l aLaunch) connect(t *testing.T, target string) {
	t.Helper()
	u, err := url.Parse(l.proxy)
	if err != nil {
		t.Fatal(err)
	}
	c, err := net.Dial("tcp", u.Host)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	auth := ""
	if u.User != nil {
		auth = "Proxy-Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(u.User.String())) + "\r\n"
	}
	if _, err := io.WriteString(c, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n"+auth+"\r\n"); err != nil {
		t.Fatal(err)
	}
	if status, err := bufio.NewReader(c).ReadString('\n'); err != nil || !strings.Contains(status, " 200 ") {
		t.Fatalf("CONNECT = %q, %v", status, err)
	}
}

func ports(t *testing.T, rows []store.EffectRow, err error) []string {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, r := range rows {
		if r.Kind == string(core.EffectNetConn) {
			out = append(out, strconv.Itoa(r.Port))
		}
	}
	slices.Sort(out)
	return out
}

func portOf(addr string) string { _, p, _ := net.SplitHostPort(addr); return p }

// Spec 065 AC3, AC5, AC6, AC13, through the running gateway: two sessions at once keep their
// own connections, one made before the first hook event included. An untagged connection, an
// old function's, is unassigned as before. The launch id and the proxy credentials are in no
// log line and in no byte of the store.
func TestRun_ConnectionsPerLaunch(t *testing.T) {
	dir := t.TempDir()
	g, api := startCapturing(t, captureEnv(dir, jsonUpstream(t), map[string]string{
		"GATEWAY_UI_LISTEN_ADDR":                   "127.0.0.1:0",
		"GATEWAY_EFFECTS_NETWORK_HTTP_PROXY_ADDR":  "127.0.0.1:0",
		"GATEWAY_EFFECTS_NETWORK_SOCKS_PROXY_ADDR": "127.0.0.1:0",
	}), nil)
	installed := claudecode.SettingsDoc(strings.TrimPrefix(api, "http://"), &claudecode.NetSettings{HTTPProxyAddr: proxyAddr(g)})
	tagged := func(id string) aLaunch {
		doc, ok, err := claudecode.TagSettings(installed, id)
		if err != nil || !ok {
			t.Fatalf("tag: %v, %v", ok, err)
		}
		return readLaunch(t, doc)
	}
	const idA, idB, idC = "launch-00000000000000aa", "launch-00000000000000bb", "launch-00000000000000cc"
	a, b, never := tagged(idA), tagged(idB), tagged(idC)
	old := readLaunch(t, installed)
	if old.id != "" || a.id != idA {
		t.Fatalf("launches %+v, %+v", old, a)
	}
	target := map[string]string{}
	for _, n := range []string{"early", "a", "b", "old", "never"} {
		target[n] = holdingTarget(t)
	}
	a.connect(t, target["early"]) // over before session A says anything
	a.prompt(t, "session-a")
	b.prompt(t, "session-b")
	// Both launches are known once both events are stored.
	r := openReader(t, dir).WithContext(context.Background())
	waitFor(t, func() bool {
		x, _ := r.HookEvents(core.PrincipalLocal, claudecode.Name, "session-a")
		y, _ := r.HookEvents(core.PrincipalLocal, claudecode.Name, "session-b")
		return len(x) == 1 && len(y) == 1
	})
	b.connect(t, target["b"])
	a.connect(t, target["a"])
	old.connect(t, target["old"])
	never.connect(t, target["never"])
	if code := g.stop(); code != exitOK {
		t.Fatalf("exit %d", code)
	}
	r = openReader(t, dir).WithContext(context.Background())
	session := func(key string) []string {
		rows, err := r.SessionEffects(store.SessionIdent{Principal: core.PrincipalLocal, Client: claudecode.Name, Key: key})
		return ports(t, rows, err)
	}
	want := func(name string, got []string, names ...string) {
		t.Helper()
		var w []string
		for _, n := range names {
			w = append(w, portOf(target[n]))
		}
		slices.Sort(w)
		if !slices.Equal(got, w) {
			t.Errorf("%s has %v, want %v (%v)", name, got, w, names)
		}
	}
	want("session A", session("session-a"), "early", "a")
	want("session B", session("session-b"), "b")
	rows, err := r.ListUnassigned(0, 50)
	want("unassigned", ports(t, rows, err), "old", "never")

	secrets := []string{idA, idB, idC, base64.StdEncoding.EncodeToString([]byte(idA + ":x"))}
	clean := func(where string, data []byte) {
		for _, s := range secrets {
			if bytes.Contains(data, []byte(s)) {
				t.Errorf("%s holds %q", where, s)
			}
		}
	}
	clean("the log", []byte(g.stdout.String()))
	files := 0
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(p)
		files++
		clean(p, data)
		return err
	})
	if err != nil || files == 0 {
		t.Fatalf("%d store files read (%v)", files, err)
	}
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for range 500 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("waited 5 s for nothing")
}

// realFunction is a home folder with the built gateway, the installed settings file and the
// function `gateway install` writes, sourced by a shell that has a fake claude on PATH.
type realFunction struct{ home, bin, launches, rc, settings, seen string }

func newRealFunction(t *testing.T, gatewayBin, api, tokenFile string, settings []byte) realFunction {
	t.Helper()
	home := t.TempDir()
	f := realFunction{home: home, bin: filepath.Join(home, "bin"), launches: filepath.Join(home, "state", launch.DirName),
		rc: filepath.Join(home, "rc"), settings: filepath.Join(home, "installed.json"), seen: filepath.Join(home, "seen")}
	local := filepath.Join(home, ".local", "bin")
	for _, d := range []string{f.bin, local} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(gatewayBin, filepath.Join(local, "gateway")); err != nil {
		t.Fatal(err)
	}
	// The fake claude keeps what it was given while it runs: its pid, its arguments, the
	// names and modes in the launches folder, and its settings.
	fake := `#!/bin/sh
{ echo "$$"; echo "$*"; ls -l "` + f.launches + `" 2>/dev/null | grep json; } >"` + f.seen + `"
cp "$2" "` + f.seen + `.json"
exit 7
`
	for p, data := range map[string]string{
		f.rc:                           claudecode.ShellFunc(api, "$HOME/installed.json", "", "$HOME/.local/bin/gateway", tokenFile, f.launches),
		f.settings:                     string(settings),
		filepath.Join(f.bin, "claude"): fake,
	} {
		if err := os.WriteFile(p, []byte(data), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return f
}

// run calls claude in shell and returns its status, its stderr, what the fake claude saw and
// the settings it was given.
func (f realFunction) run(t *testing.T, shell string) (status, stderr string, seen []string, settings []byte) {
	t.Helper()
	args := []string{"-c", `. "$HOME/rc"; claude one two; echo "status $?"`}
	if shell == "zsh" {
		args = append([]string{"-f"}, args...)
	}
	cmd := exec.Command(shell, args...)
	cmd.Env = []string{"PATH=" + f.bin + ":/usr/bin:/bin", "HOME=" + f.home}
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("%s: %v\n%s", shell, err, errb.String())
	}
	data, err := os.ReadFile(f.seen)
	if err != nil {
		t.Fatalf("claude did not start: %v\n%s", err, errb.String())
	}
	doc, _ := os.ReadFile(f.seen + ".json")
	return strings.TrimSpace(string(out)), errb.String(), strings.Split(strings.TrimSpace(string(data)), "\n"), doc
}

// Spec 065 AC7, AC8, AC9, AC10 with the built gateway and the function install writes, in
// bash and zsh: while claude runs there is one file, of mode 0600, named after claude's own
// pid; after it ends the file is gone, and a file left by a launch that was killed went at
// the start. When the folder cannot be used claude starts with the installed file and one
// line on stderr.
func TestBinary_LaunchSettings(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "gateway")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Env = buildEnv()
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	token := filepath.Join(t.TempDir(), "state", "gateway-token")
	api, _ := startWithToken(t, token)
	installed := claudecode.SettingsDoc(strings.TrimPrefix(api, "http://"), &claudecode.NetSettings{HTTPProxyAddr: "127.0.0.1:9"})
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	for _, shell := range []string{"bash", "zsh"} {
		t.Run(shell, func(t *testing.T) {
			if _, err := exec.LookPath(shell); err != nil {
				t.Skipf("%s is not installed", shell)
			}
			f := newRealFunction(t, bin, api, token, installed)
			stale, err := launch.Write(f.launches, gone.Process.Pid, "launch-00000000000000dd", []byte("{}"))
			if err != nil {
				t.Fatal(err)
			}
			ids := map[string]bool{}
			for range 2 {
				status, stderr, seen, doc := f.run(t, shell)
				if status != "status 7" || stderr != "" {
					t.Fatalf("%q, stderr %q", status, stderr)
				}
				l := readLaunch(t, doc)
				path := filepath.Join(f.launches, seen[0]+"-"+l.id+".json")
				if !launch.Valid(l.id) || l.proxy != "http://"+l.id+":x@127.0.0.1:9" || seen[1] != "--settings "+path+" one two" {
					t.Fatalf("claude saw %q with %+v", seen, l)
				}
				if len(seen) != 3 || !strings.HasPrefix(seen[2], "-rw-------") || !strings.HasSuffix(seen[2], filepath.Base(path)) {
					t.Fatalf("files while claude ran: %q (the stale one is %s)", seen[2:], filepath.Base(stale))
				}
				if left, _ := os.ReadDir(f.launches); len(left) != 0 {
					t.Fatalf("left after claude ended: %v", left)
				}
				ids[l.id] = true
			}
			if len(ids) != 2 {
				t.Fatalf("two launches share an id: %v", ids)
			}

			if err := os.Remove(f.launches); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f.launches, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			status, stderr, seen, doc := f.run(t, shell)
			if status != "status 7" || seen[1] != "--settings "+f.settings+" one two" || !bytes.Equal(doc, installed) {
				t.Fatalf("%q, claude saw %q", status, seen)
			}
			if want := "llm-gateway: this launch is not tagged (its settings file could not be written: something else is in its place); run gateway doctor\n"; stderr != want {
				t.Fatalf("stderr %q, want %q", stderr, want)
			}
		})
	}
}

// Spec 065: the command's own answers. Its errors name no path and nothing of the settings.
func TestLaunchSettings_Command(t *testing.T) {
	dir := filepath.Join(t.TempDir(), launch.DirName)
	file := func(doc string) string {
		p := filepath.Join(t.TempDir(), "s.json")
		if err := os.WriteFile(p, []byte(doc), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	call := func(args ...string) (code int, out, errs string) {
		var o, e bytes.Buffer
		code = run(context.Background(), deps{args: append([]string{"launch-settings"}, args...), stdout: &o, stderr: &e, lookupEnv: func(string) (string, bool) { return "", false }})
		return code, o.String(), e.String()
	}
	plain := file(`{"env":{"A":"b"}}`)
	if code, out, errs := call("-dir", dir, "-settings", plain); code != 0 || out != plain+"\n" || errs != "" {
		t.Errorf("nothing to tag: %d %q %q", code, out, errs)
	}
	code, out, errs := call("-dir", dir, "-settings", file(`{"env":{"HTTPS_PROXY":"http://127.0.0.1:1"}}`))
	form := regexp.MustCompile(`^` + regexp.QuoteMeta(dir) + `/` + strconv.Itoa(os.Getppid()) + `-launch-[0-9a-f]{16}\.json\n$`)
	if code != 0 || !form.MatchString(out) || errs != "" {
		t.Errorf("tagged: %d %q %q", code, out, errs)
	}
	for name, c := range map[string]struct {
		settings, want string
	}{
		"missing": {filepath.Join(dir, "none"), "its settings file could not be read: file or folder missing"},
		"broken":  {file(`{"env": s3cret`), "the settings file is not a JSON object"},
	} {
		code, out, errs := call("-dir", dir, "-settings", c.settings)
		if code != 1 || out != "" || errs != "llm-gateway: this launch is not tagged ("+c.want+"); run gateway doctor\n" {
			t.Errorf("%s: %d %q %q", name, code, out, errs)
		}
	}
	for _, args := range [][]string{{}, {"-dir", "rel", "-sweep"}, {"-dir", dir}, {"-dir", dir, "-sweep", "-settings", plain}, {"-dir", dir, "-sweep", "more"}, {"-nope"}} {
		if code, out, errs := call(args...); code != exitConfig || out != "" || !strings.HasPrefix(errs, "Usage: gateway launch-settings ") {
			t.Errorf("%q: %d %q %q", args, code, out, errs)
		}
	}
	if code, out, _ := call("-h"); code != 0 || !strings.Contains(out, "-sweep") {
		t.Errorf("help: %d %q", code, out)
	}
}

// Spec 065 AC10: a gateway that starts removes the files of launches that are gone.
func TestRun_SweepsLaunchesAtStart(t *testing.T) {
	state := t.TempDir()
	if err := os.Chmod(state, 0o700); err != nil {
		t.Fatal(err)
	}
	gone := exec.Command("true")
	if err := gone.Run(); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(state, launch.DirName)
	stale, err := launch.Write(dir, gone.Process.Pid, "launch-00000000000000dd", nil)
	if err != nil {
		t.Fatal(err)
	}
	live, err := launch.Write(dir, os.Getpid(), "launch-00000000000000ee", nil)
	if err != nil {
		t.Fatal(err)
	}
	startWithToken(t, filepath.Join(state, "gateway-token"))
	if _, err := os.Stat(stale); err == nil {
		t.Error("the file of a launch that is gone is still there")
	}
	if _, err := os.Stat(live); err != nil {
		t.Errorf("the file of a running launch: %v", err)
	}
}
