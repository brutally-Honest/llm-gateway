// Package claudecode is the Claude Code client profile. It detects the client and reports
// the session key and the agent the client's headers name.
package claudecode

import (
	"net/http"
	"strings"

	"github.com/brutally-honest/llm-gateway/internal/core"
)

// Name is the client label logged for a Claude Code request.
const Name = "claude-code"

// Profile detects Claude Code. It satisfies core.Profile.
type Profile struct{}

// Name is logged as the request's client.
func (Profile) Name() string { return Name }

// Match is true when the User-Agent starts with "claude-cli/" or the request carries
// "x-app: cli".
func (Profile) Match(r *http.Request) bool {
	if strings.HasPrefix(r.Header.Get("User-Agent"), "claude-cli/") {
		return true
	}
	return r.Header.Get("X-App") == "cli"
}

// sessionHeader carries the Claude Code session id, one value per session.
const sessionHeader = "X-Claude-Code-Session-Id"

// SessionKey is the value of the session header; present is false when the request has
// no such header. Core validates the value; the profile passes it on unparsed.
func (Profile) SessionKey(h http.Header) (key string, present bool) {
	return h.Get(sessionHeader), len(h.Values(sessionHeader)) > 0
}

// The headers that say which agent sent a request. Every subagent request has the first and
// the main agent's never do; a nested subagent also has the second. The class is sent only
// with CLAUDE_CODE_GATEWAY_HINT_HEADERS=1 (spec 070).
const (
	agentHeader       = "X-Claude-Code-Agent-Id"
	parentAgentHeader = "X-Claude-Code-Parent-Agent-Id"
	classHeader       = "X-Claude-Code-Request-Class"
)

// sideClasses are the request classes the client sends on its own behalf, with their names.
// "main", "subagent" and "workflow" are an agent's own calls; a class this table does not
// know decides nothing.
var sideClasses = map[string]string{"auxiliary": "helper call", "compaction": "compaction"}

// CallAgent reads the agent id, its parent and the request class.
func (Profile) CallAgent(h http.Header) core.CallAgent {
	a := core.CallAgent{ID: h.Get(agentHeader)}
	if a.ID != "" {
		a.ParentID = h.Get(parentAgentHeader)
	}
	switch class := h.Get(classHeader); class {
	case "main", "subagent", "workflow":
		a.Known = true
	default:
		a.SideName, a.Side = sideClasses[class]
		a.Known = a.Side
	}
	return a
}

var _ core.CallAgentReader = Profile{}
