package timeline

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// DigestRules is the client-specific knowledge a Digest needs. The timeline names no
// client, so the caller supplies it; a nil DigestRules means no side calls, prompts
// shown whole and no generated titles.
type DigestRules interface {
	// IsSideCall reports whether a request's user message texts mark a side call.
	IsSideCall(userTexts []string) bool
	// StripReminders removes injected reminder blocks from a prompt.
	StripReminders(text string) string
	// TitleOf extracts a generated title from a response; false when unusable.
	TitleOf(responseText string) (string, bool)
}

// Digest is what a session list row shows beyond SessionStats.
type Digest struct {
	// Title is the latest generated title, else the first prompt outside side calls
	// with reminders removed, cut to PreviewRunes; "" when there is neither.
	Title string
	// ToolStates counts tool calls (and hook-seen calls) per chip; every chip in Chips
	// is present.
	ToolStates map[string]int
	// MainErrors counts errors outside side calls, SideErrors those inside them.
	// Together they equal SessionStats' Errors.
	MainErrors, SideErrors int
	// HasCalls is true when the session holds a stored exchange, HasHooks when it
	// holds a hook event.
	HasCalls, HasHooks bool
}

// SessionDigest summarises a session in one pass over its exchanges. Content is read
// only for user prompts and for the response of side calls.
func SessionDigest(src Source, session store.SessionRow, rules DigestRules) (Digest, error) {
	exchanges, err := src.SessionExchanges(session.PrincipalID, session.Client, session.SessionKey)
	if err != nil {
		return Digest{}, fmt.Errorf("timeline: session exchanges: %w", err)
	}
	d := Digest{ToolStates: map[string]int{}, HasCalls: len(exchanges) > 0}
	for _, s := range Chips {
		d.ToolStates[s] = 0
	}
	var generated string
	// recs holds what the title needs of each counted non-side exchange, by request id.
	type placedText struct {
		idx  int // the message's place among the request's message events
		text string
	}
	recs := map[string][]placedText{}
	allShapes := map[string]CallShape{}
	var legacy []string // every non-side user text in order, for rules that know no agent tool
	var fr FactRules
	if rules != nil {
		var ok bool
		if fr, ok = rules.(FactRules); !ok {
			fr = noAgentTools{rules}
		}
	}
	// agentInputs is the whole input of each agent tool call, by request id and tool call
	// id: the build below cuts entry texts, and the call facts match a sub-agent by it.
	agentInputs := map[string]string{}
	agentCalls := map[string]bool{} // the calls whose request names a sub-agent
	for _, ex := range exchanges {
		evs, err := loadEvents(src, ex)
		if err != nil {
			return Digest{}, err
		}
		if len(messageHashes(evs, nil)) == 0 || foldedParse(ex.Parse) {
			// SessionStats counts nothing else from these either; what the call was for is
			// not known, so it is no side call
			d.MainErrors += gatewayErrors(ex, evs, 0)
			continue
		}
		var userTexts []string
		var placed []placedText
		var errs, idx int
		var failed bool
		var last *store.EventRow
		for i, e := range evs {
			switch e.Kind {
			case "error":
				errs++
				failed = true
			case "tool_call":
				if fr != nil {
					var p toolCallPayload
					_ = json.Unmarshal(e.Payload, &p)
					if fr.IsAgentTool(p.Name) {
						if in, err := rawContent(src, e.ContentHash); err != nil {
							return Digest{}, err
						} else {
							agentInputs[e.RequestID+"\x00"+e.ToolCallID] = in
						}
					}
				}
			case "message":
				last = &evs[i]
				if t, ok, err := userText(src, e); err != nil {
					return Digest{}, err
				} else if ok {
					userTexts = append(userTexts, t)
					placed = append(placed, placedText{idx, t})
				}
				idx++
			}
		}
		if ex.GatewayError != "" {
			errs, failed = gatewayErrors(ex, evs, 0), true
		}
		shape, err := shapeWith(src, evs, userTexts)
		if err != nil {
			return Digest{}, err
		}
		allShapes[ex.RequestID] = shape
		owner := ownerByShape(rules, ex.RequestHeaders, shape)
		if owner.id != "" {
			agentCalls[ex.RequestID] = true
		}
		if owner.side {
			d.SideErrors += errs
			if title, ok, err := generatedTitle(src, rules, last, failed || ex.Status >= 400); err != nil {
				return Digest{}, err
			} else if ok {
				generated = title
			}
			continue
		}
		d.MainErrors += errs
		recs[ex.RequestID] = placed
		legacy = append(legacy, userTexts...)
	}

	entries, err := Build(src, session, Options{Cut: 1})
	if err != nil {
		return Digest{}, err
	}
	// The title reads the texts the session view's turns start with (046 P2-a): for each
	// main-thread call, the first user text among its new messages. Rules that cannot tell
	// a side call apart have no main thread to find: every text counts, as before.
	var firstPrompt string
	if rules == nil {
		for _, t := range legacy {
			if t = strings.TrimSpace(t); t != "" {
				firstPrompt = t
				break
			}
		}
	} else {
		for i, e := range entries {
			if in, ok := agentInputs[e.RequestID+"\x00"+e.ToolCallID]; ok && e.Kind == KindToolCall {
				entries[i].Text = in
			}
		}
		facts, err := CallFactsWith(entries, fr, func(id string) (CallShape, error) { return allShapes[id], nil })
		if err != nil {
			return Digest{}, err
		}
		first, firstSynthetic := "", false
		// take keeps the first title, and lets a typed one replace a synthetic one
		take := func(title string, synthetic bool) {
			if title != "" && (first == "" || firstSynthetic && !synthetic) {
				first, firstSynthetic = title, synthetic
			}
		}
		// a thread that also has calls with an agent id, and does not begin with an agent call's
		// prompt, is one the main agent shares with the sub-agent (builder.own): no guess there
		named := map[int]bool{}
		for id := range agentCalls {
			if f := facts[id]; f != nil && f.Thread >= 0 {
				named[f.Thread] = true
			}
		}
		for _, e := range entries {
			f := facts[e.RequestID]
			if e.Kind != KindExchange || e.Call == nil || f == nil || !f.Prompted || f.Guess && (!named[f.Thread] || f.Asked) || agentCalls[e.RequestID] {
				continue
			}
			for _, u := range recs[e.RequestID] {
				if u.idx < e.Carried {
					continue // carried from the call before, not new
				}
				mr, ok := rules.(MessageReader)
				if !ok {
					// the first new user message with text starts the turn, as the view reads it
					if t := strings.TrimSpace(u.text); t != "" {
						take(titleOfPrompt(rules, t))
						break
					}
					continue
				}
				for _, p := range mr.ReadMessage("user", u.text) {
					switch p.Kind {
					case PartTyped:
						take(titleOfPrompt(rules, p.Text))
					case PartCommand:
						take("! "+strings.Join(strings.Fields(p.Text), " "), true)
					case PartMessage:
						take(titleOfPrompt(rules, p.Raw))
					}
				}
			}
			if first != "" && !firstSynthetic {
				break
			}
		}
		firstPrompt = first
	}
	d.Title = cutRunes(firstPrompt, PreviewRunes)
	if generated != "" {
		d.Title = cutRunes(generated, PreviewRunes)
	}

	hookCalls := map[string]bool{}
	for _, e := range entries {
		switch {
		case e.Kind == KindToolCall && e.Chip != "":
			d.ToolStates[e.Chip]++
		case e.Kind == KindHarness && e.Chip != "" && !hookCalls[e.ToolCallID]:
			hookCalls[e.ToolCallID] = true // one chip per tool call, not per hook event
			d.ToolStates[e.Chip]++
		}
	}
	if session.SessionKey != "" {
		hooks, err := src.HookEvents(session.PrincipalID, session.Client, session.SessionKey)
		if err != nil {
			return Digest{}, fmt.Errorf("timeline: hook events: %w", err)
		}
		d.HasHooks = len(hooks) > 0
	}
	return d, nil
}

// titleOfPrompt is the title a prompt's text gives, uncut, and whether the client wrote it.
func titleOfPrompt(rules DigestRules, text string) (string, bool) {
	title, synthetic := strings.TrimSpace(rules.StripReminders(text)), false
	if pt, ok := rules.(PromptTitler); ok {
		title, synthetic = pt.PromptTitle(title)
	}
	return strings.Join(strings.Fields(title), " "), synthetic
}

// noAgentTools makes DigestRules the FactRules of a client that names no agent tool.
type noAgentTools struct{ DigestRules }

func (noAgentTools) IsAgentTool(string) bool { return false }

// SideCallOf keeps the wrapped rules' shape rule, if they have one.
func (r noAgentTools) SideCallOf(s CallShape) (string, bool) {
	side, name := sideCallOf(r.DigestRules, s)
	return name, side
}

// TextMemo is an optional extension of a Source: a per-build memo of message texts.
// A message's content hash covers its role and each block's type and hash (see
// message() in internal/core/canonical.go), so the text of a role is a function of the
// hash alone. A request resends the whole history, so the same hash recurs in every
// later request; the memo spares decoding and reading it again. An implementation is
// used by one build at a time.
type TextMemo interface {
	// MemoText returns the text memoised for hash read as role; found is false when
	// there is none.
	MemoText(hash, role string) (text string, ok, found bool)
	// PutText memoises the text of hash read as role.
	PutText(hash, role, text string, ok bool)
}

// textOf joins the text blocks of a message; ok is false when it has none stored. When
// src is a TextMemo, a message with a content hash is read once per hash and role. A
// payload that does not decode, a content read that fails and a text with a block not stored are never memoised.
func textOf(src Source, e store.EventRow, role string) (string, bool, error) {
	memo, _ := src.(TextMemo)
	if e.Kind != "message" || e.ContentHash == "" {
		memo = nil
	}
	if memo != nil {
		if text, ok, found := memo.MemoText(e.ContentHash, role); found {
			return text, ok, nil
		}
	}
	var p messagePayload
	if err := json.Unmarshal(e.Payload, &p); err != nil {
		return "", false, nil
	}
	if p.Role != role {
		if memo != nil {
			memo.PutText(e.ContentHash, role, "", false)
		}
		return "", false, nil
	}
	var parts []string
	missing := false
	for _, b := range p.Blocks {
		if b.Type != "text" {
			continue
		}
		raw, err := content(src, b.Hash)
		if err != nil {
			return "", false, err
		}
		if raw == nil {
			missing = true
			continue
		}
		parts = append(parts, blockText(raw))
	}
	text, ok := strings.Join(parts, "\n"), len(parts) > 0
	if memo != nil && !missing { // a block not stored yet may land later (as D25)
		memo.PutText(e.ContentHash, role, text, ok)
	}
	return text, ok, nil
}

func userText(src Source, e store.EventRow) (string, bool, error) { return textOf(src, e, "user") }

// generatedTitle reads the reply of a side call: its last message when that is the
// assistant's. A failed call has no usable title.
func generatedTitle(src Source, rules DigestRules, last *store.EventRow, failed bool) (string, bool, error) {
	if failed || last == nil {
		return "", false, nil
	}
	text, ok, err := textOf(src, *last, "assistant")
	if err != nil || !ok {
		return "", false, err
	}
	title, ok := rules.TitleOf(text)
	return strings.TrimSpace(title), ok && strings.TrimSpace(title) != "", nil
}

// UserTextsOf lists the text of every user message of a request, in order, whole (not cut),
// from events the caller has already loaded; src serves only the message content.
func UserTextsOf(src Source, evs []store.EventRow) ([]string, error) {
	var out []string
	for _, e := range evs {
		if e.Kind != "message" {
			continue
		}
		t, ok, err := userText(src, e)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, t)
		}
	}
	return out, nil
}
