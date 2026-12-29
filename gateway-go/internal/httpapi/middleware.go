package httpapi

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/telemetry"
)

// traceSpan starts the gateway.request span (docs/11 span tree), continuing any
// incoming W3C traceparent, and puts it in the context. Outermost middleware so
// the whole request — and the access log — sits under one span.
func (s *Server) traceSpan(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := otel.GetTextMapPropagator().Extract(r.Context(), propagation.HeaderCarrier(r.Header))
		ctx, span := telemetry.Tracer().Start(ctx, "gateway.request")
		defer span.End()
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// requestID attaches a request ID: it honors a client-supplied X-Request-Id or
// generates one, echoes it on the response, and puts it in the context so logs
// can correlate. Outermost middleware.
func (s *Server) requestID(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := strings.TrimSpace(r.Header.Get("X-Request-Id"))
		if id == "" {
			id = newID()
		}
		w.Header().Set("X-Request-Id", id)
		ctx := context.WithValue(r.Context(), ctxRequestID, id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// accessLog logs one structured line per request. It never logs bodies or
// headers (T4), only method, path, status and duration, tagged with request_id.
func (s *Server) accessLog(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)
		s.log.LogAttrs(r.Context(), levelForStatus(rec.status), "request",
			slog.String("request_id", RequestIDFrom(r.Context())),
			slog.String("trace_id", telemetry.TraceIDFromContext(r.Context())),
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Int("status", rec.status),
			slog.Int64("dur_ms", time.Since(start).Milliseconds()),
		)
	})
}

// levelForStatus logs 5xx at error, everything else at info.
func levelForStatus(status int) slog.Level {
	if status >= 500 {
		return slog.LevelError
	}
	return slog.LevelInfo
}

// recoverer turns a panic into a logged 500 JSON response instead of a dropped
// connection.
func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.log.Error("panic recovered",
					"request_id", RequestIDFrom(r.Context()),
					"panic", rec,
				)
				s.writeError(w, http.StatusInternalServerError, "internal_error", "internal server error")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

// bodyLimit rejects oversized requests (T5). It fast-paths on Content-Length
// and also caps the actual stream via MaxBytesReader for chunked bodies.
func (s *Server) bodyLimit(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength > s.cfg.MaxBodyBytes {
			s.writeError(w, http.StatusRequestEntityTooLarge, "body_too_large", "request body too large")
			return
		}
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxBodyBytes)
		}
		next.ServeHTTP(w, r)
	})
}

// auth enforces API-key authentication on everything but public paths, and puts
// the resolved role mask in the context. The role comes only from server config
// (D25); any client header attempting to set a role is simply never read.
func (s *Server) auth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isPublicPath(r.URL.Path) {
			next.ServeHTTP(w, r)
			return
		}
		mask, ok := s.matchKey(extractAPIKey(r))
		if !ok {
			s.writeError(w, http.StatusUnauthorized, "unauthorized", "missing or invalid API key")
			return
		}
		ctx := context.WithValue(r.Context(), ctxRoleMask, mask)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func isPublicPath(p string) bool {
	return p == "/healthz" || p == "/readyz"
}

// extractAPIKey reads the key from "Authorization: Bearer <key>" (OpenAI
// clients) or "x-api-key: <key>" (Anthropic clients). It returns "" if absent.
func extractAPIKey(r *http.Request) string {
	if h := r.Header.Get("Authorization"); h != "" {
		const prefix = "Bearer "
		if len(h) >= len(prefix) && strings.EqualFold(h[:len(prefix)], prefix) {
			return strings.TrimSpace(h[len(prefix):])
		}
	}
	return strings.TrimSpace(r.Header.Get("X-Api-Key"))
}

// matchKey compares the candidate against every configured key in constant time
// and WITHOUT short-circuiting on the first match or on length (T8): a timing
// attacker learns nothing about which key, or how many bytes, matched.
func (s *Server) matchKey(candidate string) (uint64, bool) {
	cb := []byte(candidate)
	var mask uint64
	matched := 0
	for _, k := range s.cfg.APIKeys {
		if subtle.ConstantTimeCompare(cb, []byte(k.Key)) == 1 {
			mask = k.Mask
			matched = 1
		}
	}
	return mask, matched == 1
}

// newID returns a 128-bit hex request ID, falling back to a timestamp if the
// system RNG fails (never fatal for a correlation ID).
func newID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "req-" + strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
}

// statusRecorder captures the response status for the access log and forwards
// Flush so later streaming handlers keep working.
type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (r *statusRecorder) WriteHeader(code int) {
	if !r.wrote {
		r.status = code
		r.wrote = true
	}
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(b []byte) (int, error) {
	r.wrote = true
	return r.ResponseWriter.Write(b)
}

func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
