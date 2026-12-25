// Package ci tests the scripts that .github/workflows runs (spec 067). It holds tests
// only: Go ignores .github/ because of its leading dot, so the tests cannot live next to
// the scripts.
package ci

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// repoFile is the absolute path of a file of this repository.
func repoFile(t *testing.T, parts ...string) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join(append([]string{"..", ".."}, parts...)...))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// cleanEnv is the parent environment without what an outer git or a CI job would add.
func cleanEnv(extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		if strings.HasPrefix(name, "GIT_") || strings.HasPrefix(name, "GH_") || strings.HasPrefix(name, "GITHUB_") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, extra...)
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func writeFile(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

// TestWorkflowNames checks what the workflows, the retry script and branch protection must
// agree on: the two required check names, a fixed macOS version, and the retry workflow
// following the workflow named verify (AC1, AC4).
func TestWorkflowNames(t *testing.T) {
	verify := readFile(t, repoFile(t, ".github", "workflows", "verify.yml"))
	retry := readFile(t, repoFile(t, ".github", "workflows", "verify-retry.yml"))
	script := readFile(t, repoFile(t, ".github", "scripts", "retry-no-runner.sh"))

	for _, want := range []string{
		"\nname: verify\n",
		"    name: verify (ubuntu-latest)\n",
		"    name: verify (macos-latest)\n",
	} {
		if !strings.Contains(verify, want) {
			t.Errorf("verify.yml has no line %q", strings.TrimSpace(want))
		}
	}
	if !regexp.MustCompile(`(?m)^ +runs-on: macos-\d+$`).MatchString(verify) {
		t.Error("the macOS job does not run on a fixed macOS version")
	}
	if !strings.Contains(script, "name='verify (macos-latest)'\n") {
		t.Error("retry-no-runner.sh does not look for the job verify (macos-latest)")
	}
	if !strings.Contains(retry, "    workflows: [verify]\n") {
		t.Error("verify-retry.yml does not follow the workflow named verify")
	}
}

// TestJobsPerEvent checks which verify jobs each event asks for (AC5, AC6, E4).
func TestJobsPerEvent(t *testing.T) {
	home := t.TempDir()
	origin := filepath.Join(home, "origin")
	env := cleanEnv("HOME="+home, "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", origin}, args...)...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if err := os.Mkdir(origin, 0o755); err != nil {
		t.Fatal(err)
	}
	git("init", "-q", "-b", "main")
	git("config", "user.name", "Test")
	git("config", "user.email", "test@example.com")
	// GitHub serves any commit by its id; a plain repository has to be told to.
	git("config", "uploadpack.allowAnySHA1InWant", "true")
	commit := func(path string) string {
		t.Helper()
		writeFile(t, filepath.Join(origin, path), path, 0o600)
		git("add", ".")
		git("commit", "-q", "-m", path)
		return git("rev-parse", "HEAD")
	}
	base := commit("start.txt")
	goFile := commit("main.go")
	page := commit("page.js")
	doc := commit("notes.md")

	const none = "0000000000000000000000000000000000000000"
	for _, tc := range []struct {
		name, event, before, head string
		want                      string
	}{
		{"pr with a go file", "pull_request", "", goFile, "code=true\nmacos=true\n"},
		{"pr with a page file", "pull_request", "", page, "code=true\nmacos=false\n"},
		{"pr with a doc", "pull_request", "", doc, "code=false\nmacos=false\n"},
		{"push with a page file", "push", goFile, page, "code=true\nmacos=false\n"},
		{"push with a doc", "push", page, doc, "code=true\nmacos=false\n"},
		{"push of several commits, go in the first", "push", base, doc, "code=true\nmacos=true\n"},
		{"push with no earlier commit", "push", none, doc, "code=true\nmacos=true\n"},
		{"nightly", "schedule", "", doc, "code=false\nmacos=true\n"},
		{"by hand", "workflow_dispatch", "", doc, "code=true\nmacos=true\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// As actions/checkout does it: two commits deep, on a detached head.
			work := t.TempDir()
			for _, args := range [][]string{
				{"init", "-q"},
				{"remote", "add", "origin", "file://" + origin},
				{"fetch", "-q", "--depth=2", "origin", tc.head},
				{"checkout", "-q", "--detach", tc.head},
			} {
				cmd := exec.Command("git", append([]string{"-C", work}, args...)...)
				cmd.Env = env
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
				}
			}
			cmd := exec.Command(repoFile(t, ".github", "scripts", "ci-jobs.sh"), tc.event, tc.before)
			cmd.Dir = work
			cmd.Env = env
			out, err := cmd.Output()
			if err != nil {
				t.Fatalf("ci-jobs.sh: %v", err)
			}
			if string(out) != tc.want {
				t.Errorf("got %q, want %q", out, tc.want)
			}
		})
	}
}

// fakeGh answers the calls retry-no-runner.sh makes, from files in $FAKE: attempts holds
// one line per attempt, "<conclusion> <steps> <message>"; reruns counts the restarts.
// After a restart the run is first still reported as the finished old attempt, as GitHub
// does for a moment, and then as running. wrong lists restarts of an old attempt's job.
const fakeGh = `#!/usr/bin/env bash
set -euo pipefail
newest=$(($(wc -l <"$FAKE/reruns") + 1))
n=$newest
after=$(cat "$FAKE/after")
[ -z "$after" ] || n=$((newest - 1))
line=$(sed -n "${n}p" "$FAKE/attempts")
[ -n "$line" ] || line=$(tail -n 1 "$FAKE/attempts")
read -r conclusion steps message <<<"$line"
case "$*" in
  *'-X POST'*"/jobs/7$n/rerun"*)
    if [ "$n" != "$newest" ]; then
      echo x >>"$FAKE/wrong"
      exit 1
    fi
    if [ -s "$FAKE/refuse" ]; then
      sed '1d' "$FAKE/refuse" >"$FAKE/refuse.new"
      mv "$FAKE/refuse.new" "$FAKE/refuse"
      echo 'HTTP 502' >&2
      exit 1
    fi
    echo x >>"$FAKE/reruns"
    echo old >"$FAKE/after"
    ;;
  *'/workflows/verify.yml/runs'*) cat "$FAKE/newest" ;;
  *'/runs/42/jobs'*) printf '7%s\t%s\t%s\n' "$n" "$conclusion" "$steps" ;;
  *'/runs/42 '*)
    status=completed
    case "$after" in
      old) echo running >"$FAKE/after" ;;
      running)
        : >"$FAKE/after"
        n=$newest
        status=in_progress
        ;;
    esac
    printf '%s\t%s\t%s\tfix/x\n' "$status" "$n" "$(cat "$FAKE/event")"
    ;;
  *"/check-runs/7$n/annotations"*) printf '%s\n' "$message" ;;
  *)
    echo "unexpected call: gh $*" >&2
    exit 1
    ;;
esac
`

// TestRetryNoRunner checks when the macOS job is restarted and when it is left alone (AC2,
// AC3, E1-E3).
func TestRetryNoRunner(t *testing.T) {
	const noMachine = "cancelled 0 The job was not acquired by Runner of type hosted even after multiple attempts\n"
	for _, tc := range []struct {
		name     string
		attempts string
		event    string
		newest   string
		refuse   string
		reruns   int
		fails    bool
		says     string
	}{
		{name: "no machine twice, then a pass", attempts: noMachine + noMachine + "success 12\n", reruns: 2, says: "ended as success"},
		{name: "no machine, then a failed test", attempts: noMachine + "failure 12\n", reruns: 1, says: "ended as failure"},
		{name: "a failed test", attempts: "failure 12\n", says: "ended as failure"},
		{name: "stopped while it ran", attempts: "cancelled 12\n", says: "ended as cancelled"},
		{name: "stopped while it waited", attempts: "cancelled 0 Canceling since a higher priority waiting request exists\n", says: "not for lack of a machine"},
		{name: "a newer push to the pr", attempts: noMachine, newest: "43", says: "newer push"},
		{name: "a newer run on main", attempts: noMachine + "success 12\n", event: "push", newest: "43", reruns: 1, says: "ended as success"},
		{name: "never a machine", attempts: noMachine, reruns: 3, fails: true, says: "::error::no macOS machine after 3 restarts"},
		{name: "restart refused once", attempts: noMachine + "success 12\n", refuse: "x\n", reruns: 1, says: "ended as success"},
		{name: "restart always refused", attempts: noMachine, refuse: strings.Repeat("x\n", 9), fails: true, says: "::error::GitHub refused"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fake := t.TempDir()
			if tc.event == "" {
				tc.event = "pull_request"
			}
			if tc.newest == "" {
				tc.newest = "42"
			}
			writeFile(t, filepath.Join(fake, "gh"), fakeGh, 0o700)
			for name, content := range map[string]string{
				"attempts": tc.attempts, "event": tc.event, "newest": tc.newest,
				"refuse": tc.refuse, "reruns": "", "after": "", "wrong": "",
			} {
				writeFile(t, filepath.Join(fake, name), content, 0o600)
			}

			cmd := exec.Command(repoFile(t, ".github", "scripts", "retry-no-runner.sh"), "42")
			cmd.Env = cleanEnv("FAKE="+fake, "GH_REPO=o/r", "MAX_RETRIES=3", "POLL_SECONDS=0",
				"PATH="+fake+string(os.PathListSeparator)+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if (err != nil) != tc.fails {
				t.Errorf("exit: %v, want failure %v", err, tc.fails)
			}
			if got := strings.Count(readFile(t, filepath.Join(fake, "reruns")), "x"); got != tc.reruns {
				t.Errorf("restarted %d times, want %d", got, tc.reruns)
			}
			if readFile(t, filepath.Join(fake, "wrong")) != "" {
				t.Error("restarted the job of an attempt it had already restarted")
			}
			if !strings.Contains(string(out), tc.says) {
				t.Errorf("output does not say %q", tc.says)
			}
			if t.Failed() {
				t.Logf("output:\n%s", out)
			}
		})
	}
}
