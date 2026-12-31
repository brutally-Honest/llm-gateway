package install

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/launch"
)

// The folder the login service stores captures in, and writing it into the config
// (spec 052 #3, ADR 0025). The service does not read the shell's startup files, so the
// shell's XDG_DATA_HOME is never part of it.

// serviceDataDir is the capture folder the service resolves when capture.dir is unset:
// XDG_DATA_HOME from the service manager's own environment when absolute, else HOME.
// With noService, or no service manager, HOME alone (spec 052 E6).
func serviceDataDir(e *Env, noService bool) string {
	dir, _ := serviceDataDirNote(e, noService)
	return dir
}

// serviceDataDirNote is serviceDataDir, and a plan note when the manager's value could
// not be parsed, so HOME alone was used.
func serviceDataDirNote(e *Env, noService bool) (string, string) {
	xdg, note := "", ""
	if !noService && e.Run != nil {
		var ok bool
		if xdg, ok = e.service().DataHome(); !ok {
			xdg = ""
			note = "Could not read XDG_DATA_HOME from the service manager's environment, so the service's folder is taken from HOME alone."
		}
	}
	dir, _ := config.DefaultCaptureDir(func(k string) (string, bool) {
		switch k {
		case "HOME":
			return e.Home, true
		case "XDG_DATA_HOME":
			return xdg, xdg != ""
		}
		return "", false
	})
	return dir, note
}

// shellDataDir is where this shell's environment would put the store; install names a
// store there, and never uses it.
func shellDataDir(e *Env) string {
	dir, _ := config.DefaultCaptureDir(func(k string) (string, bool) {
		if k == "HOME" {
			return e.Home, true
		}
		v := e.Getenv(k)
		return v, v != ""
	})
	return dir
}

// hasStore says dir holds a gateway.db that is a regular file (not a symlink).
func hasStore(dir string) bool {
	st, err := os.Lstat(filepath.Join(dir, "gateway.db"))
	return err == nil && st.Mode().IsRegular()
}

// gatewayMade are the names the gateway creates directly in its capture folder:
// store.DBName and the files SQLite adds beside it, store's blobs folder, ui's
// view-cache folder and observability's last-shutdown.json (and its temp files).
func gatewayMade(name string) bool {
	switch name {
	case "gateway.db", "gateway.db-wal", "gateway.db-shm", "gateway.db-journal",
		"blobs", "view-cache", "last-shutdown.json":
		return true
	}
	return strings.HasPrefix(name, "last-shutdown.json.")
}

// purgeVerdict says whether --purge may delete the capture folder dir. When not, why is
// the keep-list text after its path; "" for a folder that does not exist (nothing to
// keep). Only a real folder whose every entry is one the gateway makes is deleted; a
// symlink, here or inside, is never followed.
func purgeVerdict(dir string) (del bool, why string) {
	st, err := os.Lstat(dir)
	if err != nil {
		return false, ""
	}
	switch {
	case st.Mode()&os.ModeSymlink != 0:
		return false, "a symlink; not deleted"
	case !st.IsDir():
		return false, "not a folder; not deleted"
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, "unreadable; not deleted"
	}
	for _, en := range entries {
		if !gatewayMade(en.Name()) || en.Type()&os.ModeSymlink != 0 {
			return false, "holds files the gateway did not make; delete it by hand"
		}
	}
	return true, ""
}

// stateMade are the names the gateway creates in its state folder: the identity token
// and the temp files it is written through (identity), the record of runs that missed
// the gateway (uncaptured), the startup-error record (startup) and the record of when app
// sessions are recorded (recording), named as those packages name them.
func stateMade(name string) bool {
	switch name {
	case tokenName, uncapturedName, startupName, recordingName:
		return true
	}
	return strings.HasPrefix(name, ".gateway-token-") || strings.HasPrefix(name, "."+recordingName+"-")
}

// stateVerdict says whether --purge may delete the state folder dir, under the same rules
// as purgeVerdict: a real folder named llm-gateway whose every entry is one the gateway
// makes, the launches folder and what is in it included. why is the keep-list text after its
// path; "" for a folder that does not exist.
func stateVerdict(dir string) (del bool, why string) {
	st, err := os.Lstat(dir)
	if err != nil {
		return false, ""
	}
	switch {
	case st.Mode()&os.ModeSymlink != 0:
		return false, "a symlink; not deleted"
	case !st.IsDir():
		return false, "not a folder; not deleted"
	case filepath.Base(dir) != "llm-gateway":
		return false, "not named llm-gateway; not deleted"
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, "unreadable; not deleted"
	}
	for _, en := range entries {
		if en.Name() == launch.DirName && en.IsDir() && launchesMade(filepath.Join(dir, en.Name())) {
			continue
		}
		if !stateMade(en.Name()) || en.Type()&os.ModeSymlink != 0 {
			return false, "holds files the gateway did not make; delete it by hand"
		}
	}
	return true, ""
}

// launchesMade says whether dir is a real folder that holds nothing but the launches'
// settings files (spec 065).
func launchesMade(dir string) bool {
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() {
		return false
	}
	entries, err := os.ReadDir(dir)
	return err == nil && !slices.ContainsFunc(entries, func(en os.DirEntry) bool {
		return !launch.Made(en.Name()) || !en.Type().IsRegular()
	})
}

// safeToDelete says dir is an absolute folder that is neither the root nor the home
// folder nor one that holds it, by name or by identity: a path that reaches home through
// a symlink or a differently cased name is refused too. A capture.dir set by hand to such
// a place must never reach RemoveAll.
func safeToDelete(dir, home string) bool {
	if dir == "" || !filepath.IsAbs(dir) || filepath.Dir(dir) == dir || within(home, dir) {
		return false
	}
	st, err := os.Stat(dir)
	if err != nil {
		return true // nothing there to delete
	}
	for h := filepath.Clean(home); ; h = filepath.Dir(h) {
		if hs, err := os.Stat(h); err == nil && os.SameFile(st, hs) {
			return false
		}
		if filepath.Dir(h) == h {
			return true
		}
	}
}

// captureNote names a store at the shell's path that the service will not use (E3).
func captureNote(p Paths, dir, shell string) string {
	if shell == "" || shell == dir || !hasStore(shell) {
		return ""
	}
	return "Found a capture store at " + p.tilde(shell) + " (from this shell's XDG_DATA_HOME). The service uses " +
		p.tilde(dir) + ", so that one is left as it is, not moved or deleted."
}

// captureLine is the line that sets capture.dir, double-quoted.
func captureLine(dir string) string { return "dir: " + strconv.Quote(dir) }

var (
	topCapture = regexp.MustCompile(`^capture[ ]*:[ ]*(#.*)?$`)
	anyCapture = regexp.MustCompile(`^["']?capture["']?[ ]*:`)
	anchorish  = regexp.MustCompile(`(^|[\s:\[{,-])[&*][A-Za-z0-9_]|<<[ ]*:|(^|\s)![^\s]`)
)

// withCaptureDir returns text with capture.dir set to dir, keeping every other line, or
// why it cannot do that safely (spec 052 D4). Block style only: a top-level capture:
// mapping gets dir as its first child; no capture: at all gets a block appended.
func withCaptureDir(text, dir string) (string, string) {
	if strings.Contains(text, "\r") {
		return "", "it has Windows line endings"
	}
	lines := strings.Split(text, "\n")
	at := -1
	for i, l := range lines {
		if strings.HasPrefix(strings.TrimSpace(l), "#") {
			continue
		}
		if anchorish.MatchString(l) {
			return "", "it uses anchors, aliases or tags"
		}
		if strings.HasPrefix(l, "\t") || strings.HasPrefix(l, "---") || strings.HasPrefix(l, "...") {
			return "", "it uses tabs or several documents"
		}
		if anyCapture.MatchString(l) {
			if at >= 0 {
				return "", "it names capture twice"
			}
			at = i
		}
	}
	if at < 0 {
		out := strings.TrimRight(text, "\n")
		if out != "" {
			out += "\n\n"
		}
		return out + "# Where captures are stored, written by `gateway install` (docs/install.md).\ncapture:\n  " + captureLine(dir) + "\n", ""
	}
	if !topCapture.MatchString(lines[at]) {
		return "", "its capture: is not a plain block mapping"
	}
	for j := at + 1; j < len(lines); j++ {
		t := strings.TrimSpace(lines[j])
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		indent := lines[j][:len(lines[j])-len(strings.TrimLeft(lines[j], " "))]
		if indent == "" || strings.HasPrefix(t, "-") || strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") {
			return "", "its capture: is not a block mapping"
		}
		out := append([]string{}, lines[:at+1]...)
		out = append(out, indent+captureLine(dir))
		out = append(out, lines[at+1:]...)
		return strings.Join(out, "\n"), ""
	}
	return "", "its capture: is empty"
}

// captureEdit plans the write of capture.dir into the existing config at path, whose
// loaded form is cfg. It returns the new text, or "" and why not. The edit is loaded
// back with the same loader and must differ from cfg in capture.dir only.
func captureEdit(e *Env, path string, old []byte, cfg config.Config, dir string) (string, string) {
	if st, err := os.Lstat(path); err == nil && st.Mode()&os.ModeSymlink != 0 {
		return "", "it is a symlink"
	}
	text, why := withCaptureDir(string(old), dir)
	if why != "" {
		return "", why
	}
	// Beside the config, not in /tmp: a killed run must not leave a copy of a file that
	// may hold keys somewhere world-listable. MkdirTemp makes it 0700.
	tmp, err := os.MkdirTemp(filepath.Dir(path), ".config-check-")
	if err != nil {
		return "", "a check copy could not be made"
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	check := filepath.Join(tmp, filepath.Base(path))
	if err := os.WriteFile(check, []byte(text), 0o600); err != nil {
		return "", "a check copy could not be made"
	}
	got, err := e.LoadConfig(check)
	want := cfg
	want.Capture.Dir = dir
	if err != nil || !reflect.DeepEqual(got, want) {
		return "", "the edited file did not load back the same"
	}
	return text, ""
}

// handEdit is the plan note for a config install could not edit.
func handEdit(p Paths, dir, why string) string {
	// Short lines, each under 80 columns; only the path line can be longer.
	return fmt.Sprintf("Could not add capture.dir to %s\n"+
		"    (%s).\n"+
		"    Add this line under capture: yourself,\n"+
		"    so the service and purge use one folder:\n"+
		"        %s",
		p.tilde(p.Config), why, captureLine(dir))
}
