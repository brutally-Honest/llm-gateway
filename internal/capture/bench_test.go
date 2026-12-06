package capture_test

import (
	"context"
	"testing"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/capture"
	"github.com/brutally-honest/llm-gateway/internal/core"
)

// bodyReader mimics what the real store and parsers do with a captured body: ask the
// exchange for its bytes and read them. It records the address of the first byte each
// reader saw, so a test can tell whether they shared one slice.
type bodyReader struct {
	storeReq, storeRes, parseReq, parseRes *byte
	sink                                   byte
}

func first(b []byte) *byte {
	if len(b) == 0 {
		return nil
	}
	return &b[0]
}

func (r *bodyReader) SaveExchange(_ context.Context, ex *core.Exchange) error {
	req, res := ex.Request.Bytes(), ex.Response.Bytes()
	r.storeReq, r.storeRes = first(req), first(res)
	r.sink += req[len(req)-1] + res[len(res)-1]
	return nil
}

func (r *bodyReader) SaveParse(context.Context, string, string, core.ParseStatus, []core.StoredEvent, []core.Content) error {
	return nil
}

func (r *bodyReader) Close() error { return nil }

func (r *bodyReader) Parse(in core.ParseInput) core.ParseResult {
	r.parseReq, r.parseRes = first(in.RequestBody), first(in.ResponseBody)
	r.sink += in.RequestBody[len(in.RequestBody)-1]
	return core.ParseResult{Status: core.ParseOK}
}

func (r *bodyReader) HashExcludedFields() []string { return nil }

// chunked returns n bytes as 32 KiB chunks, the way the tees copy them.
func chunked(n int) [][]byte {
	const size = 32 << 10
	var out [][]byte
	for left := n; left > 0; left -= size {
		c := make([]byte, min(size, left))
		for i := range c {
			c[i] = byte(i)
		}
		out = append(out, c)
	}
	return out
}

// newReaderSink returns a one-worker sink over rd and a channel that gets a value for
// each committed exchange.
func newReaderSink(rd *bodyReader) (*capture.Sink, chan struct{}) {
	committed := make(chan struct{}, 1)
	sink := capture.NewSink(capture.Config{QueueSize: 1, Workers: 1,
		OnCommit: func(capture.Committed) { committed <- struct{}{} }}, rd, zap.NewNop())
	return sink, committed
}

// submitAndWait sends one exchange over the given chunk lists and waits until it is
// stored. The chunk lists are shared between calls; Join must not touch them.
func submitAndWait(tb testing.TB, sink *capture.Sink, committed chan struct{}, rd *bodyReader, req, res [][]byte, reqSize, resSize int) {
	tb.Helper()
	ex := &core.Exchange{
		RequestID: "r", Parser: rd, Status: 200,
		Request:  core.Body{Chunks: req, Size: int64(reqSize)},
		Response: core.Body{Chunks: res, Size: int64(resSize)},
	}
	if !sink.Submit(ex) {
		tb.Fatal("Submit refused the exchange")
	}
	<-committed
}

// BenchmarkSinkProcess is the allocation cost of one exchange through the worker: an
// 8.8 MB request body (the largest session in spec 030's research) and a small reply,
// stored and parsed. Spec 052 AC22 compares its B/op before and after #27.
func BenchmarkSinkProcess(b *testing.B) {
	const reqSize, resSize = 8_800_000, 4 << 10
	req, res := chunked(reqSize), chunked(resSize)
	rd := &bodyReader{}
	sink, committed := newReaderSink(rd)
	defer closeSink(sink)
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		submitAndWait(b, sink, committed, rd, req, res, reqSize, resSize)
	}
}

// The store and the parser see the same joined slice of each body: a body is joined once
// per exchange, not once per reader (spec 052 AC22).
func TestSink_BodiesJoinedOnce(t *testing.T) {
	checkNoLeaksAtEnd(t)
	req, res := chunked(100_000), chunked(5_000)
	rd := &bodyReader{}
	sink, committed := newReaderSink(rd)
	submitAndWait(t, sink, committed, rd, req, res, 100_000, 5_000)
	closeSink(sink)
	if n := sink.WorkerBytes(); n != 0 {
		t.Errorf("WorkerBytes = %d after the exchange committed, want 0", n)
	}
	if rd.storeReq == nil || rd.storeReq != rd.parseReq {
		t.Errorf("request body: the store and the parser read different slices")
	}
	if rd.storeRes == nil || rd.storeRes != rd.parseRes {
		t.Errorf("response body: the store and the parser read different slices")
	}
}
