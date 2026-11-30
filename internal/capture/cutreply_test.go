package capture_test

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/capture"
	"github.com/brutally-honest/llm-gateway/internal/core"
)

// parseStore records the parse status SaveParse is given.
type parseStore struct {
	recordingStore
	pmu     sync.Mutex
	status  core.ParseStatus
	nEvents int
}

func (s *parseStore) SaveParse(_ context.Context, _, _ string, st core.ParseStatus, evs []core.StoredEvent, _ []core.Content) error {
	s.pmu.Lock()
	defer s.pmu.Unlock()
	s.status, s.nEvents = st, len(evs)
	return nil
}

// cutAwareParser stands in for a real parser (internal/capture must not name one: the
// core purity test scans it). Like a real one it reads a response copy cut mid-body as
// partial, keeping what it read, and fails a cut JSON it was not told is cut. It
// answers only from the ParseInput the sink builds.
type cutAwareParser struct{}

func (cutAwareParser) Parse(in core.ParseInput) core.ParseResult {
	if !in.ResponseIncomplete {
		return core.ParseResult{Status: core.ParseFailed}
	}
	return core.ParseResult{
		Status: core.ParsePartial,
		Events: []core.Event{{
			Kind:    core.KindMessage,
			Partial: true,
			Message: &core.MessageEvent{Role: "assistant", Source: core.SourceResponse},
		}},
	}
}

func (cutAwareParser) HashExcludedFields() []string { return nil }

// AC12: a non-streamed reply cut mid-body is stored partial with the events read,
// and logs no error-level capture_failed line. The real parser's reading of the flag
// is tested with the provider parser (TestParse_IncompleteJSONResponse).
func TestSink_CutNonStreamedReplyIsPartial(t *testing.T) {
	checkNoLeaksAtEnd(t)
	cut := []byte(`{"id":"msg_1","role":"assistant","content":[{"type":"text","text":"hi"},{"type":"tool_use","na`)
	for _, tc := range []struct {
		name string
		set  func(*core.Exchange)
		cut  bool
		want core.ParseStatus
	}{
		{"client_left", func(ex *core.Exchange) { ex.ClientDisconnected = true }, true, core.ParsePartial},
		{"upstream_dropped", func(ex *core.Exchange) { ex.UpstreamAborted = true }, true, core.ParsePartial},
		{"whole_reply", func(*core.Exchange) {}, false, core.ParseFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ex := &core.Exchange{
				RequestID:      "req-cut",
				Method:         "POST",
				Path:           "/v1/messages",
				Status:         200,
				ResponseHeader: http.Header{"Content-Type": {"application/json"}},
				Response:       core.Body{Chunks: [][]byte{cut}, Size: int64(len(cut))},
				HasTTFB:        true,
				Parser:         cutAwareParser{},
			}
			tc.set(ex)
			log, logs := newLogger()
			st := &parseStore{}
			sink := capture.NewSink(capture.Config{QueueSize: 8, Workers: 1, DecodeLimit: 1 << 20}, st, log)
			if !sink.Submit(ex) {
				t.Fatal("Submit refused the exchange")
			}
			drainSink(t, sink)
			st.pmu.Lock()
			defer st.pmu.Unlock()
			if st.status != tc.want {
				t.Errorf("stored status = %q, want %q", st.status, tc.want)
			}
			lines := captureFailed(t, logs, "req-cut")
			if tc.cut {
				if st.nEvents == 0 {
					t.Error("no events stored from the cut reply")
				}
				if len(lines) != 0 {
					t.Errorf("capture_failed lines for a cut reply: %v", lines)
				}
			} else if len(lines) != 1 {
				t.Errorf("capture_failed lines = %d, want 1 for a failed parse", len(lines))
			}
		})
	}
}
