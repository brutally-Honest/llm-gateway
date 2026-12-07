package install

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// installSh is the repo's install.sh, tested from here because it has no Go package.
var installSh, _ = filepath.Abs(filepath.Join("..", "..", "install.sh"))

// install.sh is shellcheck clean (spec AC23). shellcheck is a make verify requirement
// (ADR 0011), so it is not skipped when missing.
func TestInstallShShellcheck(t *testing.T) {
	sc, err := exec.LookPath("shellcheck")
	if err != nil {
		t.Fatal("shellcheck not found: install it (ADR 0011)")
	}
	if out, err := exec.Command(sc, installSh).CombinedOutput(); err != nil {
		t.Fatalf("shellcheck: %v\n%s", err, out)
	}
}

// release is a local server holding SHA256SUMS and one archive for this machine, built
// here: its gateway is a script that records how it was called.
type release struct {
	srv    *httptest.Server
	hits   atomic.Int32
	file   string
	sums   atomic.Pointer[string] // swapped by a test while the server runs
	sig    atomic.Pointer[[]byte] // nil: the server has no SHA256SUMS.sig
	osArc  string
	key    string // private key path of the throwaway release key
	pubKey string // its public key line, which a copy of install.sh trusts
	gw     string // body of the gateway script inside the archive
	paths  atomic.Pointer[[]string]
}

// requested lists the URL paths the server has seen, in order.
func (r *release) requested() []string {
	if p := r.paths.Load(); p != nil {
		return *p
	}
	return nil
}

// setSums swaps SHA256SUMS and signs the new content with the release's key.
func (r *release) setSums(t *testing.T, s string) {
	t.Helper()
	r.sums.Store(&s)
	r.signWith(t, r.key)
}

// signWith signs the current SHA256SUMS with the key at path, as the release step does.
func (r *release) signWith(t *testing.T, key string) {
	t.Helper()
	f := filepath.Join(t.TempDir(), "SHA256SUMS")
	if err := os.WriteFile(f, []byte(*r.sums.Load()), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("ssh-keygen", "-Y", "sign", "-f", key, "-n", "llm-gateway-release", f).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen sign: %v\n%s", err, out)
	}
	sig, err := os.ReadFile(f + ".sig")
	if err != nil {
		t.Fatal(err)
	}
	r.sig.Store(&sig)
}

// genKey makes a throwaway ed25519 key in a temp dir and returns its private path and
// public key line. Nothing under ~/.ssh is read.
func genKey(t *testing.T, name string) (string, string) {
	t.Helper()
	k := filepath.Join(t.TempDir(), name)
	if out, err := exec.Command("ssh-keygen", "-q", "-t", "ed25519", "-N", "", "-C", "test release key", "-f", k).CombinedOutput(); err != nil {
		t.Fatalf("ssh-keygen: %v\n%s", err, out)
	}
	pub, err := os.ReadFile(k + ".pub")
	if err != nil {
		t.Fatal(err)
	}
	return k, strings.TrimSpace(string(pub))
}

// embeddedKey is the line install.sh trusts. Nothing in the script's environment can swap
// it, so a test runs a copy of the script with a throwaway public key in its place.
const embeddedKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIJ1gdjZP/9OfeuKeFoHWJisfj+ZcC8fhMnj8uEe4Cpll llm-gateway release signing"

// scriptFor writes a copy of install.sh that trusts pub.
func scriptFor(t *testing.T, pub string) string {
	t.Helper()
	src, err := os.ReadFile(installSh)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), embeddedKey) {
		t.Fatal("install.sh no longer embeds the release key line this test replaces")
	}
	p := filepath.Join(t.TempDir(), "install.sh")
	if err := os.WriteFile(p, []byte(strings.Replace(string(src), embeddedKey, pub, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

const fakeGateway = "#!/bin/sh\nprintf '%s\\n' \"$0 $*\" > \"$HOME/gateway-ran\"\n[ -t 0 ] && echo tty >> \"$HOME/gateway-ran\"\nexit 0\n"

func newRelease(t *testing.T, corrupt bool) *release {
	t.Helper()
	return newReleaseWith(t, corrupt, fakeGateway)
}

func newReleaseWith(t *testing.T, corrupt bool, gw string) *release {
	t.Helper()
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen not found: the release is signed with it (ADR 0023)")
	}
	goarch := runtime.GOARCH
	r := &release{gw: gw, osArc: runtime.GOOS + "_" + goarch, file: "llm-gateway_9.9.9_" + runtime.GOOS + "_" + goarch + ".tar.gz"}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "gateway", Mode: 0o755, Size: int64(len(gw))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(gw)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	archive := buf.Bytes()
	sum := sha256.Sum256(archive)
	hexsum := hex.EncodeToString(sum[:])
	if corrupt {
		hexsum = strings.Repeat("0", 64)
	}
	r.key, r.pubKey = genKey(t, "release")
	r.setSums(t, fmt.Sprintf("%s  llm-gateway_9.9.9_other_arch.tar.gz\n%s  %s\n", strings.Repeat("1", 64), hexsum, r.file))
	r.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		r.hits.Add(1)
		for {
			old := r.paths.Load()
			var next []string
			if old != nil {
				next = append(next, *old...)
			}
			next = append(next, req.URL.Path)
			if r.paths.CompareAndSwap(old, &next) {
				break
			}
		}
		switch req.URL.Path {
		case "/rel/SHA256SUMS":
			_, _ = w.Write([]byte(*r.sums.Load()))
		case "/rel/SHA256SUMS.sig":
			if sig := r.sig.Load(); sig != nil {
				_, _ = w.Write(*sig)
			} else {
				http.NotFound(w, req)
			}
		case "/rel/" + r.file:
			_, _ = w.Write(archive)
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(r.srv.Close)
	return r
}

// restrictedPath is a folder of links to the tools install.sh uses, minus drop, plus
// extra scripts (a fake uname).
func restrictedPath(t *testing.T, drop []string, extra map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	tools := []string{"sh", "uname", "curl", "tar", "sha256sum", "shasum", "mktemp", "grep", "head", "cut",
		"mkdir", "chmod", "rm", "cat", "gzip", "printf", "ssh-keygen", "wc", "awk", "sleep"}
	for _, tool := range tools {
		if slices.Contains(drop, tool) {
			continue
		}
		if p, err := exec.LookPath(tool); err == nil {
			if err := os.Symlink(p, filepath.Join(dir, tool)); err != nil {
				t.Fatal(err)
			}
		}
	}
	for name, body := range extra {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func runInstallSh(t *testing.T, r *release, path string, args ...string) (string, string, error) {
	t.Helper()
	return runInstallShEnv(t, r, path, nil, args...)
}

// runInstallShEnv runs a copy of install.sh that trusts the release's throwaway key.
func runInstallShEnv(t *testing.T, r *release, path string, env []string, args ...string) (string, string, error) {
	t.Helper()
	home := t.TempDir()
	cmd := exec.Command("/bin/sh", append([]string{scriptFor(t, r.pubKey)}, args...)...)
	cmd.Env = append([]string{"HOME=" + home, "PATH=" + path, "LLM_GATEWAY_BASE_URL=" + r.srv.URL + "/rel/"}, env...)
	cmd.Stdin = strings.NewReader("")
	out, err := cmd.CombinedOutput()
	return home, string(out), err
}

func TestInstallShGoodChecksumHandsOver(t *testing.T) {
	r := newRelease(t, false)
	home, out, err := runInstallSh(t, r, restrictedPath(t, nil, nil), "v9.9.9", "--check", "--install-deps")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, want := range []string{"✓ [1/4] Checking tools (", "tar, ", "✓ [2/4] Verifying release signature", "✓ [3/4] Downloading 9.9.9 (", "✓ [4/4] Verifying checksum (sha256)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("output lacks %q:\n%s", want, out)
		}
	}
	ran, err := os.ReadFile(filepath.Join(home, "gateway-ran"))
	if err != nil {
		t.Fatalf("gateway not run:\n%s", out)
	}
	// Flags pass through; the version is not one of them.
	if !strings.HasSuffix(strings.TrimSpace(strings.SplitN(string(ran), "\n", 2)[0]), "gateway install --check --install-deps") {
		t.Fatalf("gateway ran as %q", ran)
	}
	// The script itself writes nothing in HOME: gateway install copies the binary.
	entries, _ := os.ReadDir(home)
	if len(entries) != 1 {
		t.Fatalf("home holds %v", entries)
	}
}

func TestInstallShBadChecksumStops(t *testing.T) {
	r := newRelease(t, true)
	home, out, err := runInstallSh(t, r, restrictedPath(t, nil, nil))
	if err == nil || !strings.Contains(out, "checksum mismatch") || !strings.Contains(out, "nothing was installed") {
		t.Fatalf("err %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(home, "gateway-ran")); err == nil {
		t.Fatal("gateway ran after a bad checksum")
	}
}

func TestInstallShUnsupportedArchStops(t *testing.T) {
	r := newRelease(t, false)
	uname := "#!/bin/sh\ncase \"$1\" in -m) echo riscv64 ;; *) echo Linux ;; esac\n"
	_, out, err := runInstallSh(t, r, restrictedPath(t, []string{"uname"}, map[string]string{"uname": uname}))
	if err == nil || !strings.Contains(out, "✗ [1/4] Checking tools") || !strings.Contains(out, "OS and CPU: ") || !strings.Contains(out, "Linux/riscv64") {
		t.Fatalf("err %v\n%s", err, out)
	}
	if r.hits.Load() != 0 {
		t.Fatal("downloaded before stopping")
	}
}

// install.sh gives the hint for the OS it runs on; uname is faked so both are checked on
// any machine (spec 024 AC6, macos-v1.md B6).
func TestInstallShMissingTarStops(t *testing.T) {
	for osName, hint := range map[string]string{
		"Linux":  "Install the tar package",
		"Darwin": "Install it (with Homebrew: brew install tar)",
	} {
		t.Run(osName, func(t *testing.T) {
			r := newRelease(t, false)
			uname := "#!/bin/sh\ncase \"$1\" in -m) echo x86_64 ;; *) echo " + osName + " ;; esac\n"
			_, out, err := runInstallSh(t, r, restrictedPath(t, []string{"tar", "uname"}, map[string]string{"uname": uname}))
			if err == nil || !strings.Contains(out, "tar: not found. ") || !strings.Contains(out, hint) {
				t.Fatalf("err %v, want the hint %q\n%s", err, hint, out)
			}
			if !strings.Contains(out, "nothing was downloaded") || r.hits.Load() != 0 {
				t.Fatalf("downloaded with tar missing:\n%s", out)
			}
		})
	}
}

func TestInstallShNoBuildForPlatform(t *testing.T) {
	r := newRelease(t, false)
	r.setSums(t, strings.Repeat("1", 64)+"  llm-gateway_9.9.9_other_arch.tar.gz\n")
	_, out, err := runInstallSh(t, r, restrictedPath(t, nil, nil))
	if err == nil || !strings.Contains(out, "this release has no build for") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// B10 (spec 024 AC7): with --check, install.sh says the archive it fetched for the check
// was removed, and leaves no temp folder behind; without it, it says nothing of the kind.
func TestInstallShCheckSaysArchiveRemoved(t *testing.T) {
	r := newRelease(t, false)
	tmp := t.TempDir()
	path := restrictedPath(t, nil, nil)
	cmd := exec.Command("/bin/sh", scriptFor(t, r.pubKey), "--check")
	cmd.Env = []string{"HOME=" + t.TempDir(), "PATH=" + path, "TMPDIR=" + tmp, "LLM_GATEWAY_BASE_URL=" + r.srv.URL + "/rel/"}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if !strings.Contains(string(out), "The archive was downloaded to a temporary folder for the check and removed.") {
		t.Fatalf("output lacks the archive line:\n%s", out)
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Fatalf("temp folder left behind: %v", left)
	}
	_, out2, err := runInstallSh(t, r, restrictedPath(t, nil, nil), "--yes")
	if err != nil || strings.Contains(out2, "for the check") {
		t.Fatalf("without --check: %v\n%s", err, out2)
	}
}

// Spec 052 AC24 (ADR 0023): the signature on SHA256SUMS is checked before any checksum is
// read; each failure stops before the archive is downloaded or unpacked.
func TestInstallShSignatureVerified(t *testing.T) {
	r := newRelease(t, false)
	_, out, err := runInstallSh(t, r, restrictedPath(t, nil, nil), "--check")
	if err != nil || !strings.Contains(out, "✓ [2/4] Verifying release signature (llm-gateway-release)") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

func ptr[T any](v T) *T { return &v }

func TestInstallShSignatureRefusals(t *testing.T) {
	otherKey, _ := genKey(t, "other")
	cases := map[string]struct {
		prep func(t *testing.T, r *release)
		want string
	}{
		"missing sig": {func(_ *testing.T, r *release) { r.sig.Store(nil) }, "this release is not signed"},
		"tampered SHA256SUMS": {func(_ *testing.T, r *release) {
			r.sums.Store(ptr(*r.sums.Load() + strings.Repeat("2", 64) + "  llm-gateway_9.9.9_x_y.tar.gz\n"))
		}, "does not verify"},
		"signed by another key": {func(t *testing.T, r *release) { r.signWith(t, otherKey) }, "does not verify"},
		"garbage sig":           {func(_ *testing.T, r *release) { r.sig.Store(ptr([]byte("not a signature\n"))) }, "does not verify"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			r := newRelease(t, false)
			c.prep(t, r)
			before := r.hits.Load()
			home, out, err := runInstallSh(t, r, restrictedPath(t, nil, nil))
			if err == nil || !strings.Contains(out, c.want) {
				t.Fatalf("err %v, want %q\n%s", err, c.want, out)
			}
			if strings.Contains(out, "[3/4] Downloading") || strings.Contains(out, "[4/4]") {
				t.Fatalf("went on past the signature check:\n%s", out)
			}
			if _, err := os.Stat(filepath.Join(home, "gateway-ran")); err == nil {
				t.Fatal("gateway ran after a bad signature")
			}
			if n := r.hits.Load() - before; n > 2 { // SHA256SUMS and SHA256SUMS.sig only
				t.Fatalf("the archive was requested: %d hits", n)
			}
		})
	}
}

// A signature made with the release key for another namespace does not verify here.
func TestInstallShSignatureWrongNamespace(t *testing.T) {
	r := newRelease(t, false)
	f := filepath.Join(t.TempDir(), "SHA256SUMS")
	if err := os.WriteFile(f, []byte(*r.sums.Load()), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("ssh-keygen", "-Y", "sign", "-f", r.key, "-n", "something-else", f).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	sig, err := os.ReadFile(f + ".sig")
	if err != nil {
		t.Fatal(err)
	}
	r.sig.Store(&sig)
	_, out, err := runInstallSh(t, r, restrictedPath(t, nil, nil))
	if err == nil || !strings.Contains(out, "does not verify") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// Spec 052 AC25: an ssh-keygen without `-Y verify` (OpenSSH before 8.1), or none at all,
// is refused by default, and goes on with a warning only when LLM_GATEWAY_SKIP_SIGNATURE=1.
func TestInstallShOldSSHKeygen(t *testing.T) {
	old := "#!/bin/sh\necho 'ssh-keygen: unknown option -- Y' >&2\necho 'usage: ssh-keygen [-q] [-b bits]' >&2\nexit 1\n"
	for _, name := range []string{"no -Y verify", "no ssh-keygen"} {
		t.Run(name, func(t *testing.T) {
			extra := map[string]string{}
			if name == "no -Y verify" {
				extra["ssh-keygen"] = old
			}
			path := restrictedPath(t, []string{"ssh-keygen"}, extra)

			r := newRelease(t, false)
			before := r.hits.Load()
			home, out, err := runInstallSh(t, r, path)
			if err == nil || !strings.Contains(out, "OpenSSH 8.1") || !strings.Contains(out, "LLM_GATEWAY_SKIP_SIGNATURE=1") {
				t.Fatalf("err %v\n%s", err, out)
			}
			if r.hits.Load() != before {
				t.Fatal("downloaded before refusing")
			}
			if _, err := os.Stat(filepath.Join(home, "gateway-ran")); err == nil {
				t.Fatal("gateway ran")
			}

			home, out, err = runInstallShEnv(t, r, path, []string{"LLM_GATEWAY_SKIP_SIGNATURE=1"}, "--check")
			if err != nil || !strings.Contains(out, "WARNING") || !strings.Contains(out, "proves nothing about who made") || !strings.Contains(out, "✓ [4/4] Verifying checksum") || !strings.Contains(out, "– [2/4] Verifying release signature: skipped (LLM_GATEWAY_SKIP_SIGNATURE=1)") {
				t.Fatalf("err %v\n%s", err, out)
			}
			if strings.Contains(out, "✓ [2/4]") {
				t.Fatalf("claimed a signature check:\n%s", out)
			}
			if _, err := os.Stat(filepath.Join(home, "gateway-ran")); err != nil {
				t.Fatalf("gateway not run with the skip set:\n%s", out)
			}
		})
	}
}

// The skip variable only helps when ssh-keygen cannot verify: with a working one, a
// missing signature still stops the install.
func TestInstallShSkipDoesNotWaiveBadSignature(t *testing.T) {
	r := newRelease(t, false)
	r.sig.Store(nil)
	_, out, err := runInstallShEnv(t, r, restrictedPath(t, nil, nil), []string{"LLM_GATEWAY_SKIP_SIGNATURE=1"})
	if err == nil || !strings.Contains(out, "this release is not signed") {
		t.Fatalf("err %v\n%s", err, out)
	}
}

// The key pasted into install.sh is the release key: a bad paste would otherwise pass,
// because every other test swaps the line for a throwaway key.
func TestInstallShEmbeddedKeyFingerprint(t *testing.T) {
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen not found: the release is signed with it (ADR 0023)")
	}
	src, err := os.ReadFile(installSh)
	if err != nil {
		t.Fatal(err)
	}
	var key string
	for _, line := range strings.Split(string(src), "\n") {
		if strings.HasPrefix(line, "RELEASE_KEY=") {
			key = strings.Trim(strings.TrimPrefix(line, "RELEASE_KEY="), `"`)
		}
	}
	if key == "" {
		t.Fatal("install.sh has no RELEASE_KEY line")
	}
	f := filepath.Join(t.TempDir(), "release.pub")
	if err := os.WriteFile(f, []byte(key+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("ssh-keygen", "-lf", f).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "SHA256:7EQ19I20fHdsRFCOwg5gA/cAgqdEm2AxbPR/UzDVhBU") {
		t.Fatalf("embedded key fingerprint: %v\n%s", err, out)
	}
}
