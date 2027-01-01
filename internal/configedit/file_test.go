package configedit

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/config"
)

func load(path string) (config.Config, error) {
	cfg, _, err := config.Load(config.Options{Path: path})
	return cfg, err
}

func write(t *testing.T, path, text string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// alone fails when anything but names is left in dir: a write leaves no file behind.
func alone(t *testing.T, dir string, names ...string) {
	t.Helper()
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range ents {
		got = append(got, e.Name())
	}
	if strings.Join(got, " ") != strings.Join(names, " ") {
		t.Errorf("folder holds %v, want %v", got, names)
	}
}

const sample = "# mine\ncapture:\n  dir: /d # here\n  keep_days: 90\nlog_level: debug\n"

func TestSaveKeepDays(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	write(t, path, sample, 0o640)
	f, err := SaveKeepDays(path, 30, "", load)
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Replace(sample, "90", "30", 1)
	if got := read(t, path); got != want || string(f.Data) != want {
		t.Fatalf("file:\n%s", got)
	}
	if st, _ := os.Stat(path); st.Mode().Perm() != 0o640 {
		t.Errorf("mode %v", st.Mode())
	}
	alone(t, dir, "config.yaml")
}

// AC12: a symlinked config stays a link, and its target is what changes.
func TestSaveKeepDaysSymlink(t *testing.T) {
	dir, dots := t.TempDir(), t.TempDir()
	target, link := filepath.Join(dots, "gw.yaml"), filepath.Join(dir, "config.yaml")
	write(t, target, sample, 0o600)
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if _, err := SaveKeepDays(link, 30, "", load); err != nil {
		t.Fatal(err)
	}
	if st, _ := os.Lstat(link); st.Mode()&os.ModeSymlink == 0 {
		t.Error("the link is gone")
	}
	if !strings.Contains(read(t, target), "keep_days: 30") {
		t.Error("the target did not change")
	}
	alone(t, dir, "config.yaml")
	alone(t, dots, "gw.yaml")
}

// AC14: content the decision was not made on is never overwritten.
func TestSaveKeepDaysChangedSinceRead(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	write(t, path, sample, 0o600)
	f, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	other := sample + "# a person's line\n"
	write(t, path, other, 0o600)
	if _, err := SaveKeepDays(path, 30, f.Rev(), load); !errors.Is(err, ErrChanged) {
		t.Fatalf("err %v", err)
	}
	if read(t, path) != other {
		t.Error("the file was written")
	}
}

// AC14: an editor that saves while the new file is being checked wins too.
func TestSaveKeepDaysChangedDuringWrite(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	write(t, path, sample, 0o600)
	other := strings.Replace(sample, "90", "365", 1)
	_, err := SaveKeepDays(path, 30, "", func(p string) (config.Config, error) {
		cfg, err := load(p)
		if p != path {
			write(t, path, other, 0o600)
		}
		return cfg, err
	})
	if !errors.Is(err, ErrChanged) || read(t, path) != other {
		t.Fatalf("err %v, file:\n%s", err, read(t, path))
	}
	alone(t, dir, "config.yaml")
}

// E4: a full disk leaves the file as it was, and nothing beside it.
func TestSaveKeepDaysFullDisk(t *testing.T) {
	old := flush
	flush = func(*os.File) error { return &os.PathError{Op: "sync", Path: "x", Err: syscall.ENOSPC} }
	t.Cleanup(func() { flush = old })
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	write(t, path, sample, 0o600)
	if _, err := SaveKeepDays(path, 30, "", load); !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("err %v", err)
	}
	if read(t, path) != sample {
		t.Error("the file changed")
	}
	alone(t, dir, "config.yaml")
}

// E4: a read-only folder or file is refused, by the check for the page as by the write.
func TestSaveKeepDaysReadOnly(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes everywhere")
	}
	for name, mode := range map[string][2]os.FileMode{"folder": {0o500, 0o600}, "file": {0o700, 0o400}} {
		dir := filepath.Join(t.TempDir(), "c")
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, "config.yaml")
		write(t, path, sample, mode[1])
		if err := os.Chmod(dir, mode[0]); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
		_, err := SaveKeepDays(path, 30, "", load)
		var u *UnsafeError
		if !errors.As(err, &u) || read(t, path) != sample {
			t.Errorf("%s: err %v", name, err)
		}
		f, rerr := Read(path)
		if rerr != nil || f.CheckKeepDays() == nil {
			t.Errorf("%s: the check says it can be changed", name)
		}
	}
}

// R2: a file that does not load is never edited.
func TestSaveKeepDaysInvalidFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")
	bad := "capture:\n  keep_days: 90\n  nonsense: 1\n"
	write(t, path, bad, 0o600)
	if _, err := SaveKeepDays(path, 30, "", load); err == nil || read(t, path) != bad {
		t.Fatalf("err %v", err)
	}
}

// Two writers at once: each write is whole, and the file ends as one of them left it.
func TestSaveKeepDaysTwoWriters(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	write(t, path, sample, 0o600)
	var wg sync.WaitGroup
	for i := 1; i <= 12; i++ {
		wg.Go(func() {
			if _, err := SaveKeepDays(path, i, "", load); err != nil {
				t.Errorf("writer %d: %v", i, err)
			}
		})
	}
	wg.Wait()
	cfg, err := load(path)
	if err != nil || cfg.Capture.KeepDays < 1 || cfg.Capture.KeepDays > 12 {
		t.Fatalf("days %d, err %v", cfg.Capture.KeepDays, err)
	}
	if got, want := read(t, path), strings.Replace(sample, "90", fmt.Sprint(cfg.Capture.KeepDays), 1); got != want {
		t.Errorf("file:\n%s", got)
	}
	alone(t, dir, "config.yaml")
}

// The new file keeps the config's group, also in a folder that gives its own group to new
// files: a config of keys must not become readable to others.
func TestSaveKeepDaysKeepsTheGroup(t *testing.T) {
	groups, err := os.Getgroups()
	if err != nil {
		t.Fatal(err)
	}
	other := -1
	for _, g := range groups {
		if g != os.Getegid() {
			other = g
		}
	}
	if other < 0 {
		t.Skip("this user has only one group")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(path, []byte("capture:\n  workers: 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(path, -1, os.Getegid()); err != nil {
		t.Fatal(err)
	}
	if err := os.Chown(dir, -1, other); err != nil {
		t.Skip("cannot give the folder another group: ", err)
	}
	if err := os.Chmod(dir, 0o700|os.ModeSetgid); err != nil {
		t.Fatal(err)
	}
	f, err := Read(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := SaveKeepDays(path, 30, f.Rev(), load); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if gid := int(st.Sys().(*syscall.Stat_t).Gid); gid != os.Getegid() {
		t.Errorf("group %d, want %d", gid, os.Getegid())
	}
}
