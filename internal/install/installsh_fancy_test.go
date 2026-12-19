package install

import (
	"bytes"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// promptGateway is fakeGateway plus a Proceed? question read from stdin, as the real
// gateway install asks it, except under --check.
const promptGateway = `#!/bin/sh
printf '%s\n' "$0 $*" > "$HOME/gateway-ran"
[ -t 0 ] && echo tty >> "$HOME/gateway-ran"
case " $* " in *" --check "*) exit 0 ;; esac
printf 'Proceed? [Y/n] '
read -r answer
printf 'answer=%s\n' "$answer" >> "$HOME/gateway-ran"
[ "$answer" = y ] || exit 1
echo 'fake gateway installed'
`

var ansi = regexp.MustCompile("\x1b\\[[0-9;]*[A-Za-z]")

// lockedBuffer collects script's output while the test watches it for the prompt.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// runInstallShPTY runs a copy of install.sh through /bin/sh under a pseudo-terminal made
// by the system script utility, in a UTF-8 locale, so fancy mode runs (spec 058 AC3). The
// script's exit status is written to a file, since script's own status differs by OS.
//
// When prompt is set, answer is typed only after prompt has appeared in the output, and
// script's stdin stays open until it exits. Typed up front and then closed, macOS (BSD)
// script put the end-of-file ahead of the answer in the terminal's input, so the
// question read nothing; util-linux script did not.
func runInstallShPTY(t *testing.T, r *release, prompt, answer string, args ...string) (home, out string, status string) {
	t.Helper()
	scriptBin, err := exec.LookPath("script")
	if err != nil {
		t.Skip("script not found: the fancy-mode test needs it to make a pseudo-terminal")
	}
	home = t.TempDir()
	statusFile := filepath.Join(t.TempDir(), "status")
	inner := "/bin/sh " + shQuote(scriptFor(t, r.pubKey))
	for _, a := range args {
		inner += " " + shQuote(a)
	}
	inner += "; echo $? > " + shQuote(statusFile)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	var cmd *exec.Cmd
	if runtime.GOOS == "darwin" {
		cmd = exec.CommandContext(ctx, scriptBin, "-q", "/dev/null", "/bin/sh", "-c", inner)
	} else {
		cmd = exec.CommandContext(ctx, scriptBin, "-qec", inner, "/dev/null")
	}
	cmd.WaitDelay = 5 * time.Second
	cmd.Env = []string{
		"HOME=" + home, "PATH=" + restrictedPath(t, nil, nil), "SHELL=/bin/sh", "TERM=xterm",
		"LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8",
		"LLM_GATEWAY_BASE_URL=" + r.srv.URL + "/rel/",
	}
	var output lockedBuffer
	cmd.Stdout = &output
	cmd.Stderr = &output
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start script: %v", err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }() // Wait closes stdin once script has exited

	var werr error
	typed := prompt == ""
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
wait:
	for {
		select {
		case werr = <-exited:
			break wait
		case <-tick.C:
			if !typed && strings.Contains(output.String(), prompt) {
				typed = true
				if _, err := io.WriteString(stdin, answer); err != nil {
					t.Logf("type answer: %v", err)
				}
			}
		}
	}
	out = output.String()
	if ctx.Err() != nil {
		t.Fatalf("script still running after 60s (prompt %q typed: %v):\n%s", prompt, typed, ansi.ReplaceAllString(out, ""))
	}
	if werr != nil {
		t.Logf("script: %v", werr)
	}
	if !typed {
		t.Fatalf("prompt %q never appeared:\n%s", prompt, ansi.ReplaceAllString(out, ""))
	}
	s, rerr := os.ReadFile(statusFile)
	if rerr != nil {
		t.Fatalf("install.sh wrote no exit status (%v):\n%s", rerr, out)
	}
	return home, out, strings.TrimSpace(string(s))
}

func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

func checkFancy(t *testing.T, out, status string) string {
	t.Helper()
	plain := ansi.ReplaceAllString(out, "")
	if strings.Contains(plain, "unbound variable") {
		t.Fatalf("install.sh hit an unbound variable:\n%s", plain)
	}
	if status != "0" {
		t.Fatalf("install.sh exit status %s:\n%s", status, plain)
	}
	for _, want := range []string{
		"┌──", "│ llm-gateway installer · 9.9.9 │", "└──",
		"✓ [1/4] Checking tools (", "✓ [2/4] Verifying release signature",
		"✓ [3/4] Downloading 9.9.9 (", "✓ [4/4] Verifying checksum (sha256)",
	} {
		if !strings.Contains(plain, want) {
			t.Fatalf("output lacks %q:\n%s", want, plain)
		}
	}
	if !strings.Contains(out, "\x1b[32m") {
		t.Fatalf("no colour codes: fancy mode did not run:\n%q", out)
	}
	return plain
}

// macOS /bin/sh is bash 3.2, which in a UTF-8 locale read the first byte of "─" in
// `bar="$bar─"` as part of the name and stopped under set -u (spec 058 AC3).
func TestInstallShFancyCheck(t *testing.T) {
	r := newReleaseWith(t, false, promptGateway)
	home, out, status := runInstallShPTY(t, r, "", "", "v9.9.9", "--check")
	plain := checkFancy(t, out, status)
	if !strings.Contains(plain, "The archive was downloaded to a temporary folder for the check and removed.") {
		t.Fatalf("no --check note:\n%s", plain)
	}
	ran, err := os.ReadFile(filepath.Join(home, "gateway-ran"))
	if err != nil || !strings.Contains(string(ran), "gateway install --check") {
		t.Fatalf("gateway ran as %q (%v)", ran, err)
	}
}

func TestInstallShFancyInstall(t *testing.T) {
	r := newReleaseWith(t, false, promptGateway)
	home, out, status := runInstallShPTY(t, r, "Proceed? [Y/n]", "y\n", "v9.9.9")
	plain := checkFancy(t, out, status)
	if !strings.Contains(plain, "Proceed? [Y/n]") || !strings.Contains(plain, "fake gateway installed") {
		t.Fatalf("the hand-over did not ask and finish:\n%s", plain)
	}
	ran, err := os.ReadFile(filepath.Join(home, "gateway-ran"))
	if err != nil {
		t.Fatalf("gateway not run:\n%s", plain)
	}
	for _, want := range []string{"gateway install\n", "tty\n", "answer=y\n"} {
		if !strings.Contains(string(ran), want) {
			t.Fatalf("gateway-ran lacks %q: %q", want, ran)
		}
	}
}
