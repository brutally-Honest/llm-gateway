package netproxy_test

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/netproxy"
)

// deadAddr is a loopback address nothing listens on, so a dial to it is refused.
func deadAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

// A target that refuses the dial gets a 502 from the proxy, for a CONNECT tunnel and for a
// plain-HTTP forward, and the effect is recorded as refused.
func TestNetProxy_FailedDialAnswers502(t *testing.T) {
	cases := []struct {
		name string
		via  string
		do   func(t *testing.T, proxyAddr, target string) int
	}{
		{"connect", "connect", func(t *testing.T, proxyAddr, target string) int {
			c, err := net.Dial("tcp", proxyAddr)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = c.Close() })
			_ = c.SetDeadline(time.Now().Add(5 * time.Second))
			if _, err := fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
				t.Fatal(err)
			}
			res, err := http.ReadResponse(bufio.NewReader(c), &http.Request{Method: http.MethodConnect})
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			return res.StatusCode
		}},
		{"plain-http", "http", func(t *testing.T, proxyAddr, target string) int {
			proxyURL, _ := url.Parse("http://" + proxyAddr)
			client := &http.Client{Timeout: 5 * time.Second, Transport: &http.Transport{Proxy: http.ProxyURL(proxyURL)}}
			res, err := client.Get("http://" + target + "/x")
			if err != nil {
				t.Fatal(err)
			}
			_ = res.Body.Close()
			return res.StatusCode
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			st, httpAddr, _ := start(t)
			if got := tc.do(t, httpAddr, deadAddr(t)); got != http.StatusBadGateway {
				t.Fatalf("status = %d, want 502", got)
			}
			e := st.next(t)
			if e.Via != tc.via || e.Outcome != core.NetRefused {
				t.Errorf("effect via %q outcome %q, want %q %q", e.Via, e.Outcome, tc.via, core.NetRefused)
			}
		})
	}
}

// halfCloseTunnel opens a CONNECT tunnel to an upstream the test controls and returns the
// client side (with a reader holding any bytes already buffered) and the upstream side.
func halfCloseTunnel(t *testing.T) (*net.TCPConn, *bufio.Reader, *net.TCPConn) {
	t.Helper()
	_, httpAddr, _ := start(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	accepted := make(chan net.Conn, 1)
	go func() {
		c, err := ln.Accept()
		if err != nil {
			close(accepted)
			return
		}
		accepted <- c
	}()
	target := ln.Addr().String()
	cc, err := net.Dial("tcp", httpAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cc.Close() })
	client := cc.(*net.TCPConn)
	_ = client.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := fmt.Fprintf(client, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target); err != nil {
		t.Fatal(err)
	}
	br := bufio.NewReader(client)
	res, err := http.ReadResponse(br, &http.Request{Method: http.MethodConnect})
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("CONNECT = %v, %v", res, err)
	}
	c, ok := <-accepted
	if !ok {
		t.Fatal("upstream never accepted")
	}
	t.Cleanup(func() { _ = c.Close() })
	up := c.(*net.TCPConn)
	_ = up.SetDeadline(time.Now().Add(5 * time.Second))
	return client, br, up
}

// When the client half-closes its write side, the upstream sees EOF and can still send
// bytes back to the client.
func TestNetProxy_ConnectHalfCloseFromClient(t *testing.T) {
	client, br, up := halfCloseTunnel(t)
	if _, err := client.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	if err := client.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(up) // returns only at EOF
	if err != nil || string(got) != "ping" {
		t.Fatalf("upstream read %q, %v; want ping then EOF", got, err)
	}
	if _, err := up.Write([]byte("pong")); err != nil {
		t.Fatal(err)
	}
	back := make([]byte, 4)
	if _, err := io.ReadFull(br, back); err != nil || string(back) != "pong" {
		t.Fatalf("client read %q, %v; want pong after its own half-close", back, err)
	}
}

// When the upstream half-closes its write side, the client sees EOF and can still send
// bytes to the upstream.
func TestNetProxy_ConnectHalfCloseFromUpstream(t *testing.T) {
	client, br, up := halfCloseTunnel(t)
	if _, err := up.Write([]byte("bye")); err != nil {
		t.Fatal(err)
	}
	if err := up.CloseWrite(); err != nil {
		t.Fatal(err)
	}
	got, err := io.ReadAll(br) // returns only at EOF
	if err != nil || string(got) != "bye" {
		t.Fatalf("client read %q, %v; want bye then EOF", got, err)
	}
	if _, err := client.Write([]byte("ack")); err != nil {
		t.Fatal(err)
	}
	back := make([]byte, 3)
	if _, err := io.ReadFull(up, back); err != nil || string(back) != "ack" {
		t.Fatalf("upstream read %q, %v; want ack after the upstream's half-close", back, err)
	}
}

// A SOCKS5 client that connects, sends half a greeting and stalls is disconnected once the
// handshake deadline passes. The test waits for it in real time; the read deadline only
// bounds a hang.
func TestNetProxy_Socks5HandshakeStallDisconnects(t *testing.T) {
	if netproxy.HandshakeTimeout != 10*time.Second { // pins the value, so a changed deadline is a deliberate edit here too
		t.Fatalf("handshake deadline = %v, want 10s", netproxy.HandshakeTimeout)
	}
	_, _, socksAddr := start(t)
	c, err := net.Dial("tcp", socksAddr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Close() })
	if _, err := c.Write([]byte{0x05}); err != nil { // version byte, then silence
		t.Fatal(err)
	}
	began := time.Now()
	_ = c.SetReadDeadline(began.Add(netproxy.HandshakeTimeout + 5*time.Second))
	_, err = c.Read(make([]byte, 1))
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		t.Fatal("proxy still held the stalled handshake open past its deadline")
	}
	if err == nil {
		t.Fatal("proxy answered a half greeting")
	}
	if waited := time.Since(began); waited < netproxy.HandshakeTimeout-time.Second {
		t.Errorf("disconnected after %v, before the handshake deadline", waited)
	}
}
