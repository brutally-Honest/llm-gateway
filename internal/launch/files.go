package launch

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/startup"
)

// DirName is the folder of the launches' settings files, in the gateway's state folder.
const DirName = "launches"

// psLimit bounds the one `ps` call of a sweep.
const psLimit = 2 * time.Second

// fileForm is a launch file's name: the pid of the process the launch runs as, then its id.
var fileForm = regexp.MustCompile(`^([1-9][0-9]{0,9})-` + idPrefix + `[0-9a-f]{16}\.json$`)

// Dir is the folder: $XDG_STATE_HOME/llm-gateway/launches, else
// ~/.local/state/llm-gateway/launches. False when neither is an absolute path.
func Dir(lookupEnv func(string) (string, bool)) (string, bool) {
	dir, ok := startup.StateDir(lookupEnv)
	if !ok {
		return "", false
	}
	return filepath.Join(dir, DirName), true
}

// Made says whether name is a file name Write gives, so uninstall removes nothing else.
func Made(name string) bool { return fileForm.MatchString(name) }

// Write stores data as the settings file of the launch id, running as process pid, and
// returns its path. The file is new and of mode 0600, in a folder of mode 0700. On an error
// no file is left behind.
func Write(dir string, pid int, id string, data []byte) (string, error) {
	if err := private(dir); err != nil {
		return "", err
	}
	path := filepath.Join(dir, strconv.Itoa(pid)+"-"+id+".json")
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	_, werr := f.Write(data)
	if err := errors.Join(werr, f.Close()); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return path, nil
}

var errNotOurs = errors.New("its folder is not a folder of yours")

// private makes dir a real folder of ours that nobody else can enter.
func private(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !st.IsDir() || !ok || int(sys.Uid) != os.Getuid() {
		return errNotOurs
	}
	if st.Mode().Perm()&0o077 != 0 {
		return os.Chmod(dir, 0o700)
	}
	return nil
}

// Check says why a launch file could not be written in dir now, or nil. It leaves nothing
// behind. A folder that does not exist yet is fine: the first launch makes it.
func Check(dir string) error {
	st, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if sys, ok := st.Sys().(*syscall.Stat_t); !st.IsDir() || !ok || int(sys.Uid) != os.Getuid() {
		return errNotOurs
	}
	f, err := os.CreateTemp(dir, ".doctor-*")
	if err != nil {
		return err
	}
	return errors.Join(f.Close(), os.Remove(f.Name()))
}

// Reason is err in a few fixed words, with no path: the shell function shows it to the user.
func Reason(err error) string {
	switch {
	case errors.Is(err, errNotOurs):
		return errNotOurs.Error()
	case errors.Is(err, fs.ErrPermission):
		return "permission denied"
	case errors.Is(err, fs.ErrNotExist):
		return "file or folder missing"
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		return "no space left on device"
	case errors.Is(err, syscall.EROFS):
		return "read-only file system"
	case errors.Is(err, syscall.ENOTDIR), errors.Is(err, fs.ErrExist):
		return "something else is in its place"
	default:
		return "cannot write"
	}
}

// Sweep removes the files in dir whose launch is no longer running. A file of any other
// name, a link or a folder is left alone.
func Sweep(dir string) { sweep(dir, running) }

func sweep(dir string, running func(written map[int]time.Time) map[int]bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	files := map[string]int{}
	written := map[int]time.Time{} // the newest file of each pid
	for _, en := range entries {
		m := fileForm.FindStringSubmatch(en.Name())
		if m == nil || !en.Type().IsRegular() {
			continue
		}
		info, err := en.Info()
		pid, perr := strconv.Atoi(m[1])
		if err != nil || perr != nil {
			continue
		}
		files[en.Name()] = pid
		if info.ModTime().After(written[pid]) {
			written[pid] = info.ModTime()
		}
	}
	if len(files) == 0 {
		return
	}
	alive := running(written)
	for name, pid := range files {
		if !alive[pid] {
			_ = os.Remove(filepath.Join(dir, name))
		}
	}
}

// running says which processes still are the ones that wrote a file at the time given: they
// exist, are this user's, and started before the file was written. A pid that was given to
// another program since, after a restart of the machine say, is not running. When `ps` does
// not say when a process started, the process counts as running.
func running(written map[int]time.Time) map[int]bool {
	alive := map[int]bool{}
	args := []string{"-o", "pid=", "-o", "etime=", "-p"}
	var pids []string
	for pid := range written {
		if syscall.Kill(pid, 0) == nil {
			alive[pid] = true
			pids = append(pids, strconv.Itoa(pid))
		}
	}
	if len(pids) == 0 {
		return alive
	}
	ctx, cancel := context.WithTimeout(context.Background(), psLimit)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", append(args, strings.Join(pids, ","))...).Output()
	if err != nil {
		return alive
	}
	now := time.Now()
	for _, line := range strings.Split(string(out), "\n") {
		f := strings.Fields(line)
		if len(f) != 2 {
			continue
		}
		pid, err := strconv.Atoi(f[0])
		age, aerr := parseEtime(f[1])
		if err != nil || aerr != nil || !alive[pid] {
			continue
		}
		// etime is whole seconds, and file systems round their times: two seconds of slack.
		if now.Add(-age).After(written[pid].Add(2 * time.Second)) {
			delete(alive, pid)
		}
	}
	return alive
}

// parseEtime reads the elapsed time of ps, [[dd-]hh:]mm:ss.
func parseEtime(s string) (time.Duration, error) {
	days, rest, ok := strings.Cut(s, "-")
	if !ok {
		days, rest = "0", s
	}
	parts := strings.Split(rest, ":")
	if len(parts) < 2 || len(parts) > 3 {
		return 0, fmt.Errorf("elapsed time %q", s)
	}
	if len(parts) == 2 {
		parts = append([]string{"0"}, parts...)
	}
	var total time.Duration
	for i, p := range append([]string{days}, parts...) {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 {
			return 0, fmt.Errorf("elapsed time %q", s)
		}
		total += time.Duration(n) * []time.Duration{24 * time.Hour, time.Hour, time.Minute, time.Second}[i]
	}
	return total, nil
}
