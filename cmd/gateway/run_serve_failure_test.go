package main

import (
	"bufio"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"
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
		"GATEWAY_EFFECTS_NETWORK_HTTP_PROXY_ADDR":  freeAddr(t),
		"GATEWAY_EFFECTS_NETWORK_SOCKS_PROXY_ADDR": freeAddr(t),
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
}
