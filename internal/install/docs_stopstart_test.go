package install

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/identity"
)

// stopStartSection is docs/install.md's "Stop, start and restart" section, with the
// table's escaped pipes read as the pipes a reader copies.
func stopStartSection(t *testing.T) string {
	t.Helper()
	doc, err := os.ReadFile(filepath.Join("..", "..", "docs", "install.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, rest, ok := strings.Cut(string(doc), "\n## Stop, start and restart\n")
	if !ok {
		t.Fatal(`docs/install.md has no "## Stop, start and restart" section`)
	}
	if i := strings.Index(rest, "\n## "); i >= 0 {
		rest = rest[:i]
	}
	return strings.ReplaceAll(rest, `\|`, "|")
}

// Spec 056 AC13, AC15: every stop, start and restart command in docs/install.md is the one
// the service code writes or doctor prints for the same state, for the unit and the label
// install writes, written as a user types it ($(id -u) for the uid, ~ for the home folder).
func TestDocs_StopStartCommandsMatchTheServices(t *testing.T) {
	doc := stopStartSection(t)

	f, _ := launchdFake(t)
	p := paths(f.env, testClient())
	l := &launchd{env: f.env}
	user := func(s string) string {
		s = strings.ReplaceAll(s, l.domain(), "gui/$(id -u)")
		return strings.ReplaceAll(s, f.env.Home, "~")
	}
	s := &systemd{env: f.env}
	want := map[string]string{
		"systemd stop":      "systemctl --user stop " + systemdUnit,
		"systemd start":     "systemctl --user start " + systemdUnit,
		"systemd restart":   s.StartHint(p),
		"systemd status":    "systemctl --user status " + systemdUnit,
		"systemd log":       s.LogHint(p),
		"systemd at login":  "systemctl --user enable " + systemdUnit,
		"systemd not login": "systemctl --user disable " + systemdUnit,
		"launchd stop":      user(l.StopHint(p)),
		"launchd start":     user(l.LoadHint(p)),
		"launchd restart":   user(l.StartHint(p)),
		"launchd status":    user("launchctl print " + l.target()),
		"launchd log":       user(l.LogHint(p)),
		"launchd at login":  user("launchctl enable " + l.target()),
		"launchd not login": user("launchctl disable " + l.target()),
	}
	for what, cmd := range want {
		if !strings.Contains(doc, "`"+cmd) {
			t.Errorf("%s: the section lacks `%s`", what, cmd)
		}
	}
	if !strings.Contains(doc, "\ncommand claude\n") {
		t.Error("the section lacks the command claude line")
	}
	for _, name := range []string{systemdUnit, launchdLabel} {
		if !strings.Contains(doc, "`"+name+"`") {
			t.Errorf("the section does not name %s", name)
		}
	}

	// The line claude prints while the gateway is stopped is the function's, with the
	// reason gateway probe gives.
	line := "llm-gateway: " + string(identity.NotAnswering) + ", starting plain Claude Code; run gateway doctor"
	if !strings.Contains(doc, line) {
		t.Errorf("the section lacks the fallback line %q", line)
	}
	for _, goos := range []string{"linux", "darwin"} {
		block, err := readFile(filepath.Join("testdata", "block-"+goos+".sh"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(block, `"llm-gateway: ${why:-identity check failed}, starting plain Claude Code; run gateway doctor"`) {
			t.Errorf("the %s claude function no longer prints the line the docs quote", goos)
		}
	}
}

func readFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	return string(b), err
}
