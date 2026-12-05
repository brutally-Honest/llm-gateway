package main

import (
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

// With capture off there is no capture run, and /healthz must still answer 200 "ok": the
// health provider reads a nil run (spec 052 AC21 added the unwatched count to it).
func TestRun_HealthzWithCaptureOff(t *testing.T) {
	up := jsonUpstream(t)
	inTempDir(t, nil)
	g := startGateway(t, options{env: map[string]string{
		"GATEWAY_LISTEN_ADDR": "127.0.0.1:0", "GATEWAY_CAPTURE_ENABLED": "false",
		"GATEWAY_UPSTREAMS_ANTHROPIC_BASE_URL": up.URL,
	}})
	url := "http://" + g.waitLine("gateway started")["addr"].(string)
	resp, err := http.Get(url + "/healthz")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("/healthz = %d %s, want 200", resp.StatusCode, body)
	}
	var h struct{ Status string }
	if err := json.Unmarshal(body, &h); err != nil || h.Status != "ok" {
		t.Fatalf("/healthz body = %s (%v), want status ok", body, err)
	}
}
