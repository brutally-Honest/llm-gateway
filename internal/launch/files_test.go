package launch

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
)

func names(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		out = append(out, e.Name())
	}
	return out
}

// AC8: the file is new, 0600, in a 0700 folder, and named so Sweep and uninstall know it.
func TestWrite_PrivateFile(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state", DirName)
	path, err := Write(dir, 4242, launchA, []byte("{}"))
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(dir, "4242-"+launchA+".json"); path != want || !Made(filepath.Base(path)) {
		t.Fatalf("path %q, want %q", path, want)
	}
	for p, want := range map[string]os.FileMode{path: 0o600, dir: 0o700, filepath.Dir(dir): 0o700} {
		if st, err := os.Stat(p); err != nil || st.Mode().Perm() != want {
			t.Errorf("%s: mode %v (%v), want %v", p, st.Mode().Perm(), err, want)
		}
	}
	if data, _ := os.ReadFile(path); string(data) != "{}" {
		t.Errorf("content %q", data)
	}
	if _, err := Write(dir, 4242, launchA, nil); err == nil || Reason(err) != "something else is in its place" {
		t.Errorf("a second write of the same file: %v", err)
	}
	// A folder others could enter is made private again.
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Write(dir, 4242, launchB, nil); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Stat(dir); st.Mode().Perm() != 0o700 {
		t.Errorf("folder mode %v", st.Mode().Perm())
	}
}

// AC9: every way the write can fail gives an error with fixed words and no path.
func TestWrite_Failures(t *testing.T) {
	base := t.TempDir()
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(t.TempDir(), link); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(base, "locked")
	if err := os.Mkdir(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ dir, want string }{
		{filepath.Join(file, "x"), "something else is in its place"},
		{link, "its folder is not a folder of yours"},
		{filepath.Join(locked, DirName), "permission denied"},
	} {
		if os.Getuid() == 0 && c.dir == filepath.Join(locked, DirName) {
			continue // root writes anywhere
		}
		_, err := Write(c.dir, 1, launchA, nil)
		if err == nil || Reason(err) != c.want {
			t.Errorf("%s: %v (%s), want %s", c.dir, err, Reason(err), c.want)
		}
	}
	if err := Check(link); Reason(err) != "its folder is not a folder of yours" {
		t.Errorf("Check(link) = %v", err)
	}
	if err := Check(filepath.Join(base, "none")); err != nil {
		t.Errorf("Check of a folder not made yet = %v", err)
	}
	if err := Check(base); err != nil || len(names(t, base)) != 3 {
		t.Errorf("Check = %v, left %v", err, names(t, base))
	}
	if Reason(syscall.ENOSPC) != "no space left on device" || Reason(syscall.EROFS) != "read-only file system" {
		t.Error("wrong words for a full or read-only disk")
	}
}

// AC10: a sweep with real processes. The files of a running and of a stopped (suspended)
// one stay; those of one that ended go. Nothing but launch files is touched.
func TestSweep_RemovesEndedLaunches(t *testing.T) {
	dir := t.TempDir()
	start := func() *exec.Cmd {
		c := exec.Command("sleep", "60")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
		return c
	}
	runs, stopped, ended := start(), start(), start()
	if err := stopped.Process.Signal(syscall.SIGSTOP); err != nil {
		t.Fatal(err)
	}
	_ = ended.Process.Kill()
	_ = ended.Wait()
	write := func(pid int, id string) string {
		p, err := Write(dir, pid, id, nil)
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Base(p)
	}
	a, b := write(runs.Process.Pid, launchA), write(stopped.Process.Pid, launchA)
	write(ended.Process.Pid, launchA)
	write(ended.Process.Pid, launchB)
	other := strconv.Itoa(ended.Process.Pid) + "-notes.json"
	if err := os.WriteFile(filepath.Join(dir, other), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(dir, "1-"+launchB+".json"), 0o700); err != nil {
		t.Fatal(err)
	}
	Sweep(dir)
	got := map[string]bool{}
	for _, n := range names(t, dir) {
		got[n] = true
	}
	if len(got) != 4 || !got[a] || !got[b] || !got[other] || !got["1-"+launchB+".json"] {
		t.Fatalf("left %v", got)
	}
	Sweep(filepath.Join(dir, "none")) // a folder that is not there is no error
}

// E8: the pid of a launch that ended was given to another program: a process that started
// after the file was written is not the launch.
func TestSweep_ReusedPid(t *testing.T) {
	dir := t.TempDir()
	path, err := Write(dir, os.Getpid(), launchA, nil)
	if err != nil {
		t.Fatal(err)
	}
	Sweep(dir)
	if len(names(t, dir)) != 1 {
		t.Fatal("the file of a running process is gone")
	}
	old := time.Now().Add(-24 * time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}
	Sweep(dir)
	if left := names(t, dir); len(left) != 0 {
		t.Fatalf("left %v", left)
	}
}

func TestParseEtime(t *testing.T) {
	for s, want := range map[string]time.Duration{
		"00:05": 5 * time.Second, "12:34": 12*time.Minute + 34*time.Second,
		"01:02:03": time.Hour + 2*time.Minute + 3*time.Second, "3-04:00:00": 76 * time.Hour,
	} {
		if got, err := parseEtime(s); err != nil || got != want {
			t.Errorf("%s = %v (%v), want %v", s, got, err, want)
		}
	}
	for _, s := range []string{"", "5", "a:b", "1:2:3:4", "-1:00"} {
		if got, err := parseEtime(s); err == nil {
			t.Errorf("%q = %v", s, got)
		}
	}
}
