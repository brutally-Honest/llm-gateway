// Package identity lets a client tell the real gateway from another program that holds its
// port (spec 052 #29, ADR 0024). At each start the gateway writes 32 random bytes to a
// token file only its user can read; GET /api/identity answers HMAC-SHA256(token, nonce)
// for a nonce the caller chose, so a replayed answer fails and no route returns the token.
//
// The package names no client and no provider.
package identity

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/brutally-honest/llm-gateway/internal/startup"
)

const (
	// TokenSize is the token's and the nonce's length in bytes.
	TokenSize = 32
	fileName  = "gateway-token"
	// Route is the identity route on the API listener.
	Route = "/api/identity"
)

// Path is the token file: $XDG_STATE_HOME/llm-gateway/gateway-token, else
// ~/.local/state/llm-gateway/gateway-token (the rule of the uncaptured-runs record). False
// when neither XDG_STATE_HOME nor HOME is an absolute path.
func Path(lookupEnv func(string) (string, bool)) (string, bool) {
	dir, ok := startup.StateDir(lookupEnv)
	if !ok {
		return "", false
	}
	return filepath.Join(dir, fileName), true
}

// Reason is why an identity check did not pass. Its text is fixed and short, safe to print
// on a terminal: it never holds the token, a nonce, an answer or a path. `gateway probe`
// prints it, the claude function shows it and doctor reports it.
type Reason string

func (r Reason) Error() string { return string(r) }

// The reasons Check gives (spec 053 #24). A status other than 200 is
// Reason("identity check failed (status <code>)").
const (
	NotAnswering   Reason = "gateway not answering"
	TokenMissing   Reason = "token file refused (missing)"
	TokenNotFile   Reason = "token file refused (not a regular file)"
	TokenNotYours  Reason = "token file refused (not owned by you)"
	TokenReadable  Reason = "token file refused (readable by group or others)"
	TokenWrongSize Reason = "token file refused (wrong size)"
	FolderNotYours Reason = "token file refused (its folder is not owned by you)"
	FolderWritable Reason = "token file refused (its folder is writable by group or others)"
	WrongAnswer    Reason = "identity check failed (wrong answer)"
	NoGatewayToken Reason = "identity check failed (the gateway has no token)"
	Unreadable     Reason = "identity check failed (unreadable answer)"
	BadURL         Reason = "identity check failed (bad url)"
	NoNonce        Reason = "identity check failed (no random nonce)"
)

// NewToken draws a fresh token and writes it to path: mode 0600 in a folder of mode 0700
// (created when missing), through a temp file in the same folder and a rename, so a reader
// sees the old token or the new one, never half of one. It returns the token to hold in
// memory.
func NewToken(path string) ([]byte, error) {
	tok := make([]byte, TokenSize)
	if _, err := rand.Read(tok); err != nil {
		return nil, err
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// a folder we don't own, or others can write, could have the file planted or swapped
	if err := ownedPrivateDir(dir); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, ".gateway-token-*") // created 0600
	if err != nil {
		return nil, err
	}
	tmp := f.Name()
	_, werr := f.Write(tok)
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return nil, err
	}
	return tok, nil
}

// MAC is HMAC-SHA256(token, addr, 0x00, nonce): the answer is bound to the API listen
// address (host:port), so a gateway on another address that holds the same token can't
// answer for a program on this one that relays the nonce to it.
func MAC(token []byte, addr string, nonce []byte) []byte {
	m := hmac.New(sha256.New, token)
	m.Write([]byte(addr))
	m.Write([]byte{0})
	m.Write(nonce)
	return m.Sum(nil)
}

// Mount returns a mount that serves GET /api/identity for the listener configured at addr
// (host:port, as the config gives it). With no token (nil or empty) the route answers
// {"known":false}.
func Mount(token []byte, addr string) func(chi.Router) {
	return func(r chi.Router) { r.Get(Route, handler(token, addr)) }
}

func handler(token []byte, addr string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		nonce, ok := decodeNonce(r.URL.Query().Get("nonce"))
		if !ok {
			http.Error(w, "nonce must be 64 lowercase hex characters", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		if len(token) == 0 {
			_, _ = io.WriteString(w, `{"known":false}`+"\n")
			return
		}
		_ = json.NewEncoder(w).Encode(struct {
			MAC string `json:"mac"`
		}{hex.EncodeToString(MAC(token, addr, nonce))})
	}
}

// decodeNonce accepts exactly 32 bytes as 64 lowercase hex characters.
func decodeNonce(s string) ([]byte, bool) {
	if len(s) != 2*TokenSize {
		return nil, false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return nil, false
		}
	}
	b, err := hex.DecodeString(s)
	return b, err == nil
}

// Check asks the program at baseURL to prove it holds the token in tokenFile. It returns
// nil only when the answer to a fresh nonce is the right MAC, within limit for the whole
// exchange. The answer must be bound to baseURL's host:port. It makes no request when the
// token file is missing, unreadable, the wrong size, a link or pipe, not ours, readable by
// others, or in a folder others can write. Every error is a Reason: fixed text, no secret and no path.
func Check(baseURL, tokenFile string, limit time.Duration) error {
	tok, err := readToken(tokenFile)
	if err != nil {
		return err
	}
	if len(tok) != TokenSize {
		return TokenWrongSize
	}
	nonce := make([]byte, TokenSize)
	if _, err := rand.Read(nonce); err != nil {
		return NoNonce
	}
	u, err := url.Parse(baseURL)
	if err != nil || u.Host == "" {
		return BadURL
	}
	u.Path = Route
	u.RawQuery = url.Values{"nonce": {hex.EncodeToString(nonce)}}.Encode()
	client := &http.Client{
		Timeout:   limit,
		Transport: &http.Transport{Proxy: nil}, // the probe talks to the port itself, never a proxy
		// never follow a redirect to somewhere else
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
	resp, err := client.Get(u.String())
	if err != nil {
		return NotAnswering
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return Reason(fmt.Sprintf("identity check failed (status %d)", resp.StatusCode))
	}
	var got struct {
		MAC   string `json:"mac"`
		Known *bool  `json:"known"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&got); err != nil {
		return Unreadable
	}
	if got.MAC == "" && got.Known != nil && !*got.Known {
		return NoGatewayToken
	}
	gotMAC, err := hex.DecodeString(got.MAC)
	if err != nil || !hmac.Equal(gotMAC, MAC(tok, u.Host, nonce)) {
		return WrongAnswer
	}
	return nil
}
