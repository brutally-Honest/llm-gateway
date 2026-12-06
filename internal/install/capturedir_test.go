package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Spec 052 #3: install writes the folder the service uses into capture.dir, and purge
// deletes the folder the config names. Every test runs in a fake HOME under t.TempDir().

const cfgRel = ".config/llm-gateway/config.yaml"

// serviceXDG makes the fake service manager's environment carry XDG_DATA_HOME=v.
func serviceXDG(f *fake, v string) {
	f.run.answers["systemctl --user show-environment"] = "LANG=C\nXDG_DATA_HOME=" + v + "\nPATH=/usr/bin\n"
}

func storeAt(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(dir, "gateway.db")
	if err := os.WriteFile(db, []byte("captures"), 0o600); err != nil {
		t.Fatal(err)
	}
	return db
}

func exists(path string) bool { _, err := os.Stat(path); return err == nil }

// AC3, AC4, E3: the shell's XDG_DATA_HOME differs from the service's. Install writes the
// service's folder (and names the store at the shell's); purge deletes the service's
// store, names it, and leaves the shell's folder alone.
func TestPurgeTargetsServiceStoreNotShells(t *testing.T) {
	f := newFake(t, "linux")
	shell := filepath.Join(f.env.Home, "shell-xdg")
	f.setEnv("XDG_DATA_HOME", shell)
	svcDir := filepath.Join(f.env.Home, ".local/share/llm-gateway") // the service env has no XDG_DATA_HOME
	shellDB := storeAt(t, filepath.Join(shell, "llm-gateway"))
	svcDB := storeAt(t, svcDir)

	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("install %d:\n%s", code, f.out)
	}
	out := f.out.String()
	contains(t, out, "Found a capture store at ~/shell-xdg/llm-gateway")
	contains(t, out, "left as it is")
	contains(t, f.read(cfgRel), "capture:\n  dir: "+`"`+svcDir+`"`+"\n")

	f.uninstall(UninstallOptions{Purge: true, Yes: true})
	out = f.out.String()
	contains(t, out, "captured data in ~/.local/share/llm-gateway and")
	contains(t, out, "Deleted ~/.config/llm-gateway and ~/.local/share/llm-gateway.")
	if exists(svcDB) {
		t.Fatal("the service's store survived purge")
	}
	if !exists(shellDB) {
		t.Fatal("purge deleted the shell's folder")
	}
}

// The service manager's own XDG_DATA_HOME decides when it is absolute; a relative one
// is ignored, as the service ignores it.
func TestInstallResolvesServiceXDG(t *testing.T) {
	f := newFake(t, "linux")
	f.setEnv("XDG_DATA_HOME", filepath.Join(f.env.Home, "shell-xdg"))
	svcXDG := filepath.Join(f.env.Home, "svc-xdg")
	serviceXDG(f, svcXDG)
	f.install(InstallOptions{Yes: true})
	contains(t, f.read(cfgRel), `dir: "`+filepath.Join(svcXDG, "llm-gateway")+`"`)

	r := newFake(t, "linux")
	serviceXDG(r, "relative/path")
	r.install(InstallOptions{Yes: true})
	contains(t, r.read(cfgRel), `dir: "`+filepath.Join(r.env.Home, ".local/share/llm-gateway")+`"`)
}

// E6: --no-service resolves from HOME alone, whatever the service manager says.
func TestInstallNoServiceUsesHomeAlone(t *testing.T) {
	f := newFake(t, "linux")
	f.setEnv("XDG_DATA_HOME", filepath.Join(f.env.Home, "shell-xdg"))
	serviceXDG(f, filepath.Join(f.env.Home, "svc-xdg"))
	f.install(InstallOptions{Yes: true, NoService: true})
	contains(t, f.read(cfgRel), `dir: "`+filepath.Join(f.env.Home, ".local/share/llm-gateway")+`"`)
}

// E3: a store at the service's path wins even when another sits at the shell's.
func TestServiceStoreWinsOverShellStore(t *testing.T) {
	f := newFake(t, "linux")
	shell := filepath.Join(f.env.Home, "shell-xdg")
	f.setEnv("XDG_DATA_HOME", shell)
	svcXDG := filepath.Join(f.env.Home, "svc-xdg")
	serviceXDG(f, svcXDG)
	storeAt(t, filepath.Join(svcXDG, "llm-gateway"))
	shellDB := storeAt(t, filepath.Join(shell, "llm-gateway"))
	f.install(InstallOptions{Yes: true})
	contains(t, f.read(cfgRel), `dir: "`+filepath.Join(svcXDG, "llm-gateway")+`"`)
	contains(t, f.out.String(), "Found a capture store at ~/shell-xdg/llm-gateway")
	if !exists(shellDB) {
		t.Fatal("the shell's store was touched")
	}
}

// E4, AC4: a capture: block without dir gets dir as its first child, at the children's
// indent; every other line, comments included, stays, and the file stays 0600 with a .bak.
func TestInstallAddsDirToExistingCaptureBlock(t *testing.T) {
	f := newFake(t, "linux")
	old := "# mine\nlisten_addr: 127.0.0.1:8197\n\ncapture:\n    # keep the queue small\n    queue_size: 64\n    workers: 1\nlog_level: debug\n"
	f.write(cfgRel, old)
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("install %d:\n%s", code, f.out)
	}
	svcDir := filepath.Join(f.env.Home, ".local/share/llm-gateway")
	want := "# mine\nlisten_addr: 127.0.0.1:8197\n\ncapture:\n    dir: \"" + svcDir + "\"\n    # keep the queue small\n    queue_size: 64\n    workers: 1\nlog_level: debug\n"
	if got := f.read(cfgRel); got != want {
		t.Fatalf("config:\n%s\nwant:\n%s", got, want)
	}
	if st, err := os.Stat(filepath.Join(f.env.Home, cfgRel)); err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("config mode %v %v", st, err)
	}
	if f.read(cfgRel+".bak") != old {
		t.Fatal("the original was not kept as a .bak")
	}
	before := f.read(cfgRel)
	f.install(InstallOptions{Yes: true})
	if f.read(cfgRel) != before {
		t.Fatal("a second install changed the config")
	}
}

// The .bak of an edited config is said once, in the Plan row, before install runs; the
// Notes do not repeat it, in a real run or in the dry run.
func TestCaptureDirBakSaidOnce(t *testing.T) {
	const cfg = "listen_addr: 127.0.0.1:8197\n"

	f := newFake(t, "linux")
	f.write(cfgRel, cfg)
	f.install(InstallOptions{Yes: true})
	plan := f.out.String()
	if i := strings.Index(plan, "Installed\n"); i >= 0 {
		plan = plan[:i]
	}
	contains(t, plan, "keeping a .bak of the current one")
	if n := strings.Count(plan, ".bak"); n != 1 {
		t.Errorf("Notes and Plan say .bak %d times:\n%s", n, plan)
	}

	// The dry run's Notes, then the config's header line; the diff and the state file's
	// preview hold paths and are not prose about the copy.
	d := newFake(t, "linux")
	d.write(cfgRel, cfg)
	d.install(InstallOptions{DryRun: true})
	dry := d.out.String()
	notes := dry
	if i := strings.Index(dry, "\n== "); i >= 0 {
		notes = dry[:i]
	}
	lacks(t, notes, ".bak")
	var header string
	for _, line := range strings.Split(dry, "\n") {
		if strings.HasPrefix(line, "== ") && strings.Contains(line, "(config): changed") {
			header = line
		}
	}
	if n := strings.Count(header, ".bak"); n != 1 {
		t.Errorf("dry run config line says .bak %d times: %q\n%s", n, header, dry)
	}
}

// No capture: at all: a block is appended and the existing lines are untouched.
func TestInstallAppendsCaptureBlock(t *testing.T) {
	f := newFake(t, "linux")
	old := "listen_addr: 127.0.0.1:8197 # mine\n"
	f.write(cfgRel, old)
	f.install(InstallOptions{Yes: true})
	got := f.read(cfgRel)
	if !strings.HasPrefix(got, old) {
		t.Fatalf("the file's lines changed:\n%s", got)
	}
	contains(t, got, "capture:\n  dir: \""+filepath.Join(f.env.Home, ".local/share/llm-gateway")+"\"\n")
}

// E5: a form install cannot edit safely is left as it is; the plan says so and prints
// the line to add by hand. Purge then falls back to the service's folder.
func TestInstallLeavesFlowStyleCapture(t *testing.T) {
	f := newFake(t, "linux")
	f.setEnv("XDG_DATA_HOME", filepath.Join(f.env.Home, "shell-xdg"))
	old := "listen_addr: 127.0.0.1:8197\ncapture: {queue_size: 64}\n"
	f.write(cfgRel, old)
	svcDir := filepath.Join(f.env.Home, ".local/share/llm-gateway")
	svcDB := storeAt(t, svcDir)
	shellDB := storeAt(t, filepath.Join(f.env.Home, "shell-xdg", "llm-gateway"))
	f.install(InstallOptions{Yes: true})
	if f.read(cfgRel) != old {
		t.Fatalf("config edited:\n%s", f.read(cfgRel))
	}
	out := f.out.String()
	contains(t, out, "Could not add capture.dir to ~/.config/llm-gateway/config.yaml")
	contains(t, out, `dir: "`+svcDir+`"`)

	f.uninstall(UninstallOptions{Purge: true, Yes: true})
	if exists(svcDB) || !exists(shellDB) {
		t.Fatalf("purge fell back wrongly: service store kept=%v, shell store kept=%v", exists(svcDB), exists(shellDB))
	}
}

// Anchors, tabs and a non-mapping capture are refused too.
func TestWithCaptureDirRefusals(t *testing.T) {
	for name, text := range map[string]string{
		"anchor":      "base: &b\n  x: 1\ncapture:\n  workers: 1\n",
		"empty":       "capture:\nlog_level: debug\n",
		"list":        "capture:\n  - a\n",
		"quoted key":  "\"capture\": {}\n",
		"inline":      "capture: null\n",
		"two":         "capture:\n  workers: 1\ncapture:\n  workers: 2\n",
		"crlf":        "listen_addr: 127.0.0.1:1\r\n",
		"tab":         "capture:\n\tworkers: 1\n",
		"doc marker":  "---\nlisten_addr: 127.0.0.1:1\n",
		"anchor tag":  "capture: &c\n  workers: 1\n",
		"alias value": "a: *x\n",
	} {
		if out, why := withCaptureDir(text, "/d"); why == "" {
			t.Errorf("%s: edited to %q", name, out)
		}
	}
}

// AC4: a capture.dir the user set is left alone: no write, no .bak.
func TestInstallLeavesSetCaptureDir(t *testing.T) {
	f := newFake(t, "linux")
	mine := filepath.Join(f.env.Home, "mine")
	old := "capture:\n  dir: " + mine + "\n"
	f.write(cfgRel, old)
	f.install(InstallOptions{Yes: true})
	if f.read(cfgRel) != old {
		t.Fatalf("config edited:\n%s", f.read(cfgRel))
	}
	if exists(filepath.Join(f.env.Home, cfgRel+".bak")) {
		t.Fatal("a .bak was written for an unchanged config")
	}
	lacks(t, f.out.String(), "Could not add capture.dir")
}

// A purge with an unreadable config falls back to the service's folder, never the shell's.
func TestPurgeFallsBackToServiceFolder(t *testing.T) {
	f := newFake(t, "linux")
	f.setEnv("XDG_DATA_HOME", filepath.Join(f.env.Home, "shell-xdg"))
	shellDB := storeAt(t, filepath.Join(f.env.Home, "shell-xdg", "llm-gateway"))
	svcDB := storeAt(t, filepath.Join(f.env.Home, ".local/share/llm-gateway"))
	f.install(InstallOptions{Yes: true})
	f.write(cfgRel, "listen_addr: [not valid\n")
	f.uninstall(UninstallOptions{Purge: true, Yes: true})
	if exists(svcDB) || !exists(shellDB) {
		t.Fatalf("service store kept=%v, shell store kept=%v", exists(svcDB), exists(shellDB))
	}
}

// Purge refuses a capture.dir that would take the home folder with it.
func TestPurgeRefusesUnsafeCaptureDir(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	f.write(cfgRel, "capture:\n  dir: "+f.env.Home+"\n")
	mark := f.write("keep.txt", "mine")
	if code := f.uninstall(UninstallOptions{Purge: true, Yes: true}); code != ExitStopped {
		t.Fatalf("code %d:\n%s", code, f.out)
	}
	if !exists(mark) || !exists(filepath.Join(f.env.Home, cfgRel)) {
		t.Fatal("purge deleted something")
	}
}

// A capture.dir naming a folder with no gateway.db is not deleted by purge: it is listed
// as kept, its files stay, and the rest of the purge goes on.
func TestPurgeKeepsCaptureDirWithoutStore(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	docs := filepath.Join(f.env.Home, "Documents", "llm")
	notes := f.write("Documents/llm/notes.txt", "mine")
	f.write(cfgRel, "capture:\n  dir: "+docs+"\n")
	if code := f.uninstall(UninstallOptions{Purge: true, Yes: true}); code != ExitOK {
		t.Fatalf("code %d:\n%s", code, f.out)
	}
	out := f.out.String()
	contains(t, out, "~/Documents/llm (holds files the gateway did not make; delete it by hand)")
	lacks(t, out, "captured data in ~/Documents/llm")
	if !exists(notes) {
		t.Fatal("purge deleted unrelated files")
	}
	if exists(filepath.Join(f.env.Home, ".config/llm-gateway")) {
		t.Fatal("the config folder was kept")
	}
}

// A capture.dir holding gateway.db is deleted, and the confirmation names it.
func TestPurgeDeletesCaptureDirWithStore(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	dir := filepath.Join(f.env.Home, "big", "captures")
	db := storeAt(t, dir)
	f.write(cfgRel, "capture:\n  dir: "+dir+"\n")
	f.uninstall(UninstallOptions{Purge: true, Yes: true})
	contains(t, f.out.String(), "captured data in ~/big/captures and")
	if exists(db) || exists(dir) {
		t.Fatal("the store folder survived purge")
	}
}

// capture.dir reaching the home folder through a symlinked parent passes the lexical
// check but is the same folder: purge refuses it and deletes nothing.
func TestPurgeRefusesCaptureDirReachingHomeThroughSymlink(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	db := storeAt(t, f.env.Home) // a gateway.db in the home folder itself
	mark := f.write("keep.txt", "mine")
	link := filepath.Join(t.TempDir(), "lnk")
	if err := os.Symlink(filepath.Dir(f.env.Home), link); err != nil {
		t.Fatal(err)
	}
	via := filepath.Join(link, filepath.Base(f.env.Home))
	f.write(cfgRel, "capture:\n  dir: "+via+"\n")
	if code := f.uninstall(UninstallOptions{Purge: true, Yes: true}); code != ExitStopped {
		t.Fatalf("code %d:\n%s", code, f.out)
	}
	for _, p := range []string{db, mark, filepath.Join(f.env.Home, cfgRel)} {
		if !exists(p) {
			t.Fatalf("%s deleted", p)
		}
	}
}

// A parent of the home folder, and the root, are refused.
func TestSafeToDelete(t *testing.T) {
	home := filepath.Join(t.TempDir(), "h", "u")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, dir := range map[string]string{
		"home":    home,
		"parent":  filepath.Dir(home),
		"grand":   filepath.Dir(filepath.Dir(home)),
		"root":    "/",
		"empty":   "",
		"relativ": "rel/dir",
	} {
		if safeToDelete(dir, home) {
			t.Errorf("%s %q judged safe", name, dir)
		}
	}
	if !safeToDelete(filepath.Join(home, "data"), home) || !safeToDelete(filepath.Join(filepath.Dir(home), "other"), home) {
		t.Error("a folder beside or under home judged unsafe")
	}
}

// A parent of the home folder named by capture.dir stops purge with nothing deleted.
func TestPurgeRefusesParentOfHome(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	parent := filepath.Dir(f.env.Home)
	storeAt(t, parent)
	f.write(cfgRel, "capture:\n  dir: "+parent+"\n")
	if code := f.uninstall(UninstallOptions{Purge: true, Yes: true}); code != ExitStopped {
		t.Fatalf("code %d:\n%s", code, f.out)
	}
	if !exists(filepath.Join(f.env.Home, cfgRel)) || !exists(filepath.Join(parent, "gateway.db")) {
		t.Fatal("something was deleted")
	}
}

// A capture.dir that is itself a symlink is kept and listed; its target is untouched.
func TestPurgeKeepsSymlinkedCaptureDir(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	target := filepath.Join(t.TempDir(), "real")
	db := storeAt(t, target)
	link := filepath.Join(f.env.Home, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	f.write(cfgRel, "capture:\n  dir: "+link+"\n")
	if code := f.uninstall(UninstallOptions{Purge: true, Yes: true}); code != ExitOK {
		t.Fatalf("code %d:\n%s", code, f.out)
	}
	contains(t, f.out.String(), "~/link (a symlink; not deleted)")
	lacks(t, f.out.String(), "Deleted ~/.config/llm-gateway and ~/link")
	if !exists(db) {
		t.Fatal("the link's target was deleted")
	}
	if _, err := os.Lstat(link); err != nil {
		t.Fatal("the link was removed")
	}
}

// A gateway.db that is a symlink does not make the folder the gateway's.
func TestPurgeKeepsFolderWithSymlinkedDB(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	real := f.write("elsewhere/gateway.db", "x")
	dir := filepath.Join(f.env.Home, "caps")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(dir, "gateway.db")); err != nil {
		t.Fatal(err)
	}
	f.write(cfgRel, "capture:\n  dir: "+dir+"\n")
	f.uninstall(UninstallOptions{Purge: true, Yes: true})
	contains(t, f.out.String(), "~/caps (holds files the gateway did not make; delete it by hand)")
	if !exists(real) || !exists(dir) {
		t.Fatal("something was deleted")
	}
}

// A folder with gateway.db plus a file the gateway did not make is kept, every file intact.
func TestPurgeKeepsFolderWithForeignFile(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	dir := filepath.Join(f.env.Home, "caps")
	db := storeAt(t, dir)
	other := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(other, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.write(cfgRel, "capture:\n  dir: "+dir+"\n")
	if code := f.uninstall(UninstallOptions{Purge: true, Yes: true}); code != ExitOK {
		t.Fatalf("code %d:\n%s", code, f.out)
	}
	contains(t, f.out.String(), "~/caps (holds files the gateway did not make; delete it by hand)")
	for _, p := range []string{db, other} {
		if !exists(p) {
			t.Fatalf("%s deleted", p)
		}
	}
}

// Everything the gateway makes there, and an empty folder, may be deleted.
func TestPurgeDeletesFolderOfGatewayFilesAndEmptyFolder(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	dir := filepath.Join(f.env.Home, "caps")
	for _, n := range []string{"gateway.db", "gateway.db-wal", "gateway.db-shm", "last-shutdown.json", "blobs/ab/x", "view-cache/v/y"} {
		f.write("caps/"+n, "x")
	}
	f.write(cfgRel, "capture:\n  dir: "+dir+"\n")
	f.uninstall(UninstallOptions{Purge: true, Yes: true})
	if exists(dir) {
		t.Fatal("the gateway's own folder survived")
	}
	e := newFake(t, "linux")
	e.install(InstallOptions{Yes: true})
	empty := filepath.Join(e.env.Home, "empty")
	if err := os.MkdirAll(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	e.write(cfgRel, "capture:\n  dir: "+empty+"\n")
	e.uninstall(UninstallOptions{Purge: true, Yes: true})
	if exists(empty) {
		t.Fatal("an empty folder survived")
	}
}

// onRead is an input that runs fn when it is first read, as a user acts while the
// confirmation question is open.
type onRead struct {
	fn   func()
	done bool
}

func (r *onRead) Read(p []byte) (int, error) {
	if !r.done {
		r.done = true
		r.fn()
	}
	return copy(p, "y\n"), nil
}

// A file dropped into the folder while the question is open is not deleted with it.
func TestPurgeRechecksFolderBeforeDeleting(t *testing.T) {
	f := newFake(t, "linux")
	f.install(InstallOptions{Yes: true})
	dir := filepath.Join(f.env.Home, "caps")
	db := storeAt(t, dir)
	f.write(cfgRel, "capture:\n  dir: "+dir+"\n")
	late := filepath.Join(dir, "late.txt")
	f.env.In = &onRead{fn: func() {
		if err := os.WriteFile(late, []byte("mine"), 0o600); err != nil {
			t.Error(err)
		}
	}}
	f.env.reader = nil
	f.out.Reset()
	if code := Uninstall(f.env, testClient(), UninstallOptions{Purge: true}); code != ExitOK {
		t.Fatalf("code %d:\n%s", code, f.out)
	}
	out := f.out.String()
	contains(t, out, "~/caps (holds files the gateway did not make; delete it by hand)")
	lacks(t, out, "Deleted ~/.config/llm-gateway and ~/caps")
	if !exists(db) || !exists(late) {
		t.Fatal("the folder was deleted")
	}
}

// systemd quotes a value with a space as $'...': it is unquoted; one that can't be
// parsed falls back to HOME with a plan note.
func TestInstallParsesQuotedServiceXDG(t *testing.T) {
	f := newFake(t, "linux")
	base := filepath.Join(f.env.Home, "my data")
	serviceXDG(f, "$'"+base+"'")
	f.install(InstallOptions{Yes: true})
	contains(t, f.read(cfgRel), `dir: "`+filepath.Join(base, "llm-gateway")+`"`)

	for in, want := range map[string]string{
		`$'/a\\b'`:      `/a\b`,
		`$'/it\'s'`:     `/it's`,
		`$'/a\nb\tc'`:   "/a\nb\tc",
		`$'/a\x20b'`:    "/a b",
		`$'/a\a\b\f\v'`: "/a\a\b\f\v",
		`/plain`:        "/plain",
	} {
		if got, ok := unquoteShowEnv(in); !ok || got != want {
			t.Errorf("%s: got %q %v", in, got, ok)
		}
	}
	for _, bad := range []string{`$'/a\q'`, `$'/a`, `$'/a\x2'`, `'/a b'`} {
		if _, ok := unquoteShowEnv(bad); ok {
			t.Errorf("%s parsed", bad)
		}
	}

	g := newFake(t, "linux")
	serviceXDG(g, `$'/bad\q'`)
	g.install(InstallOptions{Yes: true})
	contains(t, g.out.String(), "Could not read XDG_DATA_HOME from the service manager's environment")
	contains(t, g.read(cfgRel), `dir: "`+filepath.Join(g.env.Home, ".local/share/llm-gateway")+`"`)
}

// launchd reads the manager's variable with launchctl getenv.
func TestLaunchdDataHome(t *testing.T) {
	f := newFake(t, "darwin")
	f.run.answers["launchctl getenv XDG_DATA_HOME"] = "/Users/x/data\n"
	l := &launchd{env: f.env}
	if got, ok := l.DataHome(); got != "/Users/x/data" || !ok {
		t.Fatalf("got %q", got)
	}
	if got := serviceDataDir(&Env{Home: "/h", Run: f.run, Service: l}, false); got != "/Users/x/data/llm-gateway" {
		t.Fatalf("dir %q", got)
	}
}
