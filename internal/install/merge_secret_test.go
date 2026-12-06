package install

import (
	"encoding/json"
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
