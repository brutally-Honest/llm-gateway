package install

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

const secret = "sk-ant-SECRET-1234"

// No value of a key install does not own is printed: not in the Plan, not in a dry run, and
// not when the file is only put in stable order.
func TestSettingsDiffNeverShowsUserKeys(t *testing.T) {
	f := newFake(t, "linux")
	f.installMerged(InstallOptions{Yes: true})
	var doc map[string]any
	if err := json.Unmarshal([]byte(f.read(settingsRel)), &doc); err != nil {
		t.Fatal(err)
	}
	doc["env"].(map[string]any)["ANTHROPIC_API_KEY"] = secret
	doc["apiKeyHelper"] = secret
	out, _ := json.MarshalIndent(doc, "", "  ")
	canon := string(out) + "\n"

	// An owned key changed: the diff shows old and new, nothing else.
	f.write(settingsRel, strings.Replace(canon, "http://127.0.0.1:7197/anthropic", "http://elsewhere/anthropic", 1))
	f.installMerged(InstallOptions{DryRun: true})
	dry := f.out.String()
	f.installMerged(InstallOptions{Yes: true})
	for _, o := range []string{dry, f.out.String()} {
		lacks(t, o, secret)
		contains(t, o, `-    "ANTHROPIC_BASE_URL": "http://elsewhere/anthropic"`)
		contains(t, o, `+    "ANTHROPIC_BASE_URL": "http://127.0.0.1:7197/anthropic"`)
	}
	contains(t, f.read(settingsRel), secret) // still in the file

	// Only a reorder: the note, no diff, no secret.
	compact, _ := json.Marshal(doc)
	f.write(settingsRel, string(compact))
	f.installMerged(InstallOptions{DryRun: true})
	lacks(t, f.out.String(), secret)
	f.installMerged(InstallOptions{Yes: true})
	lacks(t, f.out.String(), secret)
	containsFlat(t, f.out.String(), "stable order")
}

// A settings file that is not JSON is never echoed.
func TestInvalidSettingsNotEchoed(t *testing.T) {
	f := newFake(t, "linux")
	f.installMerged(InstallOptions{Yes: true})
	f.write(settingsRel, `{"apiKeyHelper":"`+secret+`",`)
	f.installMerged(InstallOptions{DryRun: true})
	lacks(t, f.out.String(), secret)
	f.installMerged(InstallOptions{Yes: true})
	lacks(t, f.out.String(), secret)
}

// 053 F7: the settings diff is taken over the owned keys only (OwnedSettings), so a user's
// secret on the line right next to a changed owned key is not even diff context: not in
// install's Plan, not in --dry-run, and uninstall prints no settings content at all.
func TestSettingsSecretNextToChangedLineNotShown(t *testing.T) {
	f := newFake(t, "linux")
	f.installMerged(InstallOptions{Yes: true})
	var doc map[string]any
	if err := json.Unmarshal([]byte(f.read(settingsRel)), &doc); err != nil {
		t.Fatal(err)
	}
	env := doc["env"].(map[string]any)
	env["ANTHROPIC_API_KEY"] = secret // sorts right before ANTHROPIC_BASE_URL
	env["ANTHROPIC_AUTH_TOKEN"] = secret + "-token"
	env["ANTHROPIC_BASE_URL"] = "http://127.0.0.1:9999"
	out, _ := json.MarshalIndent(doc, "", "  ")
	file := string(out) + "\n"
	lines := strings.Split(file, "\n")
	at := slices.IndexFunc(lines, func(l string) bool { return strings.Contains(l, "ANTHROPIC_BASE_URL") })
	if at < 1 || !strings.Contains(lines[at-1], secret) {
		t.Fatalf("the secret is not on the line next to the changed one:\n%s", file)
	}
	f.write(settingsRel, file)

	f.installMerged(InstallOptions{DryRun: true})
	dry := f.out.String()
	f.installMerged(InstallOptions{Yes: true})
	for _, o := range []string{dry, f.out.String()} {
		contains(t, o, `-    "ANTHROPIC_BASE_URL": "http://127.0.0.1:9999"`)
		lacks(t, o, secret)
		lacks(t, o, "ANTHROPIC_API_KEY")
		lacks(t, o, "ANTHROPIC_AUTH_TOKEN")
	}
	if !strings.Contains(f.read(settingsRel), secret) {
		t.Fatal("the user's key was not kept")
	}

	f.answer("n")
	f.uninstall(UninstallOptions{})
	lacks(t, f.out.String(), secret)
}
