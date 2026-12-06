package install

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

// Spec 053 section F: install.sh's look, its prompt handling and the test-only base URL.

const quietGateway = "#!/bin/sh\necho 'gateway install output'\n"

// pipeGateway reads one answer from its stdin and says whether install.sh marked the call.
const pipeGateway = "#!/bin/sh\nread -r line\necho \"fake gateway read: $line\"\necho \"from install.sh: ${LLM_GATEWAY_FROM_INSTALL_SH-unset}\"\n"

// runSplit runs a copy of install.sh with stdout and stderr kept apart; stdout is a pipe.
func runSplit(t *testing.T, r *release, path string, env []string, args ...string) (string, string, error) {
	t.Helper()
	cmd := exec.Command("/bin/sh", append([]string{scriptFor(t, r.pubKey)}, args...)...)
	cmd.Env = append([]string{"HOME=" + t.TempDir(), "PATH=" + path, "LLM_GATEWAY_BASE_URL=" + r.srv.URL + "/rel/"}, env...)
	cmd.Stdin = strings.NewReader("")
	var so, se bytes.Buffer
	cmd.Stdout, cmd.Stderr = &so, &se
	err := cmd.Run()
	return so.String(), se.String(), err
}

var sizeRe = regexp.MustCompile(`, [0-9]+\.[0-9] MB\)`)

func normalise(r *release, s string) string {
	s = strings.ReplaceAll(s, r.srv.URL+"/rel", "<BASE_URL>")
	s = strings.ReplaceAll(s, runtime.GOOS+"/"+runtime.GOARCH, "linux/amd64")
	return sizeRe.ReplaceAllString(s, ", <SIZE> MB)")
}

const linuxUname = "#!/bin/sh\ncase \"$1\" in -m) echo x86_64 ;; *) echo Linux ;; esac\n"

func TestInstallshGoldens(t *testing.T) {
	t.Run("ok", func(t *testing.T) {
		r := newReleaseWith(t, false, quietGateway)
		out, errOut, err := runSplit(t, r, restrictedPath(t, nil, nil), nil)
		if err != nil {
			t.Fatalf("%v\n%s\n%s", err, out, errOut)
		}
		golden(t, "installsh-ok.txt", []byte(normalise(r, out)))
	})
	t.Run("badsig", func(t *testing.T) {
		r := newReleaseWith(t, false, quietGateway)
		other, _ := genKey(t, "other")
		r.signWith(t, other)
		out, errOut, err := runSplit(t, r, restrictedPath(t, nil, nil), nil)
		if err == nil || !strings.Contains(errOut, "install.sh: the signature on SHA256SUMS does not verify against the release key; nothing was downloaded or installed") {
			t.Fatalf("err %v\nstderr %s", err, errOut)
		}
		golden(t, "installsh-badsig.txt", []byte(normalise(r, out)))
	})
	t.Run("missing tool", func(t *testing.T) {
		r := newReleaseWith(t, false, quietGateway)
		path := restrictedPath(t, []string{"tar", "uname"}, map[string]string{"uname": linuxUname})
		out, errOut, err := runSplit(t, r, path, nil)
		if err == nil || !strings.Contains(errOut, "install.sh: a requirement above is missing; nothing was downloaded. Requirements: ") {
			t.Fatalf("err %v\nstderr %s", err, errOut)
		}
		golden(t, "installsh-missing-tool.txt", []byte(normalise(r, out)))
	})
}

// A pipe or NO_COLOR gets plain text: no escape codes, no box.
func TestInstallshPlainOutput(t *testing.T) {
	for name, env := range map[string][]string{"pipe": nil, "NO_COLOR": {"NO_COLOR=1"}} {
		t.Run(name, func(t *testing.T) {
			r := newReleaseWith(t, false, quietGateway)
			out, errOut, err := runSplit(t, r, restrictedPath(t, nil, nil), env)
			if err != nil {
				t.Fatalf("%v\n%s\n%s", err, out, errOut)
			}
			for _, bad := range []string{"\x1b", "┌", "│", "└", "\r"} {
				if strings.Contains(out+errOut, bad) {
					t.Fatalf("plain output holds %q:\n%q", bad, out)
				}
			}
		})
	}
}

// AC36: under `curl | sh` stdin is the script; the questions still reach the terminal
// ($TTY, replaced here by a file), and gateway install is told install.sh ran it.
func TestInstallshPipeReadsTTY(t *testing.T) {
	r := newReleaseWith(t, false, pipeGateway)
	script := scriptFor(t, r.pubKey)
	src, err := os.ReadFile(script)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "\nTTY=/dev/tty\n") {
		t.Fatal("install.sh has no TTY=/dev/tty line")
	}
	tty := filepath.Join(t.TempDir(), "tty")
	if err := os.WriteFile(tty, []byte("y\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script, []byte(strings.Replace(string(src), "\nTTY=/dev/tty\n", "\nTTY="+tty+"\n", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	path := restrictedPath(t, nil, nil)
	cmd := exec.Command("/bin/sh", "-c", "cat \"$1\" | sh", "x", script)
	cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=" + path, "LLM_GATEWAY_BASE_URL=" + r.srv.URL + "/rel/"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"fake gateway read: y", "from install.sh: 1"} {
		if !strings.Contains(string(out), want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
}

// AC37: LLM_GATEWAY_BASE_URL never skips the signature check against the embedded key,
// and neither does LLM_GATEWAY_SKIP_SIGNATURE=1 when ssh-keygen can verify.
func TestInstallshBaseURLKeepsSignatureCheck(t *testing.T) {
	for _, env := range [][]string{nil, {"LLM_GATEWAY_SKIP_SIGNATURE=1"}} {
		r := newReleaseWith(t, false, quietGateway)
		other, _ := genKey(t, "other")
		r.signWith(t, other)
		out, errOut, err := runSplit(t, r, restrictedPath(t, nil, nil), env)
		if err == nil || !strings.Contains(errOut, "does not verify") || !strings.Contains(out, "✗ [2/4] Verifying release signature") {
			t.Fatalf("env %v: err %v\n%s\n%s", env, err, out, errOut)
		}
		if strings.Contains(out, "[3/4]") {
			t.Fatalf("went past step 2:\n%s", out)
		}
		for _, p := range r.requested() {
			if p != "/rel/SHA256SUMS" && p != "/rel/SHA256SUMS.sig" {
				t.Fatalf("env %v: requested %s; all: %v", env, p, r.requested())
			}
		}
	}
}
