package claudecode

// DisplayName is the client's name as people write it.
func (Profile) DisplayName() string { return "Claude Code" }

// StartCommand is what starts it in a terminal.
func (Profile) StartCommand() string { return "claude" }

// ToolLabels are the tools a table of tools calls by another word: a call of Agent starts a
// subagent, and "Agent" beside Bash and Edit reads as the main one.
func (Profile) ToolLabels() map[string]string { return map[string]string{"Agent": "Subagent"} }
