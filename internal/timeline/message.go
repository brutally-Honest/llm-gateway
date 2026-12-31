package timeline

import (
	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
)

// What a client writes into its messages beside the text the user typed (spec 070): commands
// the user ran themselves, notices of finished background tasks and messages between agents.
// The texts and tags are the client's, so only its rules read them; the timeline reads parts.

// PartKind says what one part of a message is.
type PartKind uint8

const (
	// PartTyped is text the user typed. In an agent's own conversation it is what the agent
	// that runs it wrote.
	PartTyped PartKind = iota
	// PartCommand is a shell command the user ran themselves, with its output.
	PartCommand
	// PartReport is the notice that a background task, an agent or a command, finished.
	PartReport
	// PartMessage is a message another agent or session sent.
	PartMessage
	// PartOrder is a message the agent that runs this one sent it while it worked.
	PartOrder
	// PartNote is any other text the client added on its own.
	PartNote
)

// MessagePart is one part of a message. Raw is the part as it stands in the message.
type MessagePart struct {
	Kind PartKind
	// Text is the typed text (its reminder blocks still in it), the command, the message
	// sent, or a notice's one-line summary.
	Text string
	Raw  string
	// Stdout and Stderr are a command's output.
	Stdout, Stderr string
	// Agent is the id a notice or a message names, Tool the tool call that started the task.
	Agent, Tool string
	// Status is how a finished task ended, in the client's word; "" when it does not say.
	Status string
}

// MessageReader is optional on ViewRules: it splits a whole message, sent with role, into
// its parts, in order. Without it every user message with text is typed text.
type MessageReader interface {
	ReadMessage(role, text string) []MessagePart
}

// AgentCallReader is optional on ViewRules: it reads the two ends of an agent tool call.
type AgentCallReader interface {
	// AgentTask is the short description and the type an agent tool call's input gives; the
	// input may be cut.
	AgentTask(input string) (description, agentType string)
	// AgentIDs are the agent ids an agent tool's result names, in order.
	AgentIDs(result string) []string
}

// HelperCaller is optional on FactRules: it names the calls a client makes on its own behalf
// that the older side-call rules do not know. The JSON export (version 1) never asks it.
type HelperCaller interface {
	HelperCallOf(s CallShape) (name string, ok bool)
}

// callOwner is who made a call and whether it is a side call, from its request headers when
// they say so, else from the client's text rules (spec 070 AC1 to AC3).
type callOwner struct {
	id, parent string // the header's agent id and its parent's
	side       bool
	sideName   string
}

// CallerOf is who sent a stored call, as its request headers say it, or for a call that did
// not come through the proxy, and so has none, as its origin says it. ok is false when nothing
// can say it.
func CallerOf(rules any, ex store.ExchangeRow) (a core.CallAgent, ok bool) {
	if ex.Origin == string(core.OriginSessionFile) {
		return core.CallAgent{ID: ex.CallerAgent, ParentID: ex.CallerParent}, true
	}
	if r, is := rules.(core.CallAgentReader); is && ex.RequestHeaders != nil {
		return r.CallAgent(ex.RequestHeaders), true
	}
	return a, false
}

func ownerOf(rules any, ex store.ExchangeRow, f *CallFact) callOwner {
	var o callOwner
	if a, ok := CallerOf(rules, ex); ok {
		o.id, o.parent = a.ID, a.ParentID
		if a.Known {
			o.side, o.sideName = a.Side, a.SideName
			return o
		}
	}
	o.side, o.sideName = f.SideCall, f.SideName
	if !o.side && f.Helper != "" {
		o.side, o.sideName = true, f.Helper
	}
	return o
}

// ownerByShape is ownerOf before the call facts are known.
func ownerByShape(rules DigestRules, ex store.ExchangeRow, s CallShape) callOwner {
	if rules == nil {
		return callOwner{}
	}
	var f CallFact
	f.SideCall, f.SideName = sideCallOf(rules, s)
	if hr, ok := rules.(HelperCaller); ok && !f.SideCall {
		f.Helper, _ = hr.HelperCallOf(s)
	}
	return ownerOf(rules, ex, &f)
}
