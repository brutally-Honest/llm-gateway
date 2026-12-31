package timeline

import (
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/cost"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// Who made each call (spec 070): the main agent, or one named sub-agent. The rules, first
// match wins: the request's agent id; else today's text rules, marked guessed; else main.

// vagent is one sub-agent while the view is built. A nil *vagent is the main agent.
type vagent struct {
	id, parentID string
	sent         bool // a call carried its id
	parent       *vagent
	calls, work  []*vcall // every call; the ones that are no side calls
	tools        []*vtool // every tool call it made, seen by hooks alone included
	link         *vtool   // the agent tool call that started it
	name, typ    string
	label        string // the name, said to be a sub-agent's
	runs         []*vrun
	turn         *vturn // the turn it was started in
	// ends are the times something said it finished, with the client's word for how.
	ends   []agentEnd
	state  Mark
	totals Totals
	from   int64
	to     int64
}

type agentEnd struct {
	at     int64
	status string
}

// vrun is one run of a sub-agent while the view is built.
type vrun struct {
	kind, prompt string
	calls        []*vcall
	turn         *vturn
	from, to     int64
}

// nameOf is the sub-agent's name; "" for the main agent.
func (a *vagent) nameOf() string {
	if a == nil {
		return ""
	}
	return a.name
}

// parentName names the agent a sub-agent reports to.
func (a *vagent) parentName() string {
	if a == nil || a.parent == nil {
		return "the main agent"
	}
	return a.parent.name
}

func (a *vagent) depth() int {
	n := 0
	for p := a.parent; p != nil; p = p.parent {
		n++
	}
	return n
}

// models are the models of the agent's calls, side calls left out, in first-use order.
func (a *vagent) models() []string { return turnModels(a.work) }

// line is the sub-agent as its Agent call's line shows it.
func (a *vagent) line() *Spawned {
	if a == nil {
		return nil
	}
	s := &Spawned{ID: a.id, Name: a.name, Calls: a.totals.Calls, ToolCalls: a.totals.ToolCalls, RunMS: a.totals.RunMS,
		State: a.state, Cost: a.totals.Tokens.Cost}
	if m := a.models(); len(m) > 0 {
		s.Model = m[0]
	}
	return s
}

func (b *builder) agent(id string) *vagent {
	a, ok := b.agents[id]
	if !ok {
		a = &vagent{id: id}
		b.agents[id] = a
		b.agentList = append(b.agentList, a)
	}
	return a
}

// own gives every call and every tool call its owner, and decides the side calls.
func (b *builder) own() {
	b.agents = map[string]*vagent{}
	threadID := map[int]string{} // the agent id the hooks give the tool calls of a thread
	for _, t := range b.toolOrder {
		if t.call == nil || t.agentID == "" || t.call.fact.Thread < 0 {
			continue
		}
		if _, ok := threadID[t.call.fact.Thread]; !ok {
			threadID[t.call.fact.Thread] = t.agentID
		}
	}
	owners := make([]callOwner, len(b.calls))
	// a sub-agent that began as a copy of the main agent's conversation shares its thread: there
	// the calls with an id are the sub-agent's, and those without are the main agent's. A thread
	// that begins with an Agent call's prompt is the sub-agent's own: its calls without an id were
	// captured before the client sent one
	named := map[int]bool{}
	for i, c := range b.calls {
		owners[i] = ownerOf(b.in.Rules, b.in.Exchanges[c.id], c.fact)
		if owners[i].id != "" && c.fact.Thread >= 0 {
			named[c.fact.Thread] = true
			if c.fact.Asked && threadID[c.fact.Thread] == "" {
				threadID[c.fact.Thread] = owners[i].id
			}
		}
	}
	for i, c := range b.calls {
		o := owners[i]
		c.side, c.sideName = o.side, o.sideName
		id := o.id
		if id == "" && c.fact.Guess && (!named[c.fact.Thread] || c.fact.Asked) {
			th := c.fact.Thread
			if threadID[th] == "" {
				threadID[th] = guessedID(c.id)
			}
			id = threadID[th]
		}
		if id != "" {
			a := b.agent(id)
			a.sent = a.sent || o.id != ""
			if a.parentID == "" && o.parent != id {
				a.parentID = o.parent
			}
			c.owner = a
			a.calls = append(a.calls, c)
			if !c.side {
				a.work = append(a.work, c)
			}
		}
		// A call whose request the session file does not have cannot be told by it, but the file says
		// which subagent made it, so without one it is the main agent's.
		c.main = c.owner == nil && !c.side && (c.fact.Prompted || c.noRequest)
	}
	for _, t := range b.toolOrder {
		switch {
		case t.call != nil:
			t.owner = t.call.owner
		case t.agentID != "": // an agent type alone says how the session was started
			t.owner = b.agent(t.agentID)
			t.owner.sent = true
		}
		if t.owner != nil {
			t.owner.tools = append(t.owner.tools, t)
		}
	}
}

// guessedPrefix marks the id of a sub-agent no call and no hook gave one: the exchange its
// first call is.
const guessedPrefix = "call-"

func guessedID(exchange string) string { return guessedPrefix + exchange }

// readMessages splits the messages each call was newly sent into their parts. Only what came
// after the model's last reply is new: a request that starts a thread again (after a
// compaction, or an edited history) carries old prompts too. What a call that failed was sent
// comes again, in one message with what follows it: only what follows can start a row. The
// reports in it count for each call that was sent them.
func (b *builder) readMessages() {
	failed := map[*vagent]string{} // the last user message of an agent's call that failed, whole
	for _, c := range b.calls {
		if c.side {
			continue
		}
		last := failed[c.owner]
		var again []MessagePart
		for _, e := range c.msgs[c.fresh:] {
			x := *e
			if t, ok := b.whole(c, e); ok && last != "" && e.Role == "user" {
				// the client joins the two at a line's end, so a prompt that only begins with the same
				// letters is another one; so is one the user typed whole, after going back
				rest, ok := strings.CutPrefix(t, last)
				if ok && (rest == "" || rest[0] == '\n') && !b.promptedWhole(t, last) {
					x.Text, x.Omitted = last, 0
					again = append(again, b.partsOf(c, &x)...)
					if x.Text = strings.TrimSpace(rest); x.Text == "" {
						continue
					}
				}
			}
			c.parts = append(c.parts, b.partsOf(c, &x)...)
			if t, ok := b.whole(c, e); ok && e.Role == "user" {
				last = t
			}
		}
		if failed[c.owner] = last; !c.errored {
			failed[c.owner] = ""
		}
		for _, p := range append(again, c.parts...) {
			if p.Kind == PartReport || p.Kind == PartMessage && b.agents[p.Agent] != nil && b.agents[p.Agent] != c.owner {
				c.reads = append(c.reads, p)
			}
		}
	}
}

// promptedWhole reports whether a prompt hook gave the text of a user message as one prompt,
// which is another than failed, the message before it.
func (b *builder) promptedWhole(text, failed string) bool {
	if b.in.Prompts == nil || b.in.Rules == nil {
		return false
	}
	text = strings.TrimSpace(b.in.Rules.StripReminders(text))
	if text == strings.TrimSpace(b.in.Rules.StripReminders(failed)) {
		return false // only a reminder or a notice follows it
	}
	for _, h := range b.in.Hooks {
		if core.HarnessPhase(h.Phase) == core.PhasePrompt {
			if p, _ := b.in.Prompts.PromptOf(b.content(h.PayloadHash)); strings.TrimSpace(p) == text {
				return true
			}
		}
	}
	return false
}

// whole is the uncut text of a message; ok is false when it cannot be read back.
func (b *builder) whole(c *vcall, e *Entry) (text string, ok bool) {
	if e.Omitted == 0 {
		return e.Text, true
	}
	return wholeText(e, c.fact)
}

func (b *builder) partsOf(c *vcall, e *Entry) []MessagePart {
	text := e.Text
	if whole, ok := b.whole(c, e); ok {
		text = whole // the client may put the typed text last (spec 056 AC1)
	}
	if mr, ok := b.in.Rules.(MessageReader); ok {
		parts := mr.ReadMessage(e.Role, text)
		if n := len(parts); n > 0 && b.unread(c, e) {
			switch parts[n-1].Kind {
			case PartNote:
				parts[n-1].Kind, parts[n-1].Text = PartTyped, ""
			case PartCommand, PartReport, PartMessage:
				parts = append(parts, MessagePart{Kind: PartTyped})
			}
		}
		return parts
	}
	if e.Role != "user" {
		return nil
	}
	typed := text
	if b.in.Rules != nil {
		typed = b.in.Rules.StripReminders(text)
	}
	p := MessagePart{Kind: PartTyped, Text: text, Raw: text}
	if strings.TrimSpace(typed) == "" {
		if p.Kind = PartNote; b.unread(c, e) {
			p.Kind, p.Text = PartTyped, ""
		}
	}
	return []MessagePart{p}
}

// unread reports whether the end of a user message was cut off and cannot be read back. The
// client puts the typed text last, so such a message may well hold some (spec 056 E3).
func (b *builder) unread(c *vcall, e *Entry) bool {
	_, whole := wholeText(e, c.fact)
	return e.Role == "user" && e.Omitted > 0 && !whole
}

// linkAgents finds the agent tool call that started each sub-agent, by the finish notice,
// else the call's own result, else the prompt, and from it the parent, the name and the type.
func (b *builder) linkAgents() {
	rules, _ := b.in.Rules.(AgentCallReader)
	link := func(a *vagent, t *vtool) {
		if a == nil || t == nil || a.link != nil || t.spawned != nil || !t.isAgent() || t.owner == a {
			return
		}
		a.link, t.spawned = t, a
	}
	for _, c := range b.calls {
		for _, p := range c.reads {
			if a := b.agents[p.Agent]; a != nil && p.Kind == PartReport {
				link(a, b.tools[p.Tool])
				a.ends = append(a.ends, agentEnd{c.start, p.Status})
			}
		}
	}
	for _, t := range b.toolOrder {
		if t.isAgent() && t.spawned == nil && rules != nil {
			ids := rules.AgentIDs(t.resultText)
			for i := len(ids) - 1; i >= 0; i-- { // its own id stands last, after an answer that may name others
				link(b.agents[ids[i]], t)
			}
		}
	}
	byPrompt := map[string][]*vtool{} // the agent tool calls still unlinked
	for _, t := range b.toolOrder {
		if t.isAgent() && t.spawned == nil {
			p := agentPrompt(t.input)
			byPrompt[p] = append(byPrompt[p], t)
		}
	}
	for _, a := range b.agentList {
		if a.link != nil || len(a.work) == 0 || a.work[0].fact.Prompt == "" {
			continue
		}
		for _, t := range byPrompt[a.work[0].fact.Prompt] {
			if t.spawned == nil && (a.parentID == "" || t.owner != nil && t.owner.id == a.parentID) {
				link(a, t)
				break
			}
		}
	}
	for _, h := range b.in.Hooks {
		if a := b.agents[h.AgentID]; a != nil && core.HarnessPhase(h.Phase) == core.PhaseAgentEnd {
			a.ends = append(a.ends, agentEnd{at: h.ReceivedAt})
		}
	}
	for _, a := range b.agentList {
		p := b.agents[a.parentID]
		if p == nil && a.link != nil {
			p = a.link.owner
		}
		for q := p; q != nil; q = q.parent {
			if q == a { // never a loop, whatever the headers say
				p = nil
				break
			}
		}
		a.parent = p
		if a.link != nil && rules != nil {
			a.name, a.typ = rules.AgentTask(a.link.input)
		}
		if a.typ == "" {
			for _, t := range a.tools {
				if a.typ = t.agentType; a.typ != "" {
					break
				}
			}
		}
		if a.name == "" && a.link != nil {
			a.name = a.typ
		}
		if a.label = "Sub-agent " + a.name; a.name == "" {
			id := strings.TrimPrefix(a.id, guessedPrefix)
			a.name = "Subagent " + id[:min(4, len(id))]
			a.label = a.name
		}
	}
	// a parent before its children, else in order of the first call
	var sorted []*vagent
	placed := map[*vagent]bool{}
	var place func(a *vagent)
	place = func(a *vagent) {
		if placed[a] {
			return
		}
		placed[a] = true
		if a.parent != nil {
			place(a.parent)
		}
		sorted = append(sorted, a)
	}
	for _, a := range b.agentList {
		place(a)
	}
	b.agentList = sorted
}

// start is a main call that starts one or more rows of the turns list.
type start struct {
	c       *vcall
	prompt  bool   // typed text, or a separate session's message, starts a row
	typed   string // its text; "" when it could not be read back
	title   string // the part of it the title is made from; "" is all of it
	omitted int
	cmds    []MessagePart
	message bool // a separate session's message, with nothing typed after it
	hook    *promptHook
}

// startOf reads what a main call was sent as the rows it starts; nil when it starts none and
// joins the open turn. first is set for the session's first main call, whose request may
// hold the prompt further back.
func (b *builder) startOf(c *vcall, first bool) *start {
	s := &start{c: c}
	var other, typed []string
	for _, p := range c.parts {
		switch {
		case p.Kind == PartCommand:
			s.cmds = append(s.cmds, p)
		case p.Kind == PartTyped:
			typed = append(typed, p.Text)
		case p.Kind == PartMessage && b.agents[p.Agent] == nil:
			other = append(other, p.Raw)
		}
	}
	if first && len(typed)+len(other)+len(s.cmds) == 0 {
		for i := c.fresh - 1; i >= 0 && len(typed) == 0; i-- {
			for _, p := range b.partsOf(c, c.msgs[i]) {
				if p.Kind == PartTyped {
					typed = append(typed, p.Text)
				}
			}
		}
	}
	s.prompt = len(typed)+len(other) > 0
	switch s.typed = strings.Join(typed, "\n"); {
	case len(typed) > 0 && len(other) > 0:
		s.title, s.typed = s.typed, strings.Join(other, "\n\n")+"\n\n"+s.typed
	case len(other) > 0:
		s.typed, s.message = strings.Join(other, "\n\n"), true
	case len(typed) == 0 && len(s.cmds) == 0:
		return nil
	}
	for _, e := range c.msgs[c.fresh:] {
		if _, ok := wholeText(e, c.fact); e.Omitted > 0 && !ok {
			s.omitted += e.Omitted
		}
	}
	return s
}

// promptHooks are the session's prompt hooks that a turn may belong to: a typed prompt's and
// a separate session's message's. A notice or a sub-agent's message is a step's, never a
// row's; the same prompt delivered twice at once counts once.
func (b *builder) promptHooks() []*promptHook {
	const twice = int64(2 * time.Second)
	mr, _ := b.in.Rules.(MessageReader)
	var out []*promptHook
	for _, h := range sortHooks(b.in.Hooks) {
		if core.HarnessPhase(h.Phase) != core.PhasePrompt {
			continue
		}
		ph := &promptHook{at: h.ReceivedAt}
		if b.in.Prompts != nil {
			ph.text, _ = b.in.Prompts.PromptOf(b.content(h.PayloadHash))
		}
		if ph.text != "" && mr != nil {
			typed, stranger, known := false, false, false
			for _, p := range mr.ReadMessage("user", ph.text) {
				switch {
				case p.Kind == PartReport, p.Kind == PartNote, p.Kind == PartMessage && b.agents[p.Agent] != nil:
					known = true
				case p.Kind == PartMessage:
					stranger = true
				default:
					typed = true
				}
			}
			if !typed && !stranger && known {
				continue
			}
			ph.message = stranger && !typed
		} else if ph.text != "" && b.in.Background != nil && b.in.Background.IsBackgroundPrompt(ph.text) {
			continue
		}
		if n := len(out); n > 0 && ph.text != "" && out[n-1].text == ph.text && ph.at-out[n-1].at <= twice {
			continue
		}
		out = append(out, ph)
	}
	return out
}

// promptTurns splits the main agent's calls into turns: only a typed prompt, a "!" command
// or a separate session's message starts a row (AC7 to AC9). Every other main call joins the
// open turn, or the calls before the first prompt.
func (b *builder) promptTurns() {
	var mains []*vcall
	for _, c := range b.calls {
		switch {
		case c.side:
			b.side = append(b.side, c)
		case c.owner == nil:
			mains = append(mains, c)
		}
	}
	at := map[*vcall]*start{}
	for i, c := range mains {
		if s := b.startOf(c, i == 0); s != nil {
			at[c] = s
		}
	}
	hooks := b.promptHooks()
	b.matchHooks(mains, at, hooks)

	var turns []*vturn
	var before, open *vturn
	for i, c := range mains {
		if s := at[c]; s != nil {
			when := c.start
			if s.hook != nil {
				when = min(when, s.hook.at)
			}
			for j := range s.cmds {
				p := &s.cmds[j]
				open = &vturn{at: when, cmd: p, t: Turn{Kind: TurnCommand}}
				open.t.Command = &UserCommand{Waited: s.prompt || j+1 < len(s.cmds)}
				turns = append(turns, open)
			}
			if s.prompt {
				open = &vturn{at: when, text: s.typed, titleText: s.title, omitted: s.omitted}
				if s.hook != nil {
					open.hookPrompt = s.hook.text
				}
				if s.message {
					open.t.Kind = TurnMessage
				}
				turns = append(turns, open)
			}
			// a call that failed between the prompt and this one was the prompt's first try
			for j := i - 1; j >= 0 && at[mains[j]] == nil && mains[j].start >= when && (mains[j].errored || !mains[j].main); j-- {
				b.move(mains[j], open)
			}
		}
		if open == nil {
			if before == nil {
				before = &vturn{at: c.start}
			}
			b.move(c, before)
			continue
		}
		b.move(c, open)
	}
	alone := map[*vturn]bool{} // the turns of the prompts no call answered
	for _, h := range hooks {
		if !h.used {
			t := &vturn{at: h.at, hookText: h.text, t: Turn{HooksOnly: true}}
			if h.message {
				t.t.Kind = TurnMessage
			}
			turns, alone[t] = append(turns, t), true
		}
	}
	sort.SliceStable(turns, func(i, j int) bool { return turns[i].at < turns[j].at })
	for i, t := range turns {
		t.t.N = i + 1
	}
	b.turns = turns
	// A call that failed with nothing of its request stored, or whose session file does not have
	// the request, cannot say which prompt it was
	// for: a prompt that no other call answered, and that came just before it, was its own.
	for _, c := range mains {
		if !c.noRequest && (!c.errored || c.fact.Thread >= 0) {
			continue
		}
		if t := b.turnAt(c.start); alone[t] && t.at <= c.start {
			t.t.HooksOnly, t.hookPrompt = false, t.hookText
			b.move(c, t)
		}
	}
	if before != nil && len(before.calls) > 0 {
		turns = append([]*vturn{before}, turns...)
	}
	b.turns = turns
}

// move puts a call into turn t, out of the one it was in.
func (b *builder) move(c *vcall, t *vturn) {
	if c.turn != nil {
		c.turn.calls = slices.DeleteFunc(c.turn.calls, func(x *vcall) bool { return x == c })
	}
	c.turn = t
	t.calls = append(t.calls, c)
	sort.SliceStable(t.calls, func(i, j int) bool { return t.calls[i].n < t.calls[j].n })
}

// matchHooks gives each prompt its hook. The hook with the prompt's own text comes first,
// whatever the client did in between; then, for a prompt whose text says something else (a
// slash command, a body not stored), the latest one before the call; and last a hook may
// show that a message with no typed text of its own did carry a typed prompt.
func (b *builder) matchHooks(mains []*vcall, at map[*vcall]*start, hooks []*promptHook) {
	const skew = int64(time.Second)
	norm := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	body := func(s string) string {
		if b.in.Rules != nil {
			return norm(b.in.Rules.StripReminders(s))
		}
		return norm(s)
	}
	pick := func(after, until int64, message bool, fits func(h *promptHook) bool) *promptHook {
		var out *promptHook
		for _, h := range hooks {
			if !h.used && h.message == message && h.at > after && h.at <= until && fits(h) {
				out = h
			}
		}
		if out != nil {
			out.used = true
		}
		return out
	}
	any := func(*promptHook) bool { return true }
	const start0 = int64(-1 << 62)

	prev := start0
	for _, c := range mains {
		s := at[c]
		if s == nil || !s.prompt {
			continue
		}
		text := body(s.typed)
		s.hook = pick(prev, c.start+skew, s.message, func(h *promptHook) bool {
			t := norm(h.text)
			return t != "" && strings.Contains(text, t)
		})
		prev = c.start
	}
	prev = start0
	for i, c := range mains {
		s := at[c]
		if s == nil || !s.prompt {
			continue
		}
		until := c.start + skew
		for _, n := range mains[i+1:] {
			if at[n] != nil {
				until = min(until, n.start-1)
				break
			}
		}
		if s.hook == nil {
			s.hook = pick(prev, until, s.message, any)
		}
		prev = c.start
	}
	prev = start0
	for _, c := range mains {
		if s := at[c]; s == nil && c.main && slices.ContainsFunc(c.parts, func(p MessagePart) bool { return p.Kind == PartNote }) {
			if h := pick(prev, c.start+skew, false, func(h *promptHook) bool { return h.text != "" }); h != nil {
				at[c] = &start{c: c, prompt: true, hook: h}
			}
		}
		prev = c.start
	}
}

// turnFor is the turn a time outside the main agent's calls falls in; a session with no
// turn at all gets the row for the calls before the first prompt.
func (b *builder) turnFor(at int64) *vturn {
	if t := b.turnAt(at); t != nil {
		return t
	}
	if len(b.turns) == 0 {
		b.turns = []*vturn{{at: at}}
	}
	return b.turns[0]
}

// agentRuns splits each sub-agent's calls into its runs, gives them the turn they belong to,
// and works out its figures. A run starts with the task, and with every message the agent is
// sent, while it works or after it finished.
func (b *builder) agentRuns() {
	for _, a := range b.agentList {
		var cur *vrun
		for i, c := range a.work {
			kind := ""
			var asks []string
			for _, p := range c.parts {
				if (p.Kind == PartTyped || p.Kind == PartOrder) && (cur == nil || p.Text != cur.prompt || cur.finished()) {
					if kind = RunMessage; p.Text != "" {
						asks = append(asks, p.Text)
					}
				}
			}
			prompt := strings.Join(asks, "\n\n")
			if kind == "" && cur != nil && cur.finished() && slices.ContainsFunc(c.parts, func(p MessagePart) bool {
				return p.Kind == PartReport || p.Kind == PartMessage
			}) {
				kind = RunMessage // a report or a message woke it up
			}
			if i == 0 {
				if kind = RunTask; prompt == "" {
					prompt = c.fact.Prompt
				}
			}
			if kind != "" {
				cur = &vrun{kind: kind, prompt: prompt, from: c.start}
				a.runs = append(a.runs, cur)
			}
			cur.calls = append(cur.calls, c)
			cur.to = max(cur.to, c.end)
			for _, t := range c.tools {
				if _, to, _, ok := t.span(); ok {
					cur.to = max(cur.to, to)
				}
			}
		}
		b.agentTurns(a)
		b.agentFigures(a)
	}
	// Tool calls seen only by hooks go to the turn their first hook falls in.
	for _, t := range b.toolOrder {
		switch {
		case !t.hookOnly:
			t.turn = t.call.turn
		case t.owner != nil:
			t.turn = t.owner.turn
		default:
			if t.turn = b.turnAt(t.firstHook); t.turn == nil && len(b.agentList) > 0 {
				t.turn = b.turnFor(t.firstHook) // the split counts it, so a row shows it
			}
			if t.turn != nil {
				t.turn.hookOnly = append(t.turn.hookOnly, t)
			}
		}
	}
	b.splitTotals()
}

// finished reports whether a call ended its agent's work: it answered and asked for no tool.
func finished(c *vcall) bool { return !c.errored && len(c.tools) == 0 }

func (r *vrun) finished() bool { return finished(r.calls[len(r.calls)-1]) }

// agentTurns gives the sub-agent and its runs their turns: the task's is the turn of the
// call that started it, however late the sub-agent ran (E4); a later run's is the turn open
// when it began.
func (b *builder) agentTurns(a *vagent) {
	for _, c := range a.calls {
		a.from, a.to = first(a.from, c.start), max(a.to, c.end)
	}
	for _, t := range a.tools {
		if t.firstHook > 0 {
			a.from, a.to = first(a.from, t.firstHook), max(a.to, t.firstHook, t.end)
		}
	}
	if a.link != nil {
		if a.link.call != nil {
			a.turn = a.link.call.turn
		} else if a.link.owner != nil {
			a.turn = a.link.owner.turn
		}
	}
	if a.turn == nil {
		a.turn = b.turnFor(a.from)
	}
	a.turn.t.Agents = append(a.turn.t.Agents, a.id)
	for _, r := range a.runs {
		r.turn = a.turn
		if r.kind != RunTask {
			r.turn = b.turnFor(r.from)
		}
		for _, c := range r.calls {
			c.turn = r.turn
			r.turn.calls = append(r.turn.calls, c)
		}
	}
}

// first is the earlier of two times, 0 being unknown.
func first(a, b int64) int64 {
	if a == 0 || b > 0 && b < a {
		return b
	}
	return a
}

// agentFigures sets the sub-agent's totals and its state.
func (b *builder) agentFigures(a *vagent) {
	a.totals = b.totalsOf(a.calls, a.tools)
	var runs [][2]int64
	for _, r := range a.runs {
		runs = append(runs, [2]int64{r.from, r.to})
	}
	if len(a.runs) == 0 { // seen by hooks or side calls alone
		runs = [][2]int64{{a.from, a.to}}
	}
	a.totals.RunMS = ms(union(runs, a.from, max(a.to, a.from)))

	from, last := a.from, (*vcall)(nil)
	if n := len(a.runs); n > 0 {
		r := a.runs[n-1]
		from, last = r.from, r.calls[len(r.calls)-1]
	}
	ended, status := false, ""
	for _, e := range a.ends {
		if e.at >= from {
			if ended = true; e.status != "" {
				status = e.status
			}
		}
	}
	// an Agent call that ran on after the sub-agent's last call waited for it and is over
	if a.link != nil && last != nil && !a.link.hookOnly && a.link.end > last.start {
		ended = true
	}
	switch {
	case status == "failed", last != nil && last.errored && (ended || !b.in.Active):
		a.state = Mark{"✗", "failed"}
	case status == "stopped", status == "killed":
		a.state = Mark{"■", "stopped"}
	case last != nil && finished(last), status != "":
		a.state = Mark{"✓", "done"}
	case !ended && b.in.Active:
		a.state = Mark{"●", "running"}
	default:
		a.state = Mark{"■", "stopped"}
	}
}

// totalsOf are the figures of a set of calls and tool calls of one agent, running time left
// out. Model time leaves side calls out, as a turn's does.
func (b *builder) totalsOf(calls []*vcall, tools []*vtool) Totals {
	t := Totals{Calls: len(calls), ToolCalls: len(tools)}
	const far = int64(1) << 62
	var usages []CallUsage
	var model, run [][2]int64
	for _, c := range calls {
		if c.usage != nil {
			usages = append(usages, *c.usage)
		}
		if !c.side {
			model = append(model, [2]int64{c.start, c.end})
			if c.ownErr {
				t.Failed++
			}
		}
	}
	for _, x := range tools {
		if x.chip == ChipFailed {
			t.Failed++
		}
		if from, to, _, ok := x.span(); ok && !x.isAgent() {
			run = append(run, [2]int64{from, to})
		}
	}
	t.ModelMS, t.ToolMS, t.Tokens = ms(union(model, 0, far)), ms(union(run, 0, far)), tokenLine(usages)
	return t
}

// UnknownTokens is the total of a session whose file is no longer understood: a sum of only the
// calls read before that would look like the session's.
func UnknownTokens(calls int) TokenLine {
	return TokenLine{Incomplete: true, Cost: cost.Total{NoUsage: max(1, calls)}.JSON()}
}

func tokenLine(usages []CallUsage) TokenLine {
	sum := Summarize(usages).Total
	return TokenLine{Input: sum.Input.Value, Output: sum.Output.Value, CacheWrite: sum.CacheWrite.Value,
		CacheRead: sum.CacheRead.Value, Incomplete: sum.Incomplete(), Cost: sum.Cost.JSON()}
}

// splitTotals sets the session's figures as main and sub-agents, when it has any.
func (b *builder) splitTotals() {
	if len(b.agentList) == 0 {
		return
	}
	var mainCalls, subCalls []*vcall
	var mainTools, subTools []*vtool
	for _, c := range b.calls {
		if c.owner == nil {
			mainCalls = append(mainCalls, c)
		} else {
			subCalls = append(subCalls, c)
		}
	}
	for _, t := range b.toolOrder {
		if t.owner == nil {
			mainTools = append(mainTools, t)
		} else {
			subTools = append(subTools, t)
		}
	}
	s := &Split{Main: b.totalsOf(mainCalls, mainTools), Subagents: b.totalsOf(subCalls, subTools), Agents: len(b.agentList)}
	s.Subagents.ModelMS, s.Subagents.ToolMS = 0, 0 // the agents' own times, added up
	for _, a := range b.agentList {
		s.Subagents.RunMS += a.totals.RunMS
		s.Subagents.ModelMS += a.totals.ModelMS
		s.Subagents.ToolMS += a.totals.ToolMS
	}
	if b.in.Source.ReadState == store.ReadUnknown {
		s.Main.Tokens, s.Subagents.Tokens = UnknownTokens(len(mainCalls)), UnknownTokens(len(subCalls))
	}
	b.split = s
}

// renderAgents turns the built sub-agents into the view's list.
func (b *builder) renderAgents(v *View) {
	base, _ := b.sessionRange()
	for _, a := range b.agentList {
		x := Agent{ID: a.id, Name: a.name, Type: a.typ, Models: a.models(), Depth: a.depth(), Guessed: !a.sent,
			State: a.state, From: rfc(a.from), To: rfc(a.to), Totals: a.totals, Turn: a.turn.t.N, Runs: []Run{}}
		if a.parent != nil {
			x.Parent = a.parent.id
		}
		if a.link != nil {
			x.ToolID = a.link.id
		}
		for i, r := range a.runs {
			var tools []*vtool
			for _, c := range r.calls {
				tools = append(tools, c.tools...)
			}
			sum := b.totalsOf(r.calls, tools)
			y := Run{N: i + 1, Kind: r.kind, Turn: r.turn.t.N, From: rfc(r.from), To: rfc(r.to), OffsetMS: ms(max(0, r.from-base)),
				RunMS: ms(max(0, r.to-r.from)), ModelMS: sum.ModelMS, ToolMS: sum.ToolMS, Calls: sum.Calls, ToolCalls: sum.ToolCalls,
				Failed: sum.Failed, Steps: []Step{}}
			prompt := r.prompt
			if b.in.Rules != nil {
				prompt = b.in.Rules.StripReminders(prompt)
			}
			y.Prompt, y.PromptOmitted = cut(strings.TrimSpace(prompt), b.in.textLimit())
			if last := r.calls[len(r.calls)-1]; finished(last) {
				y.Answer, y.AnswerOmitted = cut(strings.Join(last.texts, "\n\n"), b.in.textLimit())
			}
			for j, c := range r.calls {
				y.Steps = append(y.Steps, b.step(c, j == len(r.calls)-1))
			}
			x.Runs = append(x.Runs, y)
		}
		for _, t := range a.tools {
			if t.hookOnly {
				l := b.toolLine(t)
				if a.state.Word == "running" && l.Chip == ChipUnmatched {
					l.Chip, l.State = ChipPending, chipMark(ChipPending) // its call may still be on its way
				}
				x.HookTools = append(x.HookTools, l)
			}
		}
		v.Agents = append(v.Agents, x)
	}
	if b.split != nil {
		for _, t := range v.Turns {
			b.split.Main.RunMS += t.ClockMS
		}
	}
}

// renderCommand fills a "!" command's turn.
func (b *builder) renderCommand(vt *vturn) {
	t, p := &vt.t, vt.cmd
	limit := b.in.textLimit()
	t.Prompt, t.Reminders = p.Text, []string{}
	t.Title, t.synthetic = cutRunes(strings.Join(strings.Fields(p.Text), " "), titleRunes), true
	c := t.Command
	var n int
	c.Text, c.Omitted = cut(p.Text, limit)
	c.Stdout, n = cut(strings.TrimRight(p.Stdout, "\n"), limit)
	c.Omitted += n
	c.Stderr, n = cut(strings.TrimRight(p.Stderr, "\n"), limit)
	c.Omitted += n
}

// readLines are the reports and messages a call was given, one line each: a sub-agent's
// report stands for the message it sent with it.
func (b *builder) readLines(c *vcall) []Read {
	var out []Read
	has := map[Read]bool{}
	add := func(r Read) {
		if !has[r] {
			has[r] = true
			out = append(out, r)
		}
	}
	reported := map[string]bool{}
	for _, p := range c.reads {
		if p.Kind == PartReport {
			reported[p.Agent] = true
		}
	}
	for _, p := range c.reads {
		a, t := b.agents[p.Agent], b.tools[p.Tool]
		switch {
		case p.Kind == PartMessage && reported[p.Agent]:
		case p.Kind == PartMessage:
			add(Read{Kind: ReadMessage, Agent: a.id, Name: a.name, Text: "Read a message from " + a.name})
		case a != nil:
			add(Read{Kind: ReadReport, Agent: a.id, Name: a.name, Text: "Read the report from " + a.name})
		case t != nil && t.isAgent():
			name := cmpName(b.agentCallName(t), p.Text)
			add(Read{Kind: ReadReport, Name: name, Text: "Read the report from " + name})
		default:
			name := p.Text
			if t != nil {
				name = cmpName(b.summaryText(t.sum), name)
			}
			text := "Read the result of a background command"
			if p.Status == "" {
				text = "Read an update from a background command"
			}
			add(Read{Kind: ReadReport, Name: cutRunes(name, titleRunes), Text: text})
		}
	}
	return out
}

func cmpName(name, other string) string {
	if name != "" {
		return name
	}
	if other != "" {
		return other
	}
	return "a subagent"
}

// agentCallName is the description an agent tool call gives its sub-agent.
func (b *builder) agentCallName(t *vtool) string {
	if r, ok := b.in.Rules.(AgentCallReader); ok {
		name, _ := r.AgentTask(t.input)
		return name
	}
	return ""
}

// addedBy names what a call's messages added to its context beside the last reply and the
// tool results.
func addedBy(p, c *vcall) []string {
	if c.owner != nil {
		for _, x := range c.parts {
			if x.Kind == PartOrder || x.Kind == PartTyped {
				return []string{"a message to it"}
			}
		}
	}
	var out []string
	if len(c.reads) > 0 {
		out = append(out, plural(len(c.reads), "report or message", "reports and messages"))
	}
	if c.owner == nil && c.turn != p.turn && c.turn != nil {
		switch c.turn.t.Kind {
		case TurnCommand:
			out = append(out, "your ! command")
		case TurnMessage:
			out = append(out, "a message from another session")
		default:
			out = append(out, "your next prompt")
		}
	}
	return out
}

// AgentRef names a sub-agent.
type AgentRef struct{ ID, Name string }

// ToolAgents maps the id of each tool call a sub-agent made to that sub-agent. A tool call
// that is not in it is the main agent's.
func (v View) ToolAgents() map[string]AgentRef {
	out := map[string]AgentRef{}
	for _, a := range v.Agents {
		ref := AgentRef{a.ID, a.Name}
		for _, r := range a.Runs {
			for _, s := range r.Steps {
				for _, l := range s.Tools {
					out[l.ID] = ref
				}
			}
		}
		for _, l := range a.HookTools {
			out[l.ID] = ref
		}
	}
	return out
}
