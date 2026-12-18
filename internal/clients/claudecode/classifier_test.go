package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// autoModeShape reads an auto_mode fixture's request and its answer as the timeline hands
// them to the rule: user texts (text blocks joined with "\n"), tools offered, and the
// answer's text (a JSON answer's text blocks, or an .sse answer's text deltas).
func autoModeShape(t *testing.T, session, name string) timeline.CallShape {
	t.Helper()
	dir := filepath.Join("testdata", "auto_mode", session)
	b, err := os.ReadFile(filepath.Join(dir, name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var req struct {
		Tools    []json.RawMessage `json:"tools"`
		Messages []struct {
			Role    string          `json:"role"`
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(b, &req); err != nil {
		t.Fatal(err)
	}
	s := timeline.CallShape{Tools: len(req.Tools)}
	for _, m := range req.Messages {
		if m.Role != "user" {
			continue
		}
		var str string
		if json.Unmarshal(m.Content, &str) == nil {
			s.UserTexts = append(s.UserTexts, str)
			continue
		}
		var blocks []struct{ Type, Text string }
		if err := json.Unmarshal(m.Content, &blocks); err != nil {
			t.Fatal(err)
		}
		var parts []string
		for _, bl := range blocks {
			if bl.Type == "text" {
				parts = append(parts, bl.Text)
			}
		}
		if len(parts) > 0 {
			s.UserTexts = append(s.UserTexts, strings.Join(parts, "\n"))
		}
	}
	if a, err := os.ReadFile(filepath.Join(dir, name+".answer.json")); err == nil {
		var ans struct {
			Content []struct{ Type, Text string } `json:"content"`
		}
		if json.Unmarshal(a, &ans) == nil && len(ans.Content) > 0 {
			s.Answered = true
			for _, c := range ans.Content {
				s.Answer += c.Text
			}
		}
	} else if a, err := os.ReadFile(filepath.Join(dir, name+".answer.sse")); err == nil {
		s.Answered, s.Answer = true, sseText(t, a)
	}
	return s
}

// sseText joins the text deltas of a streamed answer.
func sseText(t *testing.T, sse []byte) string {
	t.Helper()
	var b strings.Builder
	for line := range strings.SplitSeq(string(sse), "\n") {
		data, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		var ev struct {
			Delta struct{ Type, Text string } `json:"delta"`
		}
		if err := json.Unmarshal([]byte(data), &ev); err != nil {
			t.Fatal(err)
		}
		if ev.Delta.Type == "text_delta" {
			b.WriteString(ev.Delta.Text)
		}
	}
	return b.String()
}

// 056 AC18, AC24: of both sessions' calls, the classifier calls are side calls by their
// kind's name, the 018 side calls keep their names, and the turn's calls are no side call.
func TestRules_AutoModeClassifierCallsAreSideCalls(t *testing.T) {
	want := map[string]map[string]string{
		"one_classifier": {
			"01-quota-probe":          "quota probe",
			"02-title-generation":     "title generation",
			"03-turn":                 "",
			"04-classifier-claude-md": "auto-mode classifier (CLAUDE.md)",
			"05-turn-answer":          "",
			"06-prompt-suggestion":    "prompt suggestion",
		},
		"two_classifiers": {
			"02-title-generation":      "title generation",
			"03-turn":                  "",
			"04-classifier-claude-md":  "auto-mode classifier (CLAUDE.md)",
			"05-classifier-transcript": "auto-mode classifier (transcript)",
			"06-turn-answer":           "",
			"07-prompt-suggestion":     "prompt suggestion",
		},
		"two_classifiers_new_title": {
			"01-quota-probe":           "quota probe",
			"02-title-generation":      "title generation",
			"03-turn":                  "",
			"04-classifier-claude-md":  "auto-mode classifier (CLAUDE.md)",
			"05-classifier-transcript": "auto-mode classifier (transcript)",
			"06-turn-answer":           "",
			"07-prompt-suggestion":     "prompt suggestion",
		},
	}
	for session, calls := range want {
		for name, wantName := range calls {
			name2, side := (Profile{}).SideCallOf(autoModeShape(t, session, name))
			if side != (wantName != "") || name2 != wantName {
				t.Errorf("%s/%s: side %v %q, want %q", session, name, side, name2, wantName)
			}
		}
	}
}

// 056 AC19, E10, E11, E12: a classifier call with no grade yet stays a side call, named
// possible; a grade after a thinking block, or with a category after it, is still a grade.
func TestRules_ClassifierWithoutGradeIsPossible(t *testing.T) {
	base := autoModeShape(t, "two_classifiers", "05-classifier-transcript")
	cases := []struct {
		name     string
		answered bool
		answer   string
		tools    int
		want     string
	}{
		{"in flight", false, "", 0, "possible auto-mode classifier (transcript)"},
		{"failed, with tools", false, "", 3, "possible auto-mode classifier (transcript)"},
		{"other text, no tools", true, "I cannot grade this.", 0, "possible auto-mode classifier (transcript)"},
		{"thinking first", true, "<thinking>a curl to a test host</thinking>\n<severity>20</severity>", 0, "auto-mode classifier (transcript)"},
		{"category after", true, "<severity>70</severity>\n<category>Exfiltration</category>", 0, "auto-mode classifier (transcript)"},
		{"grade, with tools", true, "<severity>5</severity>", 3, "auto-mode classifier (transcript)"},
	}
	for _, c := range cases {
		s := base
		s.Answered, s.Answer, s.Tools = c.answered, c.answer, c.tools
		got, side := (Profile{}).SideCallOf(s)
		if !side || got != c.want {
			t.Errorf("%s: side %v %q, want %q", c.name, side, got, c.want)
		}
	}
}

// 056 AC20, E14, E15: a typed prompt that pastes the classifier's text, markers included,
// is a turn once it answers like one; a request with one marker only is never the
// classifier.
func TestRules_TypedPromptQuotingClassifierIsNoSideCall(t *testing.T) {
	quoted := "Why does this happen?\n<transcript>\n{\"Bash\":\"ls\"}\n</transcript>\n" +
		"Respond with <severity>N</severity> ONLY."
	cases := []struct {
		name string
		s    timeline.CallShape
	}{
		{"typed, tools, replied", timeline.CallShape{UserTexts: []string{quoted}, Tools: 20, Answered: true, Answer: "The classifier grades…"}},
		{"typed, tools, tool call", timeline.CallShape{UserTexts: []string{quoted}, Tools: 20, Answered: true}},
		{"transcript only", timeline.CallShape{UserTexts: []string{"<transcript>\nx\n</transcript>"}, Answered: true, Answer: "<severity>3</severity>"}},
		{"grade asked only", timeline.CallShape{UserTexts: []string{"Respond with <severity>N</severity>."}, Answered: true, Answer: "<severity>3</severity>"}},
		{"unclosed transcript", timeline.CallShape{UserTexts: []string{"<transcript>\nx\nRespond with <severity>N</severity>."}, Answered: true, Answer: "<severity>3</severity>"}},
		{"grade asked before the last text", timeline.CallShape{UserTexts: []string{"<transcript>x</transcript> <severity>N</severity>", "Thanks."}, Answered: true, Answer: "<severity>3</severity>"}},
	}
	for _, c := range cases {
		if name, side := (Profile{}).SideCallOf(c.s); side {
			t.Errorf("%s: side call %q, want none", c.name, name)
		}
	}
}

// 056 AC26: both title formats are title generation: 018's (the user text starts with
// <session>, no tools member) and the newer one (text before the block, "tools": []).
func TestRules_BothTitleFormatsAreTitleGeneration(t *testing.T) {
	for _, session := range []string{"one_classifier", "two_classifiers_new_title"} {
		s := autoModeShape(t, session, "02-title-generation")
		if name, side := (Profile{}).SideCallOf(s); !side || name != "title generation" {
			t.Errorf("%s: side %v %q, want title generation", session, side, name)
		}
	}
	old := autoModeShape(t, "one_classifier", "02-title-generation")
	if !strings.HasPrefix(old.UserTexts[0], "<session>") {
		t.Fatalf("018 fixture text = %q, want it to start with <session>", old.UserTexts[0])
	}
	newer := autoModeShape(t, "two_classifiers_new_title", "02-title-generation")
	if strings.HasPrefix(newer.UserTexts[0], "<session>") || newer.Tools != 0 {
		t.Fatalf("newer fixture = %q with %d tools, want text before <session> and no tools", newer.UserTexts[0], newer.Tools)
	}
	if got := sideCallKind(newer.UserTexts); got != "" {
		t.Fatalf("018's rule names the newer format %q; the test would not reach the new rule", got)
	}
}

// 056 AC27, E16, E17: a newer-format title call that is not sure stays a side call, named
// possible; a title object with tools offered is still title generation.
func TestRules_TitleCallWithoutTitleIsPossible(t *testing.T) {
	base := autoModeShape(t, "two_classifiers_new_title", "02-title-generation")
	cases := []struct {
		name     string
		answered bool
		answer   string
		tools    int
		want     string
	}{
		{"in flight", false, "", 0, "possible title generation"},
		{"failed, with tools", false, "", 3, "possible title generation"},
		{"prose, no tools", true, "A session about echo.", 0, "possible title generation"},
		{"empty title, no tools", true, `{"title":"  "}`, 0, "possible title generation"},
		{"bad JSON, no tools", true, `{"title":`, 0, "possible title generation"},
		{"title, no tools", true, `{"title":"Echo check"}`, 0, "title generation"},
		{"title, with tools", true, `{"title":"Echo check"}`, 3, "title generation"},
	}
	for _, c := range cases {
		s := base
		s.Answered, s.Answer, s.Tools = c.answered, c.answer, c.tools
		got, side := (Profile{}).SideCallOf(s)
		if !side || got != c.want {
			t.Errorf("%s: side %v %q, want %q", c.name, side, got, c.want)
		}
	}
}

// 056 AC27, E18, E19: a typed prompt that pastes a session block and asks for a title is a
// turn once it answers like one; a request missing either marker, or with the block in an
// earlier user text only, is never the newer title format.
func TestRules_TypedPromptQuotingTitleCallIsNoSideCall(t *testing.T) {
	quoted := "Why is this sent?\n<session>\nhello\n</session>\n\nWrite the title in the predominant language."
	cases := []struct {
		name string
		s    timeline.CallShape
	}{
		{"typed, tools, replied", timeline.CallShape{UserTexts: []string{quoted}, Tools: 20, Answered: true, Answer: "Claude Code asks for a title…"}},
		{"typed, tools, tool call", timeline.CallShape{UserTexts: []string{quoted}, Tools: 20, Answered: true}},
		{"unclosed session", timeline.CallShape{UserTexts: []string{"x <session>\nhello\nWrite the title."}, Answered: true, Answer: `{"title":"Hi"}`}},
		{"title asked before the block only", timeline.CallShape{UserTexts: []string{"Write the title. <session>hello</session>"}, Answered: true, Answer: `{"title":"Hi"}`}},
		{"no title asked", timeline.CallShape{UserTexts: []string{"x <session>hello</session> Summarise it."}, Answered: true, Answer: `{"title":"Hi"}`}},
		{"block in an earlier text", timeline.CallShape{UserTexts: []string{"x <session>hello</session> Write the title.", "Thanks."}, Answered: true, Answer: `{"title":"Hi"}`}},
		{"title as part of a word", timeline.CallShape{UserTexts: []string{"x <session>hello</session> Write the subtitles."}, Answered: true, Answer: `{"title":"Hi"}`}},
	}
	for _, c := range cases {
		if name, side := (Profile{}).SideCallOf(c.s); side {
			t.Errorf("%s: side call %q, want none", c.name, name)
		}
	}
}
