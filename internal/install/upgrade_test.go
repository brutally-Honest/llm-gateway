package install

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"database/sql"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// oldStore puts the store that the real 1.3.0 wrote in the gateway's data folder.
func oldStore(t *testing.T, f *fake) string {
	t.Helper()
	dir := f.paths().DataDir
	src, err := os.Open("../../cmd/gateway/testdata/store_v1_3_0.tar.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = src.Close() }()
	z, err := gzip.NewReader(src)
	if err != nil {
		t.Fatal(err)
	}
	for r := tar.NewReader(z); ; {
		h, err := r.Next()
		if errors.Is(err, io.EOF) {
			return dir
		}
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, filepath.Clean("/"+h.Name))
		if h.Typeflag == tar.TypeDir {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func storeVersion(t *testing.T, dir string) (v int) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(dir, store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// reinstallable is an older install with a store of that time: its binary is not this one's.
func reinstallable(t *testing.T) (*fake, string) {
	t.Helper()
	f := installed(t)
	f.write(".local/bin/gateway", "the gateway from before")
	f.run.outputs = nil
	return f, oldStore(t, f)
}

func svcCalls(f *fake) (out []string) {
	for _, o := range f.run.outputs {
		if strings.HasPrefix(o, "fake-svc") {
			out = append(out, o)
		}
	}
	return out
}

// 079 AC12: install says what an open session will see before it stops anything, stops the
// service, upgrades the store while showing how far it is, and starts the new gateway.
func TestInstall_UpgradesTheStore(t *testing.T) {
	f, dir := reinstallable(t)
	f.env.Interactive = false // --yes asks nothing
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	if got := svcCalls(f); !slices.Equal(got, []string{"fake-svc pause", "fake-svc start"}) {
		t.Errorf("service commands = %v", got)
	}
	out := strings.Join(strings.Fields(f.out.String()), " ")
	at := -1
	for _, want := range []string{"an open `claude` session gets no answer, and a new one is not recorded", "fake-svc pause",
		"store the repeated messages of its", "fake-svc start", "Upgrading the store: step 1 of 4", "step 2 of 4", "step 4 of 4", "Store upgraded in",
		"Gateway answers"} {
		i := strings.Index(out, want)
		if i < 0 {
			t.Errorf("the output lacks %q:\n%s", want, f.out)
		} else if i < at {
			t.Errorf("%q comes too early:\n%s", want, f.out)
		}
		at = max(at, i)
	}
	if v := storeVersion(t, dir); v < 11 {
		t.Errorf("the store has version %d", v)
	}
	if got := f.read(".local/bin/gateway"); strings.Contains(got, "from before") {
		t.Error("the binary was not replaced")
	}
	if r := results(f)["store"]; r.Level != Pass {
		t.Errorf("doctor: %+v", r)
	}

	// Again: nothing to do.
	f.run.outputs = nil
	f.svc.running = true
	before := f.snapshot()
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	lacks(t, f.out.String(), "pgrad")
	if got := svcCalls(f); len(got) != 0 {
		t.Errorf("service commands = %v", got)
	}
	for k, v := range f.snapshot() {
		if before[k] != v {
			t.Errorf("the second install changed %s", k)
		}
	}
}

// The dry run shows the upgrade and does nothing of it.
func TestInstall_UpgradeDryRun(t *testing.T) {
	f, dir := reinstallable(t)
	before := f.snapshot()
	if code := f.install(InstallOptions{DryRun: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	contains(t, f.out.String(), "upgraded, with the service stopped")
	contains(t, f.out.String(), "fake-svc pause")
	if len(svcCalls(f)) != 0 || storeVersion(t, dir) != 9 {
		t.Error("the dry run did something")
	}
	for k, v := range f.snapshot() {
		if before[k] != v && !strings.HasSuffix(k, "-shm") && !strings.HasSuffix(k, "-wal") {
			t.Errorf("the dry run changed %s", k)
		}
	}
}

// 079 AC9, AC12: with too little room, install stops before it stops the gateway.
func TestInstall_UpgradeWithoutRoom(t *testing.T) {
	f, dir := reinstallable(t)
	f.env.FreeBytes = func(string) (uint64, bool) { return 50 << 20, true }
	if code := f.install(InstallOptions{Yes: true}); code != ExitStopped {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	contains(t, strings.Join(strings.Fields(f.out.String()), " "), "of free disk space and 50.0 MiB is free")
	contains(t, f.out.String(), "Nothing was written")
	if len(svcCalls(f)) != 0 || storeVersion(t, dir) != 9 || f.read(".local/bin/gateway") != "the gateway from before" {
		t.Error("something was done")
	}
}

// 079 AC12: an upgrade that fails or is stopped leaves the store, starts the gateway that was
// there and says so; nothing is installed.
func TestInstall_UpgradeFails(t *testing.T) {
	for _, how := range []string{"stopped", "stopped in the pause", "damaged", "will not stop", "will not start"} {
		t.Run(how, func(t *testing.T) {
			f, dir := reinstallable(t)
			want := []string{"fake-svc pause", "fake-svc start"}
			say := []string{"The store is as it was, and nothing was installed.", "runs again"}
			switch how {
			case "stopped", "will not start":
				f.env.Interrupts = func(ctx context.Context) (context.Context, context.CancelFunc) {
					ctx, stop := context.WithCancel(ctx)
					stop()
					return ctx, stop
				}
				say = append(say, "was stopped")
				if how == "will not start" {
					f.run.fail["fake-svc start"] = true
					say[1] = "The gateway is not running. Start the one that was installed before"
				}
			case "stopped in the pause":
				// The signals are held before the service is stopped.
				held := false
				f.env.Interrupts = func(ctx context.Context) (context.Context, context.CancelFunc) {
					held = true
					if len(svcCalls(f)) != 0 {
						t.Error("the service was stopped before the signals were held")
					}
					ctx, stop := context.WithCancel(ctx)
					stop()
					return ctx, func() {
						if got := svcCalls(f); held && len(got) != 2 {
							t.Errorf("the signals were let go after %v", got)
						}
					}
				}
			case "damaged":
				db, err := sql.Open("sqlite", filepath.Join(dir, store.DBName))
				if err != nil {
					t.Fatal(err)
				}
				if _, err := db.Exec(`CREATE TABLE event_shares (x)`); err != nil {
					t.Fatal(err)
				}
				_ = db.Close()
				say = append(say, "could not be upgraded")
			case "will not stop":
				f.run.fail["fake-svc pause"] = true
				want = want[:1] // it still runs
				say = append(say, "stopping the gateway")
			}
			if code := f.install(InstallOptions{Yes: true}); code != ExitStopped {
				t.Fatalf("exit %d\n%s", code, f.out)
			}
			out := strings.Join(strings.Fields(f.out.String()), " ")
			for _, s := range say {
				contains(t, out, s)
			}
			if got := svcCalls(f); !slices.Equal(got, want) {
				t.Errorf("service commands = %v, want %v", got, want)
			}
			if storeVersion(t, dir) != 9 || f.read(".local/bin/gateway") != "the gateway from before" {
				t.Error("the store or the binary changed")
			}
		})
	}
}

// 079 AC12: Ctrl+C while the file is made smaller comes after the store is upgraded, and the
// gateway from before cannot open it: the install goes on and says so, and so does doctor.
func TestInstall_StoppedWhileTheFileGetsSmaller(t *testing.T) {
	f, dir := reinstallable(t)
	var stop context.CancelFunc
	f.env.Interrupts = func(ctx context.Context) (context.Context, context.CancelFunc) {
		ctx, stop = context.WithCancel(ctx)
		return ctx, stop
	}
	f.env.Out = writerFunc(func(b []byte) (int, error) {
		if strings.Contains(string(b), "step 4 of 4") {
			stop()
		}
		return f.out.Write(b)
	})
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	out := strings.Join(strings.Fields(f.out.String()), " ")
	contains(t, out, "but its file is not smaller yet")
	contains(t, out, "The install goes on")
	if got := svcCalls(f); !slices.Equal(got, []string{"fake-svc pause", "fake-svc start"}) {
		t.Errorf("service commands = %v", got)
	}
	if v := storeVersion(t, dir); v < 11 || strings.Contains(f.read(".local/bin/gateway"), "from before") {
		t.Errorf("store %d, or the old binary", v)
	}
	if r := results(f)["store"]; r.Level != Warn || !strings.Contains(r.Detail, "not smaller yet") {
		t.Errorf("doctor: %+v", r)
	}
}

type writerFunc func([]byte) (int, error)

func (w writerFunc) Write(b []byte) (int, error) { return w(b) }

// An upgrade that failed on a store that cannot be read afterwards: install does not say that the
// store is as it was.
func TestInstall_UpgradeEndsUnknown(t *testing.T) {
	f, dir := reinstallable(t)
	var stop context.CancelFunc
	f.env.Out = writerFunc(func(b []byte) (int, error) {
		if strings.Contains(string(b), "Upgrading the store: step 1") {
			for _, n := range []string{"", "-wal", "-shm"} {
				_ = os.Remove(filepath.Join(dir, store.DBName+n))
			}
			if err := os.WriteFile(filepath.Join(dir, store.DBName), []byte("not a database, long enough to be read as one"), 0o600); err != nil {
				t.Error(err)
			}
			stop()
		}
		return f.out.Write(b)
	})
	f.env.Interrupts = func(ctx context.Context) (context.Context, context.CancelFunc) {
		ctx, stop = context.WithCancel(ctx)
		return ctx, stop
	}
	if code := f.install(InstallOptions{Yes: true}); code != ExitStopped {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	out := strings.Join(strings.Fields(f.out.String()), " ")
	contains(t, out, "it is not known whether it is upgraded")
	lacks(t, out, "The store is as it was")
	if got := svcCalls(f); !slices.Equal(got, []string{"fake-svc pause", "fake-svc start"}) {
		t.Errorf("service commands = %v", got)
	}
}

// Without the service, the gateway's own start does the upgrade, and install says so.
func TestInstall_UpgradeWithoutService(t *testing.T) {
	f := newFake(t, "linux")
	dir := oldStore(t, f)
	if code := f.install(InstallOptions{Yes: true, NoService: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	contains(t, strings.Join(strings.Fields(f.out.String()), " "), "The gateway upgrades it when you start it, before it answers")
	if storeVersion(t, dir) != 9 {
		t.Error("the store was upgraded under a gateway install does not manage")
	}
}

// The wait for the new gateway does not count the time in which it works on its store.
func TestInstall_WaitsForAStartThatUpgrades(t *testing.T) {
	f := installed(t)
	dir := f.paths().DataDir
	lock, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	if r := results(f)["store"]; r.Level == Fail {
		t.Errorf("doctor: %+v", r)
	}
	var slept time.Duration
	f.healthy = false
	f.env.Sleep = func(d time.Duration) {
		if slept += d; slept > 5*time.Minute && lock != nil {
			_ = lock.Close()
			lock, f.healthy = nil, true
		}
	}
	cfg, err := f.env.LoadConfig(f.paths().Config)
	if err != nil {
		t.Fatal(err)
	}
	if !waitHealthy(f.env, cfg, dir) || slept < 5*time.Minute {
		t.Errorf("gave up after %s", slept)
	}
}

// doctor says when a store is old, being upgraded, or upgraded in a file that is still large.
func TestDoctor_StoreUpgrade(t *testing.T) {
	f, dir := reinstallable(t)
	check := func(detail, fix string) {
		t.Helper()
		if r := results(f)["store"]; r.Level != Warn || !strings.Contains(r.Detail, detail) || !strings.Contains(r.Fix, fix) {
			t.Errorf("%+v, want %q and %q", r, detail, fix)
		}
	}
	check("an older gateway wrote it", "run gateway install")
	lock, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX); err != nil {
		t.Fatal(err)
	}
	check("being upgraded right now", "wait")
	_ = lock.Close()
	if code := f.install(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatal(f.out)
	}
	db, err := sql.Open("sqlite", filepath.Join(dir, store.DBName))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`UPDATE prune_state SET rewrite = 1`); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	check("its file is not smaller yet", "restart the gateway")
	f.env.FreeBytes = func(string) (uint64, bool) { return 10 << 20, true }
	check("its file is not smaller yet", "free some disk space, about")
}

// 079 AC12 on both real service managers: the commands that stop and start, in order.
func TestPauseAndResume(t *testing.T) {
	f := newFake(t, "linux")
	s := &systemd{env: f.env}
	f.run.answers["systemctl --user is-active"] = "active\n"
	f.run.answers["systemctl --user is-enabled"] = "enabled\n"
	p := f.paths()
	join := func(cmds [][]string) (out []string) {
		for _, c := range cmds {
			out = append(out, strings.Join(c, " "))
		}
		return out
	}
	if err := s.Pause(p); err != nil || !slices.Contains(f.run.outputs, "systemctl --user stop llm-gateway.service") {
		t.Errorf("Pause: %v, %v", err, f.run.outputs)
	}
	if got := join(s.ResumeCommands(p, restartWhy{inputs: true})); !slices.Equal(got, []string{"systemctl --user start llm-gateway.service"}) {
		t.Errorf("systemd resumes with %v", got)
	}

	m, ctl := launchdFake(t)
	l := &launchd{env: m.env}
	p = m.paths()
	m.write("Library/LaunchAgents/"+launchdLabel+".plist", string(l.Render(p)))
	ctl.loaded, ctl.running, ctl.goneAfter = true, true, 2
	if err := l.Pause(p); err != nil || ctl.loaded || ctl.bootouts != 1 {
		t.Errorf("Pause: %v, loaded %v after %d bootouts", err, ctl.loaded, ctl.bootouts)
	}
	planned := join(l.ResumeCommands(p, restartWhy{}))
	if got := join(l.StartCommands(p, restartWhy{})); !slices.Equal(got, planned) {
		t.Errorf("the plan shows %v and Start runs %v", planned, got)
	}
	if err := l.Start(p, restartWhy{}); err != nil || !ctl.running {
		t.Errorf("Start after Pause: %v, running %v", err, ctl.running)
	}
	ctl.neverGone = true
	if err := l.Pause(p); err == nil {
		t.Error("a job that does not go away counts as stopped")
	}
}
