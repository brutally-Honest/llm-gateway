package appsession

// The names of the hook events, for tests outside the profile, which may not name them.
const (
	HookPrompt   = "UserPromptSubmit"
	HookPreTool  = "PreToolUse"
	HookPostTool = "PostToolUse"
	HookAgentEnd = "SubagentStop"
	HookStop     = "Stop"
)
