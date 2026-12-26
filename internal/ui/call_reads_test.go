package ui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"
	"unsafe"

	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// slowReads stands in for a store whose calls take long to read: each read of a span waits for
// a token of go_ and is counted, with the calls it read.
type slowReads struct {
	go_ chan struct{}

	mu          sync.Mutex
	now, most   int            // reads at once
	calls       map[string]int // how often each call was read
	spans       int
	failAt      int // the span that fails, 0 for none
	startedFrom []int64
}

func holdReads(t *testing.T) *slowReads {
	t.Helper()
	s := &slowReads{go_: make(chan struct{}, 1000), calls: map[string]int{}}
	was := callEventsFn
	t.Cleanup(func() { callEventsFn = was })
	callEventsFn = func(c *store.CtxReader, from, to int64, want func([]byte) bool) (map[string][]store.EventRow, error) {
		s.mu.Lock()
		s.now++
		s.spans++
		n := s.spans
		s.most = max(s.most, s.now)
		s.startedFrom = append(s.startedFrom, from)
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.now--
		}()
		<-s.go_
		if n == s.failAt {
			return nil, errors.New("disk gone")
		}
		evs, err := was(c, from, to, want)
		s.mu.Lock()
		defer s.mu.Unlock()
		for id := range evs {
			s.calls[id]++
		}
		return evs, err
	}
	return s
}

func (s *slowReads) let(n int) {
	for range n {
		s.go_ <- struct{}{}
	}
}

func (s *slowReads) readTwice() (out []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, n := range s.calls {
		if n > 1 {
			out = append(out, id)
		}
	}
	return out
}

// ask is a request that has only a moment.
func (e *digestEnv) ask(path string, moment time.Duration) (int, map[string]any) {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(e.t.Context(), moment)
	defer cancel()
	r := httptest.NewRequestWithContext(ctx, http.MethodGet, path, nil)
	r.Host = e.d.Addr
	w := httptest.NewRecorder()
	e.h.ServeHTTP(w, r)
	body := map[string]any{}
	if err := json.Unmarshal(w.Body.Bytes(), &body); err != nil {
		e.t.Fatalf("%s: %d %q", path, w.Code, w.Body)
	}
	return w.Code, body
}

func errCode(body map[string]any) any {
	e, _ := body["error"].(map[string]any)
	return e["code"]
}

// A range whose calls take longer to read than a request may is still being read after the
// request has ended: it says so, never with a number, and asking again gives the right ones.
func TestRange_ReadingGoesOnAfterTheRequest(t *testing.T) {
	for _, path := range []string{"/api/today", "/api/costs"} {
		e := splitEnv(t)
		for i := range 5 {
			e.agentCall(fmt.Sprintf("c%d", i), "k", "", "m1", 10+i, 3)
		}
		s := holdReads(t)
		url := path + "?since=" + sinceAt(0)
		for range 2 {
			if code, body := e.ask(url, 50*time.Millisecond); code != http.StatusGatewayTimeout || errCode(body) != "still_reading" || len(body) != 1 {
				t.Fatalf("%s while it is read: %d %v, want 504 still_reading and nothing else", path, code, body)
			}
		}
		s.let(1000)
		code, body := e.ask(url, 10*time.Second)
		if path == "/api/costs" {
			body, _ = body["total"].(map[string]any)["total"].(map[string]any)
		}
		if code != http.StatusOK || body["calls"] != 5.0 || body["input"].(map[string]any)["value"] != 15.0 {
			t.Errorf("%s once it is read: %d %v, want 5 calls with 15 tokens in", path, code, body)
		}
		if s.spans != 1 || len(s.readTwice()) > 0 {
			t.Errorf("%s: %d reads, %v more than once; want one read of each call", path, s.spans, s.readTwice())
		}
	}
}

// The calls are read once however many ask for them, by one round at a time, the newest first,
// so a short range does not wait for a long one.
func TestRange_OneReadingNewestFirst(t *testing.T) {
	e := splitEnv(t)
	e.d.Calls = NewCallMemo()
	n := callRound + 500
	exs := make([]store.ExchangeStub, n)
	for i := range exs {
		exs[i] = store.ExchangeStub{RequestID: fmt.Sprintf("r%05d", i), Parsed: true, StartedAt: int64(i)}
	}
	s := holdReads(t)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if u, err := e.d.callUsages(t.Context(), exs); err != nil || len(u) != n {
				t.Errorf("all calls: %d, %v", len(u), err)
			}
		})
	}
	waitFor(t, "the first round", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.now == callSpans })
	s.mu.Lock()
	if from := slices.Min(s.startedFrom); from < 500 {
		t.Errorf("the first round starts at call %d, want the newest %d calls", from, callRound)
	}
	s.mu.Unlock()
	s.let(callSpans)
	// the newest calls are here, the oldest are still being read
	if _, err := e.d.callUsages(t.Context(), exs[n-callRound:]); err != nil {
		t.Errorf("the newest calls: %v", err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if _, err := e.d.callUsages(ctx, exs); !errors.Is(err, errReading) {
		t.Errorf("all calls before the second round: %v, want errReading", err)
	}
	s.let(callSpans)
	wg.Wait()
	if s.most > callSpans {
		t.Errorf("%d reads at once, want at most %d", s.most, callSpans)
	}
	if want := callSpans + 2; s.spans != want { // 500 calls make two spans
		t.Errorf("%d reads, want %d", s.spans, want)
	}
}

// A round that fails is an error to whoever waits, not a wait for ever. What was read before it
// is kept, and the next request reads only the rest.
func TestRange_AFailedRoundKeepsWhatWasRead(t *testing.T) {
	e := splitEnv(t)
	e.d.Calls = NewCallMemo()
	n := 2 * spanCalls
	exs := make([]store.ExchangeStub, n)
	for i := range exs {
		exs[i] = store.ExchangeStub{RequestID: fmt.Sprintf("r%05d", i), Parsed: true, StartedAt: int64(i)}
	}
	s := holdReads(t)
	s.failAt = 2
	s.let(1000)
	if _, err := e.d.callUsages(t.Context(), exs); err == nil || errors.Is(err, errReading) {
		t.Fatalf("a failed read = %v, want its error", err)
	}
	if _, err := e.d.callUsages(t.Context(), exs); err != nil {
		t.Fatalf("the read after it = %v", err)
	}
	if s.spans != 3 {
		t.Errorf("%d reads, want 3: the span that was read is not read again", s.spans)
	}
}

// A cancelled wait ends at once and calls the memo knows need no wait. At shutdown the reading
// stops, is waited for, and does not start again.
func TestRange_CancelAndShutdown(t *testing.T) {
	e := splitEnv(t)
	e.d.Calls = NewCallMemo()
	exs := []store.ExchangeStub{{RequestID: "a", Parsed: true, StartedAt: 1}, {RequestID: "b", StartedAt: 2}}
	s := holdReads(t)
	server, stop := context.WithCancel(t.Context())
	e.d.Ctx = server
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := e.d.callUsages(ctx, exs); !errors.Is(err, context.Canceled) {
		t.Fatalf("a cancelled wait = %v", err)
	}
	s.let(1)
	if u, err := e.d.callUsages(t.Context(), exs); err != nil || u[1] != nil {
		t.Fatalf("after it = %v, %v", u, err)
	}
	if _, err := e.d.callUsages(ctx, exs); err != nil {
		t.Errorf("a known call waited: %v", err)
	}

	more := []store.ExchangeStub{{RequestID: "c", Parsed: true, StartedAt: 3}}
	got := make(chan error, 1)
	go func() { _, err := e.d.callUsages(t.Context(), more); got <- err }()
	waitFor(t, "the read", func() bool { s.mu.Lock(); defer s.mu.Unlock(); return s.now == 1 })
	stop()
	s.let(1)
	end, done := context.WithTimeout(t.Context(), 10*time.Second)
	defer done()
	if !e.d.Digests.Wait(end) {
		t.Error("the shutdown's wait did not see the reading end")
	}
	if err := <-got; !errors.Is(err, context.Canceled) {
		t.Errorf("the read the shutdown cut = %v", err)
	}
	if _, err := e.d.callUsages(t.Context(), more); !errors.Is(err, errStopped) {
		t.Errorf("a read after the shutdown = %v, want errStopped", err)
	}
}

// A month of more calls than the memo once held (50,000) is read once, not again on each load.
func TestCallMemo_HoldsAMonthOfHeavyUse(t *testing.T) {
	const month = 70_000
	c := NewCallMemo()
	exs, read := make([]store.ExchangeStub, month), make([]int, month)
	usages := make([]*timeline.CallUsage, month)
	for i := range exs {
		exs[i].RequestID, read[i] = fmt.Sprint(i), i
	}
	c.landed(exs, read, usages)
	if len(c.m) != month {
		t.Errorf("the memo holds %d of %d calls", len(c.m), month)
	}
	if size := unsafe.Sizeof(timeline.CallUsage{}); size > 400 {
		t.Errorf("a call is %d bytes, so a full memo is %d MB", size, size*callMemoMax>>20)
	}
}
