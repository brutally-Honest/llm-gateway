package install

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// distSign runs `make dist-sign` on the repo with DIST, SIGNING_KEY and INSTALL_SH pointed at
// throwaway paths, and HOME at a temp dir so nothing under the real ~/.ssh is touched.
func distSign(t *testing.T, dist, key, script string) ([]byte, error) {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("make", "-C", root, "dist-sign",
		"DIST="+dist, "SIGNING_KEY="+key, "INSTALL_SH="+script)
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
	return cmd.CombinedOutput()
}

// newDist makes a DIST dir holding a SHA256SUMS file, as `make dist` leaves it.
func newDist(t *testing.T) string {
	t.Helper()
	dist := t.TempDir()
	if err := os.WriteFile(filepath.Join(dist, "SHA256SUMS"), []byte(strings.Repeat("a", 64)+"  llm-gateway_1.0.0_linux_amd64.tar.gz\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return dist
}

// verifySig runs the same ssh-keygen -Y verify install.sh runs, with pub as the trusted key.
func verifySig(t *testing.T, dist, pub string) error {
	t.Helper()
	allowed := filepath.Join(t.TempDir(), "allowed_signers")
	line := "release@llm-gateway namespaces=\"llm-gateway-release\" " + pub + "\n"
	if err := os.WriteFile(allowed, []byte(line), 0o600); err != nil {
		t.Fatal(err)
	}
	sums, err := os.Open(filepath.Join(dist, "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = sums.Close() }()
	cmd := exec.Command("ssh-keygen", "-Y", "verify", "-f", allowed, "-I", "release@llm-gateway",
		"-n", "llm-gateway-release", "-s", filepath.Join(dist, "SHA256SUMS.sig"))
	cmd.Stdin = sums
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("%w: %s", err, out)
	}
	return nil
}

// Spec AC27, AC28: make dist-sign signs SHA256SUMS with the release key and checks the
// signature against the key install.sh embeds, so a signature that install.sh would accept
// is the only kind it leaves behind.
func TestDistSignSignsAndVerifiesWithInstallShKey(t *testing.T) {
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen not found: the release is signed with it (ADR 0023)")
	}
	dist := newDist(t)
	key, pub := genKey(t, "release")
	script := scriptFor(t, pub)

	if out, err := distSign(t, dist, key, script); err != nil {
		t.Fatalf("make dist-sign: %v\n%s", err, out)
	}
	if _, err := os.Stat(filepath.Join(dist, "SHA256SUMS.sig")); err != nil {
		t.Fatalf("SHA256SUMS.sig not written: %v", err)
	}
	if err := verifySig(t, dist, pub); err != nil {
		t.Fatalf("signature does not verify: %v", err)
	}
}

// Spec E15: a key that is not the one install.sh embeds makes make dist-sign fail, and no
// SHA256SUMS.sig is left for a release to ship.
func TestDistSignRejectsKeyNotInInstallSh(t *testing.T) {
	if _, err := exec.LookPath("ssh-keygen"); err != nil {
		t.Skip("ssh-keygen not found: the release is signed with it (ADR 0023)")
	}
	dist := newDist(t)
	_, embeddedPub := genKey(t, "embedded")
	otherKey, _ := genKey(t, "other")
	script := scriptFor(t, embeddedPub)

	out, err := distSign(t, dist, otherKey, script)
	if err == nil {
		t.Fatalf("make dist-sign with a key not in install.sh succeeded\n%s", out)
	}
	if !strings.Contains(string(out), "release key embedded in install.sh") {
		t.Errorf("message does not name the embedded release key:\n%s", out)
	}
	if _, statErr := os.Stat(filepath.Join(dist, "SHA256SUMS.sig")); statErr == nil {
		t.Error("SHA256SUMS.sig left behind after a failed verification")
	}
}
