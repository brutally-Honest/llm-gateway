package claudecode

import (
	"encoding/json"
	"sort"
)

// HookSnippet is the ~/.claude/settings.json fragment that sends every hook event in the
// phase table to the gateway at addr. It uses http hooks (research D1): a connection
// failure is non-blocking in Claude Code, and the hook is async so it never delays a
// tool. It sets no decision field, so Claude Code carries on as it would without it.
//
// With a sandbox on, Claude Code sends its http hooks through the sandbox's own network
// filter, which answers 403 for a host it does not know. So the fragment also allows addr
// there, with its port and nothing else (spec 065 AC15). It does not turn a sandbox on, and
// Claude Code adds it to the hosts the user allows.
func HookSnippet(addr string) []byte {
	names := make([]string, 0, len(phases))
	for n := range phases {
		names = append(names, n)
	}
	sort.Strings(names)
	hook := map[string]any{
		"type":    "http",
		"url":     "http://" + addr + "/_gateway/hooks/" + Name,
		"async":   true,
		"timeout": 5,
	}
	events := make(map[string]any, len(names))
	for _, n := range names {
		events[n] = []any{map[string]any{"hooks": []any{hook}}}
	}
	out, _ := json.MarshalIndent(map[string]any{
		"hooks":   events,
		"sandbox": map[string]any{"network": map[string]any{allowedDomains: []any{addr}}},
	}, "", "  ")
	return append(out, '\n')
}

// HintHeadersKey is the env variable that makes Claude Code add its request-class,
// agent-type, prompt-id and previous-tool-durations headers (spec 070, AC19). Without it a
// side call (a compaction, an auxiliary call) keeps no class and is labelled by the text
// rules alone. Every settings file the gateway writes sets it to hintHeadersValue.
const (
	HintHeadersKey   = "CLAUDE_CODE_GATEWAY_HINT_HEADERS"
	hintHeadersValue = "1"
)

// allowedDomains is the list of hosts the sandbox's network filter lets through, under
// sandbox.network: "host" or "host:port". Claude Code joins the lists of all its files.
const allowedDomains = "allowedDomains"

// NetSettings is what the printed settings document needs for network effects (spec
// 014): where Claude Code sends its model calls, and the gateway's proxy listeners.
type NetSettings struct {
	// BaseURL is ANTHROPIC_BASE_URL: the gateway's listener and the adapter's prefix.
	BaseURL string
	// HTTPProxyAddr is the HTTP proxy listener, host:port.
	HTTPProxyAddr string
	// HTTPProxyPort and SocksProxyPort are the ports the sandbox block points at; a
	// SocksProxyPort of 0 leaves socksProxyPort out (SOCKS5 off).
	HTTPProxyPort, SocksProxyPort int
	// Sandbox turns the sandbox on and points it at the ports, so every Bash command's traffic uses the proxy.
	Sandbox bool
}

// SettingsDoc is the Claude Code settings document the gateway prints: the hooks of
// HookSnippet and, with net set, an env block pointing Claude Code at the gateway and its
// proxy, plus the sandbox turned on for that proxy when net.Sandbox is true. A nil net prints exactly
// HookSnippet (AC12). It is saved as its own file and loaded with --settings; nothing
// here writes a settings file.
func SettingsDoc(hooksAddr string, net *NetSettings) []byte {
	if net == nil {
		return HookSnippet(hooksAddr)
	}
	var doc map[string]any
	_ = json.Unmarshal(HookSnippet(hooksAddr), &doc)
	doc["env"] = map[string]any{
		"ANTHROPIC_BASE_URL": net.BaseURL,
		"HTTPS_PROXY":        "http://" + net.HTTPProxyAddr,
		"HTTP_PROXY":         "http://" + net.HTTPProxyAddr,
		"NO_PROXY":           "127.0.0.1,localhost",
		// Node ignores the proxy variables without it (spec 024 AC3, NodeNote).
		"NODE_USE_ENV_PROXY": "1",
		HintHeadersKey:       hintHeadersValue,
	}
	if net.Sandbox {
		network := map[string]any{"httpProxyPort": net.HTTPProxyPort, allowedDomains: []any{hooksAddr}}
		if net.SocksProxyPort != 0 {
			network["socksProxyPort"] = net.SocksProxyPort
		}
		doc["sandbox"] = map[string]any{"enabled": true, "network": network}
	}
	out, _ := json.MarshalIndent(doc, "", "  ")
	return append(out, '\n')
}

// NodeNote says which Node versions honour NODE_USE_ENV_PROXY, and so are seen by the
// gateway's proxy (024 research, "Node and NODE_USE_ENV_PROXY").
const NodeNote = "Node programs' network calls are seen on Node 22.21+ or 24+ (fetch; http/https from 22.21 or 24.5), " +
	"through NODE_USE_ENV_PROXY=1 in the settings. Older Node ignores it: with the sandbox off its calls are not seen, " +
	"with it on they fail (ENOTFOUND)."
