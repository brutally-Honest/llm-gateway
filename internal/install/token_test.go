package install

import (
	"strings"
	"testing"
)

// Spec 052 #29 (ADR 0024): the token path is resolved once, at install, from the
// install-time XDG_STATE_HOME, and every consumer is given that same path: the service's
// command line (with the quoting of -uncaptured-runs), the shell block and the state file.
func TestTokenPathResolvedOnce(t *testing.T) {
	f := newFake(t, "linux")
	f.setEnv("XDG_STATE_HOME", `/srv/st"a\te%h`)
	p := f.paths()
	const token = `/srv/st"a\te%h/llm-gateway/gateway-token`
	if p.Token != token {
		t.Fatalf("Token = %q", p.Token)
	}

	unit := string((&systemd{env: f.env}).Render(p))
	if want := ` -token-file "/srv/st\"a\\te%%h/llm-gateway/gateway-token"`; !strings.Contains(unit, want) {
		t.Errorf("unit lacks %s:\n%s", want, unit)
	}
	plist := string((&launchd{env: f.env}).Render(p))
	if want := `<string>-token-file</string>
    <string>/srv/st"a\te%h/llm-gateway/gateway-token</string>`; !strings.Contains(plist, want) {
		t.Errorf("plist lacks %s:\n%s", want, plist)
	}

	if code := f.install(InstallOptions{Yes: true}); code != 0 {
		t.Fatalf("install: %d\n%s", code, f.out)
	}
	st, err := readState(p.State)
	if err != nil || st == nil || st.Token != token {
		t.Fatalf("state: %+v %v", st, err)
	}
	// the block names the same file, single-quoted with the quote escaped
	block := shellBlock(f.env, testClientReal(), p, "http://127.0.0.1:7197")
	if !strings.Contains(block, `-token-file '/srv/st"a\te%h/llm-gateway/gateway-token'`) {
		t.Errorf("the shell block lacks the token path:\n%s", block)
	}
}

// The hand-start line pastes correctly: plain paths keep ~, a path with a space or a quote
// is single-quoted and absolute.
func TestManualStartQuotesPaths(t *testing.T) {
	_, p := goldenEnv("linux")
	if got, want := manualStart(p), "~/.local/bin/gateway -config ~/.config/llm-gateway/config.yaml -token-file ~/.local/state/llm-gateway/gateway-token"; got != want {
		t.Errorf("plain: %q", got)
	}
	p.Config = "/home/u/my config/it's.yaml"
	p.Token = "/srv/state dir/gateway-token"
	want := `~/.local/bin/gateway -config '/home/u/my config/it'\''s.yaml' -token-file '/srv/state dir/gateway-token'`
	if got := manualStart(p); got != want {
		t.Errorf("got %q want %q", got, want)
	}
}

// Without a place for the state (no absolute HOME or XDG_STATE_HOME) the service gets no
// flag, and the gateway then writes no token (E14).
func TestNoTokenPathNoFlag(t *testing.T) {
	e, p := goldenEnv("linux")
	p.Token = ""
	if strings.Contains(string((&systemd{env: e}).Render(p)), "-token-file") {
		t.Error("the unit names a token file with no path")
	}
	if strings.Contains(string((&launchd{env: e}).Render(p)), "-token-file") {
		t.Error("the plist names a token file with no path")
	}
}
