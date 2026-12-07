package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Spec 053 #24: a failed check prints only the reason on stderr, the text doctor shows,
// and exits 1.
func TestProbe_StderrIsTheReason(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "state")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	good := filepath.Join(dir, "gateway-token")
	if err := os.WriteFile(good, []byte(strings.Repeat("x", 32)), 0o600); err != nil {
		t.Fatal(err)
	}
	gone := httptest.NewServer(http.NotFoundHandler())
	goneURL := gone.URL
	gone.Close()
	live := httptest.NewServer(http.NotFoundHandler())
	defer live.Close()

	for _, c := range []struct{ name, url, file, want string }{
		{"not answering", goneURL, good, "gateway not answering\n"},
		{"token missing", goneURL, filepath.Join(dir, "none"), "token file refused (missing)\n"},
		{"status", live.URL, good, "identity check failed (status 404)\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			code, msg := probe(t, "-url", c.url, "-token-file", c.file)
			if code != 1 || msg != c.want {
				t.Fatalf("probe = %d %q, want 1 %q", code, msg, c.want)
			}
		})
	}
}
