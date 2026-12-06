package install

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/config"
)

const settingsRel = ".config/llm-gateway/claude-settings.json"

// mergeClient is the test client with the real Claude Code settings document and merge.
func mergeClient() Client {
	c := testClient()
	c.Settings = func(cfg config.Config, _ bool) []byte {
		return claudecode.InstallSettings(cfg.ListenAddr, "http://"+cfg.ListenAddr+"/anthropic", nil)
	}
	c.MergeSettings = claudecode.MergeSettings
	c.OwnedSettings = claudecode.OwnedSettings
	c.HooksPath = claudecode.HooksPath()
	return c
}

func (f *fake) installMerged(o InstallOptions) int {
	f.out.Reset()
	return Install(f.env, mergeClient(), o)
}

// addUserKeys rewrites the settings file in install's own format with keys of the user's.
func addUserKeys(t *testing.T, f *fake) {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(f.read(settingsRel)), &doc); err != nil {
		t.Fatal(err)
	}
	doc["env"].(map[string]any)["FOO"] = "bar"
	doc["sandbox"] = map[string]any{"network": map[string]any{"allowAllUnixSockets": true}}
	doc["model"] = "mine"
	out, _ := json.MarshalIndent(doc, "", "  ")
	f.write(settingsRel, string(out)+"\n")
}

// Keys the user added survive a reinstall, and a file already in stable order draws no note.
func TestReinstallKeepsUserSettingsKeys(t *testing.T) {
	f := newFake(t, "linux")
	if code := f.installMerged(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	addUserKeys(t, f)
	if code := f.installMerged(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	got := f.read(settingsRel)
	for _, want := range []string{`"FOO": "bar"`, `"allowAllUnixSockets": true`, `"model": "mine"`, "/_gateway/hooks/claude-code"} {
		contains(t, got, want)
	}
	if strings.Count(got, "/_gateway/hooks/claude-code") != strings.Count(string(claudecode.HookSnippet("127.0.0.1:7197")), "/_gateway/hooks/claude-code") {
		t.Fatalf("hooks duplicated:\n%s", got)
	}
	lacks(t, f.out.String(), "stable order")
	if _, err := os.Stat(filepath.Join(f.env.Home, settingsRel+".bak")); err == nil {
		t.Fatal("a managed file got a .bak")
	}
}

// An owned key the user changed shows in the Plan as an update, with the diff under it.
func TestPlanShowsSettingsUpdateWithDiff(t *testing.T) {
	f := newFake(t, "linux")
	f.installMerged(InstallOptions{Yes: true})
	f.write(settingsRel, strings.Replace(f.read(settingsRel), "http://127.0.0.1:7197/anthropic", "http://elsewhere/anthropic", 1))
	f.installMerged(InstallOptions{Yes: true})
	out := f.out.String()
	containsFlat(t, out, "settings update ~/.config/llm-gateway/claude-settings.json")
	contains(t, out, "-    \"ANTHROPIC_BASE_URL\": \"http://elsewhere/anthropic\"")
	contains(t, out, "+    \"ANTHROPIC_BASE_URL\": \"http://127.0.0.1:7197/anthropic\"")
}

// A file whose keys are not in stable order is sorted once, with one note.
func TestStableOrderNoteOnce(t *testing.T) {
	f := newFake(t, "linux")
	f.installMerged(InstallOptions{Yes: true})
	var doc map[string]any
	if err := json.Unmarshal([]byte(f.read(settingsRel)), &doc); err != nil {
		t.Fatal(err)
	}
	doc["zz"] = 1
	compact, _ := json.Marshal(doc)
	f.write(settingsRel, string(compact))

	f.installMerged(InstallOptions{Yes: true})
	const note = "~/.config/llm-gateway/claude-settings.json: its keys were put in a stable order; nothing of yours was removed."
	if n := strings.Count(strings.Join(strings.Fields(f.out.String()), " "), note); n != 1 {
		t.Fatalf("note printed %d times:\n%s", n, f.out)
	}
	contains(t, f.read(settingsRel), `"zz": 1`)
	f.installMerged(InstallOptions{Yes: true})
	lacks(t, f.out.String(), "stable order")
}

// A settings file that is not JSON is replaced, the old one kept as .bak, with a note.
func TestInvalidSettingsReplacedWithBackupAndNote(t *testing.T) {
	f := newFake(t, "linux")
	f.installMerged(InstallOptions{Yes: true})
	f.write(settingsRel, "{not json")
	if code := f.installMerged(InstallOptions{Yes: true}); code != ExitOK {
		t.Fatalf("exit %d\n%s", code, f.out)
	}
	containsFlat(t, f.out.String(), "~/.config/llm-gateway/claude-settings.json is not valid JSON: replaced with install's settings; the old file is kept as ~/.config/llm-gateway/claude-settings.json.bak")
	if got := f.read(settingsRel + ".bak"); got != "{not json" {
		t.Fatalf(".bak holds %q", got)
	}
	contains(t, f.read(settingsRel), "ANTHROPIC_BASE_URL")
}

// A merged file with the user's keys passes the doctor's settings check.
func TestMergedSettingsPassDoctorCheck(t *testing.T) {
	f := newFake(t, "linux")
	f.installMerged(InstallOptions{Yes: true})
	addUserKeys(t, f)
	f.installMerged(InstallOptions{Yes: true})
	c := mergeClient()
	cfg := config.Defaults()
	want := c.Settings(cfg, true)
	data := []byte(f.read(settingsRel))
	if why := claudecode.CheckSettings(data, want, cfg.ListenAddr, "http://"+cfg.ListenAddr+"/anthropic"); why != "" {
		t.Fatalf("check: %s\n%s", why, data)
	}
}
