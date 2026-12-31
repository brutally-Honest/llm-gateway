package core

import "time"

// HarnessEvent is a lifecycle event a client's harness reports beside the exchanges:
// a tool about to run, a permission asked, a turn ended. It is not a StoredEvent of an
// exchange; it is stored in its own table (ADR 0012). Every field is harness-neutral.
type HarnessEvent struct {
	Phase      HarnessPhase
	SessionKey string // the client's session id, verbatim; joins exchanges.session_key
	ToolCallID string
	ToolName   string
	ToolInput  []byte // the tool's input as sent, canonical JSON; empty when none
	AgentID    string
	AgentType  string
	// SourceName is the event's name as the client sent it. It is kept for display and
	// for an unknown phase only; nothing downstream branches on it.
	SourceName string
	// WorkDir is the folder the harness says the session is working in; "" when the
	// event does not say.
	WorkDir string
	// Duration is how long the harness says the tool ran, the wait for an approval left
	// out; nil when the event does not say.
	Duration *time.Duration
}

// SourceApp marks a session that ran in the client's desktop app, whose model calls do not
// come through the proxy. A session with no source ran in a terminal.
const SourceApp = "app"

// HarnessPhase is what a harness event means, in words no client owns.
type HarnessPhase string

// The harness phases. Any event a profile cannot place is PhaseUnknown.
const (
	PhasePreTool             HarnessPhase = "pre_tool"
	PhasePermissionRequested HarnessPhase = "permission_requested"
	PhasePermissionDenied    HarnessPhase = "permission_denied"
	PhasePostTool            HarnessPhase = "post_tool"
	PhasePostToolFailed      HarnessPhase = "post_tool_failed"
	PhaseToolBatchDone       HarnessPhase = "tool_batch_done"
	PhasePrompt              HarnessPhase = "prompt"
	PhaseSessionStart        HarnessPhase = "session_start"
	PhaseSessionEnd          HarnessPhase = "session_end"
	PhaseTurnEnd             HarnessPhase = "turn_end"
	PhaseTurnFailed          HarnessPhase = "turn_failed"
	PhaseAgentStart          HarnessPhase = "agent_start"
	PhaseAgentEnd            HarnessPhase = "agent_end"
	PhaseNotice              HarnessPhase = "notice"
	PhaseCompactStart        HarnessPhase = "compact_start"
	PhaseCompactEnd          HarnessPhase = "compact_end"
	PhaseUnknown             HarnessPhase = "unknown"
)

// HarnessMapper is an optional profile interface. A profile that implements it turns
// its client's hook body into a HarnessEvent; the event names live only in that
// profile. Parsing is lenient: a body that is not JSON, or has no event name, maps to
// PhaseUnknown with whatever was readable.
type HarnessMapper interface {
	MapHarness(body []byte) HarnessEvent
}

// PromptReader is an optional profile interface. A profile that implements it reads the
// prompt the user typed out of a stored prompt hook payload, so a turn seen only by hooks
// still has its prompt; the payload's field names live only in that profile.
type PromptReader interface {
	PromptOf(payload []byte) (string, bool)
}

// BackgroundPromptReader is an optional profile interface. A profile that implements it
// tells a prompt the client submitted on its own, to hand the model a background task's
// result, from one the user typed: such a prompt is never counted as a user prompt.
type BackgroundPromptReader interface {
	IsBackgroundPrompt(prompt string) bool
}

// HarnessFiles are the files a harness event names: what the client itself writes of the
// session. The paths are input from outside: a reader checks each before it opens it.
type HarnessFiles struct {
	Session string // the session's own file
	Agent   string // the file of the subagent the event is about; "" for none
	AgentID string // that subagent's id
	Reply   string // the text of the last reply, as the event says it; "" when it does not
}

// HarnessFileReader is an optional profile interface. A profile that implements it reads the
// files a hook payload names; the payload's field names live only in that profile.
type HarnessFileReader interface {
	HarnessFiles(payload []byte) HarnessFiles
}
