package capture

import (
	"context"
	"sync"
	"sync/atomic"

	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/logging"
	"github.com/brutally-honest/llm-gateway/internal/observability"
)

// Config sizes the sink: capture.queue_size and capture.workers, both greater than 0
// (config rejects anything else), and DecodeLimit, capture.max_body_bytes, which the
// pipeline hands each parser to cap its decoded bodies. DecodeLimit 0 means the default
// of capture.max_body_bytes (config.Defaults), not a zero limit that decodes nothing.
//
// OnCommit, when set, is called once per exchange whose raw row was stored, as the
// last step of its pipeline and after SaveParse has returned, whether or not the
// parse was saved. It is called synchronously on the worker, so it must not block.
// It is never called when SaveExchange failed. A nil OnCommit is a no-op.
type Config struct {
	QueueSize, Workers int
	DecodeLimit        int64
	OnCommit           func(Committed)
	// Metrics times each store call (spec 021); nil is metrics off.
	Metrics *observability.Metrics
}

// Committed names an exchange whose raw row is stored. It carries what a subscriber
// needs to know about the exchange, and no request data.
type Committed struct {
	RequestID, PrincipalID, Client, SessionKey string
}

// Counts are the sink's drop and failure counts, logged in the shutdown line.
type Counts struct {
	// DroppedQueueFull is every exchange Submit refused: the queue was full, or the
	// sink was already closed.
	DroppedQueueFull int64
	// StoreFailed is every store call that failed, SaveExchange or SaveParse.
	StoreFailed int64
	// ParseFailed is every exchange whose parse status is failed.
	ParseFailed int64
}

// Sink is the v1 CaptureSink: a bounded in-process queue drained by worker
// goroutines. Submit never blocks. Every method is safe for concurrent use.
type Sink struct {
	store       Store
	log         *zap.Logger
	decodeLimit int64
	onCommit    func(Committed)
	metrics     *observability.Metrics

	// workerBytes is the joined body bytes the workers hold now (spec 052 #27); their
	// reservation stays in the Budget until the exchange is stored.
	workerBytes atomic.Int64

	// mu orders Submit against Close: Submit sends under the read lock, and Close
	// sets closed under the write lock before it closes queue, so no send ever
	// reaches a closed channel.
	mu     sync.RWMutex
	closed bool
	queue  chan *core.Exchange

	// ctx is the workers' context, and the one every store call gets. Close cancels
	// it when its own context runs out.
	ctx     context.Context
	cancel  context.CancelFunc
	workers []<-chan error

	droppedQueueFull atomic.Int64
	storeFailed      atomic.Int64
	parseFailed      atomic.Int64
	// abandoned counts exchanges a worker took off the queue after ctx was
	// cancelled and gave back unstored: they are undrained, like the ones left in it.
	abandoned atomic.Int64
}

var _ core.CaptureSink = (*Sink)(nil)

// NewSink makes the queue and starts cfg.Workers workers through logging.Go, each
// storing through st.
func NewSink(cfg Config, st Store, log *zap.Logger) *Sink {
	ctx, cancel := context.WithCancel(context.Background())
	decodeLimit := cfg.DecodeLimit
	if decodeLimit == 0 {
		decodeLimit = config.Defaults().Capture.MaxBodyBytes
	}
	s := &Sink{
		store:       st,
		log:         log,
		decodeLimit: decodeLimit,
		onCommit:    cfg.OnCommit,
		metrics:     cfg.Metrics,
		queue:       make(chan *core.Exchange, cfg.QueueSize),
		ctx:         ctx,
		cancel:      cancel,
	}
	for range cfg.Workers {
		s.workers = append(s.workers, logging.Go(log, "capture_worker", s.work))
	}
	return s
}

// WorkerBytes is the joined body bytes the workers hold now; their reservation stays
// in the memory budget until the exchange is stored. It is exported as gateway_capture_worker_bytes.
func (s *Sink) WorkerBytes() int64 { return s.workerBytes.Load() }

// Submit queues ex without waiting. When the queue is full or the sink is closed it
// releases ex's memory, counts the drop and returns false.
func (s *Sink) Submit(ex *core.Exchange) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if !s.closed {
		select {
		case s.queue <- ex:
			return true
		default:
		}
	}
	ex.Release()
	s.droppedQueueFull.Add(1)
	return false
}

// Close stops accepting, then lets the workers drain the queue until ctx is done. At
// that point it cancels the workers' context, which the store call in flight also
// gets, waits for each worker to finish its current item, and releases what is left
// in the queue. It returns how many exchanges were left unstored that way. Later
// calls return 0.
func (s *Sink) Close(ctx context.Context) (undrained int) {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return 0
	}
	s.closed = true
	close(s.queue)
	s.mu.Unlock()

	finished := 0
wait:
	for finished < len(s.workers) {
		select {
		case <-s.workers[finished]:
			finished++
		case <-ctx.Done():
			break wait
		}
	}
	s.cancel()
	for _, w := range s.workers[finished:] {
		<-w
	}
	n := s.abandoned.Load()
	for ex := range s.queue {
		ex.TraceEnd(core.CaptureUndrained)
		ex.Release()
		n++
	}
	return int(n)
}

// QueueDepth is how many exchanges wait in the queue now (spec 021).
func (s *Sink) QueueDepth() int { return len(s.queue) }

// QueueCapacity is the queue's size, capture.queue_size.
func (s *Sink) QueueCapacity() int { return cap(s.queue) }

// Counts is a snapshot of the sink's counts.
func (s *Sink) Counts() Counts {
	return Counts{
		DroppedQueueFull: s.droppedQueueFull.Load(),
		StoreFailed:      s.storeFailed.Load(),
		ParseFailed:      s.parseFailed.Load(),
	}
}

// work is one worker: it takes exchanges off the queue until the queue is closed and
// empty, or until the workers' context is cancelled. An exchange taken after the
// cancel is released unstored and counted as undrained.
func (s *Sink) work() error {
	for ex := range s.queue {
		if s.ctx.Err() != nil {
			ex.TraceEnd(core.CaptureUndrained)
			ex.Release()
			s.abandoned.Add(1)
			return nil
		}
		s.process(ex)
	}
	return nil
}
