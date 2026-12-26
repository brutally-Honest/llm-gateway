package claudecode

// DisplayName is the client's name as people write it.
func (Profile) DisplayName() string { return "Claude Code" }

// StartCommand is what starts it in a terminal.
func (Profile) StartCommand() string { return "claude" }
