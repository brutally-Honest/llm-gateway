package claudecode

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// autoModeShape reads an auto_mode fixture's request and its JSON answer as the timeline
// hands them to the rule: user texts (text blocks joined with "\n"), tools offered, and the
// answer's text. An .sse answer is not read: those calls are main or side calls the user
// texts already tell apart.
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
	}
	return s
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
			"03-turn":                  "",
			"04-classifier-claude-md":  "auto-mode classifier (CLAUDE.md)",
			"05-classifier-transcript": "auto-mode classifier (transcript)",
			"06-turn-answer":           "",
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
