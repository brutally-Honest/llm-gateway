package export_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/cost"
	"github.com/brutally-honest/llm-gateway/internal/export"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// agentsSample is sample with sub-agents, one nested, "!" commands, a separate session's
// message and failures. The nested sub-agent is listed before one that is not its parent,
// names are hostile, and every agent's figures differ.
func agentsSample() timeline.View {
	totals := func(calls, tools, failed int, run int64, usd string) timeline.Totals {
		return timeline.Totals{Calls: calls, ToolCalls: tools, Failed: failed, RunMS: run,
			Tokens: timeline.TokenLine{Cost: cost.TotalJSON{USD: usd, Priced: calls}}}
	}
	done := timeline.Mark{Glyph: "✓", Word: "done"}
	v := sample()
	v.Overview.UserCommands = 2
	v.Overview.Split = &timeline.Split{Main: totals(6, 4, 1, 65000, "1.5"), Subagents: totals(3, 5, 5, 9000, "0.375"), Agents: 3}
	v.Overview.Tokens.Cost = cost.TotalJSON{USD: "1.875", Priced: 9}
	v.Turns[0].Models = []string{"model-a"}
	v.Turns[0].Steps[0].Reads = []timeline.Read{{Kind: timeline.ReadReport, Agent: "a1", Name: "x", Text: "Read the report from <x>"}}
	v.Turns[0].Steps[0].Tools[0].Spawned = &timeline.Spawned{Name: "Map | routes", State: done, Calls: 2}
	v.Turns = append(v.Turns,
		timeline.Turn{N: 2, Kind: timeline.TurnCommand, Prompt: "cat notes",
			Command: &timeline.UserCommand{Text: "cat notes", Stdout: "```\n# not a heading\n````\n", Stderr: "boom\rbang", Omitted: 33, Waited: true}},
		timeline.Turn{N: 3, Kind: timeline.TurnMessage, Prompt: "<!-- hidden\n  <b>\n> <!-- deeper\n- <!-- listed\na <b> stays"})
	v.SideCalls = []timeline.SideCall{{N: 9, Name: "progress label", At: "2026-10-11T06:00:00Z", Status: "ok", Agent: "Run tests"}}
	v.Commands.Yours = []timeline.YourCommand{{Turn: 2, Text: "cat notes"}}
	run := func(n int, kind, prompt string) timeline.Run {
		return timeline.Run{N: n, Kind: kind, Turn: 1, RunMS: 4000, Prompt: prompt, Answer: "Done by " + prompt,
			Steps: []timeline.Step{{N: 7, Did: "wrote", Agent: "label"}}}
	}
	first := run(1, timeline.RunTask, "first")
	first.PromptOmitted, first.AnswerOmitted = 11, 22
	v.Agents = []timeline.Agent{
		{ID: "a1", Name: "Map | routes", Type: "Explore", Models: []string{"model-b"}, State: done, Turn: 1,
			Totals: totals(2, 3, 2, 4000, "0.25"), Runs: []timeline.Run{first, run(2, timeline.RunMessage, "second")},
			HookTools: []timeline.ToolLine{{Name: "Glob", State: timeline.Mark{Word: "ok"}, Summary: "*.go"}}},
		{ID: "a2", Name: "Run tests", State: done, Guessed: true, Totals: totals(0, 0, 0, 3000, "0"),
			Runs: []timeline.Run{run(1, timeline.RunTask, "tests")}},
		{ID: "a3", Name: "Check docs", Parent: "a1", Depth: 1, State: done, Totals: totals(1, 2, 3, 2000, "0.125"),
			Runs: []timeline.Run{run(1, timeline.RunTask, "docs")}},
	}
	return v
}

// 070: the Markdown export says who did what, main first and each nested sub-agent under its
// parent, with a total that is the session's and names no running time.
func TestMarkdown_WhoDidWhat(t *testing.T) {
	md := export.Markdown(agentsSample())
	table := md[strings.Index(md, "## Who did what"):strings.Index(md, "## Turn 1")]
	want := `## Who did what

| Agent | Type | Model | Runs | Calls | Tool calls | Failed | Running time | Cost | State |
| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | --- |
| Main agent |  | ` + "`model-a`" + ` |  | 6 | 4 | 1 | 1m 05s | $1.50 | done |
| ` + "`Map \\| routes`" + ` | ` + "`Explore` | `model-b`" + ` | 2 | 2 | 3 | 2 | 4.0s | $0.25 | done |
| &nbsp;&nbsp;↳ ` + "`Check docs`" + ` |  |  | 1 | 1 | 2 | 3 | 2.0s | $0.13 | done |
| ` + "`Run tests`" + ` |  |  | 1 | 0 | 0 | 0 | 3.0s | unknown | done |
| **Total** |  |  | 4 | 9 | 9 | 6 |  | $1.88 |  |

`
	if table != want {
		t.Errorf("table:\n%s\nwant:\n%s", table, want)
	}
}

// 070: "!" commands, report lines, side calls and the sub-agents' runs are written; output
// cannot close its fence and quoted text cannot open an HTML block.
func TestMarkdown_CommandsReportsAndSubagents(t *testing.T) {
	md := export.Markdown(agentsSample())
	for _, part := range []string{
		"- Commands you ran (`!`): 2\n",
		"  - Read the report from \\<x\\>\n",
		"    - Started subagent `Map | routes` (done), 2 calls\n",
		"You ran (`!`):\n\n```\ncat notes\n```\n\n",
		"Output:\n\n`````\n```\n# not a heading\n````\n`````\n\n",
		"Error output:\n\n```\nboom\nbang\n```\n\n",
		"(33 bytes of output are not shown here; the stored request is complete)\n\nExit code and time: not reported.\n\nIt reached the agent together with what you typed next.\n\n",
		"a message from a separate session\n\n> \\<!-- hidden\n>   \\<b>\n> > \\<!-- deeper\n> - \\<!-- listed\n> a <b> stays\n",
		"- 2026-10-11T06:00:00Z: `progress label` (ok) for `Run tests`\n",
		"## Subagents\n\n### `Map | routes`\n\nstarted by Main agent | in turn 1 | type `Explore` | model `model-b` | state done",
		"> first\n\n(the last 11 bytes of this prompt are not shown here; the stored request is complete)\n\n",
		"> Done by first\n\n(the last 22 bytes of this answer are not shown here; the stored request is complete)\n\n",
		"#### Run 2: a message to it\n\nturn 1 | running time 4.0s\n\n> second\n\n- Call 7: wrote\n",
		"> Done by second\n\nTools seen by hooks only:\n\n- Tool `Glob` [ok]: \\*.go\n",
		"running time 3.0s | guessed: its calls did not name the agent\n",
		"### `Check docs`\n\nstarted by `Map | routes`",
		"## Commands\n\nYou ran:\n\n- turn 2: `cat notes`\n\nThe agents ran:\n\n- [failed] `go test ./...`\n",
	} {
		if !strings.Contains(md, part) {
			t.Errorf("missing %q in:\n%s", part, md)
		}
	}
	if strings.Contains(md, "> cat notes") {
		t.Error("the command is quoted again as a prompt")
	}
	if strings.Index(md, "### `Check docs`") > strings.Index(md, "### `Run tests`") {
		t.Error("the nested sub-agent is not right after its parent")
	}
}

// 070: a session with no sub-agents has no table and no part for them.
// The table's indent stops at the page's deepest level: with one step a level, a long chain of
// nested sub-agents would make the file grow with the square of its length.
func TestMarkdown_DeepNestingKeepsItsIndent(t *testing.T) {
	v := timeline.View{Overview: timeline.Overview{Split: &timeline.Split{Agents: 9}}}
	for i := range 9 {
		a := timeline.Agent{ID: fmt.Sprint("a", i), Name: fmt.Sprint("Level ", i), Depth: i}
		if i > 0 {
			a.Parent = fmt.Sprint("a", i-1)
		}
		v.Agents = append(v.Agents, a)
	}
	md := export.Markdown(v)
	four := strings.Repeat("&nbsp;&nbsp;", 4) + "↳ "
	for _, want := range []string{"| " + four + "`Level 4`", "| " + four + "`Level 8`", "| " + strings.Repeat("&nbsp;&nbsp;", 3) + "↳ `Level 3`"} {
		if !strings.Contains(md, want) {
			t.Errorf("no %q in\n%s", want, md)
		}
	}
}

func TestMarkdown_NoSubagentsNoTable(t *testing.T) {
	if md := export.Markdown(sample()); strings.Contains(md, "Who did what") || strings.Contains(md, "## Subagents") {
		t.Errorf("unexpected sub-agent parts:\n%s", md)
	}
}

// 070: times and costs read as on the session page (fmt.js dur, cost.js totalCost).
func TestDurationAndCost(t *testing.T) {
	for ms, want := range map[int64]string{400: "0.4s", 32000: "32s", 125000: "2m 05s", 3_780_000: "1h 03m"} {
		if got := export.Duration(ms); got != want {
			t.Errorf("Duration(%d) = %q, want %q", ms, got, want)
		}
	}
	for _, c := range []struct {
		t    cost.TotalJSON
		want string
	}{
		{cost.TotalJSON{USD: "1234.5", Priced: 1}, "$1,234.50"},
		{cost.TotalJSON{USD: "0.0001", Priced: 1}, "< $0.01"},
		{cost.TotalJSON{USD: "0.125", Priced: 1, Partial: true}, "≥ $0.13"},
		{cost.TotalJSON{USD: "0.0001", Priced: 1, NoPrice: 2, Partial: true}, "< $0.01"},
		{cost.TotalJSON{USD: "0", NoPrice: 2, Partial: true}, "unknown"},
		{cost.TotalJSON{USD: "0"}, "unknown"},
		{cost.TotalJSON{USD: "0", Priced: 1}, "$0.00"},
	} {
		if got := export.Cost(c.t); got != c.want {
			t.Errorf("Cost(%+v) = %q, want %q", c.t, got, c.want)
		}
	}
}
