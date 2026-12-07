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
		if errors.Is(err, fs.ErrNotExist) {
			return TokenMissing
		}
		return TokenNotFile
	}
	if !st.IsDir() {
		return TokenMissing // nothing can be inside it
	}
	if !ownedByUs(st) {
		return FolderNotYours
	}
	if st.Mode().Perm()&0o022 != 0 {
		return FolderWritable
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
		if errors.Is(err, fs.ErrNotExist) {
			return nil, TokenMissing
		}
		return nil, TokenNotFile // a link (O_NOFOLLOW), or a file we cannot open
	}
	defer func() { _ = f.Close() }()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, TokenNotFile
	}
	if !ownedByUs(st) {
		return nil, TokenNotYours
	}
	if st.Mode().Perm()&0o077 != 0 {
		return nil, TokenReadable
	}
	return io.ReadAll(io.LimitReader(f, TokenSize+1))
}
