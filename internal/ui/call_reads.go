package ui

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/logging"
	"github.com/brutally-honest/llm-gateway/internal/store"
	"github.com/brutally-honest/llm-gateway/internal/timeline"
)

// What a call adds to a range's numbers is in two small events of it, each on a page of its
// own, so on a store that is not in the file cache a range of tens of thousands of calls waits
// on the disk for longer than a request may take. The calls are therefore read apart from the
// requests that need them, by one goroutine at a time (readCalls): it reads the calls asked for
// in rounds, newest first, and keeps each round in the memo, whether or not anybody still waits.

// callMemoMax bounds the memoised calls: the calls of a month and more of heavy use, at about
// 0.5 kB each. Past it the memo starts over, which costs one slow read. A month with more calls
// than this would be read again each time.
const callMemoMax = 200_000

// Calls are read side by side in at most callSpans spans of time, each on its own connection,
// and a span holds at least spanCalls calls. A round of the reader fills them all. The reads
// wait for the disk, not the processor: 8 take little more than half the time of 4.
const (
	callSpans = 8
	spanCalls = 250
	callRound = callSpans * spanCalls
)

// roundTimeout bounds one round, so a store that does not answer cannot hold the reader.
const roundTimeout = 30 * time.Second

// errReading is the answer to a request whose calls or sessions are still being read when its time
// is up. The reading goes on, so asking again gets further each time.
var errReading = errors.New("ui: still reading the range")

// CallMemo remembers, per request id, what a parsed call contributes to the totals (nil:
// the exchange is not a model call). A parse lands once, in one transaction with its
// events, and the price tables are fixed, so a parsed call's contribution never changes
// and is read from the store once. It is keyed by the call, not by the time the totals
// start from, so a new day reuses every call it shares with the old one. Safe for
// concurrent use.
//
// It also remembers which calls a subagent sent (spec 070), read from the request headers,
// which never change. Only the cost by model asks, so the day's totals read no header.
type CallMemo struct {
	mu  sync.Mutex
	m   map[string]*timeline.CallUsage
	sub map[string]bool

	// queue is the calls asked for and not read yet, in start order; queued is their ids, with
	// those of the round being read.
	queue   []store.ExchangeStub
	queued  map[string]bool
	waits   map[*callWait]bool
	reading bool // readCalls runs
}

// callWait is one request's wait for its calls.
type callWait struct {
	usages []*timeline.CallUsage // by place; nil for one that is no model call, or not parsed yet
	at     map[string]int        // the places of the calls not read yet
	done   chan struct{}         // closed when at is empty, or err is set
	err    error
}

// NewCallMemo returns an empty memo.
func NewCallMemo() *CallMemo {
	return &CallMemo{m: map[string]*timeline.CallUsage{}, sub: map[string]bool{},
		queued: map[string]bool{}, waits: map[*callWait]bool{}}
}

func (c *CallMemo) owner(id string) (sub, known bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	sub, known = c.sub[id]
	return sub, known
}

func (c *CallMemo) putOwner(id string, sub bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.sub) >= callMemoMax {
		c.sub = map[string]bool{}
	}
	c.sub[id] = sub
}

// callUsages is the usage of each of exs as the session totals read it, from its request and
// usage events; nil for one that is not a model call. It waits for the calls the memo does not
// know until ctx ends, which is errReading when its time was up.
func (d Deps) callUsages(ctx context.Context, exs []store.ExchangeStub) ([]*timeline.CallUsage, error) {
	asked := d.askCalls(exs)
	defer d.Calls.forget(asked)
	return d.Calls.wait(ctx, asked)
}

// askCalls has the calls of exs, in start order, read that the memo does not know. An unparsed
// exchange has no events yet: it is not read, and asked for again once it is parsed.
func (d Deps) askCalls(exs []store.ExchangeStub) *callWait {
	c := d.Calls
	w := &callWait{usages: make([]*timeline.CallUsage, len(exs)), at: map[string]int{}, done: make(chan struct{})}
	c.mu.Lock()
	defer c.mu.Unlock()
	added := false
	for i, ex := range exs {
		if !ex.Parsed {
			continue
		}
		if u, ok := c.m[ex.RequestID]; ok {
			w.usages[i] = u
			continue
		}
		w.at[ex.RequestID] = i
		if !c.queued[ex.RequestID] {
			c.queued[ex.RequestID], added = true, true
			c.queue = append(c.queue, ex)
		}
	}
	if len(w.at) == 0 {
		close(w.done)
		return w
	}
	c.waits[w] = true
	if added {
		slices.SortFunc(c.queue, func(a, b store.ExchangeStub) int {
			return cmp.Or(cmp.Compare(a.StartedAt, b.StartedAt), cmp.Compare(a.RequestID, b.RequestID))
		})
	}
	if !c.reading {
		// counted with the digests' goroutines, so the shutdown's wait covers it (spec 047 D16)
		if !d.Digests.begin() {
			c.stop(errStopped)
			return w
		}
		c.reading = true
		logging.Go(d.logger(), "ui_read_calls", func() error { d.readCalls(); return nil })
	}
	return w
}

// wait returns the usages asked for once all are read, or why they are not.
func (c *CallMemo) wait(ctx context.Context, w *callWait) ([]*timeline.CallUsage, error) {
	select {
	case <-w.done: // an answer that is there is given however late it is
	default:
		select {
		case <-w.done:
		case <-ctx.Done():
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return nil, errReading
			}
			return nil, ctx.Err()
		}
	}
	return w.usages, w.err
}

// forget ends a wait. The calls it asked for are still read.
func (c *CallMemo) forget(w *callWait) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.waits, w)
}

// busy reports whether calls are being read.
func (c *CallMemo) busy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.reading
}

// whileReading is err, or errReading for a read that ran out of time while calls or sessions were
// being read from the same disk.
func (d Deps) whileReading(err error) error {
	if errors.Is(err, context.DeadlineExceeded) && (d.Calls.busy() || d.Digests.busy()) {
		return errReading
	}
	return err
}

// readCalls reads the queue until it is empty, a round fails or the server stops. What was
// read before that stays read.
func (d Deps) readCalls() {
	defer d.Digests.end()
	base := d.Ctx
	if base == nil {
		base = context.Background()
	}
	err := logging.ErrPanicked // what the waits are told should a round not return
	defer func() {
		if err != nil {
			d.Calls.mu.Lock()
			defer d.Calls.mu.Unlock()
			d.Calls.stop(err)
		}
	}()
	for {
		round := d.Calls.nextRound()
		if len(round) == 0 {
			err = nil
			return
		}
		if failed := d.readRound(base, round); failed != nil {
			if err = failed; base.Err() == nil {
				d.logger().Warn("ui: cannot read calls", zap.Error(err))
			}
			return
		}
	}
}

// nextRound takes the newest calls off the queue. With none left the reader is no longer
// running, which is decided under the same lock as the next ask.
func (c *CallMemo) nextRound() []store.ExchangeStub {
	c.mu.Lock()
	defer c.mu.Unlock()
	from := max(0, len(c.queue)-callRound)
	round := slices.Clone(c.queue[from:])
	c.queue = c.queue[:from]
	c.reading = len(round) > 0
	return round
}

// stop ends every wait with err and empties the queue: whoever asks next starts again with
// what is not read. c.mu is held.
func (c *CallMemo) stop(err error) {
	for w := range c.waits {
		w.err = err
		close(w.done)
	}
	c.queue, c.queued, c.waits, c.reading = nil, map[string]bool{}, map[*callWait]bool{}, false
}

// callEventsFn is a test hook, like computeMemoFn.
var callEventsFn = func(c *store.CtxReader, from, to int64, want func(id []byte) bool) (map[string][]store.EventRow, error) {
	return c.CallEventsBetween(from, to, want)
}

// readRound reads the calls of one round. Each span is kept as soon as it is read.
func (d Deps) readRound(ctx context.Context, exs []store.ExchangeStub) error {
	ctx, cancel := context.WithTimeout(ctx, roundTimeout)
	defer cancel()
	c := d.Reader.WithContext(ctx)
	at := make(map[string]int, len(exs))
	read := make([]int, len(exs))
	for i, ex := range exs {
		at[ex.RequestID], read[i] = i, i
	}
	return eachSpan(exs, read, func(from, to int64, read []int) error {
		evs, err := callEventsFn(c, from, to, func(id []byte) bool {
			_, ok := at[string(id)]
			return ok
		})
		if err != nil {
			return err
		}
		usages := make([]*timeline.CallUsage, len(read))
		store.InParallel(len(read), func(n int) {
			s := exs[read[n]]
			usages[n] = timeline.CallOf(store.ExchangeRow{Protocol: s.Protocol, StartedAt: s.StartedAt,
				TTFBNS: s.TTFBNS, Status: s.Status, Parse: s.Parse, GatewayError: s.GatewayError, Origin: s.Origin}, evs[s.RequestID])
		})
		d.Calls.landed(exs, read, usages)
		return nil
	})
}

// landed keeps the usages of the calls exs[i], i in read, and hands them to whoever waits.
func (c *CallMemo) landed(exs []store.ExchangeStub, read []int, usages []*timeline.CallUsage) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for n, i := range read {
		id := exs[i].RequestID
		if len(c.m) >= callMemoMax {
			c.m = map[string]*timeline.CallUsage{}
		}
		c.m[id] = usages[n]
		delete(c.queued, id)
		for w := range c.waits {
			if place, ok := w.at[id]; ok {
				w.usages[place] = usages[n]
				delete(w.at, id)
			}
		}
	}
	for w := range c.waits {
		if len(w.at) == 0 {
			close(w.done)
			delete(c.waits, w)
		}
	}
}

// eachSpan splits the calls exs[i], i in read, into spans of time and calls do for all of them
// at once: with the span, from to before to, and the calls of read in it. exs is in start order
// and read is sorted.
func eachSpan(exs []store.ExchangeStub, read []int, do func(from, to int64, read []int) error) error {
	size := max(spanCalls, len(read)/callSpans+1)
	var spans [][]int
	for len(read) > 0 {
		n := min(size, len(read))
		for n < len(read) && exs[read[n]].StartedAt == exs[read[n-1]].StartedAt {
			n++ // calls of one instant stay together
		}
		spans, read = append(spans, read[:n]), read[n:]
	}
	errs := make([]error, len(spans))
	var wg sync.WaitGroup
	for i, span := range spans {
		from, to := exs[span[0]].StartedAt, exs[span[len(span)-1]].StartedAt+1
		wg.Go(func() { errs[i] = do(from, to, span) })
	}
	wg.Wait()
	return errors.Join(errs...)
}
