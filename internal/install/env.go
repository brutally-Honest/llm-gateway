// Package install is `gateway install`, `gateway uninstall` and `gateway doctor`: the
// preflight of what the gateway needs, the offers to install what is missing, the files
// and service it manages, and the checks of a live install (spec 023).
//
// It knows no client. What belongs to a client (its binary, its installer, its settings
// file and shell function) comes in as a Client, built by cmd/gateway from the client's
// own package (research D3).
package install

import (
	"bufio"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/identity"
	"github.com/brutally-honest/llm-gateway/internal/launch"
	"github.com/brutally-honest/llm-gateway/internal/startup"
	"github.com/brutally-honest/llm-gateway/internal/uncaptured"
)

// Runner runs outside commands. Tests swap it for a fake that records every call.
type Runner interface {
	// Output runs name with args and returns its combined output.
	Output(name string, args ...string) (string, error)
	// Shell runs a command line shown to the user with `sh -c`, streaming its output.
	Shell(line string, out io.Writer) error
}

// PortProbe says whether port is free on host (a loopback host from the config), and if
// not, which process holds it: its name (with its pid) for display, and its pid, 0 when
// nothing could name the owner.
type PortProbe func(host string, port int) (free bool, holder string, pid int)

// Env is everything the installer takes from the machine, so tests can fake each part.
type Env struct {
	// verbatim holds each line over the width that the printer let through: a line of code, a
	// diff or a command, or one unbreakable path. Tests read it (spec 052 AC31).
	verbatim     map[string]bool
	GOOS, GOARCH string
	Home         string
	Dir          string // the folder the command runs in; "" when it is not known
	User         string
	UID          int
	Root         bool // running as root: package commands get no sudo
	Getenv       func(string) string
	LookPath     func(string) (string, error)
	Run          Runner
	Ports        PortProbe
	// ProcDir is the /proc tree a busy port's owner is looked up in when neither lsof nor
	// ss can name it (Linux); "" means /proc. Tests point it at a fake tree.
	ProcDir string
	// HTTPStatus GETs url with a short timeout and returns the status code.
	HTTPStatus func(url string) (int, error)
	// Dial says whether something accepts TCP connections on addr.
	Dial func(addr string) bool
	// Fetch GETs url with a short timeout and returns its body (doctor reads /metrics).
	Fetch func(url string) (string, error)
	// Identity asks the program at url to prove it holds the token in tokenFile: the check
	// the claude function runs (spec 053 #11). nil: not checked.
	Identity  func(url, tokenFile string) error
	Now       func() time.Time
	FreeBytes func(path string) (uint64, bool)
	OSRelease string // path of os-release; "" means /etc/os-release
	// AppArmorRestrict is the path of kernel.apparmor_restrict_unprivileged_userns and
	// AppArmorDir where profiles live; "" means the real ones.
	AppArmorRestrict, AppArmorDir string
	// System is put before the path of a system file of the client's; "" outside tests.
	System      string
	In          io.Reader
	Out         io.Writer
	Interactive bool // In is a terminal a person answers on
	// Style says colour, bold, boxes and the spinner are used: Out is a terminal and
	// NO_COLOR is unset or empty (spec 053 F). Off, the output is plain text.
	Style bool
	// OpenTTY opens the controlling terminal for questions when In is not one (the script
	// piped into sh); nil, or an error, means there is none.
	OpenTTY    func() (io.Reader, error)
	Exe        string
	Version    string
	Service    ServiceManager // nil: chosen from GOOS with Run
	LoadConfig func(path string) (config.Config, error)
	// PlanStore says what the store in dir holds and what keeping days would delete of it now
	// (days 0: only what it holds), without writing it. nil: it cannot be said.
	PlanStore func(dir string, days int) (StorePlan, error)
	Sleep     func(time.Duration)
	// Interrupts ends the context when the person stops the command; nil: nothing does.
	Interrupts func(context.Context) (context.Context, context.CancelFunc)
	HealthWait time.Duration // how long install waits for /healthz

	reader *bufio.Reader
}

// Client is what the installer needs from the one client it wires (research D3).
type Client struct {
	Name         string   // "Claude Code"
	Binary       string   // the command on PATH, "claude"
	VersionArgs  []string // prints the version on its first line
	InstallerCmd string   // the official installer, run with sh -c after asking
	LoginNote    string   // what the user still does after installing it
	SettingsFile string   // file name in the config directory
	// Settings is the settings document for cfg; sandbox says whether its prerequisites
	// passed preflight.
	Settings func(cfg config.Config, sandbox bool) []byte
	// CheckSettings says why data differs from want, the document Settings gives for cfg
	// (spec 052 AC6), or "".
	CheckSettings func(data, want []byte, cfg config.Config) string
	// MergeSettings puts want, the document Settings gives, into old, the settings file
	// already on disk. It rewrites only the keys install writes, keeps every other key at
	// any depth, drops an owned key want no longer has, and returns the result with
	// reordered true when old's keys were not already in the order it writes. An old that
	// cannot be merged (not a JSON object) is an error. Nil means the file is replaced by
	// want.
	MergeSettings func(old, want []byte) (merged []byte, reordered bool, err error)
	// OwnedSettings returns only the part of a settings document that install writes, in
	// the form MergeSettings encodes it (nil for a document it cannot read). The Plan and
	// the dry run diff these views, so a key of the user's, which may hold a secret, is
	// never printed. Nil means the whole file is diffed.
	OwnedSettings func(doc []byte) []byte
	// HintAdvice says why the settings file data lacks what only improves what is recorded
	// (spec 070 AC19), or "" when it has it. Doctor shows a gap as a warning, never a
	// failure. Nil means the client has no such setting.
	HintAdvice func(data []byte) string
	// ShellFunc is the shell function, given the API listener's base URL, the settings
	// file as written in the shell (with $HOME), the absolute path of the record of runs
	// that missed the gateway ("" for none; spec 051 D8), the installed binary as written
	// in the shell (with $HOME), the absolute path of the identity token file (spec 052
	// #29) and the absolute path of the folder for the launches' settings files ("" for
	// none; spec 065).
	ShellFunc func(apiURL, settingsPath, record, binary, tokenFile, launches string) string
	// TagsLaunches says whether the text of a shell function gives each launch a settings
	// file of its own, so its connections name their session (spec 065).
	TagsLaunches func(fn string) bool
	// SandboxOn names the client's settings files, written by the user or an organization,
	// that turn its sandbox on whatever the gateway's own settings say (spec 065 AC16). Nil
	// for a client without one.
	SandboxOn func(e *Env) []UserSetting
	// App sets up recording of the client's desktop app sessions; nil for a client without.
	App *AppSessions
	// AppVersions are the client version last seen in an app session, "" for none, and the
	// last one tested; dir is where the store is. Nil: doctor has no line about it.
	AppVersions func(dir string) (lastSeen, lastTested string)
	// HooksPath is the hooks ingest path on the API listener.
	HooksPath string
	// NetworkNote is a line for the summary when network effects are on, such as which
	// runtimes honour the proxy settings (spec 024 AC3); "" for none.
	NetworkNote string
	// Routed says why the process running the installer is itself a client session
	// routed through the gateway in cfg (so stopping the gateway cuts it off), or "".
	Routed func(getenv func(string) string, cfg config.Config) string
}

// UserSetting is a settings file of the client's that the gateway does not write.
type UserSetting struct {
	Path string
	Dir  string // the one folder it counts for, "" when it counts everywhere
}

// Paths are where the installer reads and writes, the same on both OSes but for the
// service file and logs (research D8).
type Paths struct {
	Home      string
	BinDir    string
	Binary    string
	ConfigDir string
	Config    string
	Settings  string
	State     string
	DataDir   string
	// StartupError is the record a gateway under its service writes when its start
	// fails (spec 025 AC5); "" when no HOME places it.
	StartupError string
	// Uncaptured is the record of runs that missed the gateway, resolved once here and
	// written into the shell block, the service's command line and install-state.json, so
	// the shell and the service agree on it (spec 051 D8, D9); "" when no HOME places it.
	Uncaptured string
	// Token is the file the gateway writes its identity token to at each start, resolved
	// once here and written into the shell block, the service's command line and
	// install-state.json (spec 052 #29, ADR 0024); "" when no HOME places it.
	Token string
	// Launches is the folder of the launches' settings files, resolved once here and
	// written into the shell block (spec 065); "" when no HOME places it.
	Launches string
	// StopTimeoutS is the service's stop limit in seconds, worked out at install from the
	// config's shutdown_timeout (spec 052 D2); 0 means the default config's.
	StopTimeoutS int
}

func paths(e *Env, c Client) Paths {
	cfgDir := filepath.Join(e.Home, ".config", "llm-gateway")
	lookup := func(k string) (string, bool) {
		if k == "HOME" {
			return e.Home, true
		}
		v := e.Getenv(k)
		return v, v != ""
	}
	data := serviceDataDir(e, false) // the service's folder, never the shell's (spec 052 #3)
	startErr, _ := startup.Path(lookup)
	record, _ := uncaptured.Path(lookup)
	token, _ := identity.Path(lookup)
	launches, _ := launch.Dir(lookup)
	return Paths{
		StartupError: startErr,
		Uncaptured:   record,
		Token:        token,
		Launches:     launches,
		Home:         e.Home,
		BinDir:       filepath.Join(e.Home, ".local", "bin"),
		Binary:       filepath.Join(e.Home, ".local", "bin", "gateway"),
		ConfigDir:    cfgDir,
		Config:       filepath.Join(cfgDir, "config.yaml"),
		Settings:     filepath.Join(cfgDir, c.SettingsFile),
		State:        filepath.Join(cfgDir, "install-state.json"),
		DataDir:      data,
	}
}

// tilde writes p with ~ for the home folder, for display. A path under HOME's resolved
// form counts too: a resolved link target is under it when HOME itself goes through a
// link (macOS: /var is a link to /private/var).
func (p Paths) tilde(path string) string {
	if p.Home == "" {
		return path
	}
	homes := []string{p.Home}
	if real, err := filepath.EvalSymlinks(p.Home); err == nil && real != p.Home {
		homes = append(homes, real)
	}
	for _, h := range homes {
		if path == h {
			return "~"
		}
		if rel, ok := strings.CutPrefix(path, h+string(filepath.Separator)); ok {
			return "~/" + rel
		}
	}
	return path
}

// linkLabel is tilde(path), followed by "(→ target)" when path is a symlink, for display.
func (p Paths) linkLabel(path string) string {
	if real, dangling, err := resolveLink(path); err == nil && !dangling && real != path {
		return p.tilde(path) + " (→ " + p.tilde(real) + ")"
	}
	return p.tilde(path)
}

// shellPath writes path with $HOME for the home folder, for shell files.
func (p Paths) shellPath(path string) string {
	if rel, ok := strings.CutPrefix(path, p.Home+string(filepath.Separator)); ok {
		return "$HOME/" + rel
	}
	return path
}

func (e *Env) printf(format string, a ...any) {
	_, _ = fmt.Fprintf(e.Out, format, a...)
}

// answers is where questions are read from: stdin when it is a terminal, else the
// controlling terminal when it opens (install piped into sh), else nil (spec 053 AC32).
func (e *Env) answers() *bufio.Reader {
	if e.reader != nil {
		return e.reader
	}
	switch {
	case e.Interactive:
		e.reader = bufio.NewReader(e.In)
	case e.OpenTTY != nil:
		if r, err := e.OpenTTY(); err == nil && r != nil {
			e.reader = bufio.NewReader(r)
		}
	}
	return e.reader
}

// ask asks a yes/no question. With no terminal to read from it answers no and says so
// (research D14).
func (e *Env) ask(question string, def bool) bool {
	yes, _ := e.answer(question, def)
	return yes
}

// answer is ask that also says whether anyone answered: false with no terminal or at the
// end of the input.
func (e *Env) answer(question string, def bool) (yes, answered bool) {
	hint := "[y/N]"
	if def {
		hint = "[Y/n]"
	}
	e.printf("%s %s ", question, hint)
	in := e.answers()
	if in == nil {
		e.printf("(no terminal: no)\n")
		return false, false
	}
	line, err := in.ReadString('\n')
	if err != nil && line == "" {
		e.printf("\n")
		return false, false
	}
	switch strings.ToLower(strings.TrimSpace(line)) {
	case "":
		return def, true
	case "y", "yes":
		return true, true
	default:
		return false, true
	}
}

func (e *Env) service() ServiceManager {
	if e.Service != nil {
		return e.Service
	}
	switch e.GOOS {
	case "linux":
		e.Service = &systemd{env: e}
	case "darwin":
		e.Service = &launchd{env: e}
	default:
		e.Service = noService{}
	}
	return e.Service
}
