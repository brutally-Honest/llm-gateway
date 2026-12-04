package claudecode

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const notRunning = "llm-gateway is not running: starting plain Claude Code\n"

// shellRun is one run of the real generated function in a real shell.
type shellRun struct {
	marker string // written by the fake claude with its arguments
	stderr string
	err    error
}

// runFunc sources ShellFunc(record) in shell (bash or zsh) and calls claude. PATH holds a
// fake curl (exit curlExit: 1 is a gateway that is down) and a fake claude that writes its
// arguments to a marker file. Nothing outside t.TempDir() is touched.
func runFunc(t *testing.T, shell string, record string, curlExit int, setE bool) shellRun {
	t.Helper()
	bin := t.TempDir()
	marker := filepath.Join(t.TempDir(), "marker")
	script := func(name, body string) {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	script("curl", "exit "+string(rune('0'+curlExit)))
	script("claude", `echo "$@" >`+"'"+marker+"'")
	fn := filepath.Join(t.TempDir(), "fn.sh")
	if err := os.WriteFile(fn, []byte(ShellFunc("http://127.0.0.1:7197/healthz", "$HOME/s.json", record)), 0o600); err != nil {
		t.Fatal(err)
	}
	prefix := ""
	if setE {
		prefix = "set -e; "
	}
	args := []string{"-c", prefix + `. "` + fn + `"; claude one two; echo reached-end`}
	if shell == "zsh" {
		args = append([]string{"-f"}, args...)
	}
	cmd := exec.Command(shell, args...)
	cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + t.TempDir()}
	var errb bytes.Buffer
	cmd.Stderr = &errb
	out, err := cmd.Output()
	if err == nil && !strings.Contains(string(out), "reached-end") {
		t.Fatalf("the shell stopped before the end: %q", out)
	}
	return shellRun{marker: marker, stderr: errb.String(), err: err}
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
				if r.stderr != notRunning {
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
					if r.stderr != notRunning {
						t.Fatalf("stderr %q", r.stderr)
					}
				})
			}
		}
	}
}

// With no record path the function is the old one: nothing is recorded, nothing breaks.
func TestShellFuncNoRecordPath(t *testing.T) {
	if strings.Contains(ShellFunc("http://x/healthz", "$HOME/s.json", ""), "date") {
		t.Fatal("a function with no record path still records")
	}
}
