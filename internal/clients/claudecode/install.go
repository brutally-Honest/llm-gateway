package claudecode

import (
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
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
	doc["env"] = map[string]any{"ANTHROPIC_BASE_URL": baseURL, HintHeadersKey: hintHeadersValue}
	out, _ := json.MarshalIndent(doc, "", "  ")
	return append(out, '\n')
}

// ownedEnv are the env variables the gateway writes (SettingsDoc): one present in the file
// but absent from the expected document is stale, and is named with its value, a proxy
// address. Any other variable is the user's own and is ignored.
var ownedEnv = []string{"HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "NODE_USE_ENV_PROXY", HintHeadersKey}

// HintAdvice says why a settings file lacks the hint headers variable, or "" when it has
// it as the gateway writes it. The variable only improves what is recorded, so doctor
// reports a gap as a warning and never as a failure (spec 070 AC19, ADR 0026). data that is
// not valid JSON gives "": CheckSettings already says so.
func HintAdvice(data []byte) string {
	var doc struct {
		Env map[string]any `json:"env"`
	}
	if json.Unmarshal(data, &doc) != nil {
		return ""
	}
	v, ok := doc.Env[HintHeadersKey]
	switch {
	case !ok:
		return HintHeadersKey + " is not set, the config gives " + hintHeadersValue
	case v != hintHeadersValue:
		return fmt.Sprintf("%s is %v, the config gives %s", HintHeadersKey, v, hintHeadersValue)
	}
	return ""
}

// CheckSettings says why a settings file differs from what the current config produces,
// or "" when it matches. want is that document (InstallSettings for the config). Only what
// the expected document holds is compared, as decoded JSON values, so key order and
// whitespace never matter (spec 052 AC6, E8) and keys the user added (a permission, a
// model, an extra env variable, sandbox.network.allowAllUnixSockets) are ignored. The
// exceptions are the gateway's own proxy variables and sandbox settings: still in the file
// after network effects or capture went off, or after the proxy moved, they name a port
// nothing serves. A value is printed only for a key the expected document or the gateway
// owns; any other key is named without its value, so a credential never reaches the output.
func CheckSettings(data, want []byte, hooksAddr, baseURL string) string {
	if why := checkPointsAtGateway(data, hooksAddr, baseURL); why != "" {
		return why
	}
	var got, exp map[string]any
	if json.Unmarshal(data, &got) != nil || json.Unmarshal(want, &exp) != nil {
		return "not valid JSON"
	}
	return diffSettings(got, exp)
}

// diffSettings names the first thing the file (got) lacks of the expected document (exp),
// or holds of the gateway's own settings that exp does not.
func diffSettings(got, exp map[string]any) string {
	ge, _ := got["env"].(map[string]any)
	ee, _ := exp["env"].(map[string]any)
	for _, k := range slices.Sorted(maps.Keys(ee)) {
		if k == HintHeadersKey {
			continue // a gap is a warning, HintAdvice's to say, never a failure here
		}
		g, ok := ge[k]
		switch {
		case !ok:
			return fmt.Sprintf("%s is not set, the config gives %v", k, ee[k])
		case !reflect.DeepEqual(g, ee[k]):
			return fmt.Sprintf("%s is %v, the config gives %v", k, g, ee[k])
		}
	}
	for _, k := range ownedEnv {
		if g, ok := ge[k]; ok {
			if _, want := ee[k]; !want {
				return fmt.Sprintf("%s is %v, the config gives none", k, g)
			}
		}
	}
	for _, h := range allowed(exp) {
		if !slices.Contains(allowed(got), h) {
			return fmt.Sprintf("sandbox.network.%s has no %v, so a sandbox of your own stops the gateway's hooks", allowedDomains, h)
		}
	}
	for _, k := range slices.Sorted(maps.Keys(exp)) {
		if k != "env" && !contains(exp[k], got[k]) {
			return k + " differs"
		}
	}
	if !ownsSandbox(exp["sandbox"]) && ownsSandbox(got["sandbox"]) {
		return "sandbox is set up for the gateway's proxy, the config gives none"
	}
	if en, _ := exp["sandbox"].(map[string]any); en != nil {
		gn, _ := got["sandbox"].(map[string]any)
		gnet, _ := gn["network"].(map[string]any)
		enet, _ := en["network"].(map[string]any)
		if _, has := gnet["socksProxyPort"]; has {
			if _, want := enet["socksProxyPort"]; !want {
				return "sandbox differs"
			}
		}
	}
	return ""
}

// allowed is the document's list of hosts the sandbox lets through, nil without one.
func allowed(doc map[string]any) []any {
	sb, _ := doc["sandbox"].(map[string]any)
	nw, _ := sb["network"].(map[string]any)
	l, _ := nw[allowedDomains].([]any)
	return l
}

// ownsSandbox says whether a sandbox block carries what SettingsDoc writes to turn the
// sandbox on for the gateway's proxy: enabled, or a proxy port.
func ownsSandbox(v any) bool {
	sb, _ := v.(map[string]any)
	net, _ := sb["network"].(map[string]any)
	_, http := net["httpProxyPort"]
	_, socks := net["socksProxyPort"]
	return sb["enabled"] == true || http || socks
}

// contains says whether got holds everything exp does: objects by key, recursively, any
// other value (a list, a string, a number) equal.
func contains(exp, got any) bool {
	em, ok := exp.(map[string]any)
	if !ok {
		// A list holds each expected item, in any position: the user's own hook entries
		// sit beside the gateway's (install keeps them).
		if el, isList := exp.([]any); isList {
			gl, _ := got.([]any)
			return len(gl) >= len(el) && !slices.ContainsFunc(el, func(x any) bool {
				return !slices.ContainsFunc(gl, func(y any) bool { return reflect.DeepEqual(x, y) })
			})
		}
		return reflect.DeepEqual(exp, got)
	}
	gm, ok := got.(map[string]any)
	if !ok {
		return false
	}
	for k, v := range em {
		if !contains(v, gm[k]) {
			return false
		}
	}
	return true
}

// checkPointsAtGateway says why a settings file does not point at the gateway on hooksAddr
// with baseURL, or "" when it does.
func checkPointsAtGateway(data []byte, hooksAddr, baseURL string) string {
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
				// A hook of the user's own (another URL) is not the gateway's to judge.
				if !isGatewayHook(map[string]any{"url": h.URL}) {
					continue
				}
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
// gateway proves its identity, so a stopped gateway, or another program holding its port,
// means plain Claude Code, never a broken or a leaking one (docs/clients/claude-code.md
// §6). The proof is `gateway probe`, run from the installed binary by the path in binary
// (as written in the shell, with $HOME) against apiURL with the token file at tokenFile (an
// absolute path; spec 052 #29, ADR 0024). A fallback says why on one stderr line: what
// `gateway probe` printed (an identity.Reason), "gateway binary missing", or "identity check
// failed" when the probe exits 1 silently. When record is not "", a run that misses the
// gateway also appends the time (Unix seconds) to that file, created 0600 in a 0700 folder;
// any failure there is silent and never stops the launch (spec 051 AC18, AC19, D10).
//
// When launches is not "", the folder for the launches' settings files, each launch gets a
// settings file of its own that tags it (spec 065, ADR 0030): `gateway launch-settings`
// writes it and prints its path. The subshell turns into claude (`exec`), so the file's name
// holds claude's own pid and a sweep can tell whether the launch still runs, suspended
// included. `env` finds the program and never this function. When the file cannot be made,
// the installed one is used, as before, with one line on stderr: the command prints it and
// exits 1; any other status is a gateway that does not know the command or crashed. The
// sweep after claude ends removes its file.
func ShellFunc(apiURL, settingsPath, record, binary, tokenFile, launches string) string {
	lines := []string{
		"claude() {",
		"  local why",
		`  if [ ! -x "` + binary + `" ]; then`,
		`    why="gateway binary missing"`,
		`  elif why=$("` + binary + `" probe -url ` + shQuote(apiURL) + " -token-file " + shQuote(tokenFile) + " 2>&1 >/dev/null); then",
	}
	if launches == "" {
		lines = append(lines, `    command claude --settings "`+settingsPath+`" "$@"`, "    return")
	} else {
		run := `"` + binary + `" ` + LaunchCommand + " -dir " + shQuote(launches)
		lines = append(lines,
			"    (",
			// On one line: install takes the first line that is only "}" for the end of a
			// hand-written function.
			"      file=$(exec "+run+` -settings "`+settingsPath+`") ||`,
			`        { [ $? -eq 1 ] || echo "`+NotTagged+`; run gateway doctor" >&2; file="`+settingsPath+`"; }`,
			`      exec env claude --settings "$file" "$@"`,
			"    )",
			"    local code=$?",
			"    "+run+" -sweep >/dev/null 2>&1 || :",
			"    return $code",
		)
	}
	lines = append(lines,
		"  fi",
		`  echo "llm-gateway: ${why:-identity check failed}, starting plain Claude Code; run gateway doctor" >&2`,
	)
	if record != "" {
		lines = append(lines, "  ( umask 077; mkdir -p "+shQuote(filepath.Dir(record))+" && date +%s >>"+shQuote(record)+" ) 2>/dev/null || :")
	}
	lines = append(lines,
		`  command claude "$@"`,
		"}",
	)
	return strings.Join(lines, "\n") + "\n"
}

// NotTagged starts the one line a launch without a settings file of its own prints.
const NotTagged = "llm-gateway: this launch is not tagged"

// shQuote wraps s in single quotes for sh, bash and zsh. A single quote inside s ends the
// quoted part, adds an escaped quote, and opens a new quoted part.
func shQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
