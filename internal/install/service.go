package install

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/startup"
)

// managedMark is in every service file install writes, so a lost state file still tells
// it apart from a hand-made one (research D9).
const managedMark = "Managed by gateway install"

// ServiceStatus is the live state of the login service.
type ServiceStatus struct {
	Installed bool // the unit or plist exists
	Loaded    bool // the manager knows the job (launchd: bootstrapped; systemd: LoadState=loaded)
	Running   bool
	AtLogin   bool
}

// restartWhy is what changed of the things the service reads (ADR 0027): unit is its
// unit or plist, inputs is the binary or the config content. The client's settings file
// and the shell block are not among them.
type restartWhy struct{ unit, inputs bool }

// ServiceManager is the OS's login service manager. Tests use a fake.
type ServiceManager interface {
	Kind() string // "systemd" or "launchd"
	// Check says whether the manager is usable for this user, with a detail line.
	Check() (bool, string)
	// File is the unit or plist path; Render is its content for the given paths.
	File(p Paths) string
	Render(p Paths) []byte
	// StartCommands are what Start runs after the file is written, for the plan: what
	// changed (why) and the service's live state (Status) decide whether it is reloaded,
	// enabled, (re)started or left alone; none when nothing it reads changed and it is
	// running and enabled (ADR 0027).
	StartCommands(p Paths, why restartWhy) [][]string
	// Start runs StartCommands, with the waits and retries the manager needs. On error
	// the service may be down; a *startError says so and how to start it.
	Start(p Paths, why restartWhy) error
	// PauseCommands stop the service and leave it on at login; Pause runs them and waits until
	// it is gone. ResumeCommands are what Start runs after that.
	PauseCommands(p Paths) [][]string
	Pause(p Paths) error
	ResumeCommands(p Paths, why restartWhy) [][]string
	// StopCommands are run before the file is removed.
	StopCommands(p Paths) [][]string
	// RestoreCommands put a user's own service file, restored by uninstall, back in the
	// state it had before install: enabled at login and/or running (023 research D25).
	RestoreCommands(p Paths, enabled, running bool) [][]string
	// StopHint is the command a user runs to stop and disable the service.
	StopHint(p Paths) string
	// LoadHint is the command that loads an installed service that is not loaded, and
	// StartHint the one that starts a loaded one that is not running (spec 024 AC2).
	LoadHint(p Paths) string
	StartHint(p Paths) string
	Status(p Paths) ServiceStatus
	// Notes are extra lines for the summary, such as lingering being off.
	Notes() []string
	// LogHint says where the gateway's log is.
	LogHint(p Paths) string
	// DataHome is XDG_DATA_HOME in the manager's own environment, which the service
	// inherits: "" when unset or unreadable. The shell's is never the service's. ok is
	// false when it is set but could not be parsed.
	DataHome() (value string, ok bool)
	// MainPID is the pid of the service's main process, 0 when it has none or the manager
	// cannot say. A busy port is the running gateway's only when its holder has this pid
	// (spec 052 AC15).
	MainPID() int
}

// launchdLabel is the launchd job's label, read from the one exported copy in startup
// (research D7). The plist, launchctl and doctor all use it.
const launchdLabel = startup.LaunchdLabel

const (
	systemdUnit = "llm-gateway.service"
	// minStopTimeoutS is the least the stop limit is; stopLimitS raises it with shutdown_timeout.
	minStopTimeoutS = 30
	// throttleS is the plist's ThrottleInterval: launchd starts the job no sooner than
	// this after its last start. Its default of 10 s held a reinstall soon after a start
	// down for up to 10 s (spec 025 AC1, research D2).
	throttleS     = 1
	unitDirSuffix = ".config/systemd/user"
)

// systemd is a user unit (spec AC14).
type systemd struct{ env *Env }

func (s *systemd) Kind() string { return "systemd" }

func (s *systemd) Check() (bool, string) {
	if _, err := s.env.LookPath("systemctl"); err != nil {
		return false, "systemctl not found"
	}
	if _, err := s.env.Run.Output("systemctl", "--user", "show-environment"); err != nil {
		return false, "no systemd user session"
	}
	return true, "systemd user session"
}

func (s *systemd) DataHome() (string, bool) {
	if s.env.Run == nil {
		return "", true
	}
	out, err := s.env.Run.Output("systemctl", "--user", "show-environment")
	if err != nil {
		return "", true
	}
	for line := range strings.SplitSeq(out, "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "XDG_DATA_HOME="); ok {
			return unquoteShowEnv(v)
		}
	}
	return "", true
}

// unquoteShowEnv undoes systemd's quoting of a value with special characters in
// show-environment: $'...' with \\ \' \" \n \t \r and \xHH. A plain value is as is.
// ok is false for a quoted value it cannot parse.
func unquoteShowEnv(v string) (string, bool) {
	if !strings.HasPrefix(v, "$'") {
		if strings.ContainsAny(v, "'\"\\") {
			return "", false
		}
		return v, true
	}
	if len(v) < 3 || !strings.HasSuffix(v, "'") {
		return "", false
	}
	body := v[2 : len(v)-1]
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		c := body[i]
		if c == '\'' {
			return "", false
		}
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		i++
		if i >= len(body) {
			return "", false
		}
		switch body[i] {
		case '\\', '\'', '"':
			b.WriteByte(body[i])
		case 'a':
			b.WriteByte('\a')
		case 'b':
			b.WriteByte('\b')
		case 'f':
			b.WriteByte('\f')
		case 'v':
			b.WriteByte('\v')
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case 'r':
			b.WriteByte('\r')
		case 'x':
			if i+3 > len(body) {
				return "", false
			}
			n, err := strconv.ParseUint(body[i+1:i+3], 16, 8)
			if err != nil {
				return "", false
			}
			b.WriteByte(byte(n))
			i += 2
		default:
			return "", false
		}
	}
	return b.String(), true
}

func (s *systemd) File(p Paths) string {
	return filepath.Join(p.Home, unitDirSuffix, systemdUnit)
}

// stopLimitS is the stop limit, in seconds, a shutdown_timeout needs: the grace, a 2 s
// tunnel cut and the capture drain on a fresh budget equal to the grace (spec 019 D3, D5)
// come to about 2 x shutdown_timeout + 2, plus 15 s of room (spec 052 D2).
func stopLimitS(shutdown time.Duration) int {
	return max(minStopTimeoutS, int(math.Ceil(2*shutdown.Seconds()))+15)
}

// stopLimit is the limit Render writes: the one install worked out from the config, or
// the default config's when none was set.
func (p Paths) stopLimit() int {
	if p.StopTimeoutS > 0 {
		return p.StopTimeoutS
	}
	return stopLimitS(config.Defaults().ShutdownTimeout)
}

func (s *systemd) Render(p Paths) []byte {
	return fmt.Appendf(nil, `# %s; `+"`gateway uninstall`"+` removes it. Edits here are overwritten.
[Unit]
Description=LLM gateway
Documentation=https://github.com/brutally-Honest/llm-gateway/blob/main/docs/install.md

[Service]
ExecStart=%s -config %s%s
Restart=on-failure
# Room for shutdown_timeout, the 2 s tunnel cut and the capture drain: max(30, 2 x
# shutdown_timeout + 15) s, set by gateway install; systemd's default is 90s.
TimeoutStopSec=%d

[Install]
WantedBy=default.target
`, managedMark, p.Binary, p.Config, systemdRecordArg(p), p.stopLimit())
}

func (s *systemd) StartCommands(p Paths, why restartWhy) [][]string {
	return systemdCommands(s.Status(p), why)
}

// systemdCommands: a changed unit is reloaded and enabled; a service not enabled at login
// is enabled; a stopped one is started; a running one is restarted only when the unit, the
// binary or the config changed.
func systemdCommands(st ServiceStatus, why restartWhy) [][]string {
	var out [][]string
	switch {
	case why.unit:
		out = append(out, []string{"systemctl", "--user", "daemon-reload"}, []string{"systemctl", "--user", "enable", systemdUnit})
	case !st.AtLogin:
		out = append(out, []string{"systemctl", "--user", "enable", systemdUnit})
	}
	switch {
	case !st.Running:
		out = append(out, []string{"systemctl", "--user", "start", systemdUnit})
	case why.unit || why.inputs:
		out = append(out, []string{"systemctl", "--user", "restart", systemdUnit})
	}
	return out
}

func (s *systemd) Start(p Paths, why restartWhy) error {
	return runCommands(s.env, s.StartCommands(p, why))
}

func (s *systemd) PauseCommands(Paths) [][]string {
	return [][]string{{"systemctl", "--user", "stop", systemdUnit}}
}

// Pause: systemctl stop comes back when the process has ended.
func (s *systemd) Pause(p Paths) error { return runCommands(s.env, s.PauseCommands(p)) }

func (s *systemd) ResumeCommands(p Paths, why restartWhy) [][]string {
	st := s.Status(p)
	st.Running = false
	return systemdCommands(st, why)
}

func (s *systemd) StopCommands(Paths) [][]string {
	return [][]string{{"systemctl", "--user", "disable", "--now", systemdUnit}}
}

func (s *systemd) RestoreCommands(_ Paths, enabled, running bool) [][]string {
	switch {
	case enabled && running:
		return [][]string{{"systemctl", "--user", "enable", "--now", systemdUnit}}
	case enabled:
		return [][]string{{"systemctl", "--user", "enable", systemdUnit}}
	case running:
		return [][]string{{"systemctl", "--user", "start", systemdUnit}}
	}
	return nil
}

func (s *systemd) StopHint(Paths) string {
	return "systemctl --user disable --now " + systemdUnit
}

func (s *systemd) LoadHint(Paths) string {
	return "systemctl --user daemon-reload && systemctl --user enable --now " + systemdUnit
}

func (s *systemd) StartHint(Paths) string { return "systemctl --user restart " + systemdUnit }

func (s *systemd) Status(p Paths) ServiceStatus {
	st := ServiceStatus{}
	if _, err := os.Stat(s.File(p)); err == nil {
		st.Installed = true
	}
	out, _ := s.env.Run.Output("systemctl", "--user", "show", "-p", "LoadState", "--value", systemdUnit)
	st.Loaded = strings.TrimSpace(out) == "loaded"
	out, _ = s.env.Run.Output("systemctl", "--user", "is-active", systemdUnit)
	st.Running = strings.TrimSpace(out) == "active"
	out, _ = s.env.Run.Output("systemctl", "--user", "is-enabled", systemdUnit)
	st.AtLogin = strings.TrimSpace(out) == "enabled"
	return st
}

// MainPID is the unit's main process, 0 when it is not running.
func (s *systemd) MainPID() int {
	out, err := s.env.Run.Output("systemctl", "--user", "show", "-p", "MainPID", "--value", systemdUnit)
	if err != nil {
		return 0
	}
	n, err := strconv.Atoi(strings.TrimSpace(out))
	if err != nil || n < 0 {
		return 0
	}
	return n
}

// Notes explains lingering when it is off; the command is printed, never run (AC14).
func (s *systemd) Notes() []string {
	out, err := s.env.Run.Output("loginctl", "show-user", s.env.User, "-p", "Linger")
	if err != nil || strings.TrimSpace(out) != "Linger=no" {
		return nil
	}
	return []string{
		"Lingering is off: the gateway starts when you log in and stops when your last session ends.",
		"To keep it running without a login session (for example over ssh), run: loginctl enable-linger " + s.env.User,
	}
}

func (s *systemd) LogHint(Paths) string { return "journalctl --user -u " + systemdUnit + " -f" }

// launchd is a LaunchAgent in gui/$UID (spec AC14).
type launchd struct{ env *Env }

func (l *launchd) Kind() string { return "launchd" }

func (l *launchd) Check() (bool, string) {
	if _, err := l.env.Run.Output("launchctl", "print", l.domain()); err != nil {
		return false, "launchctl cannot reach " + l.domain()
	}
	return true, "launchd (" + l.domain() + ")"
}

func (l *launchd) DataHome() (string, bool) {
	if l.env.Run == nil {
		return "", true
	}
	out, err := l.env.Run.Output("launchctl", "getenv", "XDG_DATA_HOME")
	if err != nil {
		return "", true
	}
	return strings.TrimSpace(out), true
}

func (l *launchd) domain() string { return "gui/" + strconv.Itoa(l.env.UID) }

func (l *launchd) File(p Paths) string {
	return filepath.Join(p.Home, "Library", "LaunchAgents", launchdLabel+".plist")
}

func logDir(p Paths) string { return filepath.Join(p.Home, "Library", "Logs", "llm-gateway") }

func (l *launchd) Render(p Paths) []byte {
	logFile := filepath.Join(logDir(p), "gateway.log")
	var b bytes.Buffer
	fmt.Fprintf(&b, `<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<!-- %s; `+"`gateway uninstall`"+` removes it. Edits here are overwritten. -->
<plist version="1.0">
<dict>
  <key>Label</key><string>%s</string>
  <key>ProgramArguments</key>
  <array>
    <string>%s</string>
    <string>-config</string>
    <string>%s</string>%s
  </array>
  <key>RunAtLoad</key><true/>
  <key>KeepAlive</key>
  <dict>
    <key>SuccessfulExit</key><false/>
  </dict>
  <key>ExitTimeOut</key><integer>%d</integer>
  <key>ThrottleInterval</key><integer>%d</integer>
  <key>StandardOutPath</key><string>%s</string>
  <key>StandardErrorPath</key><string>%s</string>
</dict>
</plist>
`, managedMark, launchdLabel, xmlEscape(p.Binary), xmlEscape(p.Config), launchdRecordArgs(p), p.stopLimit(), throttleS, xmlEscape(logFile), xmlEscape(logFile))
	return b.Bytes()
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

func (l *launchd) target() string { return l.domain() + "/" + launchdLabel }

// loaded says whether launchd knows the job: `launchctl print` fails once it is gone.
func (l *launchd) loaded() bool {
	_, err := l.env.Run.Output("launchctl", "print", l.target())
	return err == nil
}

// StartCommands: a loaded job whose plist is unchanged is left alone when it is running
// and nothing it reads changed, restarted with kickstart -k when the binary or config
// changed, and started with kickstart when it is not running. A changed plist, or a job
// that is not loaded: the old job is booted out, enable keeps it on at login (and lets a
// job a user disabled load at all), bootstrap loads the new plist and kickstart makes sure
// it runs (spec 024 AC1, macos-v1.md B2; spec 053 #15, ADR 0027).
func (l *launchd) StartCommands(p Paths, why restartWhy) [][]string {
	mkdir := []string{"mkdir", "-p", logDir(p)}
	st := l.Status(p)
	if !why.unit && st.Loaded {
		var out [][]string
		if !st.Running || why.inputs {
			out = append(out, mkdir)
		}
		if !st.AtLogin {
			out = append(out, []string{"launchctl", "enable", l.target()})
		}
		switch {
		case !st.Running:
			out = append(out, []string{"launchctl", "kickstart", l.target()})
		case why.inputs:
			out = append(out, []string{"launchctl", "kickstart", "-k", l.target()})
		}
		return out
	}
	out := [][]string{mkdir}
	if st.Loaded {
		out = append(out, []string{"launchctl", "bootout", l.target()})
	}
	return append(out, l.loadCommands(p)...)
}

// loadCommands load a job launchd does not know and make sure that it runs.
func (l *launchd) loadCommands(p Paths) [][]string {
	return [][]string{{"launchctl", "enable", l.target()}, l.bootstrapCmd(p), {"launchctl", "kickstart", l.target()}}
}

// PauseCommands: launchd starts a job that it knows again by itself, so it is taken out.
func (l *launchd) PauseCommands(Paths) [][]string {
	return [][]string{{"launchctl", "bootout", l.target()}}
}

func (l *launchd) Pause(p Paths) error {
	// Fails harmlessly if the job left in the meantime; the poll decides.
	out, err := l.env.Run.Output("launchctl", "bootout", l.target())
	if l.waitGone(goneLimit(p)) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("launchctl bootout %s: %w %s", l.target(), err, strings.TrimSpace(out))
	}
	return fmt.Errorf("launchctl bootout %s: launchd had not removed the job after %s", l.target(), goneLimit(p))
}

func (l *launchd) ResumeCommands(p Paths, _ restartWhy) [][]string {
	return append([][]string{{"mkdir", "-p", logDir(p)}}, l.loadCommands(p)...)
}

func (l *launchd) bootstrapCmd(p Paths) []string {
	return []string{"launchctl", "bootstrap", l.domain(), l.File(p)}
}

// Waits of a launchd start: bootout returns before launchd has removed the job, so it is
// polled for up to the job's stop limit and a little more (goneLimit); bootstrap can still
// fail with EIO just after, so it is retried with a backoff.
const (
	launchdPoll    = 200 * time.Millisecond
	launchdTries   = 5
	launchdBackoff = 250 * time.Millisecond
)

func (l *launchd) Start(p Paths, why restartWhy) error {
	cmds := l.StartCommands(p, why)
	start := func() *startError {
		return &startError{Fix: strings.Join(l.bootstrapCmd(p), " ")}
	}
	for _, cmd := range cmds {
		line := strings.Join(cmd, " ")
		switch {
		case cmd[0] == "launchctl" && cmd[1] == "bootout":
			// Fails harmlessly if the job left in the meantime; the poll decides.
			_, _ = l.env.Run.Output(cmd[0], cmd[1:]...)
			if !l.waitGone(goneLimit(p)) {
				e := start()
				e.Err = fmt.Errorf("%s: launchd had not removed the old job after %s", line, goneLimit(p))
				return e
			}
		case cmd[0] == "launchctl" && cmd[1] == "bootstrap":
			if err := l.bootstrap(cmd); err != nil {
				e := start()
				e.Err = err
				return e
			}
		default:
			if err := runCommands(l.env, [][]string{cmd}); err != nil {
				e := start()
				if cmd[0] == "launchctl" && cmd[1] == "kickstart" {
					e.Fix = "launchctl kickstart -k " + l.target() // loaded, not running
				}
				e.Err = err
				return e
			}
		}
	}
	return nil
}

// goneLimit is how long to wait for the old job: the longest stop limit of the old and new
// plist (Paths.StopTimeoutS, set by install) plus 5 s.
func goneLimit(p Paths) time.Duration {
	return time.Duration(p.stopLimit()+5) * time.Second
}

func (l *launchd) waitGone(limit time.Duration) bool {
	for waited := time.Duration(0); waited <= limit; waited += launchdPoll {
		if !l.loaded() {
			return true
		}
		l.env.Sleep(launchdPoll)
	}
	return false
}

func (l *launchd) bootstrap(cmd []string) error {
	wait := launchdBackoff
	var err error
	var out string
	try := 1
	for ; try <= launchdTries; try++ {
		if out, err = l.env.Run.Output(cmd[0], cmd[1:]...); err == nil {
			return nil
		}
		if !isEIO(err, out) || try == launchdTries {
			break
		}
		l.env.Sleep(wait)
		wait *= 2
	}
	return fmt.Errorf("%s: %w %s (%d of %d tries)", strings.Join(cmd, " "), err, strings.TrimSpace(out), try, launchdTries)
}

// isEIO says launchctl failed with error 5, Input/output error: the job is still being
// removed, or launchd is busy with it.
func isEIO(err error, out string) bool {
	var ec interface{ ExitCode() int }
	if errors.As(err, &ec) && ec.ExitCode() == 5 {
		return true
	}
	return strings.Contains(out, "Input/output error") || strings.Contains(out, "failed: 5:")
}

// startError is a service start that failed and may have left the gateway down.
type startError struct {
	Err error
	Fix string // the exact command that starts it
}

func (e *startError) Error() string { return e.Err.Error() }
func (e *startError) Unwrap() error { return e.Err }

// runCommands runs cmds in order; mkdir is done in-process.
func runCommands(e *Env, cmds [][]string) error {
	for _, cmd := range cmds {
		if cmd[0] == "mkdir" {
			if err := os.MkdirAll(cmd[len(cmd)-1], 0o755); err != nil {
				return err
			}
			continue
		}
		if out, err := e.Run.Output(cmd[0], cmd[1:]...); err != nil {
			return fmt.Errorf("%s: %w %s", strings.Join(cmd, " "), err, strings.TrimSpace(out))
		}
	}
	return nil
}

func (l *launchd) StopCommands(Paths) [][]string {
	return [][]string{{"launchctl", "bootout", l.domain() + "/" + launchdLabel}}
}

// RestoreCommands: a plist loaded into gui/$UID runs (RunAtLoad, as a user's own usually
// has); enable keeps it on at login.
func (l *launchd) RestoreCommands(p Paths, enabled, running bool) [][]string {
	target := l.domain() + "/" + launchdLabel
	var out [][]string
	if enabled {
		out = append(out, []string{"launchctl", "enable", target})
	}
	if running {
		out = append(out, []string{"launchctl", "bootstrap", l.domain(), l.File(p)})
	}
	return out
}

func (l *launchd) StopHint(Paths) string {
	return "launchctl bootout " + l.domain() + "/" + launchdLabel
}

// LoadHint loads the job from its plist. launchd refuses to bootstrap a job a user
// disabled (launchctl disable), so a disabled job is enabled first (spec 056 E8).
func (l *launchd) LoadHint(p Paths) string {
	load := strings.Join(l.bootstrapCmd(p), " ")
	if l.disabled() {
		return "launchctl enable " + l.target() + " && " + load
	}
	return load
}

// disabled says whether `launchctl disable` turned the job off in its domain.
func (l *launchd) disabled() bool {
	dis, err := l.env.Run.Output("launchctl", "print-disabled", l.domain())
	return err == nil && strings.Contains(dis, `"`+launchdLabel+`" => disabled`)
}

func (l *launchd) StartHint(Paths) string { return "launchctl kickstart -k " + l.target() }

func (l *launchd) Status(p Paths) ServiceStatus {
	st := ServiceStatus{}
	if _, err := os.Stat(l.File(p)); err == nil {
		st.Installed = true
	}
	out, err := l.env.Run.Output("launchctl", "print", l.domain()+"/"+launchdLabel)
	if err == nil {
		st.Loaded = true
		st.Running = strings.Contains(out, "state = running")
		st.AtLogin = st.Installed // loaded from a LaunchAgent with RunAtLoad
	}
	if l.disabled() {
		st.AtLogin = false
	}
	return st
}

// launchdPID matches the "pid = N" line of the job block `launchctl print` gives; a job
// that is not running has none.
var launchdPID = regexp.MustCompile(`(?m)^\s*pid = (\d+)\s*$`)

// MainPID is the job's pid from `launchctl print gui/<uid>/dev.llm-gateway`, 0 when none.
func (l *launchd) MainPID() int {
	out, err := l.env.Run.Output("launchctl", "print", l.domain()+"/"+launchdLabel)
	if err != nil {
		return 0
	}
	if m := launchdPID.FindStringSubmatch(out); m != nil {
		n, _ := strconv.Atoi(m[1])
		return n
	}
	return 0
}

func (l *launchd) Notes() []string { return nil }

func (l *launchd) LogHint(p Paths) string {
	return "tail -f " + p.tilde(filepath.Join(logDir(p), "gateway.log"))
}

// noService stands in on an unsupported OS; preflight has already stopped there.
type noService struct{}

func (noService) Kind() string                               { return "none" }
func (noService) Check() (bool, string)                      { return false, "unsupported OS" }
func (noService) File(Paths) string                          { return "" }
func (noService) Render(Paths) []byte                        { return nil }
func (noService) StartCommands(Paths, restartWhy) [][]string { return nil }
func (noService) Start(Paths, restartWhy) error              { return nil }
func (noService) StopCommands(Paths) [][]string              { return nil }
func (noService) PauseCommands(Paths) [][]string             { return nil }
func (noService) Pause(Paths) error                          { return nil }
func (noService) ResumeCommands(Paths, restartWhy) [][]string {
	return nil
}
func (noService) RestoreCommands(Paths, bool, bool) [][]string {
	return nil
}
func (noService) StopHint(Paths) string      { return "" }
func (noService) LoadHint(Paths) string      { return "" }
func (noService) StartHint(Paths) string     { return "" }
func (noService) Status(Paths) ServiceStatus { return ServiceStatus{} }
func (noService) Notes() []string            { return nil }
func (noService) LogHint(Paths) string       { return "" }
func (noService) DataHome() (string, bool)   { return "", true }
func (noService) MainPID() int               { return 0 }

// manualArg writes path for a command line the user pastes: with ~ when it needs no
// quoting, otherwise single-quoted and absolute (a quoted ~ is not expanded).
func manualArg(p Paths, path string) string {
	t := p.tilde(path)
	plain := t != ""
	for _, r := range t {
		letter := r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9'
		if !letter && !strings.ContainsRune("/._-~+=,:@%", r) {
			plain = false
			break
		}
	}
	if plain {
		return t
	}
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}

// manualStart is how to run the gateway without a service (spec AC8).
func manualStart(p Paths) string {
	cmd := p.tilde(p.Binary) + " -config " + manualArg(p, p.Config)
	if p.Token != "" {
		// without it the gateway writes no token and the claude function never trusts it
		cmd += " -token-file " + manualArg(p, p.Token)
	}
	return cmd
}

// systemdRecordArg is the -uncaptured-runs and -token-file part of ExecStart, or "" with no path (spec
// 051 D9). The path is double-quoted, with \ and " escaped and % doubled (a systemd
// specifier), as systemd reads quoted words.
func systemdRecordArg(p Paths) string {
	return systemdPathArg("-uncaptured-runs", p.Uncaptured) + systemdPathArg("-token-file", p.Token)
}

// systemdPathArg is " flag "path"" with the quoting systemd needs, or "" with no path.
func systemdPathArg(flag, path string) string {
	if path == "" {
		return ""
	}
	q := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "%", "%%").Replace(path)
	return " " + flag + ` "` + q + `"`
}

// launchdRecordArgs is the plist's -uncaptured-runs and -token-file arguments, or "" with
// no path.
func launchdRecordArgs(p Paths) string {
	return launchdPathArgs("-uncaptured-runs", p.Uncaptured) + launchdPathArgs("-token-file", p.Token)
}

func launchdPathArgs(flag, path string) string {
	if path == "" {
		return ""
	}
	return "\n    <string>" + flag + "</string>\n    <string>" + xmlEscape(path) + "</string>"
}
