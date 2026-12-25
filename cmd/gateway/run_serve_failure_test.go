package main

import (
	"bufio"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/observability"
)

// Spec 050 AC7: when Serve fails with a non-temporary error while a CONNECT tunnel is
// open, the tunnel is cut at once and run exits within about 2 s, though the grace period
// is 10 s: a tunnel never ends by itself, so waiting for it only delays the restart.
func TestRun_ServeFailureCutsTunnelsAtOnce(t *testing.T) {
	dir := t.TempDir()
	up := jsonUpstream(t)
	inTempDir(t, nil)
	errs := make(chan error, 1)
	env := captureEnv(dir, up, map[string]string{
		"GATEWAY_LISTEN_ADDR":                      "127.0.0.1:0",
		"GATEWAY_SHUTDOWN_TIMEOUT":                 "10s",
		"GATEWAY_EFFECTS_NETWORK_HTTP_PROXY_ADDR":  "127.0.0.1:0",
		"GATEWAY_EFFECTS_NETWORK_SOCKS_PROXY_ADDR": "127.0.0.1:0",
	})
	g := startGateway(t, options{env: env, realListen: true, acceptErr: errs})
	g.waitLine("gateway started")
	target := holdingTarget(t)

	tunnel, err := net.Dial("tcp", proxyAddr(g))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tunnel.Close() }()
	if _, err := io.WriteString(tunnel, "CONNECT "+target+" HTTP/1.1\r\nHost: "+target+"\r\n\r\n"); err != nil {
		t.Fatal(err)
	}
	tr := bufio.NewReader(tunnel)
	if status, err := tr.ReadString('\n'); err != nil || !strings.Contains(status, " 200 ") {
		t.Fatalf("CONNECT = %q, %v", status, err)
	}

	start := time.Now()
	errs <- errors.New("accept: cannot allocate memory") // not temporary: Serve returns it
	select {
	case code := <-g.code:
		g.code <- code // for Cleanup
		if took := time.Since(start); took >= 2*time.Second {
			t.Errorf("exit took %v, want under 2s", took)
		}
		if code != exitRuntime {
			t.Errorf("exit code = %d, want %d", code, exitRuntime)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not exit within 5s of the serve failure")
	}
	if !endsSoon(tr, time.Second) {
		t.Error("the tunnel is still open after the serve failure")
	}
	rec, ok, err := observability.LoadLastShutdown(dir)
	if err != nil || !ok {
		t.Fatalf("no shutdown record after the serve failure: ok %v, err %v", ok, err)
	}
	if rec.TunnelsCut < 1 {
		t.Errorf("shutdown record tunnels_cut = %d, want at least 1", rec.TunnelsCut)
	}
}

// Spec 052 AC27: when Serve fails while a streamed model call is in flight, the stop is
// the signal path's: the call gets the grace period, is then cut and stored as cut by the
// gateway (gateway_shutdown), and the shutdown record is written.
func TestRun_ServeFailureShutsDownLikeASignal(t *testing.T) {
	const (
		path  = "/anthropic/v1/messages"
		grace = 400 * time.Millisecond
	)
	release := make(chan struct{})
	t.Cleanup(func() { close(release) }) // before up.Close, which waits for the handler
	up := newFakeUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\",\"type\":\"message\",\"role\":\"assistant\",\"model\":\"m\",\"content\":[],\"usage\":{\"input_tokens\":1,\"output_tokens\":1}}}\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-release:
		case <-r.Context().Done():
		}
	})
	dir := t.TempDir()
	inTempDir(t, nil)
	errs := make(chan error, 1)
	env := captureEnv(dir, up, map[string]string{
		"GATEWAY_LISTEN_ADDR":      "127.0.0.1:0",
		"GATEWAY_LOG_LEVEL":        "debug",
		"GATEWAY_SHUTDOWN_TIMEOUT": grace.String(),
	})
	g := startGateway(t, options{env: env, realListen: true, acceptErr: errs, acceptWhileOK: true})
	url := "http://" + g.waitLine("gateway started")["addr"].(string)

	resp, err := http.Post(url+path, "application/json", strings.NewReader(`{"model":"m","stream":true,"messages":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body := bufio.NewReader(resp.Body)
	if line, err := body.ReadString('\n'); err != nil || !strings.HasPrefix(line, "event: message_start") {
		t.Fatalf("first line = %q, %v", line, err)
	}

	errs <- errors.New("accept: cannot allocate memory") // not temporary: Serve returns it
	select {
	case code := <-g.code:
		g.code <- code // for Cleanup
		if code != exitRuntime {
			t.Errorf("exit code = %d, want %d", code, exitRuntime)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("run did not exit within 5s of the serve failure")
	}
	if !endsSoon(body, time.Second) {
		t.Error("the client's stream is still open after the serve failure")
	}

	ids := g.requestIDs(path)
	if len(ids) != 1 {
		t.Fatalf("request lines = %d, want 1", len(ids))
	}
	ex, err := openReader(t, dir).Exchange(ids[0])
	if err != nil {
		t.Fatalf("the cut call was not stored: %v", err)
	}
	if ex.GatewayError != "gateway_shutdown" || ex.ClientDisconnected {
		t.Errorf("stored call: gateway_error %q, client_disconnected %v; want gateway_shutdown",
			ex.GatewayError, ex.ClientDisconnected)
	}
	rec, ok, err := observability.LoadLastShutdown(dir)
	if err != nil || !ok {
		t.Fatalf("no shutdown record after the serve failure: ok %v, err %v", ok, err)
	}
	if rec.CallsCut != 1 {
		t.Errorf("shutdown record calls_cut = %d, want 1", rec.CallsCut)
	}
}
