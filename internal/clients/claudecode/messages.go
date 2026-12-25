package claudecode

import (
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// The texts Claude Code puts into a conversation beside what the user typed (spec 070,
// captured with 2.1.358). A message reaches the timeline as its text blocks joined with a
// newline, so a block always begins at the start of a line.
const (
	systemNotice     = "[SYSTEM NOTIFICATION - NOT USER INPUT]"
	coordinatorOpen  = "The coordinator sent a message while you were working:"
	coordinatorClose = "Address this before completing your current task."
	agentMessageEnd  = "</agent-message>"
	// The fixed parts of the patterns below.
	noteOpen       = "<task-notification>"
	messageOpen    = `<agent-message from="`
	otherOpening   = "Another Claude session sent a message"
	toolsUsedOpen  = "<tools-used-before-summary>"
	toolsUsedClose = "</tools-used-before-summary>"
	caveatTag      = "local-command-caveat"
	// handBackAgain is what Claude Code writes to a subagent that stopped without handing its
	// report back.
	handBackAgain = "[handback-send-enforce]"
	// The openings of calls made on Claude Code's own behalf, beside those SideCallOf knows.
	progressOpening = "Describe your most recent action in "
	searchOpening   = "Perform a web search for the query: "
	stateOpening    = "Current state: "
	stateTools      = "\nTool calls so far: "
	roleSystem      = "system"
)

var (
	// noteStart is the start of a finished task's notice: the tag and its first field, so a
	// text that only quotes the tag is not one.
	noteStart = regexp.MustCompile(`(?m)^` + noteOpen + `\s*<task-id>([^<\n]*)</task-id>`)
	// messageStart is the start of a message from another agent or session.
	messageStart = regexp.MustCompile(`(?m)^(?:` + otherOpening + `(?: while you were working)?:\s*)?` + messageOpen + `([^"\n]*)">`)
	// orderStart is the start of a message to a subagent from the agent that runs it.
	orderStart = regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(coordinatorOpen))
	// noticeHead is the line a notice may have above its tag, and the words under it.
	noticeHead = regexp.MustCompile(`(?m)^` + regexp.QuoteMeta(systemNotice))
	// imageNote is the line Claude Code writes beside an image: its size and scale, or the file
	// it came from. After a tool that returned an image it stands alone, with nothing typed.
	imageNote = regexp.MustCompile(`^\[Image: (?:original \d+x\d+, displayed at |source: )[^\n]*\](?:\n|$)`)
)

// segment is one structured text inside a message: its place and the part it reads as.
type segment struct {
	from, to int
	part     timeline.MessagePart
}

// segments finds the notices, agent messages and coordinator messages in s, in order. Each
// ends at the last closing tag before the next one starts, so a body that quotes its own
// closing tag stays whole.
func segments(s string) []segment {
	type start struct {
		from, body int
		kind       timeline.PartKind
		id         string
	}
	// A session's messages are megabytes of text and almost none holds one of these, so each
	// pattern runs only over a text that has its fixed part.
	var starts []start
	if strings.Contains(s, noteOpen) {
		for _, m := range noteStart.FindAllStringSubmatchIndex(s, -1) {
			starts = append(starts, start{m[0], m[0], timeline.PartReport, s[m[2]:m[3]]})
		}
	}
	if strings.Contains(s, messageOpen) {
		for _, m := range messageStart.FindAllStringSubmatchIndex(s, -1) {
			starts = append(starts, start{m[0], m[1], timeline.PartMessage, s[m[2]:m[3]]})
		}
	}
	if strings.Contains(s, coordinatorOpen) {
		for _, m := range orderStart.FindAllStringIndex(s, -1) {
			starts = append(starts, start{m[0], m[1], timeline.PartOrder, ""})
		}
	}
	if len(starts) == 0 {
		return nil
	}
	slices.SortFunc(starts, func(a, b start) int { return a.from - b.from })
	var heads [][]int
	if strings.Contains(s, systemNotice) {
		heads = noticeHead.FindAllStringIndex(s, -1)
	}
	var out []segment
	end := 0
	for i, st := range starts {
		if st.from < end {
			continue
		}
		limit := len(s)
		if i+1 < len(starts) {
			limit = starts[i+1].from
			for _, h := range heads { // the next notice begins at its heading line
				if h[0] > st.from && h[0] < limit && strings.TrimSpace(s[st.body:h[0]]) != "" {
					limit = h[0]
					break
				}
			}
		}
		seg := segment{from: st.from}
		body := s[st.body:limit]
		switch st.kind {
		case timeline.PartReport:
			// a notice's heading, and the words between the two, belong to it
			for _, h := range heads {
				if h[0] >= end && h[1] <= st.from && noNotice(s[h[1]:st.from]) {
					seg.from = h[0]
				}
			}
			seg.to = closing(s, st.body, limit, taskNoteEnd)
			note := s[st.body:seg.to]
			seg.part = timeline.MessagePart{Kind: timeline.PartReport, Agent: strings.TrimSpace(st.id), Tool: field(note, "tool-use-id"),
				Status: field(note, "status"), Text: strings.Join(strings.Fields(field(note, "summary")), " ")}
		case timeline.PartMessage:
			seg.to = closing(s, st.body, limit, agentMessageEnd)
			text := strings.TrimSuffix(s[st.body:seg.to], agentMessageEnd)
			seg.part = timeline.MessagePart{Kind: timeline.PartMessage, Agent: strings.TrimSpace(st.id), Text: strings.TrimSpace(text)}
			seg.to = skipFooter(s, seg.to)
		default:
			seg.to = limit
			if j := strings.LastIndex(body, coordinatorClose); j >= 0 {
				seg.to = st.body + j + len(coordinatorClose)
				body = body[:j]
			}
			seg.part = timeline.MessagePart{Kind: timeline.PartOrder, Text: strings.TrimSpace(body)}
		}
		seg.part.Raw = strings.TrimSpace(s[seg.from:seg.to])
		end = seg.to
		out = append(out, seg)
	}
	return out
}

// noNotice reports whether the words between a notice's heading and its tag are only the
// client's own explanation: no other tag in them.
func noNotice(between string) bool { return !strings.Contains(between, "<") }

// closing is the end of the last closing tag in s[from:limit]; limit when there is none.
func closing(s string, from, limit int, tag string) int {
	if i := strings.LastIndex(s[from:limit], tag); i >= 0 {
		return from + i + len(tag)
	}
	return limit
}

// skipFooter is the place after the line Claude Code puts under a message from another agent.
func skipFooter(s string, at int) int {
	rest := strings.TrimLeft(s[at:], " \t\r\n")
	if !strings.HasPrefix(rest, otherFooter) && !strings.HasPrefix(rest, otherFooterCurly) {
		return at
	}
	from := len(s) - len(rest)
	if i := strings.IndexByte(rest, '\n'); i >= 0 {
		return from + i
	}
	return len(s)
}

// field is the text of a one-line field of a notice: the first one, which stands above the
// result a subagent wrote.
func field(note, tag string) string {
	open, end := "<"+tag+">", "</"+tag+">"
	i := strings.Index(note, open)
	if i < 0 {
		return ""
	}
	rest := note[i+len(open):]
	if j := strings.Index(rest, end); j >= 0 {
		return strings.TrimSpace(rest[:j])
	}
	return ""
}

// ReadMessage splits one message into its parts. Structured texts are read where Claude Code
// puts them: inside a reminder block or a system message anywhere, in a user message only
// before the typed text, so a prompt that quotes one stays a prompt.
func (p Profile) ReadMessage(role, text string) []timeline.MessagePart {
	var parts []timeline.MessagePart
	add := func(segs []segment) {
		for _, g := range segs {
			parts = append(parts, g.part)
		}
	}
	if role == roleSystem {
		if t := strings.TrimSpace(text); strings.HasPrefix(t, midTurnOpening) {
			return []timeline.MessagePart{{Kind: timeline.PartTyped, Text: t, Raw: t}}
		}
		if add(segments(text)); len(parts) == 0 && strings.TrimSpace(text) != "" {
			parts = append(parts, timeline.MessagePart{Kind: timeline.PartNote, Text: strings.TrimSpace(text), Raw: text})
		}
		return parts
	}

	body, reminders := p.SplitReminders(text)
	var kept []string // the reminder blocks that hold no structured text
	for _, r := range reminders {
		inner := strings.TrimSuffix(strings.TrimPrefix(r, reminderOpen), reminderClose)
		if segs := segments(inner); len(segs) > 0 {
			add(segs)
		} else {
			kept = append(kept, r)
		}
	}
	rest := p.leading(body, &parts)
	if rest == "" && len(kept) == 0 {
		return parts
	}
	whole := strings.Join(append(kept, rest), "\n")
	if len(kept) > 0 && rest != "" && len(parts) == 0 {
		whole = text // nothing was taken out: the message as it was sent
	}
	part := timeline.MessagePart{Kind: timeline.PartNote, Text: strings.TrimSpace(whole), Raw: whole}
	if rest != "" {
		if _, synthetic := p.PromptTitle(rest); !synthetic && !strings.HasPrefix(rest, handBackAgain) {
			part.Kind = timeline.PartTyped
		}
	}
	return append(parts, part)
}

// leading reads the structured texts at the start of a user message's body and returns what
// is left, "" when nothing is.
func (p Profile) leading(body string, parts *[]timeline.MessagePart) string {
	s := strings.TrimSpace(body)
	for s != "" {
		switch {
		case strings.HasPrefix(s, toolsUsedOpen):
			_, after, ok := strings.Cut(s, toolsUsedClose)
			if !ok {
				return s
			}
			s = strings.TrimSpace(after)
			continue
		case imageNote.MatchString(s):
			note := strings.TrimSpace(imageNote.FindString(s))
			*parts = append(*parts, timeline.MessagePart{Kind: timeline.PartNote, Text: note, Raw: note})
			s = strings.TrimSpace(s[len(imageNote.FindString(s)):])
			continue
		case strings.HasPrefix(s, "<bash-input>"):
			cmd, after := bashCommand(s)
			*parts = append(*parts, cmd)
			s = strings.TrimSpace(after)
			continue
		case strings.HasPrefix(s, "<"+caveatTag+">") || strings.HasPrefix(s, "<command-"):
			// a caveat or a local command's output ahead of a command or a notice; ahead of
			// typed text it stays with that text, as the title rules read it
			run := leadingCommandRun(s)
			if after := strings.TrimSpace(run.rest); run.local && structured(after) {
				*parts = append(*parts, timeline.MessagePart{Kind: timeline.PartNote, Text: run.name(), Raw: strings.TrimSpace(strings.TrimSuffix(s, run.rest))})
				s = after
				continue
			}
			return s
		}
		if !structured(s) {
			return s
		}
		segs := segments(s)
		if len(segs) == 0 || strings.TrimSpace(s[:segs[0].from]) != "" {
			return s
		}
		*parts = append(*parts, segs[0].part)
		s = strings.TrimSpace(s[segs[0].to:])
	}
	return ""
}

// structured reports whether s begins with a text leading reads.
func structured(s string) bool {
	if strings.HasPrefix(s, "<bash-input>") || strings.HasPrefix(s, toolsUsedOpen) || strings.HasPrefix(s, systemNotice) || strings.HasPrefix(s, coordinatorOpen) {
		return true
	}
	var re *regexp.Regexp
	switch {
	case strings.HasPrefix(s, noteOpen):
		re = noteStart
	case strings.HasPrefix(s, messageOpen), strings.HasPrefix(s, otherOpening):
		re = messageStart
	default:
		return false
	}
	m := re.FindStringIndex(s)
	return m != nil && m[0] == 0
}

// bashCommand reads one "! command" at the start of s, its output when it follows, and
// returns the rest.
func bashCommand(s string) (timeline.MessagePart, string) {
	const inOpen, inClose = "<bash-input>", "</bash-input>"
	const outOpen, outClose, errOpen, errClose = "<bash-stdout>", "</bash-stdout>", "<bash-stderr>", "</bash-stderr>"
	part := timeline.MessagePart{Kind: timeline.PartCommand}
	cmd, rest, ok := strings.Cut(strings.TrimPrefix(s, inOpen), inClose)
	part.Text = strings.TrimSpace(cmd)
	if !ok {
		part.Raw = s
		return part, ""
	}
	if t := strings.TrimLeft(rest, " \t\r\n"); strings.HasPrefix(t, outOpen) {
		t = t[len(outOpen):]
		// the two blocks stand next to each other, so output that quotes a closing tag stays whole
		if out, after, ok := strings.Cut(t, outClose+errOpen); ok {
			part.Stdout, t = out, errOpen+after
		} else if out, after, ok := strings.Cut(t, outClose); ok {
			part.Stdout, t = out, after
		} else {
			part.Stdout, t = t, ""
		}
		rest = t
	}
	if t := strings.TrimLeft(rest, " \t\r\n"); strings.HasPrefix(t, errOpen) {
		out, after, ok := strings.Cut(t[len(errOpen):], errClose)
		if part.Stderr = out; !ok {
			after = ""
		}
		rest = after
	}
	part.Raw = strings.TrimSpace(strings.TrimSuffix(s, rest))
	return part, rest
}

var _ timeline.MessageReader = Profile{}

var (
	agentIDIn     = regexp.MustCompile(`\bagentId: ([A-Za-z0-9_-]+)`)
	descriptionIn = regexp.MustCompile(`"description"\s*:\s*("(?:[^"\\]|\\.)*")`)
	agentTypeIn   = regexp.MustCompile(`"subagent_type"\s*:\s*("(?:[^"\\]|\\.)*")`)
)

// AgentTask reads the description and the type of an Agent call. An input the timeline cut is
// no JSON any more, so its fields are then looked for in the text that is left.
func (Profile) AgentTask(input string) (description, agentType string) {
	var in struct {
		Description  string `json:"description"`
		SubagentType string `json:"subagent_type"`
	}
	if json.Unmarshal([]byte(input), &in) == nil {
		return strings.TrimSpace(in.Description), strings.TrimSpace(in.SubagentType)
	}
	str := func(re *regexp.Regexp) string {
		var s string
		if m := re.FindStringSubmatch(input); m != nil && json.Unmarshal([]byte(m[1]), &s) == nil {
			return strings.TrimSpace(s)
		}
		return ""
	}
	return str(descriptionIn), str(agentTypeIn)
}

// AgentIDs are the ids an Agent call's result names ("agentId: <id>").
func (Profile) AgentIDs(result string) []string {
	if !strings.Contains(result, "agentId: ") {
		return nil
	}
	var out []string
	for _, m := range agentIDIn.FindAllStringSubmatch(result, -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

var _ timeline.AgentCallReader = Profile{}

// HelperCallOf names more calls Claude Code makes on its own behalf, for sessions whose
// requests carry no class header: a subagent's progress label (two wordings), a compaction, a
// web search, the reading of a fetched web page and the summary of a session's state. Each is
// known by its opening text.
func (Profile) HelperCallOf(s timeline.CallShape) (string, bool) {
	n := len(s.UserTexts)
	if n == 0 {
		return "", false
	}
	last := strings.TrimSpace(s.UserTexts[n-1])
	if _, after, ok := strings.Cut(last, toolsUsedClose); ok && strings.HasPrefix(last, toolsUsedOpen) {
		last = strings.TrimSpace(after)
	}
	switch {
	case s.Tools == 0 && strings.HasPrefix(last, "<task>") && strings.Contains(last, "<recent_steps>"):
		return "progress label", true
	case strings.HasPrefix(last, progressOpening):
		return "progress label", true
	case strings.HasPrefix(last, compactOpening):
		return "compaction", true
	case n == 1 && strings.HasPrefix(last, searchOpening):
		return "web search", true
	case s.Tools == 0 && n == 1 && strings.HasPrefix(last, stateOpening) && strings.Contains(last, stateTools):
		return "state summary", true
	case s.Tools == 0 && n == 1 && strings.HasPrefix(last, webPageOpening):
		return "web page summary", true
	}
	return "", false
}

var _ timeline.HelperCaller = Profile{}
