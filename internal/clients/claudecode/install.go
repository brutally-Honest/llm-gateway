package claudecode

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
)

// What `gateway install` needs from Claude Code (spec 023, research D3).
const (
	// Binary is the command Claude Code installs.
	Binary = "claude"
	// InstallerCmd is Claude Code's official native installer, from
	// https://code.claude.com/docs/en/setup (023 research, Dependencies).
	InstallerCmd = "curl -fsSL https://claude.ai/install.sh | bash"
	// LoginNote is what the user still does after installing it.
	LoginNote = "run claude once and follow the browser prompts to log in"
	// SettingsFile is the settings file the shell function loads, in the gateway's config
	// folder (docs/clients/claude-code.md §6).
	SettingsFile = "claude-settings.json"
)

// HooksPath is the hooks ingest route for Claude Code on the API listener.
func HooksPath() string { return "/_gateway/hooks/" + Name }

// InstallSettings is the settings file install writes: SettingsDoc for the config, and
// always an env block with ANTHROPIC_BASE_URL, so a claude the function starts reaches
// the gateway even with network effects off (023 research D7).
func InstallSettings(hooksAddr, baseURL string, net *NetSettings) []byte {
	if net != nil {
		return SettingsDoc(hooksAddr, net)
	}
	var doc map[string]any
	_ = json.Unmarshal(HookSnippet(hooksAddr), &doc)
	doc["env"] = map[string]any{"ANTHROPIC_BASE_URL": baseURL}
	out, _ := json.MarshalIndent(doc, "", "  ")
	return append(out, '\n')
}

// CheckSettings says why a settings file does not point at the gateway on hooksAddr with
// baseURL, or "" when it does.
func CheckSettings(data []byte, hooksAddr, baseURL string) string {
	var doc struct {
		Env   map[string]string `json:"env"`
		Hooks map[string][]struct {
			Hooks []struct {
				URL string `json:"url"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		return "not valid JSON"
	}
	if got := doc.Env["ANTHROPIC_BASE_URL"]; got != baseURL {
		if got == "" {
			return "no env.ANTHROPIC_BASE_URL (want " + baseURL + ")"
		}
		return fmt.Sprintf("env.ANTHROPIC_BASE_URL is %s, want %s", got, baseURL)
	}
	want := "http://" + hooksAddr + HooksPath()
	n := 0
	for _, matchers := range doc.Hooks {
		for _, m := range matchers {
			for _, h := range m.Hooks {
				if h.URL != want {
					return "a hook points at " + h.URL + ", want " + want
				}
				n++
			}
		}
	}
	if n == 0 {
		return "no hooks"
	}
	return ""
}

// Routed says why the calling process is a Claude Code session routed through the
// gateway at baseURL, or "". Claude Code exports its settings' env block to the commands
// it runs, so a session started with the gateway's settings file (or with
// ANTHROPIC_BASE_URL set by hand) carries ANTHROPIC_BASE_URL into `gateway uninstall`
// (023 research D27).
func Routed(getenv func(string) string, baseURL string) string {
	got := strings.TrimRight(getenv("ANTHROPIC_BASE_URL"), "/")
	if got != "" && got == strings.TrimRight(baseURL, "/") {
		inside := ""
		if getenv("CLAUDECODE") == "1" {
			inside = ": this command runs inside a Claude Code session"
		}
		return "ANTHROPIC_BASE_URL is " + got + inside
	}
	return ""
}

// ShellFunc is the `claude` function: it loads the gateway's settings only when the
// gateway answers, so a stopped gateway means plain Claude Code, never a broken one
// (docs/clients/claude-code.md §6). When record is not "", a run that misses the gateway
// also appends the time (Unix seconds) to that file, created 0600 in a 0700 folder; any
// failure there is silent and never stops the launch (spec 051 AC18, AC19, D10).
func ShellFunc(healthURL, settingsPath, record string) string {
	lines := []string{
		"claude() {",
		"  if curl -fsS --max-time 1 " + healthURL + " >/dev/null 2>&1; then",
		`    command claude --settings "` + settingsPath + `" "$@"`,
		"  else",
		`    echo "llm-gateway is not running: starting plain Claude Code" >&2`,
	}
	if record != "" {
		lines = append(lines, "    ( umask 077; mkdir -p "+shQuote(filepath.Dir(record))+" && date +%s >>"+shQuote(record)+" ) 2>/dev/null || :")
	}
	lines = append(lines,
		`    command claude "$@"`,
		"  fi",
		"}",
	)
	return strings.Join(lines, "\n") + "\n"
}

// shQuote wraps s in single quotes for sh, bash and zsh. A single quote inside s ends the
// quoted part, adds an escaped quote, and opens a new quoted part.
func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
