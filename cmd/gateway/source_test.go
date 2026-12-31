package main

import (
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// 076 AC23: --source gives each read command the sessions the page's switch gives, and refuses
// any other word. The store's one session is made an app session by one hook.
func TestSourceFlag_MatchesAPI(t *testing.T) {
	dir := statsStore(t)
	since := time.Date(2026, 4, 11, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
	read := []struct {
		name string
		cmd  readCmd
	}{{"sessions", runSessions}, {"tools", runTools}, {"costs", runCosts}, {"time", runTime}}
	// in a terminal only: nothing names a source, and terminal is the same as no pick
	_, before, _ := runRead(t, runSessions, dir, "sessions", "--since", since, "--json")
	if strings.Contains(before, `"source"`) || strings.Contains(before, `"app_sessions"`) {
		t.Errorf("a terminal store's list names a source: %s", before)
	}

	var list struct {
		Items []struct {
			Client string `json:"client"`
			Key    string `json:"session_key"`
		} `json:"items"`
	}
	jsonOf(t, dir, &list, "sessions", "--since", since)
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveHook(t.Context(), &store.HookRecord{PrincipalID: core.PrincipalLocal, Client: list.Items[0].Client, Seq: 1000,
		ReceivedAt: time.Date(2026, 4, 11, 12, 0, 0, 0, time.UTC), Payload: []byte(`{}`), Source: core.SourceApp,
		Event: core.HarnessEvent{Phase: core.PhaseNotice, SessionKey: list.Items[0].Key}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	for _, c := range read {
		for _, source := range []string{"terminal", "app"} {
			code, doc, errs := runRead(t, c.cmd, dir, c.name, "--since", since, "--source", source, "--json")
			if code != exitOK {
				t.Fatalf("%s --source %s = %d %s %s", c.name, source, code, doc, errs)
			}
			if c.name != "sessions" { // the command's rows list their models by name
				sameAsAPI(t, dir, "llm-gateway."+c.name, doc, "/api/"+c.name+"?since="+since+"&source="+source)
			}
			if code, text, _ := runRead(t, c.cmd, dir, c.name, "--since", since, "--source", source); code != exitOK || !strings.Contains(text, ", "+source+" sessions") {
				t.Errorf("%s --source %s says no source: %s", c.name, source, text)
			}
		}
		for _, bad := range []string{"desktop", ""} {
			code, doc, _ := runRead(t, c.cmd, dir, c.name, "--source", bad, "--json")
			if code != exitConfig || !strings.Contains(doc, `"code":"usage"`) || !strings.Contains(doc, "--source must be terminal or app") {
				t.Errorf("%s --source %q = %d %s", c.name, bad, code, doc)
			}
		}
	}
	_, app, _ := runRead(t, runSessions, dir, "sessions", "--since", since, "--source", "app", "--json")
	_, term, _ := runRead(t, runSessions, dir, "sessions", "--since", since, "--source", "terminal", "--json")
	if !strings.Contains(app, `"total":1`) || !strings.Contains(app, `"source":"app"`) || !strings.Contains(term, `"total":0`) {
		t.Errorf("app = %s\nterminal = %s", app, term)
	}
	if _, text, _ := runRead(t, runSessions, dir, "sessions", "--since", since); !strings.Contains(text, "App · ") {
		t.Errorf("the list does not name the app session: %s", text)
	}
	for _, c := range []struct {
		name string
		cmd  readCmd
	}{{"turns", runTurns}, {"agents", runAgents}} {
		var rows struct {
			Items []struct {
				ID string `json:"id"`
			} `json:"items"`
		}
		jsonOf(t, dir, &rows, "sessions", "--since", since)
		if _, doc, _ := runRead(t, c.cmd, dir, c.name, rows.Items[0].ID, "--json"); !strings.Contains(doc, `"source":"app"`) {
			t.Errorf("%s does not say the source: %s", c.name, doc)
		}
	}
	if code, doc, _ := runRead(t, runTools, dir, "tools", "--session", "s", "--source", "app", "--json"); code != exitConfig || !strings.Contains(doc, "cannot be used together") {
		t.Errorf("--source with --session = %d %s", code, doc)
	}
}
