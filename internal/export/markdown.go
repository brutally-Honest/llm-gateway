// Package export renders a session view as Markdown for `gateway export` (spec 051 #26).
// It reads the timeline view only, which is built from canonical events, so it knows no
// provider and no client. It holds no raw request or response body: the story of the
// session, not its wire bytes.
//
// Everything in a view can come from a prompt, a file name or a host, so none of it may
// shape the document: identifiers (paths, names, hosts, models) go in code spans, other
// inline text is flattened to one line with its Markdown characters escaped, and prompts
// and answers are block quotes with every line break normalised first.
package export

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// Warning opens every export. The export carries prompts, replies and tool output as
// they were sent, and nothing is redacted (ADR 0005).
const Warning = "> **Warning:** this file holds prompts, replies and tool output as sent, " +
	"secrets included. Nothing is redacted (ADR 0005). Share it only with people who may see them."

// IncompleteNote is the line an export carries when some stored content could not be read.
const IncompleteNote = "> **Incomplete:** Some content could not be read; this export is incomplete."

// Markdown renders v. The output always ends with a newline.
func Markdown(v timeline.View) string { return MarkdownWith(v, false) }

// MarkdownWith is Markdown that also says so, right under the warning, when incomplete is
// true: some stored content the view refers to could not be read.
func MarkdownWith(v timeline.View, incomplete bool) string {
	var b strings.Builder
	b.WriteString(Warning + "\n\n")
	session(&b, v, incomplete)
	return b.String()
}

// session writes one session's document after the warning: the incomplete note when
// incomplete, then the overview, turns and lists. A several-session export writes it once
// per session under one warning.
func session(b *strings.Builder, v timeline.View, incomplete bool) {
	if incomplete {
		b.WriteString(IncompleteNote + "\n\n")
	}
	overview(b, v.Overview)
	whoDidWhat(b, v)
	for _, t := range v.Turns {
		turn(b, t)
	}
	for _, bt := range v.Between {
		fmt.Fprintf(b, "## Between turns (after turn %d)\n\n", bt.After)
		if s := join(esc(bt.Title), bt.At); s != "" {
			b.WriteString(s + "\n\n")
		}
		quote(b, bt.Text)
		effects(b, bt.Effects, "")
		b.WriteString("\n")
	}
	if len(v.SideCalls) > 0 {
		b.WriteString("## Side calls\n\n")
		for _, s := range v.SideCalls {
			who := ""
			if s.Agent != "" {
				who = " for " + code(s.Agent)
			}
			fmt.Fprintf(b, "- %s: %s (%s)%s\n", s.At, code(s.Name), esc(s.Status), who)
		}
		b.WriteString("\n")
	}
	subagents(b, v.Agents)
	files(b, v.Files)
	commands(b, v.Commands)
	sites(b, v.Sites)
}

func overview(b *strings.Builder, o timeline.Overview) {
	title := esc(o.Title)
	if title == "" {
		title = "Session"
	}
	fmt.Fprintf(b, "# %s\n\n", title)
	row := func(k, val string) {
		if val != "" {
			fmt.Fprintf(b, "- %s: %s\n", k, val)
		}
	}
	row("Client", code(o.Client))
	row("Session key", code(o.Key))
	row("Status", esc(strings.TrimSpace(o.Status.Glyph+" "+o.Status.Word)))
	row("From", o.From)
	row("To", o.To)
	if o.FolderFull != "" {
		row("Folder", code(o.FolderFull))
	} else {
		row("Folder", code(o.Folder))
	}
	row("Account", accountText(o.Account))
	models := make([]string, len(o.Models))
	for i, m := range o.Models {
		models[i] = code(m)
	}
	row("Models", strings.Join(models, ", "))
	row("Turns", fmt.Sprint(o.Turns))
	if o.UserCommands > 0 {
		row("Commands you ran (`!`)", fmt.Sprint(o.UserCommands))
	}
	row("Model calls", fmt.Sprint(o.Calls))
	tk := o.Tokens
	incomplete := ""
	if tk.Incomplete {
		incomplete = " (incomplete)"
	}
	row("Tokens", fmt.Sprintf("input %s, output %s, cache write %s, cache read %s%s",
		num(tk.Input), num(tk.Output), num(tk.CacheWrite), num(tk.CacheRead), incomplete))
	row("Cost", costText(tk))
	row("Note", esc(o.Empty))
	b.WriteString("\n")
}

// accountText is the session's account: the user's name for it with its folder, the folder
// alone, or unknown; then the organisation labels.
func accountText(a timeline.Account) string {
	parts := make([]string, 0, 2+len(a.Orgs))
	if a.Label != "" {
		parts = append(parts, code(a.Label))
	}
	if a.Name != "" {
		parts = append(parts, code(a.Folder))
	}
	for _, o := range a.Orgs {
		parts = append(parts, code(o))
	}
	return strings.Join(parts, ", ")
}

// costText is the session's cost: unknown when no call was priced, a figure otherwise,
// said to be partial when some model has no price.
func costText(tk timeline.TokenLine) string {
	c := tk.Cost
	if c.Priced == 0 {
		return "unknown"
	}
	s := "$" + c.USD
	if c.Partial {
		s += " (partial"
		if len(c.NoPriceModels) > 0 {
			names := make([]string, len(c.NoPriceModels))
			for i, m := range c.NoPriceModels {
				names[i] = code(m)
			}
			s += "; no price for " + strings.Join(names, ", ")
		}
		s += ")"
	}
	return s
}

func turn(b *strings.Builder, t timeline.Turn) {
	fmt.Fprintf(b, "## Turn %d\n\n", t.N)
	var meta []string
	if t.At != "" {
		meta = append(meta, t.At)
	}
	for _, m := range t.Models {
		meta = append(meta, code(m))
	}
	if t.Background {
		meta = append(meta, "started by the client for a background task")
	}
	if t.Kind == timeline.TurnMessage {
		meta = append(meta, "a message from a separate session")
	}
	if t.CallsUnread {
		meta = append(meta, "model calls not read")
	} else if t.HooksOnly {
		meta = append(meta, "hooks only: no model call captured")
	}
	if len(meta) > 0 {
		b.WriteString(strings.Join(meta, " | ") + "\n\n")
	}
	if t.Command != nil {
		userCommand(b, *t.Command) // its prompt is the command again
	} else {
		quote(b, t.Prompt)
	}
	if t.PromptSource == timeline.PromptFromHook {
		b.WriteString("(prompt taken from the client's prompt hook: the stored request held no typed text)\n\n")
	}
	if t.MessageOmitted > 0 {
		fmt.Fprintf(b, "(the last %d bytes of this message are not shown here; the stored request is complete)\n\n", t.MessageOmitted)
	}
	for _, s := range t.Steps {
		step(b, s, "")
	}
	if len(t.HookTools) > 0 {
		b.WriteString("Tools seen by hooks only:\n\n")
		for _, tl := range t.HookTools {
			toolLine(b, tl, "")
		}
		b.WriteString("\n")
	}
	if len(t.Loose) > 0 {
		b.WriteString("Effects not tied to a tool call:\n\n")
		effects(b, t.Loose, "")
		b.WriteString("\n")
	}
	if t.Answer != "" {
		b.WriteString("**Answer**\n\n")
		quote(b, t.Answer)
	}
	if t.End != nil {
		fmt.Fprintf(b, "Turn ended: %s\n\n", esc(strings.TrimSpace(t.End.Glyph+" "+t.End.Word)))
	}
}

func step(b *strings.Builder, s timeline.Step, indent string) {
	head := fmt.Sprintf("Call %d", s.N)
	if s.Agent != "" {
		head += " (" + code(s.Agent) + ")"
	}
	head += ": " + esc(s.Did)
	if s.Errored {
		head += " [errored " + esc(s.Status) + "]"
	}
	b.WriteString(indent + "- " + head + "\n")
	for _, r := range s.Reads {
		b.WriteString(indent + "  - " + esc(r.Text) + "\n")
	}
	for _, tl := range s.Tools {
		toolLine(b, tl, indent+"  ")
	}
	effects(b, s.Several, indent+"  ")
	b.WriteString("\n")
}

func toolLine(b *strings.Builder, t timeline.ToolLine, indent string) {
	s := fmt.Sprintf("%s- Tool %s [%s]", indent, code(t.Name), esc(t.State.Word))
	if t.Summary != "" {
		s += ": " + esc(t.Summary)
	}
	if t.FirstError != "" {
		s += " (error: " + esc(t.FirstError) + ")"
	}
	b.WriteString(s + "\n")
	effects(b, t.Effects, indent+"  ")
	if a := t.Spawned; a != nil {
		fmt.Fprintf(b, "%s  - Started subagent %s (%s), %s\n", indent, code(a.Name), esc(a.State.Word), count(a.Calls, "call"))
	}
	if t.Sub != nil {
		fmt.Fprintf(b, "%s  - Sub-agent %s, %d calls\n", indent, code(t.Sub.Label), t.Sub.Calls)
		for _, st := range t.Sub.Steps {
			step(b, st, indent+"    ")
		}
	}
}

func effects(b *strings.Builder, es []timeline.EffectLine, indent string) {
	for _, e := range es {
		fmt.Fprintf(b, "%s- %s\n", indent, effectText(e))
	}
}

// effectText is one effect as a line: a file change, read or search, or a connection.
func effectText(e timeline.EffectLine) string {
	var s string
	if e.Host != "" {
		s = fmt.Sprintf("Network %s", code(fmt.Sprintf("%s:%d", e.Host, e.Port)))
		if e.Up > 0 || e.Down > 0 {
			s += fmt.Sprintf(" (up %d B, down %d B)", e.Up, e.Down)
		}
	} else {
		path := e.FullPath
		if path == "" {
			path = e.Path
		}
		kind := e.Kind
		if kind == "" {
			kind = "effect"
		}
		s = esc(kind) + " " + code(path)
		if e.Change != "" {
			s += " (" + esc(e.Change)
			if e.Added > 0 || e.Removed > 0 {
				s += fmt.Sprintf(", +%d -%d", e.Added, e.Removed)
			}
			s += ")"
		}
	}
	if e.Outcome != "" {
		s += " " + esc(e.Outcome)
	}
	if e.Detail != "" {
		s += ": " + esc(e.Detail)
	}
	return s
}

func files(b *strings.Builder, f timeline.FilesList) {
	b.WriteString("## Files\n\n")
	if len(f.Changed) == 0 && len(f.Read) == 0 && len(f.Searches) == 0 {
		b.WriteString(orNone(esc(f.Empty)) + "\n\n")
		return
	}
	if len(f.Changed) > 0 {
		b.WriteString("Changed:\n\n")
		for _, c := range f.Changed {
			counts := "line counts unknown"
			if c.Lines {
				counts = fmt.Sprintf("+%d -%d", c.Added, c.Removed)
			}
			fmt.Fprintf(b, "- %s (%s, %d changes)\n", code(first(c.FullPath, c.Path)), counts, len(c.Changes))
		}
		b.WriteString("\n")
	}
	if len(f.Read) > 0 {
		b.WriteString("Read:\n\n")
		for _, r := range f.Read {
			fmt.Fprintf(b, "- %s (%d reads)\n", code(first(r.FullPath, r.Path)), r.Count)
		}
		b.WriteString("\n")
	}
	if len(f.Searches) > 0 {
		b.WriteString("Searches:\n\n")
		for _, s := range f.Searches {
			fmt.Fprintf(b, "- %s: %s\n", code(s.Name), esc(s.Summary))
		}
		b.WriteString("\n")
	}
	if f.Coverage != "" {
		b.WriteString(esc(f.Coverage) + "\n\n")
	}
}

func commands(b *strings.Builder, c timeline.CommandsList) {
	b.WriteString("## Commands\n\n")
	if len(c.Yours) > 0 {
		b.WriteString("You ran:\n\n")
		for _, y := range c.Yours {
			fmt.Fprintf(b, "- turn %d: %s\n", y.Turn, code(y.Text))
		}
		b.WriteString("\n")
	}
	if len(c.Items) == 0 {
		if len(c.Yours) > 0 {
			return
		}
		b.WriteString(orNone(esc(c.Empty)) + "\n\n")
		return
	}
	b.WriteString("The agents ran:\n\n")
	for _, it := range c.Items {
		fmt.Fprintf(b, "- [%s] %s\n", esc(it.State.Word), code(it.Summary))
	}
	b.WriteString("\n")
}

func sites(b *strings.Builder, s timeline.SitesList) {
	b.WriteString("## Sites\n\n")
	if len(s.Items) == 0 {
		b.WriteString(orNone(esc(s.Empty)) + "\n\n")
		return
	}
	for _, it := range s.Items {
		fmt.Fprintf(b, "- %s: %d connections (up %d B, down %d B)\n",
			code(fmt.Sprintf("%s:%d", it.Host, it.Port)), it.Connections, it.Up, it.Down)
	}
	if u := s.Unassigned; u != nil {
		fmt.Fprintf(b, "\nUnassigned: %d connections seen while the session ran, first to %s at %s\n", u.Count, code(u.Host), u.At)
	}
	if s.Coverage != "" {
		b.WriteString("\n" + esc(s.Coverage) + "\n")
	}
	b.WriteString("\n")
}

// opensHTML is a "<" that starts a line, after any quote or list markers: there it can open
// an HTML block, such as a comment that hides the rest of the document.
var opensHTML = regexp.MustCompile(`^([ \t]*(?:(?:>|[-*+]|\d{1,9}[.)])[ \t]*)*)<`)

// quote writes text as a block quote, so a prompt or answer with its own headings or
// fences cannot break the document's structure; it writes nothing for empty text. Every
// kind of line break (CRLF, a lone CR) ends a quoted line, as Markdown reads them all as
// line ends.
func quote(b *strings.Builder, text string) {
	if text == "" {
		return
	}
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	for _, l := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		b.WriteString("> " + opensHTML.ReplaceAllString(l, `${1}\<`) + "\n")
	}
	b.WriteString("\n")
}

// code is s as one CommonMark code span: whitespace runs collapse to one space, the fence
// is one backtick longer than the longest run inside, and the text is padded with a space
// when it starts or ends with a backtick. Empty text gives "".
func code(s string) string {
	s = oneLine(s)
	if s == "" {
		return ""
	}
	longest, run := 0, 0
	for _, r := range s {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", longest+1)
	if s[0] == '`' || s[len(s)-1] == '`' {
		s = " " + s + " "
	}
	return fence + s + fence
}

// esc is s as one line of plain Markdown text: whitespace runs collapse and every
// character Markdown reads as syntax is escaped, so it cannot form a link, emphasis,
// heading, HTML or a table cell.
func esc(s string) string {
	s = oneLine(s)
	var b strings.Builder
	for _, r := range s {
		if strings.ContainsRune("\\`*_[]()<>#!|~&", r) {
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// count is "1 call" or "3 calls".
func count(n int, one string) string {
	if n != 1 {
		one += "s"
	}
	return fmt.Sprintf("%d %s", n, one)
}

func first(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func join(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " | ")
}

// oneLine collapses every run of whitespace, line breaks included, to one space.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func num(p *int64) string {
	if p == nil {
		return "unknown"
	}
	return fmt.Sprint(*p)
}

func orNone(s string) string {
	if s == "" {
		return "None."
	}
	return s
}
