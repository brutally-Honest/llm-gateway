package install

import (
	"os/exec"
	"path/filepath"
	"testing"
)

// The unit tests of the store-shrink check script (spec 078 AC15), beside those of the upgrade
// check.
func TestStoreShrinkCheckScript(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Fatal("python3 is needed for the tests of docs/manual-checks/store-shrink-check.py")
	}
	script := filepath.Join("..", "..", "docs", "manual-checks", "store_shrink_check_test.py")
	out, err := exec.CommandContext(t.Context(), python, "-I", script).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
}
