package claudecode

import (
	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

var (
	_ timeline.SourceWords = Profile{}
	_ timeline.ReplyReader = Profile{}
)

// SourceNote implements timeline.SourceWords.
func (Profile) SourceNote(source string) string {
	if source != core.SourceApp {
		return ""
	}
	return "From the Claude app. Answers and tokens are read from Claude's session file; network is not recorded."
}

// SourceTrouble implements timeline.SourceWords.
func (Profile) SourceTrouble(source, state, version string) string {
	if source != core.SourceApp {
		return ""
	}
	switch state {
	case store.ReadUnknown:
		of := "this Claude Code"
		if version != "" {
			of = "Claude Code " + version
		}
		return "Answers and cost are missing: the session file format of " + of + " is not known (last tested: " + TestedVersion + ")."
	case store.ReadRefused:
		return "Answers and cost are missing: the session file is not in a folder the gateway may read, or it is too large. A folder named in ui.accounts is read."
	}
	return ""
}

// RebuiltNote implements timeline.SourceWords.
func (Profile) RebuiltNote(requestStored bool) string {
	if !requestStored {
		return "The reply is read from Claude's session file. There are no headers."
	}
	return "Rebuilt from Claude's session file, not the exact bytes: headers, the user id and Claude Code's billing line are not in it."
}
