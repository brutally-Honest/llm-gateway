package ui

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// agentHeaderTest is the header splitRules reads an agent id from.
const agentHeaderTest = "X-Test-Agent"

// splitRules is testRules with what the tool stats and the cost split ask a client for.
type splitRules struct{ testRules }

func (splitRules) IsAgentTool(n string) bool { return n == "spawn" }

func (splitRules) CallAgent(h http.Header) core.CallAgent {
	return core.CallAgent{ID: h.Get(agentHeaderTest)}
}

func (splitRules) SummarizeTool(name string, _ []byte, _ string) core.ToolSummary {
	kinds := map[string]core.ToolKind{"sh": core.ToolCommand, "grep": core.ToolSearch}
	if k, ok := kinds[name]; ok {
		return core.ToolSummary{Kind: k}
	}
	return core.ToolSummary{Kind: core.ToolOther}
}

func splitEnv(t *testing.T) *digestEnv {
	return newDigestEnv(t, map[string]ClientRules{"cc": splitRules{}})
}

// agentCall stores a model call of session key sent by agent ("" is the main agent), with a
// usage event of in input tokens (none when in is 0) and the events extra.
func (e *digestEnv) agentCall(id, key, agent, model string, at, in int, extra ...core.StoredEvent) {
	e.t.Helper()
	e.agentCallWith(id, key, agent, model, at, in, nil, extra...)
}

// agentCallWith is agentCall with the texts that extra's events refer to.
func (e *digestEnv) agentCallWith(id, key, agent, model string, at, in int, texts []string, extra ...core.StoredEvent) {
	e.t.Helper()
	ex := &core.Exchange{
		RequestID: id, PrincipalID: core.PrincipalLocal, Protocol: "test", Client: "cc",
		Auth: core.AuthAPIKey, Method: "POST", Path: "/v1/x", Status: 200, SessionKey: key,
		Start: baseTime.Add(time.Duration(at) * time.Second), RequestHeader: http.Header{},
	}
	if agent != "" {
		ex.RequestHeader.Set(agentHeaderTest, agent)
	}
	ex.End = ex.Start.Add(time.Second)
	if err := e.s.SaveExchange(e.t.Context(), ex); err != nil {
		e.t.Fatal(err)
	}
	evs := []core.StoredEvent{{Kind: core.KindRequest, Payload: fmt.Appendf(nil, `{"model":%q}`, model)},
		{Kind: core.KindMessage, ContentHash: sha("message of " + id), Payload: []byte(`{"role":"user","blocks":[]}`)}}
	if in != 0 {
		evs = append(evs, core.StoredEvent{Kind: core.KindUsage,
			Payload: fmt.Appendf(nil, `{"input_tokens":%d,"output_tokens":1}`, in)})
	}
	evs = append(evs, extra...)
	for i := range evs {
		evs[i].Seq = i
	}
	contents := []core.Content{{Hash: sha("message of " + id), Bytes: []byte("{}")}}
	for _, s := range texts {
		contents = append(contents, core.Content{Hash: sha(s), Bytes: []byte(s)})
	}
	if err := e.s.SaveParse(e.t.Context(), id, core.PrincipalLocal, core.ParseOK, evs, contents); err != nil {
		e.t.Fatal(err)
	}
}

func (e *digestEnv) toolsAt(path string, into any) {
	e.t.Helper()
	rec := e.get(path)
	if rec.Code != 200 {
		e.t.Fatalf("%s = %d %s", path, rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
		e.t.Fatal(err)
	}
}

// stats writes a list of stats as words, one tool each, so a test can compare them.
func stats(items []ToolStat) []string {
	num := func(v *int64) string {
		if v == nil {
			return "-"
		}
		return fmt.Sprint(*v)
	}
	out := []string{}
	for _, s := range items {
		out = append(out, fmt.Sprintf("%s %s calls=%d failed=%d timed=%d approx=%d median=%s longest=%s total=%s",
			s.Name, s.Kind, s.Calls, s.Failed, s.Timed, s.Approx, num(s.MedianMS), num(s.LongestMS), num(s.TotalMS)))
	}
	return out
}

func toolEvent(phase core.HarnessPhase, id, name, agent string) core.HarnessEvent {
	return core.HarnessEvent{Phase: phase, ToolCallID: id, ToolName: name, AgentID: agent}
}

func timed(ev core.HarnessEvent, ms int) core.HarnessEvent {
	d := time.Duration(ms) * time.Millisecond
	ev.Duration = &d
	return ev
}

// seedTools is a session k with hooks (a duplicate delivery, a reported time, a gap, a
// failure, the agent tool, a subagent), and a session quiet with calls and no hooks.
func seedTools(e *digestEnv) {
	e.hook("k", toolEvent(core.PhasePreTool, "t1", "sh", ""), 10)
	e.hook("k", timed(toolEvent(core.PhasePostTool, "t1", "sh", ""), 3000), 20)
	e.hook("k", timed(toolEvent(core.PhasePostTool, "t1", "sh", ""), 3000), 20) // delivered twice
	e.hook("k", toolEvent(core.PhasePreTool, "t1", "sh", ""), 21)
	e.hook("k", toolEvent(core.PhasePreTool, "t2", "sh", "a1b2c3"), 30)
	e.hook("k", timed(toolEvent(core.PhasePostToolFailed, "t2", "sh", "a1b2c3"), 160000), 31)
	e.hook("k", toolEvent(core.PhasePreTool, "t3", "grep", "a1b2c3"), 40)
	e.hook("k", toolEvent(core.PhasePostTool, "t3", "grep", "a1b2c3"), 42) // no time: the gap
	e.hook("k", toolEvent(core.PhasePreTool, "t4", "spawn", ""), 50)
	e.hook("k", timed(toolEvent(core.PhasePostTool, "t4", "spawn", ""), 9000), 59)
	e.hook("k", toolEvent(core.PhasePreTool, "t5", "sh", ""), 60) // still running
	e.hook("k", core.HarnessEvent{Phase: core.PhaseNotice}, 61)
	e.agentCall("c1", "k", "", "m1", 5, 1)
	e.agentCall("q1", "quiet", "", "m1", 6, 1)
}

// 070 AC15: calls, failed, median, longest and total; none for the agent tool; a duplicate
// delivery counts once; the hook's own time wins over the gap between hooks; and the sessions
// without hooks are counted.
func TestTools_Range(t *testing.T) {
	e := splitEnv(t)
	seedTools(e)
	var p ToolsPage
	e.toolsAt("/api/tools?since="+sinceAt(0), &p)
	want := []string{
		"sh command calls=3 failed=1 timed=2 approx=0 median=81500 longest=160000 total=163000",
		"grep search calls=1 failed=0 timed=1 approx=1 median=2000 longest=2000 total=2000",
		"spawn agent calls=1 failed=0 timed=0 approx=0 median=- longest=- total=-",
	}
	if got := stats(p.Items); !slices.Equal(got, want) {
		t.Errorf("items = %q, want %q", got, want)
	}
	if p.Sessions != 2 || p.SessionsWithoutHooks != 1 || p.Since != baseTime.UTC().Format(time.RFC3339) {
		t.Errorf("page = %+v", p)
	}
	e.toolsAt("/api/tools?since="+sinceAt(1000), &p)
	rec := e.get("/api/tools?since=" + sinceAt(1000))
	if !strings.Contains(rec.Body.String(), `"sessions":0,"sessions_without_hooks":0,"items":[]`) {
		t.Errorf("empty range = %s", rec.Body)
	}
	if rec := e.get("/api/tools?since=yesterday"); rec.Code != 400 {
		t.Errorf("bad since = %d", rec.Code)
	}
}

// 070 AC15: a session's stats are split by agent, the main agent first, and add up.
func TestTools_SessionSplitByAgent(t *testing.T) {
	e := splitEnv(t)
	seedTools(e)
	var p SessionToolsPage
	e.toolsAt("/api/sessions/"+sid()+"/tools", &p)
	if !p.HasHooks || p.SessionID != sid() || len(p.Agents) != 2 {
		t.Fatalf("page = %+v", p)
	}
	if a := p.Agents[0]; a.ID != "" || a.Name != "Main agent" || !slices.Equal(stats(a.Items), []string{
		"sh command calls=2 failed=0 timed=1 approx=0 median=3000 longest=3000 total=3000",
		"spawn agent calls=1 failed=0 timed=0 approx=0 median=- longest=- total=-",
	}) {
		t.Errorf("main = %v %q", a.Name, stats(a.Items))
	}
	if a := p.Agents[1]; a.ID != "a1b2c3" || a.Name != "Subagent a1b2" || len(a.Items) != 2 || a.Items[1].Failed != 1 {
		t.Errorf("subagent = %+v %q", a, stats(a.Items))
	}
	for _, item := range p.Items {
		sum := 0
		for _, a := range p.Agents {
			for _, s := range a.Items {
				if s.Name == item.Name {
					sum += s.Calls
				}
			}
		}
		if sum != item.Calls {
			t.Errorf("%s: agents give %d calls, session %d", item.Name, sum, item.Calls)
		}
	}
	if rec := e.get("/api/sessions/nope/tools"); rec.Code != 404 {
		t.Errorf("unknown session = %d", rec.Code)
	}
}

// 070 AC15: a session without hooks lists the tool calls its exchanges hold, each once
// however often it was sent again, with no times.
func TestTools_SessionWithoutHooks(t *testing.T) {
	e := splitEnv(t)
	call := func(id, name string) core.StoredEvent {
		return core.StoredEvent{Kind: core.KindToolCall, ToolCallID: id, Payload: fmt.Appendf(nil, `{"name":%q}`, name)}
	}
	result := func(id string, failed bool) core.StoredEvent {
		return core.StoredEvent{Kind: core.KindToolResult, ToolCallID: id, Payload: fmt.Appendf(nil, `{"is_error":%t}`, failed)}
	}
	e.agentCall("c1", "k", "", "m1", 1, 1, call("t1", "sh"))
	e.agentCall("c2", "k", "", "m1", 2, 1, call("t1", "sh"), result("t1", true))
	e.agentCall("c3", "k", "z9", "m1", 3, 1, call("t2", "grep"))
	e.agentCall("c4", "k", "z9", "m1", 4, 1, call("t2", "grep"), result("t2", false))
	var p SessionToolsPage
	e.toolsAt("/api/sessions/"+sid()+"/tools", &p)
	if p.HasHooks || !slices.Equal(stats(p.Items), []string{
		"grep search calls=1 failed=0 timed=0 approx=0 median=- longest=- total=-",
		"sh command calls=1 failed=1 timed=0 approx=0 median=- longest=- total=-",
	}) {
		t.Errorf("page = %+v %q", p, stats(p.Items))
	}
	if len(p.Agents) != 2 || p.Agents[1].ID != "z9" || p.Agents[1].Name != "Subagent z9" || len(p.Agents[0].Items) != 1 {
		t.Errorf("agents = %+v", p.Agents)
	}
}

// 070 AC15: a session whose hooks all came before the range has hooks.
func TestTools_HooksBeforeTheRangeStillCount(t *testing.T) {
	e := splitEnv(t)
	e.hook("k", toolEvent(core.PhasePreTool, "t1", "sh", ""), 1)
	e.agentCall("c1", "k", "", "m1", 20, 1)
	e.agentCall("q1", "quiet", "", "m1", 21, 1)
	var p ToolsPage
	e.toolsAt("/api/tools?since="+sinceAt(10), &p)
	if p.Sessions != 2 || p.SessionsWithoutHooks != 1 || len(p.Items) != 0 {
		t.Errorf("page = %+v", p)
	}
}

// 070 AC1: a tool call sent again belongs to the first exchange that holds it, also when a
// later copy stands earlier among its exchange's events.
func TestTools_ResentCallKeepsItsFirstAgent(t *testing.T) {
	e := splitEnv(t)
	call := core.StoredEvent{Kind: core.KindToolCall, ToolCallID: "t1", Payload: []byte(`{"name":"sh"}`)}
	filler := core.StoredEvent{Kind: core.KindError, Payload: []byte(`{}`)}
	e.agentCall("c1", "k", "z9", "m1", 1, 1, filler, filler, filler, call) // at seq 6
	e.agentCall("c2", "k", "", "m1", 2, 0, filler, call)                   // at seq 3
	var p SessionToolsPage
	e.toolsAt("/api/sessions/"+sid()+"/tools", &p)
	if len(p.Agents) != 2 || p.Agents[1].ID != "z9" || len(p.Agents[0].Items) != 0 {
		t.Errorf("agents = %+v", p.Agents)
	}
}

// 070 E8: a session a cleanup has marked is in neither the stats nor the counts.
func TestTools_HidesMarkedSessions(t *testing.T) {
	e := splitEnv(t)
	seedTools(e)
	execOnStore(t, e.dir, `INSERT INTO prune_marks (principal_id, client, session_key, cutoff) VALUES ('local', 'cc', 'k', 9000000000000000000)`)
	var p ToolsPage
	e.toolsAt("/api/tools?since="+sinceAt(0), &p)
	if len(p.Items) != 0 || p.Sessions != 1 || p.SessionsWithoutHooks != 1 {
		t.Errorf("page = %+v", p)
	}
	if rec := e.get("/api/sessions/" + sid() + "/tools"); rec.Code != 404 {
		t.Errorf("marked session = %d %s", rec.Code, rec.Body)
	}
}

// execOnStore runs one statement on the store in dir, beside the gateway's writer.
func execOnStore(t *testing.T, dir, query string) {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(dir, store.DBName)+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.ExecContext(t.Context(), query); err != nil {
		t.Fatal(err)
	}
}
