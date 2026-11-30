// Package server is the gateway's HTTP surface: the http.Server, the middleware every
// route runs under, and GET /healthz. Later features mount their routes on it.
package server

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"sync/atomic"
	"time"

	"github.com/go-chi/chi/v5"
	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/logging"
	"github.com/brutally-honest/llm-gateway/internal/observability"
)

// Server is an http.Server with the gateway's router and an in-flight count.
type Server struct {
	srv      *http.Server
	inflight atomic.Int64
	// cancel ends the base context every request's context derives from (spec 019).
	cancel context.CancelCauseFunc
}

// New builds the router with the middleware and /healthz, then calls each mount on
// it. main passes no mounts; tests pass their own routes, which then run under the
// same middleware as production ones.
func New(log *zap.Logger, mount ...func(chi.Router)) *Server {
	return NewWithMetrics(log, nil, mount...)
}

// NewWithMetrics is New with the gateway's own metrics (spec 021): every request is
// counted, a proxied call's upstream timings and errors are recorded, and GET /metrics
// serves them. A nil m is New.
func NewWithMetrics(log *zap.Logger, m *observability.Metrics, mount ...func(chi.Router)) *Server {
	return NewWithHealth(log, m, nil, mount...)
}

// NewWithHealth is NewWithMetrics with the capture health /healthz reports (spec 045).
// A nil health is ok with zero counts, since the server was built. /healthz answers 200
// whether ok or degraded: the claude shell function and install key on the status code,
// so a degraded gateway must never be bypassed. Only "not serving" is non-200.
func NewWithHealth(log *zap.Logger, m *observability.Metrics, health func() observability.Health, mount ...func(chi.Router)) *Server {
	s := &Server{}
	if health == nil {
		born := time.Now()
		health = func() observability.Health { return observability.HealthOf(observability.Loss{}, born) }
	}
	base, cancel := context.WithCancelCause(context.Background())
	s.cancel = cancel
	r := chi.NewRouter()
	// Outermost first. inflight wraps everything, so a request that panics is still
	// counted and decremented.
	r.Use(s.countInFlight, requestID, accessLog(log, m), recoverer(log), hostOriginGuard)
	r.Get("/healthz", healthz(health))
	if m != nil {
		r.Get("/metrics", m.Handler().ServeHTTP)
	}
	for _, m := range mount {
		m(r)
	}
	// /_gateway/ is the gateway's own prefix: anything under it that no route above
	// claimed is answered here, never forwarded to a provider. chi prefers the more
	// specific routes mounted above.
	r.Handle("/_gateway/*", http.NotFoundHandler())
	s.srv = &http.Server{
		Handler: r,
		// Slowloris guard. No ReadTimeout or WriteTimeout: a write timeout would cut
		// 001's streams.
		ReadHeaderTimeout: 10 * time.Second,
		ErrorLog:          logging.StdLog(log),
		BaseContext:       func(net.Listener) context.Context { return base },
	}
	return s
}

// Serve serves on ln until Shutdown or Close. It returns http.ErrServerClosed then.
func (s *Server) Serve(ln net.Listener) error {
	return s.srv.Serve(ln)
}

// Shutdown stops accepting connections and waits for in-flight requests, up to ctx.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.srv.Shutdown(ctx)
}

// Close closes the listener and every connection at once.
func (s *Server) Close() error {
	return s.srv.Close()
}

// Cancel cancels every in-flight request's context with cause, so their handlers stop
// and record why (spec 019: the shutdown grace period ran out). Requests that arrive
// later start cancelled.
func (s *Server) Cancel(cause error) {
	s.cancel(cause)
}

// WaitIdle waits until no handler is running or ctx ends; it reports whether none is.
func (s *Server) WaitIdle(ctx context.Context) bool {
	t := time.NewTicker(5 * time.Millisecond)
	defer t.Stop()
	for s.inflight.Load() > 0 {
		select {
		case <-ctx.Done():
			return false
		case <-t.C:
		}
	}
	return true
}

// InFlight is the number of handlers still running.
func (s *Server) InFlight() int64 {
	return s.inflight.Load()
}

func (s *Server) countInFlight(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.inflight.Add(1)
		defer s.inflight.Add(-1)
		next.ServeHTTP(w, r)
	})
}

func healthz(health func() observability.Health) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		body, err := json.Marshal(health())
		if err != nil { // cannot happen for this type; still answer, serving is what 200 says
			body = []byte(`{"status":"ok"}`)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(body)
	}
}
