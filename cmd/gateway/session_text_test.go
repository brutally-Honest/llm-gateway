package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/cost"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
	"github.com/brutally-honest/llm-gateway/internal/ui"
)

// hostileText holds a control character, a text direction override, a zero-width space and a
// line separator; shownHostile is what may reach a terminal of it.
const (
	hostileText  = "a\x1b[31m\u202eb\u200b\u2028c\td"
	shownHostile = "a [31m b  c d"
)

const textAt = "2026-07-06T10:00:00Z"

// shownAt is textAt as the text output shows it, in the local zone.
func shownAt(t *testing.T) string {
	t.Helper()
	v, err := time.Parse(time.RFC3339, textAt)
	if err != nil {
		t.Fatal(err)
	}
	return v.Local().Format("2006-01-02 15:04")
}

// words is text with every run of spaces as one, so a row reads without the table's padding.
func words(text string) string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		out = append(out, strings.Join(strings.Fields(l), " "))
	}
	return strings.Join(out, "\n")
}

func check(t *testing.T, got, want string) {
	t.Helper()
	if words(got) != words(want) {
		t.Errorf("text:\n%s\nwant:\n%s", words(got), words(want))
	}
	if strings.ContainsAny(got, "\x1b\u202e\u200b\u2028\t\r") {
		t.Errorf("a control or format character reached the output: %q", got)
	}
}

// 070 AC17: the sessions table: the page's counts and states, a hooks-only row with no
// cost, a row that cannot be read with no figure.
func TestSessionsText_Rows(t *testing.T) {
	row := func(id, extra, list string) string {
		return `{"id":"` + id + `","last_at":"` + textAt + `",` + extra + `"list":{` + list + `}}`
	}
	figures := `"prompts":3,"commands":7,"user_commands":1,"subagents":2`
	priced := `"usage":{"cost":{"usd":"1.25","priced":4}},`
	title, err := json.Marshal(hostileText)
	if err != nil {
		t.Fatal(err)
	}
	raw := `{"since":"` + textAt + `","total":9,"items":[` + strings.Join([]string{
		row("s-ended", priced+`"title":`+string(title)+`,`, figures),
		row("s-active", priced+`"title":"Now","active":true,"tool_states":{"failed":1},`, figures),
		row("s-tool", priced+`"title":"Tool","tool_states":{"failed":1},`, figures),
		row("s-error", `"usage":{"cost":{"usd":"0","no_price":1}},"title":"Error","main_errors":1,"side_errors":1,`, figures),
		row("s-hooks", priced+`"title":"Hooks","hooks_only":true,`, figures),
		row("s-pending", priced+`"title":"Hidden","active":true,`, figures),
	}, ",") + `]}`
	var list ui.SessionsList
	if err := json.Unmarshal([]byte(raw), &list); err != nil {
		t.Fatal(err)
	}
	list.Items[5].Pending = true
	var b bytes.Buffer
	sessionsText(&b, list, &accountFlag{})
	at := shownAt(t)
	check(t, b.String(), "Sessions since "+at+": 6 of 9\n\n"+
		"LAST ACTIVITY STATE PROMPTS COMMANDS ! COMMANDS SUBAGENTS COST ID TITLE\n"+
		at+" ended 3 7 1 2 $1.25 s-ended "+shownHostile+"\n"+
		at+" active 3 7 1 2 $1.25 s-active Now\n"+
		at+" failed 3 7 1 2 $1.25 s-tool Tool\n"+
		at+" failed 3 7 1 2 unknown s-error Error\n"+
		at+" hooks only 3 7 1 2 — s-hooks Hooks\n"+
		at+" unreadable — — — — — s-pending —\n")
}

// 070 AC17: the turns table.
func TestTurnsText_Rows(t *testing.T) {
	var b bytes.Buffer
	turnsText(&b, turnsDoc{Title: hostileText, Items: []turnRow{
		{N: 1, Title: hostileText, At: textAt, ClockMS: 125000, Counts: timeline.TurnCounts{Calls: 5, Tools: 4, Failed: 1}, Agents: []string{"x", "y"}},
		{N: 2, Kind: "command", Title: "! ls", At: textAt},
		{N: 3, Kind: "message", Title: "Hello", At: textAt, ClockMS: 4000, Counts: timeline.TurnCounts{Calls: 1}, Running: true},
	}})
	at := shownAt(t)
	check(t, b.String(), shownHostile+"\n\n"+
		"TURN STARTED KIND STATE TIME CALLS TOOLS FAILED SUBAGENTS TITLE\n"+
		"1 "+at+" prompt ended 2m 05s 5 4 1 2 "+shownHostile+"\n"+
		"2 "+at+" command ended 0.0s 0 0 0 0 ! ls\n"+
		"3 "+at+" message running 4.0s 1 0 0 0 Hello\n")
}

// 070 AC17: the agents table: the main agent's own figures and models, not the session's,
// and each nested sub-agent under its parent.
func TestAgentsText_Rows(t *testing.T) {
	totals := func(calls, tools, failed int, run int64, usd string) timeline.Totals {
		return timeline.Totals{Calls: calls, ToolCalls: tools, Failed: failed, RunMS: run,
			Tokens: timeline.TokenLine{Cost: cost.TotalJSON{USD: usd, Priced: calls}}}
	}
	agent := func(a timeline.Agent) agentRow { return agentRow{Agent: a} }
	one := []timeline.Run{{N: 1}}
	doc := agentsDoc{Title: hostileText,
		Split: &timeline.Split{Main: totals(6, 4, 1, 65000, "1.5"), Subagents: totals(3, 5, 5, 9000, "0.375"), Agents: 3},
		Items: []agentRow{
			agent(timeline.Agent{ID: "a1", Name: hostileText, Type: hostileText, Models: []string{"model-b"}, State: timeline.Mark{Word: "failed"},
				Totals: totals(2, 3, 2, 4000, "0.25"), Runs: []timeline.Run{{N: 1}, {N: 2}}}),
			agent(timeline.Agent{ID: "a2", Name: "Other", State: timeline.Mark{Word: "running"}, Guessed: true,
				Totals: totals(0, 0, 0, 3000, "0"), Runs: one}),
			agent(timeline.Agent{ID: "a3", Name: "Nested", Parent: "a1", Depth: 1, State: timeline.Mark{Word: "done"},
				Totals: totals(1, 2, 3, 2000, "0.125"), Runs: one}),
		}}
	var b bytes.Buffer
	agentsText(&b, doc, "ended", []string{"model-a", "model-c"})
	check(t, b.String(), shownHostile+"\n\n"+
		"AGENT TYPE MODEL RUNS CALLS TOOLS FAILED TIME COST STATE\n"+
		"Main agent - model-a, model-c - 6 4 1 1m 05s $1.50 ended\n"+
		shownHostile+" "+shownHostile+" model-b 2 2 3 2 4.0s $0.25 failed\n"+
		"↳ Nested - - 1 1 2 3 2.0s $0.13 done\n"+
		"Other - - 1 0 0 0 3.0s unknown running (guessed)\n")
	if !strings.Contains(b.String(), "\n  ↳ Nested") {
		t.Errorf("the nested sub-agent is not indented:\n%s", b.String())
	}
}

// 070 AC17: without --since the range is 7 days, --limit lists at most ui.MaxSessions, and
// the usage line says so.
func TestSessionsCommand_DefaultsAndCap(t *testing.T) {
	dir := t.TempDir()
	s, err := store.Open(dir, zap.NewNop())
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 7, 6, 10, 0, 0, 0, time.UTC)
	for i := range ui.MaxSessions + 1 {
		key := "s" + strings.Repeat("x", i%7) + time.Duration(i).String()
		rec := &store.HookRecord{PrincipalID: core.PrincipalLocal, Client: "claude-code", Seq: int64(i + 1),
			ReceivedAt: start.Add(time.Duration(i) * time.Second), Payload: []byte(`{"n":"` + key + `"}`),
			Event: core.HarnessEvent{Phase: core.PhasePrompt, SessionKey: key}}
		if err := s.SaveHook(t.Context(), rec); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (int, string) {
		var out, errOut bytes.Buffer
		code := sessionsCommand(t.Context(), deps{args: append([]string{"sessions"}, args...), stdout: &out, stderr: &errOut,
			stdin: noRead{t}, now: func() time.Time { return start.Add(72 * time.Hour) },
			lookupEnv: func(k string) (string, bool) {
				if k == "GATEWAY_CAPTURE_DIR" {
					return dir, true
				}
				return "", false
			}})
		return code, out.String()
	}
	var doc readDocument
	code, out := run("--json", "--limit", "100000")
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != exitOK {
		t.Fatalf("exit %d, %v", code, err)
	}
	y, m, day := start.Add(72 * time.Hour).Date()
	since := time.Date(y, m, day-6, 0, 0, 0, 0, time.UTC).Format(time.RFC3339Nano)
	if doc.Since != since || doc.Total != ui.MaxSessions+1 || len(doc.Items) != ui.MaxSessions {
		t.Errorf("since %s (want %s), %d rows of %d", doc.Since, since, len(doc.Items), doc.Total)
	}
	code, out = run("--json")
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != exitOK || len(doc.Items) != sessionsDefaultLimit {
		t.Errorf("default limit: exit %d, %d rows, %v", code, len(doc.Items), err)
	}
	want := "Usage: gateway sessions [--since 7d] [--limit N, up to 500] [--account <name>] [--source terminal|app] [--json] [--config <path>]\n"
	if code, out := run("--help"); code != exitOK || out != want {
		t.Errorf("help: exit %d, %q", code, out)
	}
}
