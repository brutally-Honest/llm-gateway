package claudecode

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// fallback is the one stderr line of a launch that misses the gateway, for a reason.
func fallback(why string) string {
	return "llm-gateway: " + why + ", starting plain Claude Code; run gateway doctor\n"
}

// silentProbe is the line for a probe that exits 1 and says nothing.
var silentProbe = fallback("identity check failed")

// missingBinary is the probeExit that leaves no installed gateway binary at all (spec 052
// E15).
const missingBinary = -1

// shellRun is one run of the real generated function in a real shell.
type shellRun struct {
	marker string // written by the fake claude with its arguments
	gwArgs string // written by the fake installed gateway with its arguments
	token  string // the token path the function was generated with
	// launchRuns are the arguments of each `gateway launch-settings` the function ran, in
	// order; tagged is the path the fake one prints for a launch.
	launchRuns []string
	launches   string // the folder the function was generated with
	tagged     string
	stderr     string
	status     int // the status the call of claude returned
	err        error
}

// runFunc sources ShellFunc(record) in shell (bash or zsh) and calls claude. The fake
// installed gateway at $HOME/.local/bin/gateway exits probeExit (1 is a gateway that is
// down or not the real one; missingBinary leaves no binary). PATH also holds a decoy
// `gateway` that always succeeds, which must never stand in (research D10), and a fake
// claude that writes its arguments to a marker file. Nothing outside t.TempDir() is touched.
func runFunc(t *testing.T, shell string, record string, probeExit int, setE bool) shellRun {
	t.Helper()
	return runFuncSays(t, shell, record, probeExit, setE, "", 0)
}

// runFuncSays is runFunc with a probe that prints says on stderr, and a fake claude that
// exits claudeExit. status is the exit status the call of claude left.
func runFuncSays(t *testing.T, shell string, record string, probeExit int, setE bool, says string, claudeExit int) shellRun {
	t.Helper()
	return runFuncLaunch(t, shell, record, probeExit, setE, says, claudeExit, `echo "$HOME/tagged.json"`)
}

// runFuncLaunch is runFuncSays with a fake gateway that runs the shell code launch when it
// is asked for a launch's settings file.
func runFuncLaunch(t *testing.T, shell string, record string, probeExit int, setE bool, says string, claudeExit int, launch string) shellRun {
	t.Helper()
	bin := t.TempDir()
	home := t.TempDir()
	scratch := t.TempDir()
	marker := filepath.Join(scratch, "marker")
	gwArgs := filepath.Join(scratch, "gwargs")
	token := filepath.Join(scratch, "it's a dir", "gateway-token")
	launches := filepath.Join(scratch, "it's a dir", "launches")
	launchArgs := filepath.Join(scratch, "launchargs")
	script := func(dir, name, body string) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	script(bin, "gateway", "exit 0")
	script(bin, "claude", `echo "$@" >`+"'"+marker+"'; exit "+strconv.Itoa(claudeExit))
	if probeExit != missingBinary {
		script(filepath.Join(home, ".local", "bin"), "gateway", `case "$1" in launch-settings)
  echo "$@" >>'`+launchArgs+`'
  case "$*" in *-sweep) exit 0 ;; esac
  `+launch+`
  exit ;;
esac
echo "$@" >`+"'"+gwArgs+"'; echo '"+says+"' >&2; exit "+strconv.Itoa(probeExit))
	}
	fn := filepath.Join(t.TempDir(), "fn.sh")
	if err := os.WriteFile(fn, []byte(ShellFunc("http://127.0.0.1:7197", "$HOME/s.json", record, "$HOME/.local/bin/gateway", token, launches)), 0o600); err != nil {
		t.Fatal(err)
	}
	prefix := ""
	if setE {
		prefix = "set -e; "
	}
	args := []string{"-c", prefix + `. "` + fn + `"; claude one two; echo "reached-end $?"`}
	if shell == "zsh" {
		args = append([]string{"-f"}, args...)
	}
	cmd := exec.Command(shell, args...)
	cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + home}
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err == nil && !strings.Contains(string(out), "reached-end") {
		t.Fatalf("the shell stopped before the end: %q", out)
	}
	status := -1
	if i := strings.Index(string(out), "reached-end "); i >= 0 {
		status, _ = strconv.Atoi(strings.TrimSpace(string(out)[i+len("reached-end "):]))
	}
	var runs []string
	if data, err := os.ReadFile(launchArgs); err == nil {
		runs = strings.Split(strings.TrimSpace(string(data)), "\n")
	}
	return shellRun{marker: marker, gwArgs: gwArgs, token: token, stderr: errb.String(), err: err, status: status,
		launchRuns: runs, launches: launches, tagged: filepath.Join(home, "tagged.json")}
}

func needShell(t *testing.T, shell string) {
	t.Helper()
	if _, err := exec.LookPath(shell); err != nil {
		t.Skipf("%s is not installed", shell)
	}
}

func started(t *testing.T, r shellRun) {
	t.Helper()
	data, err := os.ReadFile(r.marker)
	if err != nil {
		t.Fatalf("claude did not start (err %v, stderr %q)", r.err, r.stderr)
	}
	if got := strings.TrimSpace(string(data)); got != "one two" {
		t.Fatalf("claude args %q", got)
	}
}

var digits = regexp.MustCompile(`^[0-9]+\n$`)

// Spec 051 AC18: with the gateway down, one line (Unix seconds) is appended to the record
// and Claude Code still starts, in bash and zsh, with and without set -e.
func TestShellFuncRecordsUncapturedRun(t *testing.T) {
	for _, shell := range []string{"bash", "zsh"} {
		for _, setE := range []bool{false, true} {
			t.Run(shell+map[bool]string{true: "/set-e", false: ""}[setE], func(t *testing.T) {
				needShell(t, shell)
				// a quote and a space in the path: the function must quote it safely
				record := filepath.Join(t.TempDir(), "it's a dir", "state", "uncaptured-runs")
				r := runFunc(t, shell, record, 1, setE)
				if r.err != nil {
					t.Fatalf("shell failed: %v (stderr %q)", r.err, r.stderr)
				}
				started(t, r)
				if r.stderr != silentProbe {
					t.Fatalf("stderr %q", r.stderr)
				}
				data, err := os.ReadFile(record)
				if err != nil || !digits.Match(data) {
					t.Fatalf("record %q (%v)", data, err)
				}
				if st, _ := os.Stat(record); st.Mode().Perm() != 0o600 {
					t.Fatalf("mode %v", st.Mode().Perm())
				}
				if st, _ := os.Stat(filepath.Dir(record)); st.Mode().Perm() != 0o700 {
					t.Fatalf("dir mode %v", st.Mode().Perm())
				}
				// a second run appends a second line
				r = runFunc(t, shell, record, 1, setE)
				started(t, r)
				data, _ = os.ReadFile(record)
				if got := strings.Count(string(data), "\n"); got != 2 {
					t.Fatalf("a second run left %d lines, want 2: %q", got, data)
				}
			})
		}
	}
}

// A run with the gateway up records nothing.
func TestShellFuncUpRecordsNothing(t *testing.T) {
	for _, shell := range []string{"bash", "zsh"} {
		t.Run(shell, func(t *testing.T) {
			needShell(t, shell)
			record := filepath.Join(t.TempDir(), "uncaptured-runs")
			r := runFunc(t, shell, record, 0, false)
			if r.stderr != "" {
				t.Fatalf("stderr %q", r.stderr)
			}
			if _, err := os.Stat(record); err == nil {
				t.Fatal("the record was written with the gateway up")
			}
			data, err := os.ReadFile(r.marker)
			if err != nil || !strings.HasPrefix(string(data), "--settings ") {
				t.Fatalf("marker %q (%v)", data, err)
			}
		})
	}
}

// Spec 051 AC19: a record that cannot be written leaves Claude Code started and prints
// nothing extra.
func TestShellFuncUnwritableRecord(t *testing.T) {
	file := filepath.Join(t.TempDir(), "plain-file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	dirAsFile := t.TempDir() // the record path is a directory: the append fails
	cases := map[string]string{
		"parent is a file": filepath.Join(file, "sub", "uncaptured-runs"),
		"path is a dir":    dirAsFile,
	}
	for name, record := range cases {
		for _, shell := range []string{"bash", "zsh"} {
			for _, setE := range []bool{false, true} {
				t.Run(name+"/"+shell+map[bool]string{true: "/set-e", false: ""}[setE], func(t *testing.T) {
					needShell(t, shell)
					r := runFunc(t, shell, record, 1, setE)
					if r.err != nil {
						t.Fatalf("shell failed: %v (stderr %q)", r.err, r.stderr)
					}
					started(t, r)
					if r.stderr != silentProbe {
						t.Fatalf("stderr %q", r.stderr)
					}
				})
			}
		}
	}
}

// Spec 052 AC13: with the probe passing the function routes through the gateway, and it
// asks the installed binary (not a PATH entry) with the API URL and the token file.
func TestShellFuncProbePassRoutes(t *testing.T) {
	for _, shell := range []string{"bash", "zsh"} {
		t.Run(shell, func(t *testing.T) {
			needShell(t, shell)
			r := runFunc(t, shell, "", 0, false)
			data, err := os.ReadFile(r.marker)
			if err != nil || !strings.HasPrefix(string(data), "--settings ") {
				t.Fatalf("marker %q (%v)", data, err)
			}
			got, err := os.ReadFile(r.gwArgs)
			want := "probe -url http://127.0.0.1:7197 -token-file " + r.token + "\n"
			if err != nil || string(got) != want {
				t.Fatalf("the probe ran with %q (%v), want %q", got, err, want)
			}
		})
	}
}

// Spec 052 AC12, AC16: a failed probe, or no installed binary at all (E15), starts plain
// claude and records the run. A decoy `gateway` on PATH that succeeds changes nothing.
func TestShellFuncProbeFailureFallsBack(t *testing.T) {
	for name, exit := range map[string]int{"probe fails": 1, "binary missing": missingBinary} {
		for _, shell := range []string{"bash", "zsh"} {
			for _, setE := range []bool{false, true} {
				t.Run(name+"/"+shell+map[bool]string{true: "/set-e", false: ""}[setE], func(t *testing.T) {
					needShell(t, shell)
					record := filepath.Join(t.TempDir(), "state", "uncaptured-runs")
					r := runFunc(t, shell, record, exit, setE)
					if r.err != nil {
						t.Fatalf("shell failed: %v (stderr %q)", r.err, r.stderr)
					}
					started(t, r) // plain: args are exactly "one two"
					want := silentProbe
					if exit == missingBinary {
						want = fallback("gateway binary missing")
					}
					if r.stderr != want {
						t.Fatalf("stderr %q, want %q", r.stderr, want)
					}
					if data, err := os.ReadFile(record); err != nil || !digits.Match(data) {
						t.Fatalf("record %q (%v)", data, err)
					}
				})
			}
		}
	}
}

// With no record path the function is the old one: nothing is recorded, nothing breaks.
func TestShellFuncNoRecordPath(t *testing.T) {
	if strings.Contains(ShellFunc("http://x", "$HOME/s.json", "", "$HOME/.local/bin/gateway", "/t", ""), "date") {
		t.Fatal("a function with no record path still records")
	}
}

// Spec 053 #24: the one stderr line names the cause: what the probe said, or that it said
// nothing, or that the binary is missing. The record is appended on a fallback only, the
// arguments pass through, and claude's exit status is the function's.
func TestShellFuncSaysWhy(t *testing.T) {
	cases := []struct {
		name     string
		exit     int
		says     string
		wantLine string
		fallback bool
	}{
		{"binary missing", missingBinary, "", fallback("gateway binary missing"), true},
		{"probe says a reason", 1, "gateway not answering", fallback("gateway not answering"), true},
		{"probe token refusal", 1, "token file refused (missing)", fallback("token file refused (missing)"), true},
		{"probe silent", 1, "", silentProbe, true},
		{"probe passes", 0, "", "", false},
	}
	for _, c := range cases {
		for _, shell := range []string{"bash", "zsh"} {
			for _, setE := range []bool{false, true} {
				t.Run(c.name+"/"+shell+map[bool]string{true: "/set-e", false: ""}[setE], func(t *testing.T) {
					needShell(t, shell)
					record := filepath.Join(t.TempDir(), "state", "uncaptured-runs")
					r := runFuncSays(t, shell, record, c.exit, setE, c.says, 0)
					if r.err != nil {
						t.Fatalf("shell failed: %v (stderr %q)", r.err, r.stderr)
					}
					if r.stderr != c.wantLine {
						t.Fatalf("stderr %q, want %q", r.stderr, c.wantLine)
					}
					data, err := os.ReadFile(r.marker)
					if err != nil {
						t.Fatalf("claude did not start: %v", err)
					}
					if c.fallback && string(data) != "one two\n" {
						t.Fatalf("a fallback must pass the arguments through: %q", data)
					}
					if !c.fallback && (!strings.HasPrefix(string(data), "--settings ") || !strings.HasSuffix(string(data), "one two\n")) {
						t.Fatalf("marker %q", data)
					}
					rec, rerr := os.ReadFile(record)
					if c.fallback && (rerr != nil || !digits.Match(rec)) {
						t.Fatalf("record %q (%v)", rec, rerr)
					}
					if !c.fallback && rerr == nil {
						t.Fatalf("a run through the gateway recorded %q", rec)
					}
				})
			}
		}
	}
}

// The function returns claude's own exit status, routed or plain.
func TestShellFuncReturnsClaudeStatus(t *testing.T) {
	for _, shell := range []string{"bash", "zsh"} {
		for _, probeExit := range []int{0, 1} {
			t.Run(shell+map[int]string{0: "/up", 1: "/down"}[probeExit], func(t *testing.T) {
				needShell(t, shell)
				r := runFuncSays(t, shell, "", probeExit, false, "gateway not answering", 7)
				if r.err != nil || r.status != 7 {
					t.Fatalf("status %d, err %v (stderr %q)", r.status, r.err, r.stderr)
				}
			})
		}
	}
}
