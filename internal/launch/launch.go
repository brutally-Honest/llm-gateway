// Package launch ties what one start of a client sends, its hook events and its proxied
// connections, to one session (spec 065, ADR 0030). A launch has a random id. Its hook
// events carry the id in a header, its connections as the proxy user name; the Tracker
// learns the session from the first and gives it to the second.
//
// The package names no client and no provider. The id gives no access and is no secret, but
// it is never logged or stored: only the session it leads to is.
package launch

import (
	"crypto/rand"
	"encoding/hex"
	"regexp"
)

// Header is the request header a hook delivery carries its launch id in.
const Header = "X-LLM-Gateway-Launch"

const idPrefix = "launch-"

var idForm = regexp.MustCompile(`^` + idPrefix + `[0-9a-f]{16}$`)

// NewID is a fresh random launch id.
func NewID() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return idPrefix + hex.EncodeToString(b), nil
}

// Valid says whether s has the form of a launch id. Anything else is dropped unread.
func Valid(s string) bool { return idForm.MatchString(s) }
