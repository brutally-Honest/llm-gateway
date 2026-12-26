package main

import (
	"bytes"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/clients/claudecode"
	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// statsNow is the clock of the tool and cost command tests.
var statsNow = time.Date(2026, 5, 10, 12, 0, 0, 0, time.UTC)

// statsStore is a store with a main and a subagent call and two tool runs of one session,
// all made up.
func statsStore(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := s.Close(); err != nil {
			t.Error(err)
		}
	}()
	at := statsNow.Add(-time.Hour)
	for i, agent := range []string{"", "a1b2c3"} {
		ex := &core.Exchange{RequestID: fmt.Sprintf("r%d", i), PrincipalID: core.PrincipalLocal, Protocol: "test",
			Client: claudecode.Name, SessionKey: "k", Auth: core.AuthAPIKey, Method: "POST", Path: "/v1/x",
			Status: 200, Start: at, End: at.Add(time.Second), RequestHeader: http.Header{}}
		if agent != "" {
			ex.RequestHeader.Set("x-claude-code-agent-id", agent)
		}
		if err := s.SaveExchange(t.Context(), ex); err != nil {
			t.Fatal(err)
		}
		evs := []core.StoredEvent{{Seq: 0, Kind: core.KindRequest, Payload: []byte(`{"model":"made-up-model"}`)},
			{Seq: 1, Kind: core.KindUsage, Payload: []byte(`{"input_tokens":5,"output_tokens":1}`)}}
		if err := s.SaveParse(t.Context(), ex.RequestID, core.PrincipalLocal, core.ParseOK, evs, nil); err != nil {
			t.Fatal(err)
		}
		took := 1500 * time.Millisecond
		for j, phase := range []core.HarnessPhase{core.PhasePreTool, core.PhasePostTool} {
			h := &store.HookRecord{PrincipalID: core.PrincipalLocal, Client: claudecode.Name, Seq: int64(2*i + j),
				ReceivedAt: at.Add(time.Duration(j) * time.Second), Payload: fmt.Appendf(nil, `{"n":%d}`, 2*i+j),
				Event: core.HarnessEvent{Phase: phase, SessionKey: "k", ToolCallID: fmt.Sprintf("t%d", i),
					ToolName: "Bash", AgentID: agent, Duration: &took}}
			if err := s.SaveHook(t.Context(), h); err != nil {
				t.Fatal(err)
			}
		}
	}
	return dir
}

func runRead(t *testing.T, cmd readCmd, dir string, args ...string) (int, string, string) {
	t.Helper()
	var out, errs bytes.Buffer
	code := cmd(t.Context(), deps{args: args, stdout: &out, stderr: &errs, stdin: noRead{t},
		now: func() time.Time { return statsNow },
		lookupEnv: func(k string) (string, bool) {
			if k == "GATEWAY_CAPTURE_DIR" {
				return dir, true
			}
			return "", false
		}})
	return code, out.String(), errs.String()
}

// sameAsAPI checks that a command's document is, byte for byte, the API's answer with
// format and version in front, so its field order is the API's too.
func sameAsAPI(t *testing.T, dir, format, doc, path string) {
	t.Helper()
	r, err := store.OpenReader(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	d := ui.ReadDeps(t.Context(), r, ui.ViewSettings{Rules: uiRules()})
	d.Addr = "127.0.0.1:7777"
	req := httptest.NewRequest(http.MethodGet, "http://"+d.Addr+path, nil)
	rec := httptest.NewRecorder()
	ui.Handler(d).ServeHTTP(rec, req)
	body, ok := strings.CutPrefix(rec.Body.String(), "{")
	if rec.Code != 200 || !ok {
		t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
	}
	if want := `{"format":"` + format + `","version":1,` + body; doc != want {
		t.Errorf("%s:\ncommand %s\nwant    %s", path, doc, want)
	}
}

// A stored name cannot move the cursor, reorder a line or start a new one.
func TestTermText(t *testing.T) {
	for in, want := range map[string]string{
		"Bash":                          "Bash",
		"a\x1b[2Jb\nc\td":               "a [2Jb c d",
		"a\u009bb\x7fc":                 "a b c",
		"a\u202eb\u200bc\u2066d\ufeffe": "a b c d e",
		"a\u2028b\u2029c":               "a b c",
		"modèle 模型":                     "modèle 模型",
	} {
		if got := termText(in); got != want {
			t.Errorf("termText(%q) = %q, want %q", in, got, want)
		}
	}
}

const statsSessionID = "WyJsb2NhbCIsImNsYXVkZS1jb2RlIiwiayJd" // ["local","claude-code","k"]

// 070 AC17: `gateway tools` says what the API says, for a range and for one session.
func TestTools_CommandMatchesAPI(t *testing.T) {
	dir := statsStore(t)
	since := time.Date(2026, 5, 4, 0, 0, 0, 0, time.UTC).Format(time.RFC3339)
	code, doc, errs := runRead(t, runTools, dir, "tools", "--since", since, "--json")
	if code != exitOK || !strings.Contains(doc, `"name":"Bash"`) {
		t.Fatalf("tools = %d %s %s", code, doc, errs)
	}
	sameAsAPI(t, dir, "llm-gateway.tools", doc, "/api/tools?since="+since)
	code, doc, errs = runRead(t, runTools, dir, "tools", "--session", statsSessionID, "--json")
	if code != exitOK || !strings.Contains(doc, `"Subagent a1b2"`) {
		t.Fatalf("session tools = %d %s %s", code, doc, errs)
	}
	sameAsAPI(t, dir, "llm-gateway.tools", doc, "/api/sessions/"+statsSessionID+"/tools")

	code, text, _ := runRead(t, runTools, dir, "tools", "--session", statsSessionID)
	if code != exitOK || !strings.Contains(text, "TOOL") || !strings.Contains(text, "1.5s") || !strings.Contains(text, "Main agent") {
		t.Errorf("text = %d %s", code, text)
	}
	if code, text, _ := runRead(t, runTools, dir, "tools"); code != exitOK || !strings.Contains(text, "Bash") {
		t.Errorf("default range = %d %s", code, text)
	}
}

// 070 AC17, E9: bad flags and unknown ids are one error document with a stable code.
func TestTools_CommandErrors(t *testing.T) {
	dir := statsStore(t)
	for _, c := range []struct {
		args []string
		code string
		exit int
	}{
		{[]string{"tools", "--since", "7d", "--session", statsSessionID}, readErrUsage, exitConfig},
		{[]string{"tools", "extra"}, readErrUsage, exitConfig},
		{[]string{"tools", "--since", "soon"}, readErrUsage, exitConfig},
		{[]string{"tools", "--session", "nope"}, readErrNoSession, exitRuntime},
		{[]string{"tools", "--session", ""}, readErrNoSession, exitRuntime},
	} {
		code, doc, _ := runRead(t, runTools, dir, append(c.args, "--json")...)
		if code != c.exit || !strings.Contains(doc, `"code":"`+c.code+`"`) {
			t.Errorf("%q = %d %s, want %d %s", c.args, code, doc, c.exit, c.code)
		}
	}
}
