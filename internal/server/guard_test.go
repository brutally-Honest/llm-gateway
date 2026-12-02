package server

import (
	"net"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/brutally-honest/llm-gateway/internal/logging"
	"github.com/brutally-honest/llm-gateway/internal/observability"
)

// guardHarness serves a proxy-like route that counts how often it is reached, plus
// /healthz and /metrics, on 127.0.0.1.
func guardHarness(t *testing.T) (url string, reached *atomic.Int64) {
	t.Helper()
	reached = &atomic.Int64{}
	srv := NewWithMetrics(logging.New(&syncBuffer{}, "debug"), observability.NewMetrics("test"), func(r chi.Router) {
		r.HandleFunc("/proxy/v1/messages", func(w http.ResponseWriter, _ *http.Request) {
			reached.Add(1)
			w.WriteHeader(http.StatusOK)
		})
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return "http://" + ln.Addr().String(), reached
}

func guardStatus(t *testing.T, url, path, host string, hdr map[string]string) int {
	t.Helper()
	method := http.MethodPost
	if path == "/metrics" || path == "/healthz" {
		method = http.MethodGet
	}
	req, err := http.NewRequest(method, url+path, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	if host != "" {
		req.Host = host
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}

// AC1
func TestGuardRefusesBrowserHeadersBeforeAnyHandler(t *testing.T) {
	url, reached := guardHarness(t)
	cases := []map[string]string{
		{"Origin": "https://evil.example"},
		{"Origin": "null"},
		{"Sec-Fetch-Site": "cross-site"},
		{"Sec-Fetch-Site": "same-origin"},
	}
	for _, hdr := range cases {
		for _, path := range []string{"/proxy/v1/messages", "/metrics", "/healthz"} {
			if got := guardStatus(t, url, path, "", hdr); got != http.StatusForbidden {
				t.Errorf("%v on %s: status %d, want 403", hdr, path, got)
			}
		}
	}
	if n := reached.Load(); n != 0 {
		t.Errorf("handler reached %d times behind the guard, want 0", n)
	}
}

// AC2
func TestGuardRefusesNonLoopbackHostBeforeAnyHandler(t *testing.T) {
	url, reached := guardHarness(t)
	for _, host := range []string{"evil.example", "evil.example:7197", "192.168.1.5:7197", "host.docker.internal:7197"} {
		for _, path := range []string{"/proxy/v1/messages", "/healthz"} {
			if got := guardStatus(t, url, path, host, nil); got != http.StatusMisdirectedRequest {
				t.Errorf("host %q on %s: status %d, want 421", host, path, got)
			}
		}
	}
	if n := reached.Load(); n != 0 {
		t.Errorf("handler reached %d times behind the guard, want 0", n)
	}
}

// AC4
func TestGuardLetsMetricsBeScrapedFromDockerHost(t *testing.T) {
	url, _ := guardHarness(t)
	if got := guardStatus(t, url, "/metrics", "host.docker.internal:7197", nil); got != http.StatusOK {
		t.Errorf("status %d, want 200", got)
	}
}

// The /metrics exemption is exact: look-alike paths under a foreign Host never reach a handler.
func TestGuardMetricsExemptionIsExact(t *testing.T) {
	url, reached := guardHarness(t)
	for _, path := range []string{"/metricsX", "/metrics/", "/metric%73"} {
		got := guardStatus(t, url, path, "evil.example", nil)
		if got != http.StatusMisdirectedRequest && got != http.StatusNotFound {
			t.Errorf("%s: status %d, want 421 or 404", path, got)
		}
	}
	if n := reached.Load(); n != 0 {
		t.Errorf("handler reached %d times, want 0", n)
	}
}

// AC5, and every loopback spelling passes.
func TestGuardForwardsSecFetchModeAndLoopbackHosts(t *testing.T) {
	url, reached := guardHarness(t)
	hosts := []string{"", "localhost:7197", "127.0.0.1:7197", "127.0.0.2", "[::1]:7197", "[::1]"}
	for _, host := range hosts {
		if got := guardStatus(t, url, "/proxy/v1/messages", host, map[string]string{"Sec-Fetch-Mode": "cors"}); got != http.StatusOK {
			t.Errorf("host %q: status %d, want 200", host, got)
		}
	}
	if n := reached.Load(); n != int64(len(hosts)) {
		t.Errorf("handler reached %d times, want %d", n, len(hosts))
	}
}

func TestLoopbackHost(t *testing.T) {
	for host, want := range map[string]bool{
		"localhost": true, "LOCALHOST:80": true, "127.0.0.1": true, "127.5.5.5:1": true,
		"[::1]:80": true, "::1": true, "": false, "evil.example": false,
		"localhost.evil.example": false, "10.0.0.1:80": false, "0.0.0.0": false,
		"localhost.": false, "[::1]": true, "user@127.0.0.1": false, "::ffff:127.0.0.1": true,
	} {
		if got := LoopbackHost(host); got != want {
			t.Errorf("LoopbackHost(%q) = %v, want %v", host, got, want)
		}
	}
}
