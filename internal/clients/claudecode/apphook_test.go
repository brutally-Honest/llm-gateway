package claudecode

import "testing"

const (
	hookLine  = `'/home/u/.local/bin/gateway' app-hook -url 'http://127.0.0.1:7197' -token-file '/home/u/.local/state/llm-gateway/gateway-token'`
	otherLine = `'/opt/old/gateway' app-hook -url 'http://127.0.0.1:9999' -token-file '/tmp/t'`
)

func TestAppHookLineIsOurs(t *testing.T) {
	for cmd, want := range map[string]bool{
		hookLine:  true,
		otherLine: true,
		AppHookLine(`/home/it's me/.local/bin/gateway`, "http://127.0.0.1:7197", "/x y/t"): true,
		`gateway app-hook`: true,
		`"$HOME/.local/bin/gateway" app-hook --url=http://127.0.0.1:1 -token-file=/t`: true,
		`gateway app-hook; rm -rf x`:       false,
		`gateway app-hook | tee log`:       false,
		`gateway app-hook > log`:           false,
		`gateway app-hook --extra`:         false,
		`gateway app-hook word`:            false,
		`gateway probe`:                    false,
		`my-gateway app-hook`:              false,
		`sh -c 'gateway app-hook'`:         false,
		`echo gateway app-hook`:            false,
		`$(which gateway) app-hook`:        false,
		`gateway app-hook -url "$(cat x)"`: false,
		`gateway app-hook '`:               false,
		``:                                 false,
	} {
		if got := isAppHookLine(cmd); got != want {
			t.Errorf("%q: %v, want %v", cmd, got, want)
		}
	}
}

func TestAppHookWanted(t *testing.T) {
	gw := "http://127.0.0.1:7197"
	for _, c := range []struct {
		entry, base string
		want        bool
	}{
		{"claude-desktop", "", true},
		{"claude-desktop", "https://api.anthropic.com", true},
		{"claude-desktop", "http://127.0.0.1:7195/anthropic", true},
		{"claude-desktop", "http://10.0.0.1:7197", true},
		{"claude-desktop", "http://127.0.0.1:7197/anthropic", false},
		{"claude-desktop", "http://localhost:7197", false},
		{"claude-desktop", "http://[::1]:7197/anthropic", false},
		{"cli", "", false},
		{"", "", false},
		{"sdk-cli", "", false},
	} {
		env := map[string]string{"CLAUDE_CODE_ENTRYPOINT": c.entry, "ANTHROPIC_BASE_URL": c.base}
		if got := AppHookWanted(func(k string) string { return env[k] }, gw); got != c.want {
			t.Errorf("%+v: %v", c, got)
		}
	}
}
