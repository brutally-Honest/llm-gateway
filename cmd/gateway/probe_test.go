package main

import (
	"encoding/hex"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func probe(t *testing.T, args ...string) (int, string) {
	t.Helper()
	var out, errb syncBuffer
	code := run(t.Context(), deps{args: append([]string{"probe"}, args...), stdout: &out, stderr: &errb,
		lookupEnv: func(string) (string, bool) { return "", false }})
	if out.String() != "" {
		t.Errorf("stdout %q", out.String())
	}
	return code, errb.String()
}

// startWithToken starts a real gateway with -token-file and returns its URL.
func startWithToken(t *testing.T, tokenFile string) (string, string) {
	t.Helper()
	inTempDir(t, nil)
	ln := heldListener(t) // the answer is bound to listen_addr as configured, so not port 0
	g := startGateway(t, options{
		args: []string{"-token-file", tokenFile},
		env: map[string]string{
			"GATEWAY_LISTEN_ADDR": ln.Addr().String(), "GATEWAY_UI_LISTEN_ADDR": "127.0.0.1:0",
			"GATEWAY_EFFECTS_NETWORK_HTTP_PROXY_ADDR":  "127.0.0.1:0",
			"GATEWAY_EFFECTS_NETWORK_SOCKS_PROXY_ADDR": "127.0.0.1:0",
		},
		realListen: true,
		held:       ln,
	})
	addr, _ := g.waitLine("gateway started")["addr"].(string)
	return "http://" + addr, "http://" + uiAddr(g)
}

// Spec 052 AC13, AC15: the real gateway passes the probe; each start writes a new 0600
// token; the token is in no health body.
func TestProbe_RealGatewayAndTokenFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "state", "gateway-token")
	url, ui := startWithToken(t, file)
	if st, err := os.Stat(file); err != nil || st.Mode().Perm() != 0o600 || st.Size() != 32 {
		t.Fatalf("token file: %v %v", st, err)
	}
	first, _ := os.ReadFile(file)
	start := time.Now()
	if code, msg := probe(t, "-url", url, "-token-file", file); code != 0 || msg != "" {
		t.Fatalf("probe = %d %q", code, msg)
	}
	t.Logf("probe against a live handler took %v", time.Since(start))
	// no body carries the token, raw or as hex: the API's /healthz and /metrics, and the
	// UI's /api/health (capture is on)
	hexTok := hex.EncodeToString(first)
	for _, u := range []string{url + "/healthz", url + "/metrics", ui + "/api/health"} {
		body := getBody(t, u)
		if body == "" || strings.Contains(body, string(first)) || strings.Contains(body, hexTok) {
			t.Fatalf("%s: empty or carries the token: %q", u, body)
		}
	}

	// a second start writes a different token
	url2, _ := startWithToken(t, file)
	second, _ := os.ReadFile(file)
	if string(first) == string(second) {
		t.Fatal("two starts wrote the same token")
	}
	if code, _ := probe(t, "-url", url2, "-token-file", file); code != 0 {
		t.Fatalf("probe of the second start = %d", code)
	}
	// the first gateway holds the old token in memory: the new file no longer matches it
	if code, _ := probe(t, "-url", url, "-token-file", file); code == 0 {
		t.Fatal("the old gateway passed with the new token")
	}
}

// E14: a gateway without the flag writes no token and is never trusted.
func TestProbe_NoFlagIsUnknown(t *testing.T) {
	inTempDir(t, nil)
	ln := heldListener(t)
	g := startGateway(t, options{
		env:        map[string]string{"GATEWAY_LISTEN_ADDR": ln.Addr().String()},
		realListen: true,
		held:       ln,
	})
	addr, _ := g.waitLine("gateway started")["addr"].(string)
	file := filepath.Join(t.TempDir(), "state", "gateway-token")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(strings.Repeat("x", 32)), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _ := probe(t, "-url", "http://"+addr, "-token-file", file); code != 1 {
		t.Fatalf("probe = %d, want 1", code)
	}
}

// A token file the gateway cannot write: it still starts and serves.
func TestProbe_UnwritableTokenFileStillStarts(t *testing.T) {
	plain := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(plain, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	url, _ := startWithToken(t, filepath.Join(plain, "sub", "gateway-token"))
	if body := getBody(t, url+"/healthz"); !strings.Contains(body, "ok") {
		t.Fatalf("healthz %q", body)
	}
}

func TestProbe_BadArgs(t *testing.T) {
	for _, args := range [][]string{nil, {"-url", "http://127.0.0.1:1"}, {"-url", "http://127.0.0.1:1", "-token-file", "rel"}, {"-bogus"}} {
		if code, msg := probe(t, args...); code != 1 || !strings.HasPrefix(msg, "gateway probe: ") {
			t.Errorf("%v: %d %q", args, code, msg)
		}
	}
}

func getBody(t *testing.T, url string) string {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	return string(b)
}
