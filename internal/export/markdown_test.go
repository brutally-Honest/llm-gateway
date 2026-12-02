package export_test

import (
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/cost"
	"github.com/brutally-honest/llm-gateway/internal/export"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

func i64(n int64) *int64 { return &n }

// sample is a small view with every part the export shows.
func sample() timeline.View {
	changed := timeline.EffectLine{Kind: "change", Path: "main.go", FullPath: "/w/main.go", Change: "modified", Added: 3, Removed: 1}
	conn := timeline.EffectLine{Kind: "net", Host: "example.com", Port: 443, Up: 10, Down: 20}
	return timeline.View{
		Overview: timeline.Overview{
			Title: "Fix the parser", Client: "some-client", Key: "sess-1", Turns: 1, Calls: 2,
			Models: []string{"model-a"}, From: "2026-10-11T05:59:00Z", To: "2026-10-11T06:00:00Z",
			Status: timeline.Mark{Glyph: "✓", Word: "done"},
			Tokens: timeline.TokenLine{Input: i64(100), Output: i64(50),
				Cost: cost.TotalJSON{USD: "0.0123", Priced: 2}},
		},
		Turns: []timeline.Turn{{
			N: 1, Prompt: "please fix\nthe parser", Answer: "Fixed it.",
			Steps: []timeline.Step{{N: 1, Did: "ran tools", Tools: []timeline.ToolLine{
				{ID: "t1", Name: "Edit", State: timeline.Mark{Word: "ok"}, Summary: "main.go", Effects: []timeline.EffectLine{changed}},
				{ID: "t2", Name: "Bash", State: timeline.Mark{Word: "failed"}, Summary: "go test ./...", FirstError: "exit 1"},
			}}},
		}},
		Files: timeline.FilesList{
			Changed: []timeline.FileItem{{Path: "main.go", FullPath: "/w/main.go", Added: 3, Removed: 1, Lines: true, Changes: []timeline.EffectLine{changed}}},
			Read:    []timeline.ReadItem{{Path: "go.mod", FullPath: "/w/go.mod", Count: 2}},
		},
		Commands: timeline.CommandsList{Items: []timeline.CommandItem{{ToolID: "t2", Summary: "go test ./...", State: timeline.Mark{Word: "failed"}}}},
		Sites:    timeline.SitesList{Items: []timeline.SiteItem{{Host: "example.com", Port: 443, Connections: 1, Up: 10, Down: 20, Conns: []timeline.EffectLine{conn}}}},
	}
}

func TestMarkdown_OpensWithSecretsWarning(t *testing.T) { // AC10
	out := export.Markdown(sample())
	head := out[:min(len(out), 600)]
	for _, want := range []string{"prompts", "replies", "tool output", "as sent", "secrets"} {
		if !strings.Contains(head, want) {
			t.Errorf("warning near the top lacks %q:\n%s", want, head)
		}
	}
	if i, j := strings.Index(out, "secrets"), strings.Index(out, "Fix the parser"); i < 0 || j < 0 || i > j {
		t.Errorf("warning must come before the title: secrets at %d, title at %d", i, j)
	}
}

func TestMarkdown_MatchesView(t *testing.T) { // AC7
	out := export.Markdown(sample())
	for _, want := range []string{
		"Fix the parser", "some-client", "sess-1", "model-a",
		"## Turn 1", "> please fix", "> the parser", "Fixed it.",
		"Edit", "Bash", "go test ./...", "exit 1",
		"main.go", "+3", "-1", "go.mod",
		"example.com:443",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("export lacks %q:\n%s", want, out)
		}
	}
}

func TestMarkdown_CostKnownAndUnknown(t *testing.T) {
	if out := export.Markdown(sample()); !strings.Contains(out, "$0.0123") {
		t.Errorf("priced cost missing:\n%s", out)
	}
	v := sample()
	v.Overview.Tokens.Cost = cost.TotalJSON{NoPrice: 2, NoPriceModels: []string{"model-a"}}
	out := export.Markdown(v)
	if !strings.Contains(out, "unknown") {
		t.Errorf("unpriced model must show cost unknown:\n%s", out)
	}
	if strings.Contains(out, "$0.00") {
		t.Errorf("unpriced model must not show a zero cost:\n%s", out)
	}
}

func TestMarkdown_EmptyView(t *testing.T) {
	out := export.Markdown(timeline.View{})
	if !strings.Contains(out, "secrets") {
		t.Errorf("empty view still opens with the warning:\n%s", out)
	}
}

func TestMarkdown_LoneCRDoesNotLeaveTheQuote(t *testing.T) {
	for _, nl := range []string{"\r", "\r\n", "\n"} {
		v := sample()
		v.Turns[0].Prompt = "ok" + nl + "# Owned"
		v.Turns[0].Answer = "fine" + nl + "# Owned too"
		out := export.Markdown(v)
		if strings.Contains(out, "\r") {
			t.Errorf("break %q: a raw CR is still in the output", nl)
		}
		for _, l := range strings.Split(out, "\n") {
			if strings.HasPrefix(l, "# Owned") {
				t.Errorf("break %q: a line left the quote: %q", nl, l)
			}
		}
		if !strings.Contains(out, "> # Owned\n") {
			t.Errorf("break %q: quoted line missing:\n%s", nl, out)
		}
	}
}

func TestMarkdown_HostileNamesStayInline(t *testing.T) {
	bad := "a\n# Owned `x` [y](http://evil)"
	v := sample()
	v.Overview.Title = bad
	v.Overview.Client, v.Overview.Key, v.Overview.Models = bad, bad, []string{bad}
	v.Files.Changed[0].FullPath = bad
	v.Files.Read[0].FullPath = bad
	v.Files.Searches = []timeline.SearchItem{{Name: bad, Summary: bad}}
	v.Turns[0].Steps[0].Tools[0].Name = bad
	v.Turns[0].Steps[0].Tools[0].Effects = []timeline.EffectLine{{Kind: "change", FullPath: bad}}
	v.Between = []timeline.Between{{After: 1, Title: bad, Effects: []timeline.EffectLine{{Kind: "change", Path: bad}}}}
	v.SideCalls = []timeline.SideCall{{Name: bad, Status: "ok"}}
	v.Sites.Items[0].Host = bad
	out := export.Markdown(v)
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(l, "# Owned") {
			t.Errorf("a name started a heading: %q", l)
		}
	}
	// the path is one code span whose fence is longer than its backtick runs
	if !strings.Contains(out, "``a # Owned `x` [y](http://evil)``") {
		t.Errorf("path not in a code span:\n%s", out)
	}
	// the title is plain text with its syntax escaped, on the heading line
	if !strings.Contains(out, "# a \\# Owned \\`x\\` \\[y\\]\\(http://evil\\)\n") {
		t.Errorf("title not escaped:\n%s", out)
	}
}

func TestMarkdown_CommandKeepsItsBackticks(t *testing.T) {
	for cmd, want := range map[string]string{
		"echo `date`":    "`` echo `date` ``",
		"`ls`":           "`` `ls` ``",
		"echo ``x`` `y`": "``` echo ``x`` `y` ```",
		"plain":          "`plain`",
		"two\nlines now": "`two lines now`",
	} {
		v := sample()
		v.Commands.Items[0].Summary = cmd
		out := export.Markdown(v)
		if !strings.Contains(out, "] "+want+"\n") {
			t.Errorf("command %q: want %s in\n%s", cmd, want, out)
		}
	}
}

func TestMarkdown_IncompleteNote(t *testing.T) {
	if out := export.MarkdownWith(sample(), true); !strings.Contains(out, "this export is incomplete") {
		t.Errorf("incomplete export has no note:\n%s", out)
	}
	if out := export.MarkdownWith(sample(), false); strings.Contains(out, "this export is incomplete") {
		t.Errorf("a whole export carries the note")
	}
}
