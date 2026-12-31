package timeline

import (
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// maxLook is how many "Needs a look" items show before "and N more".
const maxLook = 8

// byUse lists the models of the last count, the most used first: by the first count, then by
// the next where that one says the same, then by name.
func byUse(counts ...map[string]int) []string {
	names := slices.Collect(maps.Keys(counts[len(counts)-1]))
	slices.SortFunc(names, func(a, b string) int {
		for _, n := range counts {
			if n[a] != n[b] {
				return n[b] - n[a]
			}
		}
		return strings.Compare(a, b)
	})
	return names
}

// titleRunes is the longest title taken from a prompt.
const titleRunes = 120

// overview builds the top of the page (AC2): title, status, range, folder, model and
// client, the five cards, "Needs a look", tokens and the side calls.
func (b *builder) overview(v *View) {
	o := Overview{Client: b.in.Session.Client, Key: b.in.Session.SessionKey, Models: []string{}, NeedsLook: []LookItem{}}
	o.SessionOrigin = b.origin()
	o.Status = Mark{"■", "ended"}
	if b.in.Active {
		o.Status = Mark{"●", "active"}
	}
	o.FolderFull, o.Folder = b.folder, FolderDisplay(b.folder, b.in.Home)
	o.Account = AccountOf(b.accountFolder(b.in.Hooks), b.in.Home, b.in.Orgs)

	from, to := b.sessionRange()
	o.From, o.To = rfc(from), rfc(to)
	models, main, all := map[string]int{}, map[string]int{}, map[string]int{}
	var usages []CallUsage
	for _, c := range b.calls {
		if c.usage == nil {
			continue
		}
		usages = append(usages, *c.usage)
		if c.usage.Model == UnknownModel {
			continue
		}
		all[c.usage.Model]++
		if !c.side {
			models[c.usage.Model]++
			if c.owner == nil {
				main[c.usage.Model]++
			}
		}
	}
	o.Models = append(o.Models, byUse(models)...)
	o.ModelsByOwner = byUse(main, all)
	o.Calls, o.Split = len(b.calls), b.split
	var inTurns int64 // the clock the turns cover
	for _, t := range v.Turns {
		switch {
		case t.N == 0 || t.Background || t.Kind == TurnMessage: // no user prompt (018, 070)
		case b.in.OldGrouping:
			o.Turns++
		case t.Kind == TurnCommand:
			o.Turns++
			o.UserCommands++
		default:
			o.Turns++
			o.Prompts++
		}
		o.Time.ModelMS += t.ModelMS
		o.Time.ToolMS += t.ToolMS
		o.Time.WaitMS += t.WaitMS
		inTurns += t.ClockMS
	}
	o.Time.ClockMS = ms(max(0, to-from))
	o.Time.BetweenMS = max(0, o.Time.ClockMS-inTurns)

	o.Files.Changed = len(v.Files.Changed)
	for _, f := range v.Files.Changed {
		o.Files.Added += f.Added
		o.Files.Removed += f.Removed
	}
	o.Files.Read = len(v.Files.Read)
	o.Commands.Count = len(v.Commands.Items)
	for _, c := range v.Commands.Items {
		if c.DurMS != nil && (o.Commands.LongestMS == nil || *c.DurMS > *o.Commands.LongestMS) {
			d := *c.DurMS
			o.Commands.LongestMS = &d
			o.Commands.Longest = c.Summary
		}
	}
	o.Sites.Count = len(v.Sites.Items)
	for _, s := range v.Sites.Items {
		o.Sites.Connections += s.Connections
	}
	o.Context.Last = v.Context.Now

	o.Tokens = tokenLine(usages)
	if b.in.Source.ReadState == store.ReadUnknown {
		o.Tokens = UnknownTokens(len(usages))
	}

	v.SideCalls = []SideCall{}
	namer, _ := b.in.Rules.(SideCallNamer)
	for _, c := range b.side {
		s := SideCall{N: c.n, ExchangeID: c.id, At: rfc(c.start), DurMS: ms(c.end - c.start), Name: "side call", Status: "ok", Agent: c.owner.nameOf(), Origin: b.originOf(c.id)}
		switch {
		case c.sideName != "":
			s.Name = c.sideName
		case namer != nil:
			s.Name = namer.SideCallName(c.fact.UserTexts)
		}
		if c.errored {
			s.Status = statusWord(c.status, c.errType)
		}
		v.SideCalls = append(v.SideCalls, s)
	}

	b.title(&o, v)
	look := b.needsLook(v)
	o.LookKinds = lookKinds(look)
	o.HeldLook = heldLook(v, look, b.in.Active)
	if len(look) > maxLook {
		o.MoreLook = len(look) - maxLook
		look = look[:maxLook]
	}
	o.NeedsLook = look
	if o.Turns == 0 {
		switch {
		case !b.in.OldGrouping && len(v.Turns) > 0: // calls or messages, and no prompt
		case len(b.side) > 0:
			o.Empty = "Only side calls were captured: no prompt, so no turns."
		default:
			o.Empty = "Nothing was captured for this session yet."
		}
	}
	v.Overview = o
}

// sessionRange is the session's first and last activity: calls, hook events and effects.
func (b *builder) sessionRange() (from, to int64) {
	see := func(a, z int64) {
		if a > 0 && (from == 0 || a < from) {
			from = a
		}
		if z > to {
			to = z
		}
	}
	for _, c := range b.calls {
		see(c.start, c.end)
	}
	for _, h := range b.in.Hooks {
		see(h.ReceivedAt, h.ReceivedAt)
	}
	for _, e := range b.in.Effects {
		see(e.At, max(e.At, e.EndedAt))
	}
	return from, to
}

// title names the session, never by its key (D10): the latest generated title, else the
// first prompt, else what is known: "Hooks only · <folder>", "No prompt · <folder>", or
// with no folder the client and start time.
func (b *builder) title(o *Overview, v *View) {
	if b.in.Rules != nil {
		for i := len(b.side) - 1; i >= 0; i-- {
			c := b.side[i]
			if c.errored {
				continue
			}
			if t, ok := b.in.Rules.TitleOf(strings.Join(c.texts, "\n")); ok {
				o.Title, o.TitleSource, o.TitleCall = t, "generated", c.n
				return
			}
		}
	}
	// the first typed prompt; when every prompt is synthetic, the first of those (046 D4)
	first := -1
	for i, t := range v.Turns {
		if t.N == 0 || t.Background || t.Title == "" {
			continue
		}
		if !t.synthetic {
			o.Title, o.TitleSource = t.Title, "prompt"
			return
		}
		if first < 0 {
			first = i
		}
	}
	if first >= 0 {
		o.Title, o.TitleSource = v.Turns[first].Title, "prompt"
		if v.Turns[first].Kind == TurnCommand {
			o.Title = "! " + o.Title
		}
		return
	}
	kind, src := "No prompt", "no_prompt"
	// an exchange stored but not yet parsed is a call, not hooks only
	if len(b.calls) == 0 && len(b.in.Exchanges) == 0 {
		kind, src = "Hooks only", "hooks_only"
	}
	o.TitleSource = src
	if o.Folder != "" {
		o.Title = kind + " · " + o.Folder
		return
	}
	from, _ := b.sessionRange()
	when := ""
	// a hooks-only title leaves the start out: the list shows it in its own column
	if from > 0 && src != "hooks_only" {
		when = " · " + time.Unix(0, from).Local().Format("Jan 2 15:04")
	}
	o.Title = kind + " · " + o.Client + when
}

// needsLook is the fixed set of things worth a second look (Decisions for Karthik 5):
// secrets touched and tried for (063), failed tool calls, errored model calls outside side
// calls, changes with no tool running, effects not pinned to one tool call, hooks-only turns (in a session that also
// has model calls, D31) and unmatched calls.
func (b *builder) needsLook(v *View) []LookItem {
	// secrets come first: eight failed tools must not push one past the items shown (063)
	out := append(b.secretItems(v.Secrets), attemptItems(v.SecretAttempts)...)
	hasSecretChange := map[string]bool{} // files whose outside change is a secret item already
	for _, s := range v.Secrets {
		if s.outside != "" {
			hasSecretChange[s.outside] = true
		}
	}
	var tools []ToolLine
	var steps []Step
	var walkStep func(s Step)
	walkStep = func(s Step) {
		steps = append(steps, s)
		for _, l := range s.Tools {
			tools = append(tools, l)
			if l.Sub != nil {
				for _, x := range l.Sub.Steps {
					walkStep(x)
				}
			}
		}
	}
	turnOf := map[string]int{}
	for _, t := range v.Turns {
		for _, s := range t.Steps {
			walkStep(s)
		}
		tools = append(tools, t.HookTools...)
		for _, s := range steps {
			if _, ok := turnOf[s.ExchangeID]; !ok {
				turnOf[s.ExchangeID] = t.N
			}
		}
	}
	for _, a := range v.Agents {
		for _, r := range a.Runs {
			for _, s := range r.Steps {
				walkStep(s)
				turnOf[s.ExchangeID] = r.Turn
			}
		}
		tools = append(tools, a.HookTools...)
	}
	where := turnWhere
	// by names the sub-agent of a tool or a model call, after its place
	by := func(agent string) string {
		if agent == "" || b.in.OldGrouping {
			return ""
		}
		return " · " + agent
	}
	for _, l := range tools {
		if l.Chip != ChipFailed {
			continue
		}
		sub := where(l.Turn) + by(l.Agent)
		if l.FirstError != "" {
			sub += " · " + l.FirstError
		}
		title := l.Name + " failed"
		if l.Summary != "" {
			title += " on " + l.Summary
		}
		out = append(out, LookItem{Kind: LookFailedTool, Tone: "bad", Glyph: "✗", Title: title, Sub: sub, Go: "Open", Target: Target{Kind: "tool", ID: l.ID, Turn: l.Turn}})
	}
	for _, s := range steps {
		if !s.Errored {
			continue
		}
		n := turnOf[s.ExchangeID]
		out = append(out, LookItem{Kind: LookFailedCall, Tone: "bad", Glyph: "✗", Title: "Model call #" + strconv.Itoa(s.N) + " failed: " + s.Status,
			Sub: where(n) + by(s.Agent), Go: "Open", Target: Target{Kind: "call", ID: s.ExchangeID, Turn: n}})
	}
	seen := map[string]bool{}
	for _, f := range v.Files.Changed {
		for _, c := range f.Changes {
			if c.Label != string(core.AttrOutside) || seen[f.FullPath] || hasSecretChange[f.FullPath] {
				continue
			}
			seen[f.FullPath] = true
			out = append(out, LookItem{Kind: LookOutside, Tone: "warn", Glyph: "○", Title: f.Path + " changed with no tool running",
				Sub: c.Where + " · most likely your own edit", Go: "Open", Target: Target{Kind: "file", ID: f.FullPath, Turn: c.Turn}})
		}
	}
	unpinned := func(n int, steps []Step) {
		var group func(s Step)
		group = func(s Step) {
			if len(s.Several) > 0 {
				files, conns := 0, 0
				for _, e := range s.Several {
					if e.Kind == "net" {
						conns++
					} else {
						files++
					}
				}
				var what []string
				if files > 0 {
					what = append(what, plural(files, "file change", "file changes"))
				}
				if conns > 0 {
					what = append(what, plural(conns, "connection", "connections"))
				}
				out = append(out, LookItem{Kind: LookUnpinned, Tone: "info", Glyph: "◌", Title: strings.Join(what, " and ") + " can't be pinned to one tool call",
					Sub: where(n) + ": " + strings.Join(s.SeveralNames, " and ") + " ran together", Go: "Show in " + where(n),
					Target: Target{Kind: "several", ID: s.ExchangeID, Turn: n}})
			}
			for _, l := range s.Tools {
				if l.Sub != nil {
					for _, x := range l.Sub.Steps {
						group(x)
					}
				}
			}
		}
		for _, s := range steps {
			group(s)
		}
	}
	for _, t := range v.Turns {
		unpinned(t.N, t.Steps)
	}
	for _, a := range v.Agents {
		for _, r := range a.Runs {
			unpinned(r.Turn, r.Steps)
		}
	}
	// 017 D31: in a session with no exchanges every turn is hooks only, so none is
	// singled out; hooks-only turns are listed only beside turns with model calls.
	hooksSession := len(b.in.Exchanges) == 0
	hooksItem := map[int]int{} // a hooks-only turn's number -> its item's index in out
	for _, t := range v.Turns {
		// a running turn's first call may not be stored yet (051 #31)
		if t.HooksOnly && !t.Background && !hooksSession && !t.Running && !b.fromFile() { // a lone notice is no lost turn (018)
			hooksItem[t.N] = len(out)
			out = append(out, LookItem{Kind: LookHooksOnly, Tone: "info", Glyph: "◇", Title: "Turn " + strconv.Itoa(t.N) + " has no model calls captured",
				Sub: "only the hooks saw it: its tool calls show, the conversation does not", Go: "Show turn " + strconv.Itoa(t.N),
				Target: Target{Kind: "turn", Turn: t.N}})
		}
	}
	// 027 C4: in a hooks-only turn no call is captured, so its tools are unmatched by
	// nature; they are named in that turn's item instead of each being an item of its own.
	inHooksTurn := map[int][]string{}
	for _, l := range tools {
		if l.Chip != ChipUnmatched {
			continue
		}
		title := l.Name
		if l.Summary != "" {
			title += " " + l.Summary
		}
		if _, ok := hooksItem[l.Turn]; ok {
			inHooksTurn[l.Turn] = append(inHooksTurn[l.Turn], title)
			continue
		}
		out = append(out, LookItem{Kind: LookUnmatched, Tone: "info", Glyph: "?", Title: title + " ran with no captured call asking for it",
			Sub: where(l.Turn) + by(l.Agent) + " · ? unmatched", Go: "Open", Target: Target{Kind: "tool", ID: l.ID, Turn: l.Turn}})
	}
	for n, titles := range inHooksTurn {
		out[hooksItem[n]].Sub = "only the hooks saw it: " + strings.Join(titles, ", ")
	}
	return out
}

// turnWhere is a turn's number as a place; 0 is the calls before the first prompt.
func turnWhere(n int) string {
	if n == 0 {
		return "before the first prompt"
	}
	return "turn " + strconv.Itoa(n)
}

// heldLook is, in a settled view (the session not active), the items a live view would
// hold back because its last turn is still running (051 D32, D39): that turn's unmatched
// tools and its hooks-only item, when it has no final answer. A live view holds them
// already, so it names none.
func heldLook(v *View, look []LookItem, active bool) []LookKind {
	if active || len(v.Turns) == 0 {
		return nil
	}
	last := v.Turns[len(v.Turns)-1]
	if last.AnswerCall != 0 {
		return nil
	}
	var held []LookItem
	for _, it := range look {
		if (it.Kind == LookUnmatched || it.Kind == LookHooksOnly) && it.Target.Turn == last.N {
			held = append(held, it)
		}
	}
	if len(held) == 0 {
		return nil
	}
	return lookKinds(held)
}

// WithoutHeld is kinds with the held counts taken off, kinds that reach zero left out and
// the words written again: the "Needs a look" counts of a session whose last turn runs.
func WithoutHeld(kinds, held []LookKind) []LookKind {
	if len(held) == 0 {
		return kinds
	}
	n := map[string]int{}
	for _, k := range kinds {
		n[k.Kind] += k.Count
	}
	for _, h := range held {
		n[h.Kind] = max(0, n[h.Kind]-h.Count)
	}
	out := []LookKind{}
	for _, k := range lookOrder {
		if c := n[k.kind]; c > 0 {
			out = append(out, LookKind{Kind: k.kind, Count: c, Words: plural(c, k.one, k.many)})
		}
	}
	return out
}

// LookCount is how many items the kinds count in all.
func LookCount(kinds []LookKind) int {
	n := 0
	for _, k := range kinds {
		n += k.Count
	}
	return n
}

// FolderDisplay is how a session's working folder shows: the full path, or "~/rel" when
// it lies under home. The sessions list reads the folder from SQL and shows it through
// this function, so it equals the one the built view shows.
func FolderDisplay(full, home string) string {
	if h := strings.TrimSuffix(home, "/"); h != "" {
		if rel, ok := strings.CutPrefix(full, h+"/"); ok {
			return "~/" + rel
		}
	}
	return full
}

// turnTitle is a prompt's title and whether it is synthetic. Rules that know no
// PromptTitler leave the prompt as it is, whitespace collapsed and cut.
func turnTitle(rules any, prompt string) (string, bool) {
	title, synthetic := strings.TrimSpace(prompt), false
	if pt, ok := rules.(PromptTitler); ok {
		title, synthetic = pt.PromptTitle(title)
	}
	// a prompt of block placeholders only ("[media]") has no typed words: the title keeps
	// the placeholder for the rail, but the session title looks past it (046 P3-1)
	if prompt != "" && strings.TrimSpace(stripPlaceholders(prompt)) == "" {
		synthetic = true
	}
	return cutRunes(strings.Join(strings.Fields(title), " "), titleRunes), synthetic
}
