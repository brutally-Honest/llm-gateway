package timeline

import (
	"encoding/json"
	"strings"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// FactRules is the client knowledge CallFacts needs. A nil FactRules means no side calls,
// prompts taken whole and no agent tools.
type FactRules interface {
	// IsSideCall reports whether a request's user message texts mark a side call.
	IsSideCall(userTexts []string) bool
	// StripReminders removes injected reminder blocks from a prompt.
	StripReminders(text string) string
	// IsAgentTool reports whether a tool name spawns a sub-agent.
	IsAgentTool(name string) bool
}

// CallShape is what a client's side-call rule may read of one model call: its user message
// texts, whole; how many tools its request offered; whether a reply was stored, and the
// reply's text (its text blocks joined, "" when it has none). It is read from the call's
// canonical events only (spec 056 AC23).
type CallShape struct {
	UserTexts []string
	Tools     int
	Answered  bool
	Answer    string
}

// ShapedSideCalls is optional on a client's rules: it tells a side call from the call's
// whole shape, not from its user texts alone, and names it; ok is false for a call that is
// not one. Rules without it are asked IsSideCall(UserTexts).
type ShapedSideCalls interface {
	SideCallOf(s CallShape) (name string, ok bool)
}

// sideCallOf reports whether rules call a call of shape s a side call, and the name the
// rules gave it ("" when they name none).
func sideCallOf(rules interface{ IsSideCall([]string) bool }, s CallShape) (bool, string) {
	if rules == nil {
		return false, ""
	}
	if sr, ok := rules.(ShapedSideCalls); ok {
		name, side := sr.SideCallOf(s)
		return side, name
	}
	return rules.IsSideCall(s.UserTexts), ""
}

// requestShapePayload is what a call's shape reads of its request event.
type requestShapePayload struct {
	HasTools  bool     `json:"has_tools"`
	ToolNames []string `json:"tool_names"`
	ToolsHash string   `json:"tools_hash"`
}

// toolsOffered counts the tools of a request whose tools carry no names: an empty list
// offers none (spec 056 AC29); anything else (unnamed tools, content not stored, not a
// list) counts as one, so a call that may offer tools is never taken for one that does not.
func toolsOffered(src Source, hash string) (int, error) {
	raw, err := content(src, hash)
	if err != nil {
		return 0, err
	}
	var list []json.RawMessage
	if raw != nil && json.Unmarshal(raw, &list) == nil && len(list) == 0 {
		return 0, nil
	}
	return 1, nil
}

// ShapeOf reads a call's shape from its loaded events; src serves only message content.
func ShapeOf(src Source, evs []store.EventRow) (CallShape, error) {
	texts, err := UserTextsOf(src, evs)
	if err != nil {
		return CallShape{}, err
	}
	return shapeWith(src, evs, texts)
}

// shapeWith is ShapeOf for a caller that has already read the user texts.
func shapeWith(src Source, evs []store.EventRow, texts []string) (CallShape, error) {
	s := CallShape{UserTexts: texts}
	var parts []string
	for _, e := range evs {
		switch {
		case e.Kind == "request":
			var p requestShapePayload
			if json.Unmarshal(e.Payload, &p) == nil {
				s.Tools = len(p.ToolNames)
				if s.Tools == 0 && p.HasTools {
					n, err := toolsOffered(src, p.ToolsHash)
					if err != nil {
						return CallShape{}, err
					}
					s.Tools = n
				}
			}
		case e.Kind == "message" && e.Source == "response":
			t, ok, err := textOf(src, e, "assistant")
			if err != nil {
				return CallShape{}, err
			}
			var p messagePayload
			if json.Unmarshal(e.Payload, &p) == nil && p.Role == "assistant" {
				s.Answered = true
			}
			if ok {
				parts = append(parts, t)
			}
		}
	}
	s.Answer = strings.Join(parts, "\n")
	return s, nil
}

// CallFact is what the timeline knows about one model call beyond its own exchange: the
// thread it belongs to and the call it continues, whether the client's rules call it a
// side call, whether it is a main-thread call, and how its request's messages split into
// those carried from PrevID and new ones. A folded call (events not parsed) has thread -1
// and is never main. Prompt is the call's first user prompt with reminders removed; "" when
// it has none. UserTexts are its user message texts, as the side-call rule read them;
// SideName is the side call's name when the rules gave one from the call's shape.
type CallFact struct {
	Thread    int
	PrevID    string
	SideCall  bool
	SideName  string
	Main      bool
	Sub       bool // a sub-agent's call
	Carried   int
	New       int
	Prompt    string
	UserTexts []string
	// Prompted says whether the thread holds a user prompt at all.
	Prompted bool
	// Guess says that today's text rules put the thread under a sub-agent: a tool call of it
	// carries an agent id, or its first prompt is an agent tool call's. Unlike Sub it does not
	// count an agent type alone, which also marks a session started as an agent (spec 070 AC2).
	Guess bool
	// Asked says that the thread begins with the prompt of an agent tool call made in another
	// thread: all of it is that sub-agent's, unlike a thread it shares with the main agent.
	Asked bool
	// Helper names a call the client made on its own behalf by the rules of HelperCaller; ""
	// for none.
	Helper string
}

// CallFacts classifies every model call of a session, keyed by request id. A thread is
// main when it holds a user prompt and is not a sub-agent: its tool calls carry an agent
// id or type, or its first prompt is the prompt of an agent tool call made in another
// thread. evs holds the events already loaded for each request, so nothing is read twice.
func CallFacts(src Source, built []Entry, rules FactRules, evs map[string][]store.EventRow) (map[string]*CallFact, error) {
	return CallFactsWith(built, rules, func(id string) (CallShape, error) { return ShapeOf(src, evs[id]) })
}

// CallFactsWith is CallFacts that reads a request's shape from shapes instead of from
// loaded events.
func CallFactsWith(built []Entry, rules FactRules, shapes func(requestID string) (CallShape, error)) (map[string]*CallFact, error) {
	type call struct {
		req    string
		thread int
	}
	var calls []call
	reqThread := map[string]int{}
	sub := map[int]bool{}
	guess := map[int]bool{} // sub, an agent type alone left out
	asked := map[int]bool{}
	hasPrompt := map[int]bool{}
	firstPrompt := map[int]string{}
	agentPrompts := map[string]int{} // prompt of an agent tool call -> thread that made it
	facts := map[string]*CallFact{}

	for _, e := range built {
		switch e.Kind {
		case KindFolded:
			if e.Call != nil {
				facts[e.RequestID] = &CallFact{Thread: -1}
				calls = append(calls, call{req: e.RequestID, thread: -1})
			}
		case KindExchange:
			if e.Call == nil {
				continue
			}
			shape, err := shapes(e.RequestID)
			if err != nil {
				return nil, err
			}
			userTexts := shape.UserTexts
			f := &CallFact{Thread: e.Thread, PrevID: e.PrevID, Carried: e.Carried,
				New: NewMessages(e.RequestMessages, e.Carried), UserTexts: userTexts}
			if rules != nil {
				f.SideCall, f.SideName = sideCallOf(rules, shape)
				if hr, ok := rules.(HelperCaller); ok && !f.SideCall {
					f.Helper, _ = hr.HelperCallOf(shape)
				}
			}
			for _, t := range userTexts {
				if rules != nil {
					t = rules.StripReminders(t)
				}
				if t = strings.TrimSpace(t); t != "" {
					f.Prompt = t
					break
				}
			}
			if f.Prompt != "" {
				hasPrompt[e.Thread] = true
				if _, ok := firstPrompt[e.Thread]; !ok && !f.SideCall {
					firstPrompt[e.Thread] = f.Prompt
				}
			}
			reqThread[e.RequestID] = e.Thread
			facts[e.RequestID] = f
			calls = append(calls, call{req: e.RequestID, thread: e.Thread})
		case KindToolCall:
			th, ok := reqThread[e.RequestID]
			if !ok {
				continue
			}
			if e.AgentID != "" || e.AgentType != "" {
				sub[th] = true
			}
			if e.AgentID != "" {
				guess[th] = true
			}
			if rules != nil && rules.IsAgentTool(e.Name) {
				if p := agentPrompt(e.Text); p != "" {
					agentPrompts[p] = th
				}
			}
		}
	}
	for th, p := range firstPrompt {
		if parent, ok := agentPrompts[p]; ok && parent != th {
			sub[th], guess[th], asked[th] = true, true, true
		}
	}
	for _, c := range calls {
		if c.thread < 0 {
			continue
		}
		f := facts[c.req]
		f.Sub = sub[c.thread] && !f.SideCall
		f.Main = hasPrompt[c.thread] && !f.SideCall && !sub[c.thread]
		f.Prompted, f.Guess, f.Asked = hasPrompt[c.thread], guess[c.thread], asked[c.thread]
	}
	return facts, nil
}

// agentPrompt is the "prompt" field of an agent tool call's input, trimmed; "" when none.
func agentPrompt(input string) string {
	var in struct {
		Prompt string `json:"prompt"`
	}
	if json.Unmarshal([]byte(input), &in) != nil {
		return ""
	}
	return strings.TrimSpace(in.Prompt)
}
