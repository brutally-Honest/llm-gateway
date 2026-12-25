package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
)

// SandboxPlaces are the folders Claude Code reads settings files from.
type SandboxPlaces struct {
	Home string
	// ConfigDir is CLAUDE_CONFIG_DIR, "" when it is not set: then it is ~/.claude.
	ConfigDir string
	// Dir is the folder to look for a project's settings in, "" for none.
	Dir string
	// System is put before the managed settings' path; "" outside tests.
	System string
	GOOS   string
}

// SandboxFile is a settings file that turns Claude Code's Bash sandbox on.
type SandboxFile struct {
	Path string
	// Dir is the one folder the file counts for, "" when it counts everywhere.
	Dir string
}

// SandboxOn finds the user's own settings files that turn the Bash sandbox on for a session
// started with the gateway's settings, which say nothing about it (spec 065 AC16). It
// follows Claude Code's order: managed settings decide alone; else a project's local file,
// its shared file and the user's file, the first that sets the key. The projects looked at
// are the home folder and p.Dir. A file that is missing or not valid JSON sets nothing, as in
// Claude Code. Policies from an MDM profile or from Anthropic's console are not seen.
func SandboxOn(p SandboxPlaces) []SandboxFile {
	if file, on, set := managedSandbox(p); set {
		if on {
			return []SandboxFile{{Path: file}}
		}
		return nil
	}
	user := p.ConfigDir
	if user == "" {
		user = filepath.Join(p.Home, ".claude")
	}
	var out []SandboxFile
	add := func(f SandboxFile) {
		if !slices.ContainsFunc(out, func(o SandboxFile) bool { return o.Path == f.Path }) {
			out = append(out, f)
		}
	}
	if file := filepath.Join(user, "settings.json"); isOn(file) {
		add(SandboxFile{Path: file})
	}
	for _, dir := range []string{p.Dir, p.Home} {
		if dir == "" {
			continue
		}
		for _, file := range projectFiles(dir, p.Home) {
			if on, set := sandboxIn(file); set {
				if on {
					add(SandboxFile{Path: file, Dir: dir})
				}
				break
			}
		}
	}
	return out
}

// projectFiles are a project's settings files for a session started in dir, the strongest
// first. The local one is at the top of the git repository, unless that is the home folder.
func projectFiles(dir, home string) []string {
	const local = "settings.local.json"
	var files []string
	for top := dir; ; top = filepath.Dir(top) {
		if _, err := os.Stat(filepath.Join(top, ".git")); err == nil && top != dir && top != home {
			files = append(files, filepath.Join(top, ".claude", local))
		} else if err != nil && top != filepath.Dir(top) {
			continue
		}
		break
	}
	return append(files, filepath.Join(dir, ".claude", local), filepath.Join(dir, ".claude", "settings.json"))
}

// managedSandbox reads what an organization's settings files say: managed-settings.json,
// then managed-settings.d in name order, a later file over an earlier one.
func managedSandbox(p SandboxPlaces) (file string, on, set bool) {
	dir := filepath.Join(p.System, "/etc/claude-code")
	if p.GOOS == "darwin" {
		dir = filepath.Join(p.System, "/Library/Application Support/ClaudeCode")
	}
	files := []string{filepath.Join(dir, "managed-settings.json")}
	more, _ := os.ReadDir(filepath.Join(dir, "managed-settings.d")) // sorted by name
	for _, f := range more {
		if filepath.Ext(f.Name()) == ".json" {
			files = append(files, filepath.Join(dir, "managed-settings.d", f.Name()))
		}
	}
	for _, f := range files {
		if v, ok := sandboxIn(f); ok {
			file, on, set = f, v, true
		}
	}
	return file, on, set
}

func isOn(file string) bool {
	on, _ := sandboxIn(file)
	return on
}

// sandboxIn reads sandbox.enabled from a settings file; set is false when the file does not
// say. Nothing else of the file is kept.
func sandboxIn(file string) (on, set bool) {
	data, err := os.ReadFile(file)
	if err != nil {
		return false, false
	}
	var doc struct {
		Sandbox struct {
			Enabled *bool `json:"enabled"`
		} `json:"sandbox"`
	}
	if json.Unmarshal(data, &doc) != nil || doc.Sandbox.Enabled == nil {
		return false, false
	}
	return *doc.Sandbox.Enabled, true
}
