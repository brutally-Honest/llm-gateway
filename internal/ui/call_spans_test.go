package ui

import (
	"errors"
	"slices"
	"sync"
	"testing"

	"github.com/brutally-honest/llm-gateway/internal/store"
)

// Every call to read is in exactly one span, inside that span's time, and calls of one
// instant are never split, since a span ends just before the next one's first call.
func TestEachSpan_CoversEveryCallOnce(t *testing.T) {
	for _, n := range []int{0, 1, spanCalls - 1, spanCalls, spanCalls + 1, 3*spanCalls + 7, 10 * spanCalls} {
		var exs []store.ExchangeStub
		for i := range n {
			exs = append(exs, store.ExchangeStub{StartedAt: int64(i / 3)}) // three calls an instant
		}
		var read []int
		for i := range exs {
			if i%5 != 0 { // a fifth is known already
				read = append(read, i)
			}
		}
		var mu sync.Mutex
		var got []int
		spans := 0
		err := eachSpan(exs, read, func(from, to int64, part []int) error {
			mu.Lock()
			defer mu.Unlock()
			spans++
			for _, i := range part {
				if at := exs[i].StartedAt; at < from || at >= to {
					t.Errorf("n=%d: call %d at %d is outside its span %d..%d", n, i, at, from, to)
				}
			}
			for _, i := range read {
				if at := exs[i].StartedAt; at >= from && at < to && !slices.Contains(part, i) {
					t.Errorf("n=%d: call %d at %d is in the span %d..%d but not handed to it", n, i, at, from, to)
				}
			}
			got = append(got, part...)
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		slices.Sort(got)
		if !slices.Equal(got, read) {
			t.Errorf("n=%d: read %d calls, want %d", n, len(got), len(read))
		}
		if spans > callSpans {
			t.Errorf("n=%d: %d spans, want at most %d", n, spans, callSpans)
		}
	}
}

func TestEachSpan_ReturnsAFailedSpan(t *testing.T) {
	boom := errors.New("boom")
	exs := make([]store.ExchangeStub, 2*spanCalls)
	read := make([]int, len(exs))
	for i := range exs {
		exs[i].StartedAt, read[i] = int64(i), i
	}
	err := eachSpan(exs, read, func(_, to int64, _ []int) error {
		if to == int64(len(exs)) {
			return boom
		}
		return nil
	})
	if !errors.Is(err, boom) {
		t.Errorf("err = %v, want the last span's", err)
	}
}
