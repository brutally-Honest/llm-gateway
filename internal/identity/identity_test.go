package identity

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"
)

func router(tok []byte) http.Handler { return routerAt(tok, testAddr) }

const testAddr = "127.0.0.1:7197"

func routerAt(tok []byte, addr string) http.Handler {
	r := chi.NewRouter()
	Mount(tok, addr)(r)
	return r
}

func get(h http.Handler, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, target, nil)
	req.Host = "127.0.0.1:7197"
	h.ServeHTTP(rec, req)
	return rec
}

// The answer is HMAC-SHA256(token, nonce bytes), hex (spec 052 AC13).
func TestMACKnownValue(t *testing.T) {
	tok := []byte(strings.Repeat("k", 32))
	nonce := make([]byte, 32)
	m := hmac.New(sha256.New, tok)
	m.Write([]byte(testAddr))
	m.Write([]byte{0})
	m.Write(nonce)
	want := hex.EncodeToString(m.Sum(nil))
	if got := hex.EncodeToString(MAC(tok, testAddr, nonce)); got != want {
		t.Fatalf("got %s want %s", got, want)
	}
	rec := get(router(tok), "/api/identity?nonce="+strings.Repeat("00", 32))
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"mac":"`+want+`"}` {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
}

func TestBadNonce(t *testing.T) {
	h := router([]byte(strings.Repeat("k", 32)))
	for _, n := range []string{"", "zz", strings.Repeat("0", 63), strings.Repeat("0", 66), strings.Repeat("g", 64), strings.Repeat("A", 64)} {
		if rec := get(h, "/api/identity?nonce="+n); rec.Code != 400 {
			t.Fatalf("nonce %q: %d", n, rec.Code)
		}
	}
}

// E14: no token means "unknown", and the route says nothing else.
func TestNoToken(t *testing.T) {
	rec := get(router(nil), "/api/identity?nonce="+strings.Repeat("00", 32))
	if rec.Code != 200 || strings.TrimSpace(rec.Body.String()) != `{"known":false}` {
		t.Fatalf("%d %q", rec.Code, rec.Body.String())
	}
}

// AC15: 0600 file in a 0700 folder, a new value at each start, the token never in a body.
func TestWriteTokenFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state", "gateway-token")
	a, err := NewToken(path)
	if err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(path)
	if err != nil || st.Mode().Perm() != 0o600 || st.Size() != 32 {
		t.Fatalf("%v %v", st, err)
	}
	if d, _ := os.Stat(filepath.Dir(path)); d.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v", d.Mode().Perm())
	}
	onDisk, _ := os.ReadFile(path)
	if string(onDisk) != string(a) {
		t.Fatal("memory and file differ")
	}
	b, err := NewToken(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(a) == string(b) {
		t.Fatal("two starts wrote the same token")
	}
	if left, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "*")); len(left) != 1 {
		t.Fatalf("temp files left: %v", left)
	}
	body := get(router(b), "/api/identity?nonce="+strings.Repeat("11", 32)).Body.String()
	if strings.Contains(body, hex.EncodeToString(b)) || strings.Contains(body, string(b)) {
		t.Fatal("the token is in the body")
	}
}

func TestNewTokenUnwritable(t *testing.T) {
	file := filepath.Join(t.TempDir(), "f")
	_ = os.WriteFile(file, nil, 0o600)
	if tok, err := NewToken(filepath.Join(file, "sub", "gateway-token")); err == nil || tok != nil {
		t.Fatalf("%v %v", tok, err)
	}
}

func tokenFile(t *testing.T, tok []byte) string {
	p := filepath.Join(privateDir(t), "gateway-token")
	if err := os.WriteFile(p, tok, 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// AC12-AC14, AC16: only the real answer passes.
func TestCheck(t *testing.T) {
	tok := []byte(strings.Repeat("s", 32))
	file := tokenFile(t, tok)
	real := gatewayServer(tok)
	defer real.Close()
	if err := Check(real.URL, file, time.Second); err != nil {
		t.Fatalf("real gateway: %v", err)
	}

	for name, body := range map[string]string{
		"fixed":   `{"mac":"` + strings.Repeat("a", 64) + `"}`,
		"garbage": `not json`,
		"unknown": `{"known":false}`,
		"empty":   `{}`,
	} {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(body))
		}))
		if err := Check(s.URL, file, time.Second); err == nil {
			t.Errorf("%s answer was trusted", name)
		}
		s.Close()
	}

	// a different gateway's token
	other := gatewayServer([]byte(strings.Repeat("o", 32)))
	defer other.Close()
	if Check(other.URL, file, time.Second) == nil {
		t.Error("another token was trusted")
	}
}

// AC14: a server that recorded one real answer and returns it for every nonce.
func TestCheckReplay(t *testing.T) {
	tok := []byte(strings.Repeat("s", 32))
	file := tokenFile(t, tok)
	rs := gatewayServer(tok)
	defer rs.Close()
	recorded := fetch(t, rs.URL+"/api/identity?nonce="+strings.Repeat("ab", 32))
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(recorded)) }))
	defer s.Close()
	if Check(s.URL, file, time.Second) == nil {
		t.Fatal("a replayed answer was trusted")
	}
}

func TestCheckSlowServer(t *testing.T) {
	tok := []byte(strings.Repeat("s", 32))
	file := tokenFile(t, tok)
	g := gatewayServer(tok)
	defer g.Close()
	h := g.Config.Handler
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(2 * time.Second)
		h.ServeHTTP(w, r)
	}))
	defer s.Close()
	start := time.Now()
	if Check(s.URL, file, time.Second) == nil {
		t.Fatal("a slow answer was trusted")
	}
	if d := time.Since(start); d > 1200*time.Millisecond {
		t.Fatalf("took %v", d)
	}
}

// A missing, unreadable or wrong-size token file: no network call (AC16).
func TestCheckNoTokenFile(t *testing.T) {
	calls := 0
	s := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls++ }))
	defer s.Close()
	short := tokenFile(t, []byte("short"))
	for _, f := range []string{filepath.Join(t.TempDir(), "none"), short, t.TempDir()} {
		if Check(s.URL, f, time.Second) == nil {
			t.Errorf("%s passed", f)
		}
	}
	if calls != 0 {
		t.Fatalf("%d requests made", calls)
	}
}

func TestPath(t *testing.T) {
	look := func(m map[string]string) func(string) (string, bool) {
		return func(k string) (string, bool) { v, ok := m[k]; return v, ok }
	}
	if p, _ := Path(look(map[string]string{"HOME": "/h"})); p != "/h/.local/state/llm-gateway/gateway-token" {
		t.Fatal(p)
	}
	if p, _ := Path(look(map[string]string{"HOME": "/h", "XDG_STATE_HOME": "/x"})); p != "/x/llm-gateway/gateway-token" {
		t.Fatal(p)
	}
	if _, ok := Path(look(nil)); ok {
		t.Fatal("no home, yet a path")
	}
}
