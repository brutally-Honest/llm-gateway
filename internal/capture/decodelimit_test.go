package capture

import (
	"testing"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/config"
)

// A Config with DecodeLimit 0 (as capture.Config{} in tests) uses capture.max_body_bytes'
// default, not a zero limit that would decode every body to nothing (spec AC30).
func TestNewSink_ZeroDecodeLimitUsesDefault(t *testing.T) {
	want := config.Defaults().Capture.MaxBodyBytes
	if want == 0 {
		t.Fatal("config default max_body_bytes is 0; the test needs a non-zero default")
	}
	sink := NewSink(Config{QueueSize: 1, Workers: 1}, nil, zap.NewNop())
	t.Cleanup(func() { sink.Close(t.Context()) })
	if sink.decodeLimit != want {
		t.Errorf("decodeLimit = %d, want the default %d for DecodeLimit 0", sink.decodeLimit, want)
	}
}

// An explicit DecodeLimit is kept as given.
func TestNewSink_ExplicitDecodeLimitKept(t *testing.T) {
	sink := NewSink(Config{QueueSize: 1, Workers: 1, DecodeLimit: 1 << 20}, nil, zap.NewNop())
	t.Cleanup(func() { sink.Close(t.Context()) })
	if sink.decodeLimit != 1<<20 {
		t.Errorf("decodeLimit = %d, want %d", sink.decodeLimit, 1<<20)
	}
}
