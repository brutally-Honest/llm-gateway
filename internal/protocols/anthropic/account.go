package anthropic

import (
	"crypto/sha256"
	"encoding/hex"
	"net/http"
)

// orgHeader names the organisation a call was billed to, on Anthropic's responses.
const orgHeader = "Anthropic-Organization-Id"

// orgLabelBytes is how much of the hash a label shows: enough to tell a user's few
// organisations apart, and too little to say anything about the id.
const orgLabelBytes = 3

// OrgLabel is a short, stable label for the organisation a response names, "" when it
// names none: "org " and six hex digits of a SHA-256 of the id (spec 064). The id is a
// random UUID, so it can be neither read nor guessed from the label.
func (Adapter) OrgLabel(response http.Header) string {
	id := response.Get(orgHeader)
	if id == "" {
		return ""
	}
	sum := sha256.Sum256([]byte("llm-gateway organisation label\x00" + id))
	return "org " + hex.EncodeToString(sum[:orgLabelBytes])
}
