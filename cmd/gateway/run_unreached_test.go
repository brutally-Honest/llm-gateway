package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// A session of one call that never reached the provider: the gateway answered 502 itself and
// stored no request body, since nobody read it. The call is failed in every command, with the
// text output and with --json.
func TestRun_CallThatNeverReachedTheProviderFailed(t *testing.T) {
	const (
		path    = "/anthropic/v1/messages"
		session = "3f2a9c1e-7b4d-4e8a-9c2f-1d5b6a7e8f90"
	)
	dir := t.TempDir()
	g, url := servedAgainst(t, dir, "http://"+refusedAddr, nil)
	code, err := do(t, http.MethodPost, url+path, map[string]string{
		"User-Agent":               "claude-cli/1.0.0 (external, cli)",
		"X-Claude-Code-Session-Id": session,
	}, `{"model":"claude-sonnet-4-5","max_tokens":8,"messages":[{"role":"user","content":"hi"}]}`)
	if err != nil || code != http.StatusBadGateway {
		t.Fatalf("status %d, err %v; want 502", code, err)
	}
	if ex, _ := storedExchange(t, g, dir, path); ex.GatewayError == "" || ex.RequestBody != "" {
		t.Fatalf("gateway_error %q, request body %q; want an error and no body", ex.GatewayError, ex.RequestBody)
	}
	id := sessionURLID(core.PrincipalLocal, "claude-code", session)

	// the session is still active here; once it is over, its state is how it ended
	var over ui.SessionsList
	jsonOf(t, dir, &over, "sessions")
	over.Items[0].Active = false
	var text bytes.Buffer
	if sessionsText(&text, over, &accountFlag{}); !strings.Contains(text.String(), "  failed  ") {
		t.Errorf("gateway sessions does not say failed: %s", text.String())
	}
	var sessions struct {
		Items []struct {
			Errors int `json:"errors"`
			Main   int `json:"main_errors"`
			List   struct {
				Kinds []struct {
					Kind  string `json:"kind"`
					Count int    `json:"count"`
				} `json:"look_kinds"`
			} `json:"list"`
		} `json:"items"`
	}
	jsonOf(t, dir, &sessions, "sessions")
	if len(sessions.Items) != 1 || sessions.Items[0].Errors != 1 || sessions.Items[0].Main != 1 ||
		len(sessions.Items[0].List.Kinds) != 1 || sessions.Items[0].List.Kinds[0].Kind != "failed_call" {
		t.Errorf("sessions --json = %+v, want one failed call", sessions.Items)
	}
	var turns struct {
		Items []struct {
			Counts struct {
				Calls  int `json:"calls"`
				Failed int `json:"failed"`
			} `json:"counts"`
		} `json:"items"`
	}
	jsonOf(t, dir, &turns, "turns", id)
	if len(turns.Items) != 1 || turns.Items[0].Counts.Calls != 1 || turns.Items[0].Counts.Failed != 1 {
		t.Errorf("turns --json = %+v, want one turn with the failed call", turns.Items)
	}
	var costs struct {
		Total struct {
			Total struct {
				Calls int `json:"calls"`
				Cost  struct {
					Errored int `json:"errored"`
				} `json:"cost"`
			} `json:"total"`
		} `json:"total"`
	}
	jsonOf(t, dir, &costs, "costs")
	if c := costs.Total.Total; c.Calls != 1 || c.Cost.Errored != 1 {
		t.Errorf("costs --json counts %d calls, %d failed; want 1 and 1", c.Calls, c.Cost.Errored)
	}
	if _, out, errs := readRunCmd(t, dir, "export", id); !strings.Contains(out, "errored 502 Bad Gateway") {
		t.Errorf("the export does not show the failed call: %s%s", out, errs)
	}
}

// jsonOf reads the answer of a command run with --json into v.
func jsonOf(t *testing.T, dir string, v any, args ...string) {
	t.Helper()
	code, out, errs := readRunCmd(t, dir, append(args, "--json")...)
	if code != exitOK {
		t.Fatalf("%v: exit %d: %s", args, code, errs)
	}
	var doc struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("%v: %v in %s", args, err, out)
	}
	raw := []byte(out)
	if len(doc.Data) > 0 {
		raw = doc.Data
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("%v: %v in %s", args, err, out)
	}
}
