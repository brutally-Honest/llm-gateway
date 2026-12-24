// Package timeline turns one session's stored exchanges and events into a list of
// entries a viewer can print. It reads only canonical events and content, so it
// names no provider and no client.
package timeline

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// DefaultEntryLimit is the most bytes of one text, tool input or tool result that an
// entry keeps unless Options.Full is set.
const DefaultEntryLimit = 2000

// Unavailable is the text of a block whose content the store cannot supply: the hash has
// no row, or its blob is missing or unreadable.
const Unavailable = "[content unavailable]"

// Source is what Build reads. *store.Reader satisfies it.
type Source interface {
	SessionExchanges(principal, client, key string) ([]store.ExchangeRow, error)
	Events(requestID string) ([]store.EventRow, error)
	Content(hash string) ([]byte, error)
	HookEvents(principal, client, key string) ([]store.HookRow, error)
}

// Options changes how Build cuts entries.
type Options struct {
	// Full keeps every entry whole instead of cutting at DefaultEntryLimit.
	Full bool
	// Cut is the most bytes an entry's text keeps when Full is not set; 0 keeps
	// DefaultEntryLimit.
	Cut int
	// Secrets finds the secrets in user messages and tool results, read whole, before the
	// cut (spec 063); nil looks for none.
	Secrets SecretRules
	// Targets reads the files a tool call names from its whole input, before the cut; it is
	// asked only when Secrets is set, and nil leaves that to the view.
	Targets ToolTargeter
}

func (o Options) limit() int {
	if o.Cut > 0 {
		return o.Cut
	}
	return DefaultEntryLimit
}

// Kind names an entry.
type Kind string

// The entry kinds.
const (
	KindExchange   Kind = "exchange"    // header of an exchange that is shown in full
	KindFolded     Kind = "folded"      // one line for an exchange with nothing to show
	KindMarker     Kind = "marker"      // "history diverged"
	KindMessage    Kind = "message"     // Role and Text
	KindToolCall   Kind = "tool_call"   // Name, ToolCallID and Text (the input)
	KindToolResult Kind = "tool_result" // ToolCallID, IsError and Text
	KindError      Kind = "error"       // Status and Text
	KindHarness    Kind = "harness"     // a hook event with no captured tool call; see harness.go
)

// MarkerDiverged is the text of the marker that precedes a rewritten history.
const MarkerDiverged = "history diverged"

// Entry is one line of a timeline. Which fields are set depends on Kind; RequestID
// and Start are always set.
type Entry struct {
	Kind      Kind
	RequestID string
	Start     int64 // unix nanoseconds of the exchange's start
	// Index is the entry's position among its own exchange's entries.
	Index int

	Method, Path string
	Status       int
	Parse        string

	Role       string
	Name       string
	ToolCallID string
	IsError    bool
	Text       string
	// Omitted is how many bytes of Text were cut off; 0 when nothing was.
	Omitted int
	// Thinking is the readable text of the message's thinking blocks; empty when
	// the message has none or they are redacted or not stored.
	Thinking string
	// ThinkingOmitted is how many bytes of Thinking were cut off.
	ThinkingOmitted int
	// Partial marks an entry built from an exchange or event that is incomplete.
	Partial bool
	// Call is the usage of the model call this exchange or folded entry stands for;
	// nil for any other entry.
	Call *CallUsage

	// Thread, PrevID, Messages and Carried are set on the exchange entry only.
	// Thread numbers the conversation thread the call belongs to, from 0 in order of
	// first appearance. PrevID is the request id of the earlier call it continues,
	// empty when it starts a new thread. Messages is the request's message count and
	// Carried how many of them it shares with that earlier call, so the new ones are
	// Messages - Carried. RequestMessages is how many of Messages the request itself
	// holds, without the reply; NewMessages gives the new ones.
	Thread          int
	PrevID          string
	Messages        int
	RequestMessages int
	Carried         int

	// Harness fields. On a tool call: State, Reason, Outcome, InputDiffers, HookInput
	// and the agent labels. On a KindHarness entry: Phase, State, Name, ToolCallID,
	// the agent labels and Text (the event's name as the client sent it).
	State   string
	Reason  string
	Outcome string
	// HookReason and HookOutcome are what a KindHarness entry's own hook phases say
	// (denied; succeeded or failed). Display only; the text viewer does not print them.
	HookReason, HookOutcome string
	// Chip is the tool call's chip (ChipOf); set on a tool call and on a KindHarness
	// entry that carries a tool call id.
	Chip         string
	InputDiffers bool
	HookInput    string
	// HookOmitted is how many bytes of HookInput were cut off.
	HookOmitted int
	Phase       string
	AgentID     string
	AgentType   string
	// HookID is the stored row id of the hook event a KindHarness entry stands for.
	HookID int64
	// Secrets names the kinds of secret in a user message or a tool result, never a value;
	// set only when Options.Secrets is.
	Secrets []string
	// Refused is what a tool result says was not allowed; set with Secrets, when Options.Targets
	// is a RefusalReader.
	Refused Refusals
	// Files are the files a tool call names; set only when Options.Secrets and Targets are.
	Files *NamedFiles
	// HookSeq is the hook event's sequence number; with its receive time and HookID
	// it is the entry's place in the timeline's order.
	HookSeq int64
}

type thread struct {
	hashes []string
	id     int    // the conversation thread this call belongs to
	reqID  string // the call's request id
	ex     int    // the call's position among the session's exchanges
}

// Build lists a session's entries: exchanges by start time then request id, each
// reduced to what it adds to the best-matching earlier exchange. A source error is
// returned; missing content is shown as Unavailable.
func Build(src Source, session store.SessionRow, opts Options) ([]Entry, error) {
	out, _, err := BuildWithUsage(src, session, opts)
	return out, err
}

// BuildWithUsage is Build that also returns the session's usage summary, taken from
// the same pass over the events.
func BuildWithUsage(src Source, session store.SessionRow, opts Options) ([]Entry, Summary, error) {
	out, sum, _, err := buildFull(src, session, opts, nil)
	return out, sum, err
}

// BuildWithState is BuildWithUsage that also returns the state an incremental update
// continues from (spec 040). memo is the state's memo (NewMemo()); the state keeps it.
// The entries and the summary are those of BuildWithUsage.
func BuildWithState(src Source, session store.SessionRow, opts Options, memo *Memo) ([]Entry, Summary, *State, error) {
	if memo == nil {
		memo = NewMemo()
	}
	return buildFull(src, session, opts, memo)
}

// buildFull is the full build; with a memo it also collects the incremental state.
func buildFull(src Source, session store.SessionRow, opts Options, memo *Memo) ([]Entry, Summary, *State, error) {
	exchanges, err := src.SessionExchanges(session.PrincipalID, session.Client, session.SessionKey)
	if err != nil {
		return nil, Summary{}, nil, fmt.Errorf("timeline: session exchanges: %w", err)
	}
	var (
		out     []Entry
		earlier []thread
		calls   []CallUsage
		tools   = make([][]toolDatum, 0, len(exchanges))
		threads int // conversation threads started so far
		in      = newInterner()
		st      *State
	)
	if memo != nil {
		src = memoSource{src, memo}
		st = &State{opts: opts, in: in, memo: memo, slots: make([]slot, 0, len(exchanges))}
	}
	for i, ex := range exchanges {
		rec, evs, err := deriveExchange(src, ex, in, st != nil)
		if err != nil {
			return nil, Summary{}, nil, err
		}
		tools = append(tools, rec.tools)
		if rec.folded {
			fe := rec.foldedEntry()
			if fe.Call != nil {
				calls = append(calls, *fe.Call)
			}
			out = append(out, fe) // Index 0
			if st != nil {
				st.slots = append(st.slots, slot{rec: rec, first: fe})
			}
			continue
		}
		pl := placeExchange(earlier, &threads, rec)
		earlier = append(earlier, thread{hashes: rec.hashes, id: pl.tid, reqID: ex.RequestID, ex: i})
		entries, err := exchangeBody(src, rec, evs, pl, opts)
		if err != nil {
			return nil, Summary{}, nil, err
		}
		if entries[0].Call != nil {
			calls = append(calls, *entries[0].Call)
		}
		out = append(out, entries...)
		if st != nil {
			st.slots = append(st.slots, slot{rec: rec, pl: pl, first: entries[0], rest: entries[1:]})
		}
	}
	hooks, err := sessionHooks(src, session)
	if err != nil {
		return nil, Summary{}, nil, err
	}
	out, err = applyHooks(hooks, tools, out, readerOf(src), memoOf(st), opts)
	if err != nil {
		return nil, Summary{}, nil, err
	}
	if st != nil {
		st.finish()
	}
	return out, Summarize(calls), st, nil
}

func callOf(ex store.ExchangeRow, evs []store.EventRow) *CallUsage {
	c, ok := callUsage(ex, evs)
	if !ok {
		return nil
	}
	return &c
}

func foldedParse(p string) bool {
	return p == "failed" || p == "skipped" || p == "unsupported_encoding"
}

func loadEvents(src Source, ex store.ExchangeRow) ([]store.EventRow, error) {
	if foldedParse(ex.Parse) {
		return nil, nil
	}
	evs, err := src.Events(ex.RequestID)
	if err != nil {
		return nil, fmt.Errorf("timeline: events of %s: %w", ex.RequestID, err)
	}
	return evs, nil
}

// interner gives equal hash strings one shared copy per pass, so lcp compares equal
// hashes by pointer (memequal returns early on equal pointers). It only grows.
type interner struct {
	m     map[string]string
	bytes int64 // estimated bytes the interner holds
}

func newInterner() *interner { return &interner{m: map[string]string{}} }

func (in *interner) intern(h string) string {
	if in == nil {
		return h
	}
	if c, ok := in.m[h]; ok {
		return c
	}
	in.m[h] = h
	in.bytes += int64(len(h)) + mapEntryBytes
	return h
}

// messageHashes are the content hashes of the message events in seq order, interned
// through in when it is not nil. A message without a hash gets a value no other message
// can equal.
func messageHashes(evs []store.EventRow, in *interner) []string {
	var out []string
	for _, e := range evs {
		if e.Kind != "message" {
			continue
		}
		h := e.ContentHash
		if h == "" {
			h = fmt.Sprintf("\x00%s/%d", e.RequestID, e.Seq)
		} else {
			h = in.intern(h)
		}
		out = append(out, h)
	}
	return out
}

// requestMessageCount is how many message events the request holds, the reply left out.
func requestMessageCount(evs []store.EventRow) int {
	n := 0
	for _, e := range evs {
		if e.Kind == "message" && e.Source != sourceResponse {
			n++
		}
	}
	return n
}

// NewMessages is how many of a request's own messages are not in the earlier call of
// its thread. Carried may be larger than requestMessages (it also covers the earlier
// reply); the reply is never counted as new. Every view uses this one rule.
func NewMessages(requestMessages, carried int) int {
	return max(requestMessages-max(carried, 0), 0)
}

func folded(ex store.ExchangeRow) Entry {
	return Entry{Kind: KindFolded, RequestID: ex.RequestID, Start: ex.StartedAt,
		Method: ex.Method, Path: ex.Path, Status: ex.Status, Parse: ex.Parse}
}

func lcp(a, b []string) int {
	n := 0
	for n < len(a) && n < len(b) && a[n] == b[n] {
		n++
	}
	return n
}

// bestMatch picks the earlier thread sharing the longest leading run with hashes.
// Ties go to a thread whose own list equals the shared run, then to the latest. A
// run of 0 means a new thread, and best is then nil.
func bestMatch(earlier []thread, hashes []string) (int, *thread) {
	n, i := bestMatchIdx(earlier, hashes)
	if i < 0 {
		return n, nil
	}
	return n, &earlier[i]
}

// bestMatchIdx is bestMatch returning the index of the best thread in earlier, -1 for none.
func bestMatchIdx(earlier []thread, hashes []string) (int, int) {
	var (
		best      = -1
		bestLCP   int
		bestExact bool
	)
	for i := range earlier {
		n := lcp(earlier[i].hashes, hashes)
		if n == 0 {
			continue
		}
		exact := len(earlier[i].hashes) == n
		if n > bestLCP || (n == bestLCP && (exact || !bestExact)) {
			best, bestLCP, bestExact = i, n, exact
		}
	}
	return bestLCP, best
}

type messagePayload struct {
	Role   string `json:"role"`
	Blocks []struct {
		Hash string `json:"hash"`
		Type string `json:"type"`
	} `json:"blocks"`
}

type toolCallPayload struct {
	Name string `json:"name"`
}

type toolResultPayload struct {
	IsError bool `json:"is_error"`
}

type errorPayload struct {
	Status  int    `json:"status"`
	Type    string `json:"type"`
	Message string `json:"message"`
}

func exchangeEntries(src Source, ex store.ExchangeRow, evs []store.EventRow, shared int, diverged bool, opts Options) ([]Entry, error) {
	partialEx := ex.Parse == "partial"
	out := []Entry{{Kind: KindExchange, RequestID: ex.RequestID, Start: ex.StartedAt,
		Method: ex.Method, Path: ex.Path, Status: ex.Status, Parse: ex.Parse, Partial: partialEx}}
	if diverged {
		out = append(out, Entry{Kind: KindMarker, RequestID: ex.RequestID, Start: ex.StartedAt,
			Text: MarkerDiverged, Partial: partialEx})
	}
	base := Entry{RequestID: ex.RequestID, Start: ex.StartedAt}
	idx := -1 // index of the latest message event
	for _, e := range evs {
		en := base
		en.Partial = partialEx || e.Partial
		var err error
		switch e.Kind {
		case "message":
			idx++
			if idx < shared {
				continue
			}
			en.Kind = KindMessage
			err = fillMessage(src, e, &en)
		case "tool_call":
			if idx >= 0 && idx < shared {
				continue
			}
			en.Kind, en.ToolCallID = KindToolCall, e.ToolCallID
			var p toolCallPayload
			_ = json.Unmarshal(e.Payload, &p)
			en.Name = p.Name
			en.Text, err = rawContent(src, e.ContentHash)
		case "tool_result":
			if idx >= 0 && idx < shared {
				continue
			}
			en.Kind, en.ToolCallID = KindToolResult, e.ToolCallID
			var p toolResultPayload
			_ = json.Unmarshal(e.Payload, &p)
			en.IsError = p.IsError
			en.Text, err = toolResultText(src, e.ContentHash)
		case "error":
			en.Kind = KindError
			var p errorPayload
			_ = json.Unmarshal(e.Payload, &p)
			en.Status = p.Status
			en.Name = p.Type
			en.Text = p.Message
		default: // request and usage are not part of the timeline
			continue
		}
		if err != nil {
			return nil, err
		}
		if opts.Secrets != nil && (en.Kind == KindToolResult || en.Kind == KindMessage && en.Role == "user") {
			en.Secrets = opts.Secrets.Find(en.Text)
			if en.Kind == KindToolResult {
				en.Refused = refusalsIn(opts.Targets, opts.Secrets, en.Text)
			}
		}
		if opts.Secrets != nil && opts.Targets != nil && en.Kind == KindToolCall {
			en.Files = namedFiles(opts.Targets, opts.Secrets, en.Name, en.Text)
		}
		if !opts.Full {
			en.Text, en.Omitted = cut(en.Text, opts.limit())
			en.Thinking, en.ThinkingOmitted = cut(en.Thinking, opts.limit())
		}
		out = append(out, en)
	}
	return out, nil
}

func fillMessage(src Source, e store.EventRow, en *Entry) error {
	var p messagePayload
	if err := json.Unmarshal(e.Payload, &p); err != nil {
		return fmt.Errorf("timeline: message %s/%d: %w", e.RequestID, e.Seq, err)
	}
	en.Role = p.Role
	var text string
	var thinking []string
	for _, b := range p.Blocks {
		var part string
		switch b.Type {
		case "text":
			raw, err := content(src, b.Hash)
			if err != nil {
				return err
			}
			part = blockText(raw)
		case "reasoning", "media", "unknown":
			if b.Type == "reasoning" {
				raw, err := content(src, b.Hash)
				if err != nil {
					return err
				}
				if t := thinkingText(raw); t != "" {
					thinking = append(thinking, t)
				}
			}
			part = "[" + b.Type + "]"
		default: // tool blocks show as their own tool events
			continue
		}
		if text != "" {
			text += "\n"
		}
		text += part
	}
	en.Text = text
	en.Thinking = strings.Join(thinking, "\n")
	return nil
}

// thinkingText is the "thinking" string of a stored thinking block; a redacted,
// missing or unreadable block has none.
func thinkingText(raw []byte) string {
	var t struct {
		Thinking string `json:"thinking"`
	}
	if raw == nil || json.Unmarshal(raw, &t) != nil {
		return ""
	}
	return t.Thinking
}

// content reads stored content; absent content is nil, not an error.
func content(src Source, hash string) ([]byte, error) {
	if hash == "" {
		return nil, nil
	}
	b, err := src.Content(hash)
	if errors.Is(err, store.ErrNotFound) || errors.Is(err, store.ErrContentUnavailable) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("timeline: content %s: %w", hash, err)
	}
	return b, nil
}

func rawContent(src Source, hash string) (string, error) {
	b, err := content(src, hash)
	if err != nil {
		return "", err
	}
	if b == nil {
		return Unavailable, nil
	}
	return string(b), nil
}

// toolResultText is the tool result's content decoded to text when it is stored as a
// JSON string, else the content as stored (an array of blocks keeps its JSON form).
func toolResultText(src Source, hash string) (string, error) {
	b, err := content(src, hash)
	if err != nil {
		return "", err
	}
	if b == nil {
		return Unavailable, nil
	}
	var s string
	if json.Unmarshal(b, &s) == nil {
		return s, nil
	}
	return string(b), nil
}

// blockText is the block's "text" string, else the block as stored.
func blockText(raw []byte) string {
	if raw == nil {
		return Unavailable
	}
	var t struct {
		Text *string `json:"text"`
	}
	if json.Unmarshal(raw, &t) == nil && t.Text != nil {
		return *t.Text
	}
	return string(raw)
}

// cut shortens s to at most limit bytes at a rune boundary and says how many bytes
// it dropped.
func cut(s string, limit int) (string, int) {
	if len(s) <= limit {
		return s, 0
	}
	i := limit
	for i > 0 && !utf8.RuneStart(s[i]) {
		i--
	}
	return s[:i], len(s) - i
}
