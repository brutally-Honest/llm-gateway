package install

import (
	"os"
	"syscall"
	"unsafe"
)

// isatty says whether f is a terminal: the ioctl that reads its attributes succeeds only
// on one. It uses syscall so the module needs no terminal package (spec 053 F).
func isatty(f *os.File) bool {
	var t syscall.Termios
	_, _, errno := syscall.Syscall(syscall.SYS_IOCTL, f.Fd(), syscall.TIOCGETA, uintptr(unsafe.Pointer(&t)))
	return errno == 0
}
