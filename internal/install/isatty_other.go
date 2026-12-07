//go:build !linux && !darwin

package install

import "os"

// isatty is false where there is no terminal check: the output stays plain.
func isatty(*os.File) bool { return false }
