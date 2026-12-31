package install

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// The unit tests of docs/manual-checks/upgrade-check.py, which upgrades a user's own store. They
// run here so that CI runs them on Linux and on macOS, where the copy uses the real APFS clone.
func TestUpgradeCheckScript(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal("python3 is needed for the tests of docs/manual-checks/upgrade-check.py")
	}
	script := filepath.Join("..", "..", "docs", "manual-checks", "upgrade_check_test.py")
	out, err := exec.CommandContext(t.Context(), python, "-I", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
