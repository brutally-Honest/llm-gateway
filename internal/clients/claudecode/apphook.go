package claudecode

import (
	"net/url"
	"path/filepath"
	"strings"
)

// The Claude app's sessions (spec 076). The app sets ANTHROPIC_BASE_URL itself, so its model
// calls do not come through the gateway; command hooks in the user's own settings file hand
// its events to `gateway app-hook`.
const (
	// AppHookCommand is the gateway command those hooks run.
	AppHookCommand = "app-hook"

	entrypointEnv = "CLAUDE_CODE_ENTRYPOINT"
	appEntrypoint = "claude-desktop"
	baseURLEnv    = "ANTHROPIC_BASE_URL"
)

// AppHookWanted says whether `gateway app-hook` has something to do: the session runs in the
// Claude desktop app, and its model calls do not already go to the gateway at gatewayURL (a
// `claude` started inside an app session may carry the app's entrypoint).
func AppHookWanted(getenv func(string) string, gatewayURL string) bool {
	return getenv(entrypointEnv) == appEntrypoint && !sameListener(getenv(baseURLEnv), gatewayURL)
}

// sameListener says whether base reaches the gateway at gatewayURL: the same port on this
// machine. 127.0.0.1, localhost and ::1 are the same.
func sameListener(base, gatewayURL string) bool {
	a, err1 := url.Parse(base)
	b, err2 := url.Parse(gatewayURL)
	if err1 != nil || err2 != nil || a.Host == "" || b.Host == "" {
		return false
	}
	return port(a) == port(b) && loopback(a.Hostname()) && (loopback(b.Hostname()) || a.Hostname() == b.Hostname())
}

func port(u *url.URL) string {
	switch {
	case u.Port() != "":
		return u.Port()
	case u.Scheme == "https":
		return "443"
	}
	return "80"
}

func loopback(host string) bool {
	return host == "127.0.0.1" || host == "::1" || strings.EqualFold(host, "localhost")
}

// AppSettingsFile is the user's own settings file, which the app reads: in the folder
// CLAUDE_CONFIG_DIR names (configDir), else in ~/.claude.
func AppSettingsFile(home, configDir string) string {
	if !filepath.IsAbs(configDir) {
		configDir = filepath.Join(home, ".claude")
	}
	return filepath.Join(configDir, "settings.json")
}

// AppHookLine is the command a hook entry runs, each value quoted for the shell.
func AppHookLine(binary, apiURL, tokenFile string) string {
	return shQuote(binary) + " " + AppHookCommand + " -url " + shQuote(apiURL) + " -token-file " + shQuote(tokenFile)
}

// isAppHookLine says whether a hook's command is a gateway binary's app-hook and nothing
// else. The command is read as a shell would read it, so a script of the user's own that
// only mentions app-hook is not taken for ours.
func isAppHookLine(command string) bool {
	words, ok := shellWords(command)
	if !ok || len(words) < 2 || filepath.Base(words[0]) != "gateway" || words[1] != AppHookCommand {
		return false
	}
	for i := 2; i < len(words); i++ {
		name, _, inline := strings.Cut(strings.TrimPrefix(words[i], "-"), "=")
		name = strings.TrimPrefix(name, "-")
		if !strings.HasPrefix(words[i], "-") || (name != "url" && name != "token-file") {
			return false
		}
		if !inline {
			i++
		}
	}
	return true
}

// shellWords splits one simple shell command into its words. ok is false when it is more than
// that: a list, a pipe, a redirect, a substitution, or an open quote.
func shellWords(s string) (words []string, ok bool) {
	var w strings.Builder
	in := false // inside a word
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case ' ', '\t':
			if in {
				words = append(words, w.String())
				w.Reset()
				in = false
			}
		case '\'':
			end := strings.IndexByte(s[i+1:], '\'')
			if end < 0 {
				return nil, false
			}
			w.WriteString(s[i+1 : i+1+end])
			i += end + 1
			in = true
		case '"':
			for i++; i < len(s) && s[i] != '"'; i++ {
				switch {
				case s[i] == '`' || strings.HasPrefix(s[i:], "$("):
					return nil, false
				case s[i] == '\\' && i+1 < len(s) && strings.IndexByte("\"\\$`", s[i+1]) >= 0:
					i++
				}
				w.WriteByte(s[i])
			}
			if i >= len(s) {
				return nil, false
			}
			in = true
		case '\\':
			if i+1 >= len(s) {
				return nil, false
			}
			i++
			w.WriteByte(s[i])
			in = true
		case ';', '&', '|', '<', '>', '(', ')', '`', '\n', '\r', '#':
			return nil, false
		default:
			w.WriteByte(c)
			in = true
		}
	}
	if in {
		words = append(words, w.String())
	}
	return words, true
}
