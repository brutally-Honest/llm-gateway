package identity

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// privateDir is a new folder of mode 0700 whatever the umask: t.TempDir makes 0777 &^ umask.
func privateDir(t *testing.T) string {
	t.Helper()
	d := filepath.Join(t.TempDir(), "private")
	if err := os.Mkdir(d, 0o700); err != nil {
		t.Fatal(err)
	}
	return d
}

// gatewayServer is a real handler bound to its own listener address, as the gateway is.
func gatewayServer(tok []byte) *httptest.Server {
	s := httptest.NewUnstartedServer(nil)
	s.Config.Handler = routerAt(tok, s.Listener.Addr().String())
	s.Start()
	return s
}

func fetch(t *testing.T, u string) string {
	t.Helper()
	resp, err := http.Get(u)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}

// A token file anyone could have planted is never trusted, and no request is made.
func TestCheckRefusesUntrustedTokenFile(t *testing.T) {
	tok := []byte(strings.Repeat("t", 32))
	calls := 0
	g := gatewayServer(tok)
	defer g.Close()
	counter := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		g.Config.Handler.ServeHTTP(w, r)
	}))
	defer counter.Close()

	mk := func(t *testing.T) string { // a good file in a private folder
		return tokenFile(t, tok)
	}
	cases := map[string]func(t *testing.T) string{
		"symlink": func(t *testing.T) string {
			real := mk(t)
			link := filepath.Join(privateDir(t), "gateway-token")
			if err := os.Symlink(real, link); err != nil {
				t.Fatal(err)
			}
			return link
		},
		"mode 0644": func(t *testing.T) string {
			p := mk(t)
			if err := os.Chmod(p, 0o644); err != nil {
				t.Fatal(err)
			}
			return p
		},
		"mode 0640": func(t *testing.T) string {
			p := mk(t)
			if err := os.Chmod(p, 0o640); err != nil {
				t.Fatal(err)
			}
			return p
		},
		"fifo": func(t *testing.T) string {
			p := filepath.Join(privateDir(t), "gateway-token")
			if err := syscall.Mkfifo(p, 0o600); err != nil {
				t.Skip("no fifo here")
			}
			return p
		},
		"group-writable folder": func(t *testing.T) string {
			p := mk(t)
			if err := os.Chmod(filepath.Dir(p), 0o770); err != nil {
				t.Fatal(err)
			}
			return p
		},
		"world-writable folder": func(t *testing.T) string {
			p := mk(t)
			if err := os.Chmod(filepath.Dir(p), 0o777); err != nil {
				t.Fatal(err)
			}
			return p
		},
		"device": func(t *testing.T) string { return "/dev/zero" },
	}
	for name, setup := range cases {
		t.Run(name, func(t *testing.T) {
			path := setup(t)
			done := make(chan error, 1)
			go func() { done <- Check(counter.URL, path, time.Second) }()
			select {
			case err := <-done:
				if err == nil {
					t.Fatal("an untrusted token file was accepted")
				}
			case <-time.After(3 * time.Second):
				t.Fatal("Check hung")
			}
		})
	}
	if calls != 0 {
		t.Fatalf("%d requests were made", calls)
	}
}

// NewToken refuses a folder others can write; the gateway then answers "unknown".
func TestNewTokenRefusesSharedFolder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o770); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "gateway-token")
	if tok, err := NewToken(path); err == nil || tok != nil {
		t.Fatalf("%v %v", tok, err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatal("a token was written")
	}
}

// The answer is bound to the listen address: a gateway on another address that holds the
// same token can't answer for a program here that relays our nonce to it.
func TestCheckRejectsRelayToAnotherAddress(t *testing.T) {
	tok := []byte(strings.Repeat("r", 32))
	file := tokenFile(t, tok)
	real := gatewayServer(tok) // a real gateway on its own port
	defer real.Close()
	target, _ := url.Parse(real.URL)
	relay := httptest.NewServer(httputil.NewSingleHostReverseProxy(target)) // the squatter
	defer relay.Close()
	if err := Check(real.URL, file, time.Second); err != nil {
		t.Fatalf("the real gateway: %v", err)
	}
	if err := Check(relay.URL, file, time.Second); err == nil {
		t.Fatal("a relay to a real gateway on another port was trusted")
	}
}
