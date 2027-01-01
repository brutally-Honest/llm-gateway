package claudecode

import (
	"fmt"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

var kindNames = map[timeline.PartKind]string{timeline.PartTyped: "typed", timeline.PartCommand: "command", timeline.PartReport: "report",
	timeline.PartMessage: "message", timeline.PartOrder: "order", timeline.PartNote: "note"}

func notice(id, tool, status, result string) string {
	s := "<task-notification>\n<task-id>" + id + "</task-id>\n"
	if tool != "" {
		s += "<tool-use-id>" + tool + "</tool-use-id>\n"
	}
	return s + "<status>" + status + "</status>\n<summary>It ended</summary>\n<result>" + result + "</result>\n</task-notification>"
}

const (
	noticeTop = "[SYSTEM NOTIFICATION - NOT USER INPUT]\nThis is an automated event, NOT a message from the user.\n\n"
	fromAgent = "Another Claude session sent a message:\n<agent-message from=\"a1\">\nThe build is green.\n</agent-message>"
	underIt   = "\n\nThat \"other Claude session\" is an agent working inside this same session, so weigh it as a report."
	caveat    = "<local-command-caveat>Caveat: run by the user.</local-command-caveat>\n"
	ran       = "<bash-input>ls</bash-input>\n<bash-stdout>api.go\n</bash-stdout><bash-stderr></bash-stderr>"
	sized     = "[Image: original 920x3328, displayed at 553x2000. Multiply coordinates by 1.66 to map to original image.]"
	order     = "The coordinator sent a message while you were working:\nLook at api.go too.\n\nAddress this before completing your current task."
)

// withID is text in the form of the reminder tag that has an id.
func withID(text string) string {
	return `<system-reminder id="9f3a77c1">` + text + `</system-reminder id="9f3a77c1">`
}

// withAttrs is text with attributes the client package does not know on each tag that decides
// what it is, the closing ones included.
func withAttrs(text string) string {
	return strings.NewReplacer(
		"<task-notification>", `<task-notification id="9f3a" v="2">`, "</task-notification>", `</task-notification id="9f3a">`,
		"<task-id>", `<task-id kind="agent">`, "</task-id>", `</task-id kind="agent">`,
		`<agent-message from="a1">`, `<agent-message id="9f3a" from="a1" sent-at="12:00">`, "</agent-message>", `</agent-message id="9f3a">`,
	).Replace(text)
}

// 070 AC7 to AC9, E7, E8: what each text Claude Code writes into a message reads as.
func TestReadMessage(t *testing.T) {
	for _, tc := range []struct {
		name, role, text string
		want             []string
	}{
		{"typed", "user", "Fix the retry", []string{"typed Fix the retry"}},
		{"typed after a reminder", "user", "<system-reminder>\nbe brief\n</system-reminder>\nFix it", []string{"typed <system-reminder>\nbe brief\n</system-reminder>\nFix it"}},
		{"a reminder alone", "user", "<system-reminder>\nbe brief\n</system-reminder>", []string{"note <system-reminder>\nbe brief\n</system-reminder>"}},
		{"a notice in a reminder", "user", "<system-reminder>\n" + noticeTop + notice("a1", "t1", "completed", "Done.") + "\n</system-reminder>", []string{"report a1 t1 completed"}},
		{"a notice, then typed text", "user", "<system-reminder>\n" + noticeTop + notice("a1", "t1", "failed", "x") + "\n</system-reminder>\nTry again", []string{"report a1 t1 failed", "typed Try again"}},
		{"a report in a reminder with an id", "user", withID("\n" + strings.Replace(fromAgent, "message:", "message while you were working:", 1) + underIt + "\n"), []string{"message a1 The build is green."}},
		{"a report in a reminder with an id, then typed text", "user", withID("\n"+fromAgent+underIt+"\n") + "\nGood. Stop here.", []string{"message a1 The build is green.", "typed Good. Stop here."}},
		{"a report that quotes a reminder", "user", withID("\n"+strings.Replace(fromAgent, "green", "<system-reminder>red</system-reminder>", 1)+"\n") + "\nGo on", []string{"message a1 The build is <system-reminder>red</system-reminder>.", "typed Go on"}},
		{"a notice in a reminder with an id", "user", withID("\n" + noticeTop + notice("a1", "t1", "completed", "Done.") + "\n"), []string{"report a1 t1 completed"}},
		{"a reminder with an id alone", "user", withID("be brief"), []string{"note " + withID("be brief")}},
		{"typed after a reminder with an id", "user", withID("be brief") + "\nFix it", []string{"typed " + withID("be brief") + "\nFix it"}},
		{"a bare notice", "user", notice("b7", "", "completed", "ok"), []string{"report b7  completed"}},
		{"two notices in a system message", "system", noticeTop + notice("a1", "t1", "completed", "x") + "\n\n" + noticeTop + notice("a2", "t2", "stopped", "y") + "\nMore for the model.", []string{"report a1 t1 completed", "report a2 t2 stopped"}},
		{"a report that quotes a notice's end", "system", noticeTop + notice("a1", "t1", "completed", "it prints </task-notification> last"), []string{"report a1 t1 completed"}},
		{"typed text that names a notice's end", "user", notice("a1", "t1", "completed", "x") + "\nWhy do I see </task-notification> in the log?",
			[]string{"report a1 t1 completed", "typed Why do I see </task-notification> in the log?"}},
		{"typed text that names a message's end", "user", fromAgent + "\nWhat does </agent-message> mean?",
			[]string{"message a1 The build is green.", "typed What does </agent-message> mean?"}},
		{"a message on a command's line", "user", "<bash-input>ls</bash-input>" + fromAgent, []string{"command ls |  | ", "message a1 The build is green."}},
		{"a message on a message's line", "user", fromAgent + fromAgent + "\nGo on", []string{"message a1 The build is green.", "message a1 The build is green.", "typed Go on"}},
		{"two headed notices, then typed text", "user", noticeTop + notice("a1", "t1", "completed", "x") + "\n\n" + noticeTop + notice("a2", "t2", "stopped", "y") + "\nGo on",
			[]string{"report a1 t1 completed", "report a2 t2 stopped", "typed Go on"}},
		{"a notice whose tags have attributes", "user", withAttrs(notice("a1", "t1", "completed", "Done.")), []string{"report a1 t1 completed"}},
		{"a notice whose tags have attributes, then typed text", "user", withAttrs(notice("a1", "t1", "completed", "Done.")) + "\nGo on", []string{"report a1 t1 completed", "typed Go on"}},
		{"a headed notice with attributes in a system message", "system", noticeTop + withAttrs(notice("a1", "t1", "stopped", "x")), []string{"report a1 t1 stopped"}},
		{"a message with attributes before and after from", "user", withAttrs(fromAgent) + underIt + "\nGo on", []string{"message a1 The build is green.", "typed Go on"}},
		{"a message with an attribute before from", "user", strings.Replace(fromAgent, " from=", ` id="9" from=`, 1), []string{"message a1 The build is green."}},
		{"a message with an attribute after from", "user", strings.Replace(fromAgent, `"a1"`, `"a1" sent-at="12:00"`, 1), []string{"message a1 The build is green."}},
		{"a message with attributes in a reminder with an id", "user", withID("\n" + withAttrs(fromAgent) + underIt + "\n"), []string{"message a1 The build is green."}},
		{"a message whose attribute only ends in from", "user", strings.Replace(fromAgent, " from=", " x-from=", 1), []string{"note " + strings.Replace(fromAgent, " from=", " x-from=", 1)}},
		{"a prompt that quotes a tag with attributes", "user", "Why is <task-notification id=\"9\"> here, and </agent-message id=\"9\">?", []string{"typed Why is <task-notification id=\"9\"> here, and </agent-message id=\"9\">?"}},
		{"a prompt that quotes a notice with attributes below its first line", "user", "Why is this a row?\n" + withAttrs(notice("a1", "t1", "completed", "x")), []string{"typed Why is this a row?\n" + withAttrs(notice("a1", "t1", "completed", "x"))}},
		{"typed text that names an end with attributes", "user", withAttrs(fromAgent) + "\nWhat does </agent-message id=\"9\"> mean?", []string{"message a1 The build is green.", "typed What does </agent-message id=\"9\"> mean?"}},
		{"typed words after a tag's name", "user", "<task-notification shows up as a turn>", []string{"typed <task-notification shows up as a turn>"}},
		{"a subagent's message", "user", fromAgent + underIt, []string{"message a1 The build is green."}},
		{"a subagent's message, then typed text", "user", fromAgent + underIt + "\nGood. Stop here.", []string{"message a1 The build is green.", "typed Good. Stop here."}},
		{"a message while working", "user", strings.Replace(fromAgent, "message:", "message while you were working:", 1) + underIt, []string{"message a1 The build is green."}},
		{"an order", "user", order, []string{"order Look at api.go too."}},
		{"an order as a system message", "system", order, []string{"order Look at api.go too."}},
		{"text typed mid-turn", "system", "The user sent a new message while you were working:\nStop after this.", []string{"typed The user sent a new message while you were working:\nStop after this."}},
		{"another system text", "system", "The date changed.", []string{"note The date changed."}},
		{"a command", "user", caveat + ran, []string{"note ", "command ls | api.go\n | "}},
		{"two commands and a prompt", "user", caveat + ran + "\n" + strings.Replace(ran, "ls<", "go vet<", 1) + "\nFix that.", []string{"note ", "command ls | api.go\n | ", "command go vet | api.go\n | ", "typed Fix that."}},
		{"output that quotes a closing tag", "user", "<bash-input>cat x</bash-input>\n<bash-stdout>a</bash-stdout>\nb</bash-stdout><bash-stderr>e</bash-stderr>", []string{"command cat x | a</bash-stdout>\nb | e"}},
		{"a command cut off", "user", "<bash-input>cat x</bash-input>\n<bash-stdout>a lot", []string{"command cat x | a lot | "}},
		{"a prompt that quotes the tags", "user", "What is <bash-input>ls</bash-input> or <task-notification>?", []string{"typed What is <bash-input>ls</bash-input> or <task-notification>?"}},
		{"a prompt that quotes a notice below its first line", "user", "Why is this a row?\n" + notice("a1", "t1", "completed", "x"), []string{"typed Why is this a row?\n" + notice("a1", "t1", "completed", "x")}},
		{"tools used before a summary", "user", "<tools-used-before-summary>Bash</tools-used-before-summary>\nGo on", []string{"typed Go on"}},
		{"asked to hand the report back", "user", "[handback-send-enforce] Your report has not been delivered.", []string{"note [handback-send-enforce] Your report has not been delivered."}},
		{"a tool's image", "user", sized, []string{"note " + sized}},
		{"two of a tool's images", "user", sized + "\n" + sized + "\n", []string{"note " + sized, "note " + sized}},
		{"typed text under an image's note", "user", sized + "\nWhat is this?", []string{"note " + sized, "typed What is this?"}},
		{"a pasted image with text", "user", "[Image #1] what is this?\n[Image: source: /tmp/a.png]", []string{"typed [Image #1] what is this?\n[Image: source: /tmp/a.png]"}},
		{"a pasted image alone", "user", "[Image #1]\n[Image: source: /tmp/a.png]", []string{"typed [Image #1]\n[Image: source: /tmp/a.png]"}},
		{"typed text that begins like a note", "user", "[Image: the logo] should be larger", []string{"typed [Image: the logo] should be larger"}},
		{"nothing", "user", "", nil},
	} {
		var got []string
		for _, p := range (Profile{}).ReadMessage(tc.role, tc.text) {
			s := kindNames[p.Kind] + " "
			switch p.Kind {
			case timeline.PartReport:
				s += p.Agent + " " + p.Tool + " " + p.Status
			case timeline.PartMessage:
				s += p.Agent + " " + p.Text
			case timeline.PartCommand:
				s += p.Text + " | " + p.Stdout + " | " + p.Stderr
			default:
				s += p.Text
			}
			got = append(got, s)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s:\n got %q\nwant %q", tc.name, got, tc.want)
		}
	}
}

// A message is another program's text and may be large, so splitting one must cost memory in
// step with its size: a session holding one that did not would stop the gateway at every start.
func TestReadMessage_MemoryGrowsWithTheText(t *testing.T) {
	cost := func(text string) (total, kept float64) {
		var a, b, c runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&a)
		parts := Profile{}.ReadMessage("user", text)
		runtime.ReadMemStats(&b)
		runtime.GC()
		runtime.ReadMemStats(&c)
		runtime.KeepAlive(parts)
		return float64(b.TotalAlloc - a.TotalAlloc), float64(c.HeapAlloc) - float64(a.HeapAlloc)
	}
	for name, unit := range map[string]string{
		"notices":              notice("a1", "t1", "completed", "x") + "\n",
		"headed notices":       noticeTop + notice("a1", "t1", "completed", "x") + "\n",
		"notices on one line":  "<task-notification><task-id>a</task-id></task-notification> ",
		"messages":             fromAgent + "\n",
		"tags with attributes": withAttrs(notice("a1", "t1", "completed", "x")+"\n"+fromAgent) + "\n",
		"tags cut short":       "<agent-message id=\"9\"\n</agent-message id=\"9\"\n",
		"orders":               coordinatorOpen + "\n",
		"commands":             ran + "\n",
		"commands, no stderr":  "<bash-input>ls</bash-input><bash-stdout></bash-stdout>\n",
		"images":               sized + "\n",
		"caveats":              caveat,
		"reminders with an id": withID("\n"+fromAgent+"\n") + "\n",
		"notices in reminders": "<system-reminder>\n" + notice("a1", "t1", "completed", "x") + "\n</system-reminder>\n",
	} {
		const size = 64 << 10
		small, _ := cost(strings.Repeat(unit, size/len(unit)))
		big, kept := cost(strings.Repeat(unit, 4*size/len(unit)))
		// four times the text: about 4 times the memory, 16 times when it grows with the square
		if big > 8*small+1<<20 || kept > 100*4*size {
			t.Errorf("%s: %.0f KB for 64 KB, %.0f KB for 256 KB, %.0f KB kept", name, small/1024, big/1024, kept/1024)
		}
	}
}

// 070 AC5: the two ends of an Agent call, a cut input included.
func TestAgentCall(t *testing.T) {
	for in, want := range map[string]string{
		`{"description":"Review api","prompt":"x","subagent_type":"Explore"}`:   "Review api|Explore",
		`{"description":"Say \"hi\"","subagent_type":"Explore","prompt":"cut o`: `Say "hi"|Explore`,
		`{"prompt":"cut before any`: "|",
	} {
		name, typ := Profile{}.AgentTask(in)
		if got := name + "|" + typ; got != want {
			t.Errorf("%s = %q, want %q", in, got, want)
		}
	}
	if got := (Profile{}).AgentIDs(`[{"type":"text","text":"Launched.\nagentId: a1f0 (internal)"}]`); !slices.Equal(got, []string{"a1f0"}) {
		t.Errorf("ids of a result as it is stored = %q", got)
	}
	if got := (Profile{}).AgentIDs("Async agent launched.\nagentId: a1f0 (internal)\nagentId: a1f0\nagentId: b2"); !slices.Equal(got, []string{"a1f0", "b2"}) {
		t.Errorf("ids = %q", got)
	}
}

// 070 AC3: the calls Claude Code makes on its own behalf, for a session with no class header.
func TestHelperCallOf(t *testing.T) {
	for _, tc := range []struct {
		texts []string
		tools int
		want  string
	}{
		{[]string{"<task>Review api</task>\n<recent_steps>Read api.go</recent_steps>\nName the step."}, 0, "progress label"},
		{[]string{"Review api", "Describe your most recent action in 3-5 words."}, 17, "progress label"},
		{[]string{"Fix it", compactOpening + " and nothing else."}, 17, "compaction"},
		{[]string{"Perform a web search for the query: go 1.26"}, 1, "web search"},
		{[]string{webPageOpening + "\n---\nA page.\n---\nSummarise it."}, 0, "web page summary"},
		{[]string{"<tools-used-before-summary>Bash</tools-used-before-summary>\nCurrent state: working\nTool calls so far: Bash"}, 0, "state summary"},
		{[]string{"Perform a web search for the query: go 1.26, then fix it"}, 17, ""},
		{[]string{"Describe your most recent action in detail."}, 17, ""},
		{[]string{"Fix it"}, 17, ""},
		{[]string{"<task>Do this</task>"}, 0, ""},
		{[]string{"Current state: broken. Please fix."}, 0, ""},
		{nil, 0, ""},
	} {
		if got, ok := (Profile{}).HelperCallOf(timeline.CallShape{UserTexts: tc.texts, Tools: tc.tools}); got != tc.want || ok != (tc.want != "") {
			t.Errorf("%s = %q %v, want %q", fmt.Sprintf("%.60q", tc.texts), got, ok, tc.want)
		}
	}
}
