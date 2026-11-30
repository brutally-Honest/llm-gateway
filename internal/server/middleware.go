package server

import (
	"context"
	"crypto/rand"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5/middleware"
	"go.uber.org/zap"

	"github.com/brutally-honest/llm-gateway/internal/config"
	"github.com/brutally-honest/llm-gateway/internal/core"
	"github.com/brutally-honest/llm-gateway/internal/logging"
	"github.com/brutally-honest/llm-gateway/internal/observability"
)

// LoopbackHost reports whether a Host header names localhost or a loopback address.
// It only strips the port and brackets, then defers to config.LoopbackHost.
func LoopbackHost(hostport string) bool {
	host := hostport
	if hp, _, err := net.SplitHostPort(hostport); err == nil {
		host = hp
	}
	return config.LoopbackHost(strings.TrimSuffix(strings.TrimPrefix(host, "["), "]"))
}

// hostOriginGuard keeps a web page from driving the API listener. A request that
// carries Origin or Sec-Fetch-Site came from a browser: 403 on every route. A Host
// that is not loopback is a DNS-rebinding page or a LAN caller: 421, except on
// /metrics, which a containerised Prometheus scrapes as host.docker.internal.
// Sec-Fetch-Mode is deliberately not checked: Node's fetch sends it on every call.
func hostOriginGuard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if len(r.Header.Values("Origin")) > 0 || len(r.Header.Values("Sec-Fetch-Site")) > 0 {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		if r.URL.Path != "/metrics" && !LoopbackHost(r.Host) {
			http.Error(w, "misdirected request", http.StatusMisdirectedRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// requestIDHeader is the response header that carries the request ID.
const requestIDHeader = "X-Request-Id"

type requestIDKey struct{}

// RequestID is the ID the requestID middleware gave this request, or "" outside one.
func RequestID(ctx context.Context) string {
	id, _ := ctx.Value(requestIDKey{}).(string)
	return id
}

// requestID gives every request a server-generated ID: 128 random bits, 26 base32
// characters. An incoming X-Request-Id is untrusted and ignored, but left in
// r.Header, because what passthrough forwards is 001's call. chi's
// middleware.RequestID is not used because it trusts the incoming header.
func requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := rand.Text()
		w.Header().Set(requestIDHeader, id)
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestIDKey{}, id)))
	})
}

// accessLog logs one line per request. It logs r.URL.Path only, never the query,
// because some providers put keys there, and no headers or body.
//
// It puts a core.Meta in the context before the handler chain and logs from a defer,
// so a handler that ends in http.ErrAbortHandler (the proxy's only abort) still gets
// its line; the panic carries on to net/http untouched. The proxy fields are added
// only when a proxy set Meta.Protocol, so every other line is exactly 000's.
func accessLog(log *zap.Logger, metrics *observability.Metrics) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			start := time.Now()
			ctx, meta := core.WithMeta(r.Context())
			meta.RequestID = RequestID(ctx)
			r = r.WithContext(ctx)
			// Keeps http.Flusher, which 001's streams need.
			ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			defer func() {
				meta.Settle(r.Context())
				fields := []zap.Field{
					zap.String("request_id", RequestID(r.Context())),
					zap.String("method", r.Method),
					zap.String("path", r.URL.Path),
					zap.Int("status", ww.Status()),
					zap.Int("bytes", ww.BytesWritten()),
					zap.Float64("duration_ms", millis(time.Since(start))),
					zap.String("remote_addr", r.RemoteAddr),
				}
				log.Info("request", append(fields, proxyFields(meta)...)...)
				recordMetrics(metrics, meta, ww.Status(), time.Since(start))
			}()
			next.ServeHTTP(ww, r)
		})
	}
}

// proxyFields are the access-line fields a proxy adds through Meta: none unless it
// set Protocol, and the optional ones only when set or true. capture is set by every
// proxy, off included. Never a header, body,
// query or model.
func proxyFields(m *core.Meta) []zap.Field {
	if m.Protocol == "" {
		return nil
	}
	f := []zap.Field{
		zap.String("protocol", m.Protocol),
		zap.String("client", m.Client),
		zap.String("auth", string(m.Auth)),
		zap.Bool("stream", m.Stream),
	}
	if m.HasTTFB {
		f = append(f, zap.Float64("ttfb_ms", millis(m.TTFB)))
	}
	if m.GatewayError != "" {
		f = append(f, zap.String("gateway_error", m.GatewayError))
	}
	if m.ClientDisconnected {
		f = append(f, zap.Bool("client_disconnected", true))
	}
	if m.UpstreamAborted {
		f = append(f, zap.Bool("upstream_aborted", true))
	}
	if m.Capture != "" {
		f = append(f, zap.String("capture", m.Capture))
	}
	return f
}

// recordMetrics counts one API request and, for a proxied call, its upstream timings
// and error (spec 021). Labels come from fixed sets and the protocol name only.
func recordMetrics(metrics *observability.Metrics, m *core.Meta, status int, d time.Duration) {
	if metrics == nil {
		return
	}
	proxied := m.Protocol != ""
	metrics.Request(observability.ListenerAPI, status, proxied, d)
	if !proxied {
		return
	}
	overhead, sent := m.Overhead()
	metrics.Proxied(observability.Upstream{
		Protocol:    m.Protocol,
		Stream:      m.Stream,
		Answered:    m.HasTTFB,
		TTFB:        m.TTFB,
		Total:       m.Elapsed(),
		Overhead:    overhead,
		HasOverhead: sent,
		ErrorKind:   upstreamErrorKind(m),
	})
}

// upstreamErrorKind is what went wrong upstream, or "": a timeout or no connection
// before headers, a response cut mid-body, or upstream answering 429 or 5xx. A client
// that left, a bad client body and a shutdown cut are not upstream's.
func upstreamErrorKind(m *core.Meta) string {
	switch {
	case m.GatewayError == core.GatewayErrorUpstreamTimeout:
		return observability.UpstreamTimeout
	case m.GatewayError == core.GatewayErrorUpstreamUnreachable:
		return observability.UpstreamUnreachable
	case m.UpstreamAborted:
		return observability.UpstreamAborted
	case m.HasTTFB && m.Status == http.StatusTooManyRequests:
		return observability.UpstreamRateLimited
	case m.HasTTFB && m.Status >= 500 && m.Status <= 599:
		return observability.UpstreamStatus5xx
	}
	return ""
}

// millis is d in milliseconds with microsecond precision.
func millis(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000
}

// recoverer turns a handler panic into one error line and, if nothing has been
// written yet, a 500. http.ErrAbortHandler is re-panicked so net/http aborts the
// response silently, as it does by default.
func recoverer(log *zap.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ww, ok := w.(middleware.WrapResponseWriter)
			if !ok {
				ww = middleware.NewWrapResponseWriter(w, r.ProtoMajor)
			}
			defer func() {
				v := recover()
				if v == nil {
					return
				}
				if err, ok := v.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(v)
				}
				logging.LogPanic(log, "panic recovered", v,
					zap.String("request_id", RequestID(r.Context())))
				if ww.Status() == 0 {
					ww.WriteHeader(http.StatusInternalServerError)
				}
			}()
			next.ServeHTTP(ww, r)
		})
	}
}
