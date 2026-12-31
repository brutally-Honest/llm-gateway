package claudecode_test

import (
	"os"
	"regexp"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
)

// AC24: the table of tested versions has a row with the versions the code names, and it passed.
func TestTestedVersions_HaveARow(t *testing.T) {
	doc, err := os.ReadFile("../../../docs/clients/claude-desktop.md")
	if err != nil {
		t.Fatal(err)
	}
	row := regexp.MustCompile(`(?m)^\| \d{4}-\d\d-\d\d \| [^|]+ \| ` + regexp.QuoteMeta(claudecode.TestedAppVersion) + ` \| ` +
		regexp.QuoteMeta(claudecode.TestedVersion) + ` \| [^|]+ \| [^|]+ \| pass \|$`)
	if !row.Match(doc) {
		t.Errorf("docs/clients/claude-desktop.md has no row for app %s with Claude Code %s", claudecode.TestedAppVersion, claudecode.TestedVersion)
	}
}
