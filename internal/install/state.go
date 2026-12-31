package install

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"time"
)

// State is what install made, kept in install-state.json for uninstall and doctor
// (research D9). It holds no time, so installing twice writes the same bytes (AC17).
type State struct {
	Version string `json:"version"`
	// Files are the files install wrote and owns, the binary and config excluded.
	Files []string `json:"files"`
	// Backups maps a file install replaced to the .bak it kept of the original.
	Backups map[string]string `json:"backups,omitempty"`
	// ConfigCreated says install wrote the config (it is still kept on uninstall).
	ConfigCreated bool          `json:"config_created,omitempty"`
	Shell         *ShellState   `json:"shell,omitempty"`
	Service       *ServiceState `json:"service,omitempty"`
	// Uncaptured is the record of runs that missed the gateway, the path written into the
	// shell function and the service's command line (spec 051 D9); "" for an install from
	// before 051, so doctor says nothing about it (E14).
	Uncaptured string `json:"uncaptured,omitempty"`
	// Token is the identity token file the service's command line and the shell block name
	// (spec 052 #29, ADR 0024); "" for an install from before it.
	Token string `json:"token,omitempty"`
	// AppSessions is the answer about recording app sessions; nil when never asked, as in a
	// state from before the question (spec 076).
	AppSessions *AppState `json:"app_sessions,omitempty"`
}

// ShellState is the startup file install put its block in.
type ShellState struct {
	File string `json:"file"`
	// Replaced is the hand-written function the block took the place of, put back on
	// uninstall (research D10).
	Replaced string `json:"replaced,omitempty"`
	// Created says the file did not exist before install.
	Created bool `json:"created,omitempty"`
}

// ServiceState is the login service install set up.
type ServiceState struct {
	Kind string `json:"kind"`
	File string `json:"file"`
	// Prior is the state of the user's own service file install replaced, put back on
	// uninstall (research D25); nil when install replaced none.
	Prior *PriorService `json:"prior,omitempty"`
}

// PriorService is whether a replaced service was enabled at login and running.
type PriorService struct {
	Enabled bool `json:"enabled"`
	Running bool `json:"running"`
}

func readState(path string) (*State, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s State
	if err := json.Unmarshal(data, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &s, nil
}

// brokenFix is what install does about an unreadable state file; doctor and uninstall
// quote it as the fix.
const brokenFix = "run gateway install: it moves the broken file aside and rebuilds it"

// brokenAside is where an unreadable state file goes: beside it, named by the UTC time,
// and never onto an existing file.
func brokenAside(e *Env, path string) string {
	now := time.Now
	if e.Now != nil {
		now = e.Now
	}
	base := path + ".broken-" + now().UTC().Format("20060102T150405Z")
	cand := base
	for n := 1; ; n++ {
		if _, err := os.Lstat(cand); errors.Is(err, fs.ErrNotExist) {
			return cand
		}
		cand = base + "." + strconv.Itoa(n)
	}
}

// brokenNote is the plan line for an unreadable state file.
func brokenNote(p Paths, err error, aside string) string {
	return fmt.Sprintf("Cannot read %s (%v). Install moves it aside to %s (never deleted by install) and rebuilds the state.",
		p.tilde(p.State), err, p.tilde(aside))
}

func (s *State) encode() []byte {
	slices.Sort(s.Files)
	s.Files = slices.Compact(s.Files)
	out, _ := json.MarshalIndent(s, "", "  ")
	return append(out, '\n')
}

func (s *State) owns(path string) bool {
	return s != nil && slices.Contains(s.Files, path)
}

func (s *State) backup(path string) string {
	if s == nil {
		return ""
	}
	return s.Backups[path]
}

// readMaybe reads path; ok is false when it does not exist.
func readMaybe(path string) ([]byte, bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	return data, err == nil, err
}

// writeAtomic writes data to path through a temp file and a rename, so a reader never
// sees half a file and a running binary is replaced, not overwritten (no "text file
// busy"). An existing file keeps its mode.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

// resolveLink follows every symlink in path and returns the real file. A path that is
// not a link comes back as it is. dangling is true when path is a link whose chain ends
// at nothing, so there is no file to edit.
func resolveLink(path string) (real string, dangling bool, err error) {
	st, err := os.Lstat(path)
	if err != nil || st.Mode()&os.ModeSymlink == 0 {
		return path, false, nil
	}
	real, err = filepath.EvalSymlinks(path)
	if errors.Is(err, fs.ErrNotExist) {
		return path, true, nil
	}
	return real, false, err
}

func pathIsLink(path string) bool {
	st, err := os.Lstat(path)
	return err == nil && st.Mode()&os.ModeSymlink != 0
}

// dirWritable reports whether a file can be created in dir, by making and removing one:
// the rename that replaces the target needs exactly that.
func dirWritable(dir string) bool {
	f, err := os.CreateTemp(dir, ".gateway.probe-*")
	if err != nil {
		return false
	}
	_ = f.Close()
	_ = os.Remove(f.Name())
	return true
}

// writeThrough is writeAtomic for a file the user may keep as a symlink (a dotfiles
// manager's link): the temp file goes beside the real target, so the link stays a link
// and the target keeps its mode.
func writeThrough(path string, data []byte, mode os.FileMode) error {
	real, dangling, err := resolveLink(path)
	if err != nil {
		return err
	}
	if dangling {
		return fmt.Errorf("%s is a link to a file that does not exist", path)
	}
	return writeAtomic(real, data, mode)
}

// copyAtomic copies src to dst as an executable, through a temp file and a rename.
func copyAtomic(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".gateway.tmp-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o755); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

// backupPath is the first of path.bak, path.bak.1, … that does not exist, so an older
// backup is never overwritten.
func backupPath(path string) string {
	cand := path + ".bak"
	for n := 1; ; n++ {
		if _, err := os.Lstat(cand); errors.Is(err, fs.ErrNotExist) {
			return cand
		}
		cand = path + ".bak." + strconv.Itoa(n)
	}
}

func sameFile(a, b string) bool {
	if a == b {
		return true
	}
	return sameContent(a, b)
}

// sameContent says both files read and hold the same bytes. The sizes are compared first,
// then both are streamed through sha256, so a 40 MB binary is never held in memory.
func sameContent(a, b string) bool {
	sa, err1 := os.Stat(a)
	sb, err2 := os.Stat(b)
	if err1 != nil || err2 != nil || !sa.Mode().IsRegular() || !sb.Mode().IsRegular() || sa.Size() != sb.Size() {
		return false
	}
	ha, ok1 := fileSum(a)
	hb, ok2 := fileSum(b)
	return ok1 && ok2 && ha == hb
}

func fileSum(path string) ([sha256.Size]byte, bool) {
	var sum [sha256.Size]byte
	f, err := os.Open(path)
	if err != nil {
		return sum, false
	}
	defer func() { _ = f.Close() }()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return sum, false
	}
	h.Sum(sum[:0])
	return sum, true
}

// dirSize is the total size of the files under dir.
func dirSize(dir string) uint64 {
	var n uint64
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			if info, ierr := d.Info(); ierr == nil {
				n += uint64(info.Size())
			}
		}
		return nil
	})
	return n
}
