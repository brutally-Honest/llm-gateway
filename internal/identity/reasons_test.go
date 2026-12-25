//go:build linux || darwin

package identity

import (
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// reasonOf is the text Check gives for a failure; it must be a Reason.
func reasonOf(t *testing.T, err error) string {
	t.Helper()
	if err == nil {
		t.Fatal("Check passed, want a refusal")
	}
	var r Reason
	if !errors.As(err, &r) {
		t.Fatalf("%T %q is not a Reason", err, err)
	}
	return err.Error()
}

// Each way Check can fail says exactly one fixed reason, and never a secret or a path
// (spec 053 #24).
func TestCheckReasons(t *testing.T) {
	tok := []byte(strings.Repeat("s", 32))
	body := func(code int, b string) string {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(code)
			_, _ = w.Write([]byte(b))
		}))
		t.Cleanup(s.Close)
		return s.URL
	}
	good := tokenFile(t, tok)
	const deadURL = "http://127.0.0.1:1" // refused: no test's listener is ever given port 1

	mode := func(m os.FileMode) string {
		p := tokenFile(t, tok)
		if err := os.Chmod(p, m); err != nil {
			t.Fatal(err)
		}
		return p
	}
	sharedDir := func(m os.FileMode) string {
		p := tokenFile(t, tok)
		if err := os.Chmod(filepath.Dir(p), m); err != nil {
			t.Fatal(err)
		}
		return p
	}
	fifo := filepath.Join(privateDir(t), "gateway-token")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("no fifo here")
	}
	link := filepath.Join(privateDir(t), "gateway-token")
	if err := os.Symlink(good, link); err != nil {
		t.Fatal(err)
	}
	short := tokenFile(t, []byte("short"))

	cases := []struct{ name, url, file, want string }{
		{"not answering", deadURL, good, "gateway not answering"},
		{"missing file", deadURL, filepath.Join(privateDir(t), "none"), "token file refused (missing)"},
		{"missing folder", deadURL, filepath.Join(t.TempDir(), "nodir", "gateway-token"), "token file refused (missing)"},
		{"fifo", deadURL, fifo, "token file refused (not a regular file)"},
		{"symlink", deadURL, link, "token file refused (not a regular file)"},
		{"directory", deadURL, t.TempDir(), "token file refused (not a regular file)"},
		{"group readable", deadURL, mode(0o640), "token file refused (readable by group or others)"},
		{"wrong size", deadURL, short, "token file refused (wrong size)"},
		{"group writable folder", deadURL, sharedDir(0o770), "token file refused (its folder is writable by group or others)"},
		{"wrong answer", body(200, `{"mac":"`+strings.Repeat("a", 64)+`"}`), good, "identity check failed (wrong answer)"},
		{"gateway has no token", body(200, `{"known":false}`), good, "identity check failed (the gateway has no token)"},
		{"status", body(404, "nope"), good, "identity check failed (status 404)"},
		{"unreadable", body(200, "not json"), good, "identity check failed (unreadable answer)"},
		{"bad url", "://", good, "identity check failed (bad url)"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := reasonOf(t, Check(c.url, c.file, time.Second))
			if got != c.want {
				t.Fatalf("got %q want %q", got, c.want)
			}
			for _, secret := range []string{string(tok), hex.EncodeToString(tok), c.file, filepath.Dir(c.file)} {
				if strings.Contains(got, secret) {
					t.Fatalf("%q leaks %q", got, secret)
				}
			}
		})
	}
}
