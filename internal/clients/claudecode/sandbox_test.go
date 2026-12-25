package claudecode

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// Spec 065 AC16: a sandbox turned on in any settings file of the user's or the organization's
// is found, in Claude Code's own order, and named with the folder it counts for.
func TestSandboxOn(t *testing.T) {
	const on, off = `{"model":"x","sandbox":{"enabled":true,"network":{"allowLocalBinding":true}}}`, `{"sandbox":{"enabled":false}}`
	const macManaged = "sys/Library/Application Support/ClaudeCode/"
	everywhere := func(p string) SandboxFile { return SandboxFile{Path: p} }
	for name, c := range map[string]struct {
		files map[string]string // path under the test's folder → content
		goos  string
		conf  string // CLAUDE_CONFIG_DIR
		dir   string // the folder doctor runs in
		want  []SandboxFile
	}{
		"nothing":                      {},
		"no word about it":             {files: map[string]string{"home/.claude/settings.json": `{"model":"x","sandbox":{"network":{"allowLocalBinding":true}}}`}},
		"off":                          {files: map[string]string{"home/.claude/settings.json": off}},
		"not valid JSON":               {files: map[string]string{"home/.claude/settings.json": `{"sandbox":{"enabled":true},}`}},
		"not a yes or no":              {files: map[string]string{"home/.claude/settings.json": `{"sandbox":{"enabled":"true"}}`}},
		"the user's file":              {files: map[string]string{"home/.claude/settings.json": on}, want: []SandboxFile{everywhere("home/.claude/settings.json")}},
		"another config folder":        {files: map[string]string{"cc/settings.json": on, "home/.claude/other": on}, conf: "cc", want: []SandboxFile{everywhere("cc/settings.json")}},
		"the home folder's local file": {files: map[string]string{"home/.claude/settings.local.json": on}, want: []SandboxFile{{"home/.claude/settings.local.json", "home"}}},
		"home's local file off again":  {files: map[string]string{"home/.claude/settings.json": on, "home/.claude/settings.local.json": off}, want: []SandboxFile{everywhere("home/.claude/settings.json")}},
		"this project's local file": {
			files: map[string]string{"home/p/.claude/settings.local.json": on}, dir: "home/p",
			want: []SandboxFile{{"home/p/.claude/settings.local.json", "home/p"}},
		},
		"another project's":             {files: map[string]string{"home/q/.claude/settings.local.json": on}, dir: "home/p"},
		"shared on, local off":          {files: map[string]string{"home/p/.claude/settings.json": on, "home/p/.claude/settings.local.json": off}, dir: "home/p"},
		"the repository's local file":   {files: map[string]string{"home/p/.git/HEAD": "", "home/p/.claude/settings.local.json": on, "home/p/sub/x": ""}, dir: "home/p/sub", want: []SandboxFile{{"home/p/.claude/settings.local.json", "home/p/sub"}}},
		"home as a repository":          {files: map[string]string{"home/.git/HEAD": "", "home/.claude/settings.local.json": on, "home/p/x": ""}, dir: "home/p", want: []SandboxFile{{"home/.claude/settings.local.json", "home"}}},
		"managed, Linux":                {files: map[string]string{"sys/etc/claude-code/managed-settings.json": on}, goos: "linux", want: []SandboxFile{everywhere("sys/etc/claude-code/managed-settings.json")}},
		"managed, macOS":                {files: map[string]string{macManaged + "managed-settings.json": on}, goos: "darwin", want: []SandboxFile{everywhere(macManaged + "managed-settings.json")}},
		"managed off beats the user's":  {files: map[string]string{macManaged + "managed-settings.json": off, "home/.claude/settings.json": on}, goos: "darwin"},
		"a later managed file":          {files: map[string]string{macManaged + "managed-settings.json": off, macManaged + "managed-settings.d/10.json": on, macManaged + "managed-settings.d/x.txt": off}, goos: "darwin", want: []SandboxFile{everywhere(macManaged + "managed-settings.d/10.json")}},
		"managed says nothing about it": {files: map[string]string{macManaged + "managed-settings.json": `{}`, "home/.claude/settings.json": on}, goos: "darwin", want: []SandboxFile{everywhere("home/.claude/settings.json")}},
		"the user's file and a project's": {
			files: map[string]string{"home/.claude/settings.json": on, "home/p/.claude/settings.json": on}, dir: "home/p",
			want: []SandboxFile{everywhere("home/.claude/settings.json"), {"home/p/.claude/settings.json", "home/p"}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			for p, body := range c.files {
				p = filepath.Join(root, p)
				if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			at := func(p string) string {
				if p == "" {
					return ""
				}
				return filepath.Join(root, p)
			}
			var want []SandboxFile
			for _, f := range c.want {
				want = append(want, SandboxFile{at(f.Path), at(f.Dir)})
			}
			got := SandboxOn(SandboxPlaces{Home: at("home"), ConfigDir: at(c.conf), Dir: at(c.dir), System: at("sys"), GOOS: c.goos})
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("got  %v\nwant %v", got, want)
			}
		})
	}
}
