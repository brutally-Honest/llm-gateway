package main

import (
	"net"
	"net/http"
	"testing"
	"time"
)

// closedLoopbackURL is an http URL on a loopback port that was free a moment ago and has
// no listener: a dial to it is refused at once, as with a collector that is down.
func closedLoopbackURL(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	if err := ln.Close(); err != nil {
		t.Fatal(err)
	}
	return "http://" + addr
}

// Spec 059 AC7: with tracing on and the collector down (connection refused), calls still
// return 200 and the stop is bounded by traceFlushTimeout. otlptracehttp 1.48 retries a
// refused connection, so the last export, with spans still queued, runs until the flush
// context ends; the exporter's own export timeout (10 s) must not hold the stop.
// The test uses the real exporter and does not assert the log lines, whose timing is the
// exporter's.
func TestRun_TracingCollectorDownDoesNotSlowCallsOrStop(t *testing.T) {
	const path = "/anthropic/v1/messages"
	up := jsonUpstream(t)
	g, url := startCapturing(t, captureEnv(t.TempDir(), up, map[string]string{
		"GATEWAY_TRACING_ENABLED":       "true",
		"GATEWAY_TRACING_OTLP_ENDPOINT": closedLoopbackURL(t),
	}), nil)

	// A few calls, all within the batch interval (5 s), so their spans are still queued
	// when the gateway stops and the final flush has work to export.
	for range 3 {
		start := time.Now()
		code, err := do(t, http.MethodPost, url+path, nil, `{"model":"claude-opus-5-5"}`)
		if err != nil || code != http.StatusOK {
			t.Fatalf("status %d, err %v; want 200 with the collector down", code, err)
		}
		if took := time.Since(start); took > 5*time.Second {
			t.Errorf("call took %v with the collector down", took)
		}
	}

	// The margin is generous for a slow CI machine and still far below the exporter's own
	// 10 s export timeout, which an unbounded flush would run to.
	const margin = 5 * time.Second
	start := time.Now()
	g.cancel()
	var code int
	select {
	case code = <-g.code:
		g.code <- code // for Cleanup
	case <-time.After(traceFlushTimeout + 2*margin):
		t.Fatalf("run did not return within %v of the stop", traceFlushTimeout+2*margin)
	}
	if code != exitOK {
		t.Errorf("exit code = %d, want %d", code, exitOK)
	}
	if took := time.Since(start); took > traceFlushTimeout+margin {
		t.Errorf("stop took %v, want within traceFlushTimeout (%v) plus %v", took, traceFlushTimeout, margin)
	}
	g.waitLine("gateway stopped")
}
