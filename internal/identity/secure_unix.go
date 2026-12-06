//go:build linux || darwin

package identity

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
)

// ownedPrivateDir refuses a folder we do not own, or that group or others can write: in
// such a folder another user could plant or swap the token file.
func ownedPrivateDir(dir string) error {
	st, err := os.Stat(dir)
	if err != nil {
		return err
	}
	if !st.IsDir() {
		return errors.New("token folder is not a folder")
	}
	if !ownedByUs(st) {
		return errors.New("token folder is not ours")
	}
	if st.Mode().Perm()&0o022 != 0 {
		return errors.New("token folder is writable by others")
	}
	return nil
}

func ownedByUs(st fs.FileInfo) bool {
	sys, ok := st.Sys().(*syscall.Stat_t)
	return ok && int(sys.Uid) == os.Getuid()
}

// readToken reads the token file only when it is what install and the gateway made: a
// regular file (not a link, a pipe or a device), owned by us, with no group or other
// permission, in a folder only we can write. It never blocks on a pipe and reads at most
// TokenSize+1 bytes.
func readToken(path string) ([]byte, error) {
	if err := ownedPrivateDir(filepath.Dir(path)); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, errors.New("token file not readable")
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, errors.New("token file is not a regular file")
	}
	if !ownedByUs(st) {
		return nil, errors.New("token file is not ours")
	}
	if st.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("token file is readable by others")
	}
	return io.ReadAll(io.LimitReader(f, TokenSize+1))
}
