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
	// The names of the tags around a finished task's notice and an agent's message. Claude Code
	// may give a tag attributes this package does not know (spec 075), as it gave
	// <system-reminder> an id: they are passed over, in the opening tag and the closing one.
	noteTag    = "task-notification"
	messageTag = "agent-message"
	// tagAttrs are such attributes, quoted as the client writes them. Words without quotes
	// after a tag's name are a person's text about the tag, not the tag.
	tagAttrs     = `(?:[ \t]+[A-Za-z_][A-Za-z0-9_.:-]*="[^"\n]*")*`
	tagAttrsLazy = tagAttrs + "?" // as few as can be, so the first from= is the one read
	// The fixed parts of the patterns below.
	noteOpen       = "<" + noteTag
	messageOpen    = "<" + messageTag
	otherOpening   = "Another Claude session sent a message"
	toolsUsedOpen  = "<tools-used-before-summary>"
	toolsUsedClose = "</tools-used-before-summary>"
	caveatTag      = "local-command-caveat"
	// handBackAgain is what Claude Code writes to a subagent that stopped without handing its
	// report back.
	handBackAgain = "[handback-send-enforce]"
	// The openings of calls made on Claude Code's own behalf, beside those SideCallOf knows.
	progressOpening = "Describe your most recent action in 3-5 words"
	searchOpening   = "Perform a web search for the query: "
	stateOpening    = "Current state: "
	stateTools      = "\nTool calls so far: "
	roleSystem      = "system"
)

var (
	// noteStart is the start of a finished task's notice: the tag and its first field, so a
	// text that only quotes the tag is not one.
	noteStart = regexp.MustCompile(`(?m)^` + noteOpen + tagAttrs + `>\s*<task-id` + tagAttrs + `>([^<\n]*)</task-id` + tagAttrs + `>`)
	// noteTagOpen is that tag alone, at the start of a text.
	noteTagOpen = regexp.MustCompile(`^` + noteOpen + tagAttrs + `>`)
	// tagEnd is what a closing tag has after its name.
	tagEnd = regexp.MustCompile(`^` + tagAttrs + `>`)
	// messageStart is the start of a message from another agent or session.
	messageStart = regexp.MustCompile(`(?m)^(?:` + otherOpening + `(?: while you were working)?:\s*)?` + messageOpen + tagAttrsLazy + `[ \t]+from="([^"\n]*)"` + tagAttrs + `>`)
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

// start is where a structured text begins and where its body does.
type start struct {
	from, body int
	kind       timeline.PartKind
	id         string
}

// scan is one text with the places where its structured texts begin and where a notice has its
// heading, both in order. They are found once, so reading a text takes time in step with its size.
type scan struct {
	s      string
	starts []start
	heads  [][]int
}

func newScan(s string) *scan {
	c := &scan{s: s}
	// A session's messages are megabytes of text and almost none holds one of these, so each
	// pattern runs only over a text that has its fixed part.
	if strings.Contains(s, noteOpen) {
		for _, m := range noteStart.FindAllStringSubmatchIndex(s, -1) {
			c.starts = append(c.starts, start{m[0], m[0], timeline.PartReport, s[m[2]:m[3]]})
		}
	}
	if strings.Contains(s, messageOpen) {
		for _, m := range messageStart.FindAllStringSubmatchIndex(s, -1) {
			c.starts = append(c.starts, start{m[0], m[1], timeline.PartMessage, s[m[2]:m[3]]})
		}
	}
	if strings.Contains(s, coordinatorOpen) {
		for _, m := range orderStart.FindAllStringIndex(s, -1) {
			c.starts = append(c.starts, start{m[0], m[1], timeline.PartOrder, ""})
		}
	}
	if len(c.starts) == 0 {
		return c
	}
	slices.SortFunc(c.starts, func(a, b start) int { return a.from - b.from })
	if strings.Contains(s, systemNotice) {
		c.heads = noticeHead.FindAllStringIndex(s, -1)
	}
	return c
}

// after is the place in starts of the first one at or after at.
func (c *scan) after(at int) int {
	i, _ := slices.BinarySearchFunc(c.starts, at, func(st start, at int) int { return st.from - at })
	return i
}

// headAfter is the place in heads of the first one at or after at.
func (c *scan) headAfter(at int) int {
	i, _ := slices.BinarySearchFunc(c.heads, at, func(h []int, at int) int { return h[0] - at })
	return i
}

// read is the structured text of starts[i], whose heading is looked for from end on.
func (c *scan) read(i, end int) segment {
	s, st := c.s, c.starts[i]
	limit := len(s)
	if i+1 < len(c.starts) {
		limit = c.starts[i+1].from
		for _, h := range c.heads[c.headAfter(st.from+1):] { // the next notice begins at its heading line
			if h[0] >= limit {
				break
			}
			if strings.TrimSpace(s[min(st.body, h[0]):h[0]]) != "" {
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
		if k := c.headAfter(st.from) - 1; k >= 0 && c.heads[k][0] >= end && noNotice(s[c.heads[k][1]:st.from]) {
			seg.from = c.heads[k][0]
		}
		_, seg.to = closing(s, st.body, limit, noteTag)
		note := s[st.body:seg.to]
		seg.part = timeline.MessagePart{Kind: timeline.PartReport, Agent: strings.TrimSpace(st.id), Tool: field(note, "tool-use-id"),
			Status: field(note, "status"), Text: strings.Join(strings.Fields(field(note, "summary")), " ")}
	case timeline.PartMessage:
		var end int
		end, seg.to = closing(s, st.body, limit, messageTag)
		seg.part = timeline.MessagePart{Kind: timeline.PartMessage, Agent: strings.TrimSpace(st.id), Text: strings.TrimSpace(s[st.body:end])}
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
	return seg
}

// segments finds the notices, agent messages and coordinator messages in s, in order. Each
// ends at the last closing tag before the next one starts, so a body that quotes its own
// closing tag stays whole.
func segments(s string) []segment {
	c := newScan(s)
	var out []segment
	end := 0
	for i, st := range c.starts {
		if st.from < end {
			continue
		}
		seg := c.read(i, end)
		end = seg.to
		out = append(out, seg)
	}
	return out
}

// at is the structured text that begins at place p, its heading included; ok is false when
// something else stands there.
func (c *scan) at(p int) (seg segment, ok bool) {
	rest := c.s[p:]
	i := c.after(p)
	// what follows another structured text on its line begins no line, so newScan left it out
	if i == len(c.starts) || c.starts[i].from != p {
		if st, found := startAt(rest); found {
			st.from, st.body = st.from+p, st.body+p
			j := i // it takes the place of one that newScan found inside its opening
			for j < len(c.starts) && c.starts[j].from < st.body {
				j++
			}
			c.starts = slices.Replace(c.starts, i, j, st)
		}
	}
	if k := c.headAfter(p); strings.HasPrefix(rest, systemNotice) && (k == len(c.heads) || c.heads[k][0] != p) {
		c.heads = slices.Insert(c.heads, k, []int{p, p + len(systemNotice)})
	}
	if i == len(c.starts) {
		return segment{}, false
	}
	seg = c.read(i, p)
	return seg, strings.TrimSpace(c.s[p:seg.from]) == ""
}

// startAt is the structured text s begins with.
func startAt(s string) (start, bool) {
	switch {
	case strings.HasPrefix(s, noteOpen):
		if m := noteStart.FindStringSubmatchIndex(s); m != nil && m[0] == 0 {
			return start{0, 0, timeline.PartReport, s[m[2]:m[3]]}, true
		}
	case strings.HasPrefix(s, messageOpen), strings.HasPrefix(s, otherOpening):
		if m := messageStart.FindStringSubmatchIndex(s); m != nil && m[0] == 0 {
			return start{0, m[1], timeline.PartMessage, s[m[2]:m[3]]}, true
		}
	case strings.HasPrefix(s, coordinatorOpen):
		return start{0, len(coordinatorOpen), timeline.PartOrder, ""}, true
	}
	return start{}, false
}

// noNotice reports whether the words between a notice's heading and its tag are only the
// client's own explanation: no other tag in them.
func noNotice(between string) bool { return !strings.Contains(between, "<") }

// closing is the place and the end of the closing tag called name in s[from:limit]: the last
// one that begins a line, as the client writes it, so one the user typed after it is not taken
// for it; else the last one; limit twice when there is none.
func closing(s string, from, limit int, name string) (at, end int) {
	if at, end = lastClosing(s[from:limit], "\n", name); at < 0 {
		at, end = lastClosing(s[from:limit], "", name)
	}
	if at < 0 {
		return limit, limit
	}
	return from + at, from + end
}

// lastClosing is the place and the end of the last closing tag called name in s that has
// before in front of it, with or without attributes; -1 twice when there is none.
func lastClosing(s, before, name string) (at, end int) {
	tag := "</" + name
	for rest := s; ; {
		i := strings.LastIndex(rest, before+tag)
		if i < 0 {
			return -1, -1
		}
		at = i + len(before)
		if m := tagEnd.FindStringIndex(s[at+len(tag):]); m != nil {
			return at, at + len(tag) + m[1]
		}
		rest = rest[:i]
	}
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
		inner := insideReminder(r)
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
	whole := strings.TrimSpace(body)
	var found *scan // of whole, when there is something to find
	// the last place where an output's end and an error output's start stand together
	lastPair := strings.LastIndex(whole, bashPair)
	for s := whole; s != ""; { // s is always the end of whole
		at := len(whole) - len(s)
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
		case strings.HasPrefix(s, bashOpen):
			cmd, after := bashCommand(s, at <= lastPair)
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
		if found == nil {
			found = newScan(whole)
		}
		seg, ok := found.at(at)
		if !ok {
			return s
		}
		*parts = append(*parts, seg.part)
		s = strings.TrimSpace(whole[seg.to:])
	}
	return ""
}

// structured reports whether s begins with a text leading reads.
func structured(s string) bool {
	if strings.HasPrefix(s, bashOpen) || strings.HasPrefix(s, toolsUsedOpen) || strings.HasPrefix(s, systemNotice) || strings.HasPrefix(s, coordinatorOpen) {
		return true
	}
	_, ok := startAt(s)
	return ok
}

const (
	bashOpen, bashClose = "<bash-input>", "</bash-input>"
	outOpen, outClose   = "<bash-stdout>", "</bash-stdout>"
	errOpen, errClose   = "<bash-stderr>", "</bash-stderr>"
	bashPair            = outClose + errOpen
)

// bashCommand reads one "! command" at the start of s, its output when it follows, and
// returns the rest. paired says that s has a bashPair somewhere. What it returns shares the
// memory of s: a message can hold thousands of commands, and a copy for each would add up.
func bashCommand(s string, paired bool) (timeline.MessagePart, string) {
	part := timeline.MessagePart{Kind: timeline.PartCommand}
	cmd, rest, ok := strings.Cut(strings.TrimPrefix(s, bashOpen), bashClose)
	part.Text = strings.TrimSpace(cmd)
	if !ok {
		part.Raw = s
		return part, ""
	}
	if t := strings.TrimLeft(rest, " \t\r\n"); strings.HasPrefix(t, outOpen) {
		t = t[len(outOpen):]
		// the two blocks stand next to each other, so output that quotes a closing tag stays whole
		pair := -1
		if paired {
			pair = strings.Index(t, bashPair)
		}
		if pair >= 0 {
			part.Stdout, t = t[:pair], t[pair+len(outClose):]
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
	part.Raw = strings.TrimSpace(s[:len(s)-len(rest)])
	return part, rest
}

var _ timeline.MessageReader = Profile{}

var (
	agentIDIn     = regexp.MustCompile(`(?:\b|\\n)agentId: ([A-Za-z0-9_-]+)`)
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

// AgentIDs are the ids an Agent call's result names ("agentId: <id>"). The result is JSON, so
// a line's start is the two characters \n.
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
	case s.Tools <= 1 && n == 1 && strings.HasPrefix(last, searchOpening): // it offers the search tool alone
		return "web search", true
	case s.Tools == 0 && n == 1 && strings.HasPrefix(last, stateOpening) && strings.Contains(last, stateTools):
		return "state summary", true
	case s.Tools == 0 && n == 1 && strings.HasPrefix(last, webPageOpening):
		return "web page summary", true
	}
	return "", false
}

var _ timeline.HelperCaller = Profile{}
