package export

import (
	"fmt"
	"slices"
	"strings"

	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// mainAgent is what the main agent is called.
const mainAgent = "Main agent"

// totalName names the table's last row.
const totalName = "**Total**"

// AgentTree is the sub-agents with each one's own sub-agents right after it, kept in the
// view's order otherwise. One whose parent is not listed stands with the main agent's.
func AgentTree(agents []timeline.Agent) []timeline.Agent {
	listed := map[string]bool{}
	for _, a := range agents {
		listed[a.ID] = true
	}
	children := map[string][]timeline.Agent{}
	for _, a := range agents {
		parent := a.Parent
		if !listed[parent] || parent == a.ID {
			parent = ""
		}
		children[parent] = append(children[parent], a)
	}
	out := make([]timeline.Agent, 0, len(agents))
	var walk func(parent string)
	walk = func(parent string) {
		for _, a := range children[parent] {
			out = append(out, a)
			walk(a.ID)
		}
	}
	walk("")
	return out
}

// MainModels is the models the main agent's turns used, in the order they were first used.
func MainModels(v timeline.View) []string {
	var models []string
	for _, t := range v.Turns {
		for _, m := range t.Models {
			if !slices.Contains(models, m) {
				models = append(models, m)
			}
		}
	}
	return models
}

// cell is code-span text made safe for a table cell: a pipe ends a cell even inside a code
// span, unless it is escaped. Text from esc is escaped already.
func cell(s string) string { return strings.ReplaceAll(s, "|", `\|`) }

func codeList(ss []string) string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = code(s)
	}
	return strings.Join(out, ", ")
}

// whoDidWhat writes the table of the main agent and every sub-agent, nothing for a session
// with none. The total row is the session's.
func whoDidWhat(b *strings.Builder, v timeline.View) {
	split := v.Overview.Split
	if split == nil || len(v.Agents) == 0 {
		return
	}
	b.WriteString("## Who did what\n\n")
	b.WriteString("| Agent | Type | Model | Runs | Calls | Tool calls | Failed | Running time | Cost | State |\n")
	b.WriteString("| --- | --- | --- | ---: | ---: | ---: | ---: | ---: | ---: | --- |\n")
	row := func(name, typ, models, runs string, t timeline.Totals, state string) {
		ran := Duration(t.RunMS)
		if name == totalName {
			ran = "" // the main agent's time already covers its waiting for sub-agents
		}
		fmt.Fprintf(b, "| %s | %s | %s | %s | %d | %d | %d | %s | %s | %s |\n", name, typ, models, runs,
			t.Calls, t.ToolCalls, t.Failed, ran, Cost(t.Tokens.Cost), state)
	}
	row(mainAgent, "", cell(codeList(MainModels(v))), "", split.Main, esc(v.Overview.Status.Word))
	runs := 0
	for _, a := range AgentTree(v.Agents) {
		name := cell(code(a.Name))
		if a.Depth > 0 {
			name = strings.Repeat("&nbsp;&nbsp;", min(a.Depth, maxIndent)) + "↳ " + name
		}
		runs += len(a.Runs)
		row(name, cell(code(a.Type)), cell(codeList(a.Models)), fmt.Sprint(len(a.Runs)), a.Totals, esc(a.State.Word))
	}
	m, s := split.Main, split.Subagents
	total := timeline.Totals{Calls: m.Calls + s.Calls, ToolCalls: m.ToolCalls + s.ToolCalls, Failed: m.Failed + s.Failed,
		Tokens: v.Overview.Tokens}
	row(totalName, "", "", fmt.Sprint(runs), total, "")
	b.WriteString("\n")
}

// maxIndent is the deepest indent of the table: rows below it stand at it, as on the page.
const maxIndent = 4

// subagents writes each sub-agent's runs and their steps, a nested one under the name of
// the agent that started it.
func subagents(b *strings.Builder, agents []timeline.Agent) {
	if len(agents) == 0 {
		return
	}
	b.WriteString("## Subagents\n\n")
	names := map[string]string{}
	for _, a := range agents {
		names[a.ID] = a.Name
	}
	for _, a := range AgentTree(agents) {
		fmt.Fprintf(b, "### %s\n\n", code(a.Name))
		by := mainAgent
		if n := names[a.Parent]; a.Parent != "" && n != "" {
			by = code(n)
		}
		meta := []string{"started by " + by}
		if a.Turn > 0 {
			meta = append(meta, fmt.Sprintf("in turn %d", a.Turn))
		}
		if a.Type != "" {
			meta = append(meta, "type "+code(a.Type))
		}
		if len(a.Models) > 0 {
			meta = append(meta, "model "+codeList(a.Models))
		}
		meta = append(meta, "state "+esc(a.State.Word), "running time "+Duration(a.Totals.RunMS))
		if a.Guessed {
			meta = append(meta, "guessed: its calls did not name the agent")
		}
		b.WriteString(strings.Join(meta, " | ") + "\n\n")
		for _, r := range a.Runs {
			kind := "its task"
			if r.Kind == timeline.RunMessage {
				kind = "a message to it"
			}
			fmt.Fprintf(b, "#### Run %d: %s\n\n", r.N, kind)
			when := []string{r.From}
			if r.Turn > 0 {
				when = append(when, fmt.Sprintf("turn %d", r.Turn))
			}
			when = append(when, "running time "+Duration(r.RunMS))
			b.WriteString(join(when...) + "\n\n")
			quote(b, r.Prompt)
			leftOut(b, "prompt", r.PromptOmitted)
			for _, s := range r.Steps {
				s.Agent = "" // the heading names it
				step(b, s, "")
			}
			if r.Answer != "" {
				b.WriteString("**Answer**\n\n")
				quote(b, r.Answer)
				leftOut(b, "answer", r.AnswerOmitted)
			}
		}
		if len(a.HookTools) > 0 {
			b.WriteString("Tools seen by hooks only:\n\n")
			for _, tl := range a.HookTools {
				toolLine(b, tl, "")
			}
			b.WriteString("\n")
		}
	}
}

// leftOut says how much of a run's prompt or answer the export does not show.
func leftOut(b *strings.Builder, what string, bytes int) {
	if bytes > 0 {
		fmt.Fprintf(b, "(the last %d bytes of this %s are not shown here; the stored request is complete)\n\n", bytes, what)
	}
}

// fence writes text as a code block under label, its fence longer than any run of backticks
// inside, so the text cannot close it. It writes nothing for empty text.
func fence(b *strings.Builder, label, text string) {
	if text == "" {
		return
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	f := strings.Repeat("`", max(3, longestRun(text, '`')+1))
	fmt.Fprintf(b, "%s:\n\n%s\n%s\n%s\n\n", label, f, strings.TrimRight(text, "\n"), f)
}

// userCommand writes a "!" command the user ran.
func userCommand(b *strings.Builder, c timeline.UserCommand) {
	fence(b, "You ran (`!`)", c.Text)
	fence(b, "Output", c.Stdout)
	fence(b, "Error output", c.Stderr)
	if c.Omitted > 0 {
		fmt.Fprintf(b, "(%d bytes of output are not shown here; the stored request is complete)\n\n", c.Omitted)
	}
	b.WriteString("Exit code and time: not reported.\n\n")
	if c.Waited {
		b.WriteString("It reached the agent together with what you typed next.\n\n")
	}
}
