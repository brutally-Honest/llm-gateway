// Package core is the protocol-agnostic proxy. It knows no provider and no client:
// everything provider- or client-shaped is a value an Adapter or a Profile hands it.
package core

import "net/http"

// AuthKind is the kind of credential a request carries, never the credential itself.
type AuthKind string

// The auth kinds an adapter can report.
const (
	AuthNone   AuthKind = "none"
	AuthAPIKey AuthKind = "api_key"
	AuthBearer AuthKind = "bearer"
	AuthBoth   AuthKind = "both" // an API key and a bearer token are both present
)

// ClientUnknown labels a request that no registered profile matches. It is still
// proxied and captured.
const ClientUnknown = "unknown"

// Adapter is one wire protocol. Everything provider-shaped is a value it returns.
type Adapter interface {
	// Name is logged as the request's protocol.
	Name() string
	// Prefix is where the adapter is mounted: a leading slash and no trailing one.
	Prefix() string
	// DefaultBaseURL is the upstream's default. Config only checks that it parses
	// (url.Parse); the base_url rules for file and env values are not applied to it.
	DefaultBaseURL() string
	// AuthKind reports which kind of credential the request headers carry.
	AuthKind(h http.Header) AuthKind
	// ErrorBody is the protocol's error envelope for a gateway-created error.
	ErrorBody(reason string) (contentType string, body []byte)
}

// Profile is one client. It only detects the client in this phase.
type Profile interface {
	// Name is logged as the request's client.
	Name() string
	// Match reports whether the request came from this client.
	Match(r *http.Request) bool
}

// SessionKeyer is an optional Profile capability: it reports the opaque key a client
// uses to say which requests belong to one session. Core only measures and compares
// it. present is false when the request carries no session header at all, which is
// "no key" and not worth a log line; a present header is validated by core, even if empty.
type SessionKeyer interface {
	SessionKey(h http.Header) (key string, present bool)
}

// maxSessionKeyBytes is the longest session key core accepts.
const maxSessionKeyBytes = 256

// The reasons ValidSessionKey gives for a key it rejects.
const (
	SessionKeyEmpty            = "empty"
	SessionKeyTooLong          = "too_long"
	SessionKeyControlCharacter = "control_character"
)

// ValidSessionKey returns "" for a usable key, else why it is rejected: empty, over
// 256 bytes, or holding a control character (C0, DEL or C1).
func ValidSessionKey(key string) (reason string) {
	if key == "" {
		return SessionKeyEmpty
	}
	if len(key) > maxSessionKeyBytes {
		return SessionKeyTooLong
	}
	for _, r := range key {
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			return SessionKeyControlCharacter
		}
	}
	return ""
}

// CallAgent is what a request's headers say about the agent that sent it. The zero value is
// a request that says nothing.
type CallAgent struct {
	ID       string // the agent's id; "" for the main agent, or when the client does not say
	ParentID string // the agent that started it; "" when that is the main agent
	// Side says whether the client made this call on its own behalf (a title, a progress
	// label, a compaction) and Known whether the headers say so at all; SideName names it.
	Side, Known bool
	SideName    string
}

// CallAgentReader is an optional Profile capability: it reads the agent out of a request's
// headers, live or stored. The header names live only in the profile.
type CallAgentReader interface {
	CallAgent(h http.Header) CallAgent
}
