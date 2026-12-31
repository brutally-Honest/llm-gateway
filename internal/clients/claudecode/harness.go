package claudecode

import (
	"bytes"
	"encoding/json"
	"strings"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
)

// phases maps Claude Code hook event names to harness-neutral phases. This table is the
// only place the event names live.
var phases = map[string]core.HarnessPhase{
	"PreToolUse":         core.PhasePreTool,
	"PostToolUse":        core.PhasePostTool,
	"PostToolUseFailure": core.PhasePostToolFailed,
	"PostToolBatch":      core.PhaseToolBatchDone,
	"UserPromptSubmit":   core.PhasePrompt,
	"SessionStart":       core.PhaseSessionStart,
	"SessionEnd":         core.PhaseSessionEnd,
	"Stop":               core.PhaseTurnEnd,
	"StopFailure":        core.PhaseTurnFailed,
	"SubagentStart":      core.PhaseAgentStart,
	"SubagentStop":       core.PhaseAgentEnd,
	"PermissionRequest":  core.PhasePermissionRequested,
	"PermissionDenied":   core.PhasePermissionDenied,
	"Notification":       core.PhaseNotice,
	"PreCompact":         core.PhaseCompactStart,
	"PostCompact":        core.PhaseCompactEnd,
}

// maxDurationMS is the longest tool run believed, thirty days; past it the figure is broken
// and is left out.
const maxDurationMS = 30 * 24 * 60 * 60 * 1000

// MapHarness reads a Claude Code hook body leniently. A body that is not a JSON object,
// or has no readable hook_event_name, maps to PhaseUnknown with whatever was readable;
// a field of the wrong type is left empty. session_id is passed verbatim.
func (Profile) MapHarness(body []byte) core.HarnessEvent {
	ev := core.HarnessEvent{Phase: core.PhaseUnknown}
	var m map[string]json.RawMessage
	if json.Unmarshal(body, &m) != nil {
		return ev
	}
	str := func(k string) string {
		var s string
		if json.Unmarshal(m[k], &s) != nil {
			return ""
		}
		return s
	}
	ev.SourceName = str("hook_event_name")
	ev.SessionKey = str("session_id")
	ev.ToolCallID = str("tool_use_id")
	ev.ToolName = str("tool_name")
	ev.AgentID = str("agent_id")
	ev.AgentType = str("agent_type")
	ev.WorkDir = str("cwd")
	// PostToolUse and PostToolUseFailure say how long the tool ran, approval waits left out
	var ms *float64
	if json.Unmarshal(m["duration_ms"], &ms) == nil && ms != nil && *ms >= 0 && *ms < maxDurationMS {
		d := time.Duration(*ms * float64(time.Millisecond))
		ev.Duration = &d
	}
	if raw, ok := m["tool_input"]; ok {
		var buf bytes.Buffer
		if json.Compact(&buf, raw) == nil && buf.String() != "null" {
			ev.ToolInput = buf.Bytes()
		}
	}
	if p, ok := phases[ev.SourceName]; ok {
		ev.Phase = p
	}
	return ev
}

var _ core.HarnessMapper = Profile{}

// PromptOf reads the "prompt" field of a UserPromptSubmit payload; ok is false when the
// payload has none.
func (Profile) PromptOf(payload []byte) (string, bool) {
	var v struct {
		Prompt string `json:"prompt"`
	}
	if json.Unmarshal(payload, &v) != nil || v.Prompt == "" {
		return "", false
	}
	return v.Prompt, true
}

var _ core.PromptReader = Profile{}

// taskNotification opens the prompt Claude Code submits itself when a background task
// (a background Bash command, a sub-agent) finishes; the model reads it as a system
// message (018 research D7).
const taskNotification = "<task-notification>"

// IsBackgroundPrompt reports whether a prompt is a task notification, not text the user
// typed.
func (Profile) IsBackgroundPrompt(prompt string) bool {
	return strings.HasPrefix(strings.TrimSpace(prompt), taskNotification)
}

var _ core.BackgroundPromptReader = Profile{}

// HarnessFiles reads the paths of the session file and of a subagent's file, and the text of
// the last reply, which Stop, StopFailure and SubagentStop have.
func (Profile) HarnessFiles(payload []byte) core.HarnessFiles {
	var v struct {
		Transcript      string `json:"transcript_path"`
		AgentTranscript string `json:"agent_transcript_path"`
		AgentID         string `json:"agent_id"`
		Reply           string `json:"last_assistant_message"`
	}
	_ = json.Unmarshal(payload, &v) // what could be read is kept; the caller checks the paths
	if v.AgentTranscript == "" && v.AgentID != "" && v.Transcript != "" {
		v.AgentTranscript = agentFile(v.Transcript, v.AgentID) // only SubagentStop names it
	}
	return core.HarnessFiles{Session: v.Transcript, Agent: v.AgentTranscript, AgentID: v.AgentID, Reply: v.Reply}
}

var _ core.HarnessFileReader = Profile{}
