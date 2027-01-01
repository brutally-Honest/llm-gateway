package configedit

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"syscall"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/brutally-honest/llm-gateway/internal/config"
)

// Loader is the gateway's real config loader. It must leave GATEWAY_CAPTURE_KEEP_DAYS out:
// that variable would hide what the file says.
type Loader func(path string) (config.Config, error)

// The errors of a write that changed nothing. Each is safe to show.
var (
	// ErrChanged is a file that is not what it was when it was read.
	ErrChanged = errors.New("the config file changed since it was read")
	// ErrBusy is another gateway command holding the lock.
	ErrBusy = errors.New("another gateway command is writing the config file")
)

// UnsafeError is a file that cannot be edited safely, with why in words that follow "The
// config file cannot be changed safely: ".
type UnsafeError struct{ Why string }

func (e *UnsafeError) Error() string {
	return "the config file cannot be changed safely: " + e.Why
}

func unsafeBecause(why string) error { return &UnsafeError{Why: why} }

// File is a config file as it was read.
type File struct {
	Path string // as named by the caller
	Real string // behind the symlinks
	Data []byte
	Info os.FileInfo
}

// Rev names the file's content.
func (f File) Rev() string {
	sum := sha256.Sum256(f.Data)
	return hex.EncodeToString(sum[:])
}

// Read reads the file at path, through a symlink.
func Read(path string) (File, error) {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return File{}, err
	}
	st, err := os.Stat(real)
	if err != nil {
		return File{}, err
	}
	if !st.Mode().IsRegular() {
		return File{}, unsafeBecause("it is not a regular file")
	}
	data, err := os.ReadFile(real)
	if err != nil {
		return File{}, err
	}
	return File{Path: path, Real: real, Data: data, Info: st}, nil
}

// lockWait is how long a write waits for another one. lockTry is a seam-free poll: flock has
// no timeout of its own.
const (
	lockWait = 3 * time.Second
	lockTry  = 20 * time.Millisecond
)

// lock takes the lock every write by the gateway and its commands holds: a flock on the
// folder, which leaves no file behind. A file system that has no such lock gives none: the
// compare before the rename still holds.
func lock(dir string) (unlock func(), err error) {
	d, err := os.Open(dir) //nolint:gosec // G304: the config's own folder
	if err != nil {
		return nil, err
	}
	fd := int(d.Fd()) //nolint:gosec // G115: a file descriptor fits an int
	for deadline := time.Now().Add(lockWait); ; time.Sleep(lockTry) {
		err := syscall.Flock(fd, syscall.LOCK_EX|syscall.LOCK_NB)
		if errors.Is(err, syscall.EINTR) {
			continue
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) {
			return func() { _ = d.Close() }, nil // locked, or no locks here; Close unlocks
		}
		if time.Now().After(deadline) {
			_ = d.Close()
			return nil, ErrBusy
		}
	}
}

// Writable says why the file could not be replaced, or nil. It writes nothing.
func (f File) Writable() error {
	st, ok := f.Info.Sys().(*syscall.Stat_t)
	if ok && st.Nlink > 1 {
		return unsafeBecause("it has a second name (a hard link)")
	}
	const wOK = 2
	if err := syscall.Access(f.Real, wOK); err != nil {
		return unsafeBecause("it is read-only for the gateway")
	}
	if err := syscall.Access(filepath.Dir(f.Real), wOK); err != nil {
		return unsafeBecause("its folder is read-only for the gateway")
	}
	return nil
}

// tempPrefix starts the name of the file a write goes through; a killed run can leave one.
const tempPrefix = ".config-new-"

// flush writes the temporary file to the disk; tests replace it to fail as a full disk does.
var flush = (*os.File).Sync

// replace puts data in the file's place in one step, once check has passed on the very file
// that is put there. On any error the file is as it was and nothing is left beside it.
func (f File) replace(data []byte, check func(path string) error) (err error) {
	if err := f.Writable(); err != nil {
		return err
	}
	dir := filepath.Dir(f.Real)
	tmp, err := os.CreateTemp(dir, tempPrefix+"*.yaml") // 0600: it may hold keys
	if err != nil {
		return unsafeBecause("no file can be made in its folder")
	}
	name := tmp.Name()
	defer func() {
		if err != nil {
			_ = tmp.Close()
			_ = os.Remove(name)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("the new config could not be written: %w", bare(err))
	}
	// The new file can have the folder's group, not this process's, so look at the file itself.
	info, err := tmp.Stat()
	if err != nil {
		return fmt.Errorf("the new config could not be written: %w", bare(err))
	}
	st, ok := f.Info.Sys().(*syscall.Stat_t)
	made, okMade := info.Sys().(*syscall.Stat_t)
	if ok && okMade && (st.Uid != made.Uid || st.Gid != made.Gid) {
		if err := tmp.Chown(int(st.Uid), int(st.Gid)); err != nil {
			return unsafeBecause("it belongs to another user or group")
		}
	}
	if err := tmp.Chmod(f.Info.Mode().Perm()); err != nil {
		return fmt.Errorf("the new config could not be written: %w", bare(err))
	}
	if err := flush(tmp); err != nil {
		return fmt.Errorf("the new config could not be written: %w", bare(err))
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("the new config could not be written: %w", bare(err))
	}
	if err := check(name); err != nil {
		return err
	}
	// The last look, right before the rename: an editor that saved meanwhile wins.
	now, rerr := Read(f.Path)
	if rerr != nil || now.Real != f.Real || now.Rev() != f.Rev() || now.Info.Mode() != f.Info.Mode() {
		return ErrChanged
	}
	if err := os.Rename(name, f.Real); err != nil {
		return fmt.Errorf("the new config could not be put in place: %w", bare(err))
	}
	if d, derr := os.Open(dir); derr == nil { //nolint:gosec // G304: the config's own folder
		_ = d.Sync() // the rename has happened; this only makes it last through a power cut
		_ = d.Close()
	}
	return nil
}

// bare drops the path from a file error: the temporary file's name says nothing to a person.
func bare(err error) error {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	var le *os.LinkError
	if errors.As(err, &le) {
		return le.Err
	}
	return err
}

// editKeepDays is f's text with keep_days at days, held to the raw YAML of both.
func (f File) editKeepDays(days int) ([]byte, error) {
	text, why := SetKeepDays(string(f.Data), days)
	if why != "" {
		return nil, unsafeBecause(why)
	}
	if err := onlyKeepDays(f.Data, []byte(text), days); err != nil {
		return nil, err
	}
	return []byte(text), nil
}

// CheckKeepDays says why keep_days in f cannot be changed, or nil. It writes nothing.
func (f File) CheckKeepDays() error {
	for _, days := range []int{1, 0} {
		if _, err := f.editKeepDays(days); err != nil {
			return err
		}
	}
	return f.Writable()
}

// SaveKeepDays sets capture.keep_days in the file at path to days, 0 for forever, and
// returns the file as it now is. rev, when set, is the content the caller's decision was
// made on: any other content is ErrChanged. A file that says days already is not written.
func SaveKeepDays(path string, days int, rev string, load Loader) (File, error) {
	if days < 0 || days > config.MaxKeepDays {
		return File{}, fmt.Errorf("days must be from 1 to %d", config.MaxKeepDays)
	}
	at, err := Read(path)
	if err != nil {
		return File{}, readError(err)
	}
	unlock, err := lock(filepath.Dir(at.Real))
	if err != nil {
		return File{}, err
	}
	defer unlock()
	f, err := Read(path)
	if err != nil {
		return File{}, readError(err)
	}
	if f.Real != at.Real || rev != "" && f.Rev() != rev {
		return File{}, ErrChanged
	}
	old, err := load(path)
	if err != nil {
		return File{}, unsafeBecause("it is not valid: " + reason(err))
	}
	if old.Capture.KeepDays == days {
		return f, nil
	}
	data, err := f.editKeepDays(days)
	if err != nil {
		return File{}, err
	}
	err = f.replace(data, func(tmp string) error {
		got, err := load(tmp)
		want := old
		want.Capture.KeepDays = days
		if err != nil || !reflect.DeepEqual(got, want) {
			return unsafeBecause("the edited file did not load back the same")
		}
		return nil
	})
	if err != nil {
		return File{}, err
	}
	done, err := Read(path)
	if err != nil {
		// It is in place; only the look at it failed.
		return File{Path: path, Real: f.Real, Data: data, Info: f.Info}, nil //nolint:nilerr // the write is done
	}
	return done, nil
}

// readError is a failed read in plain words.
func readError(err error) error {
	var u *UnsafeError
	switch {
	case errors.As(err, &u):
		return err
	case errors.Is(err, fs.ErrNotExist):
		return unsafeBecause("it is not there any more")
	case errors.Is(err, fs.ErrPermission):
		return unsafeBecause("it cannot be read")
	}
	return unsafeBecause("it cannot be read: " + bare(err).Error())
}

// reason is a loader's error without the file's path.
func reason(err error) string {
	var ce *config.Error
	if !errors.As(err, &ce) {
		return err.Error()
	}
	if ce.Line > 0 {
		return ce.Message() + " (line " + strconv.Itoa(ce.Line) + ")"
	}
	return ce.Message()
}

// Reason is why a config did not load, without the file's path.
func Reason(err error) string { return reason(err) }

// onlyKeepDays holds two texts to be the same YAML but for capture.keep_days, which must be
// days in the second one (absent for 0). It reads the raw trees, which no environment
// variable or default can make look alike.
func onlyKeepDays(before, after []byte, days int) error {
	a, _, err := treeWithout(before)
	if err != nil {
		return unsafeBecause("it is not valid YAML")
	}
	b, got, err := treeWithout(after)
	want := ""
	if days > 0 {
		want = strconv.Itoa(days)
	}
	if err != nil || got != want || !reflect.DeepEqual(a, b) {
		return unsafeBecause("the edit would change more than keep_days")
	}
	return nil
}

// treeWithout is the YAML tree of data without capture.keep_days, and that key's value. A
// capture: with nothing else in it counts as none.
func treeWithout(data []byte) (map[string]any, string, error) {
	var root map[string]any
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, "", err
	}
	if root == nil {
		root = map[string]any{}
	}
	val := ""
	switch c := root["capture"].(type) {
	case nil:
		delete(root, "capture")
	case map[string]any:
		if v, ok := c["keep_days"]; ok {
			if v != nil {
				val = fmt.Sprint(v)
			}
			delete(c, "keep_days")
		}
		if len(c) == 0 {
			delete(root, "capture")
		}
	}
	return root, val, nil
}
