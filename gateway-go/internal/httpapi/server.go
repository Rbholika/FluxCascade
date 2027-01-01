// Package httpapi is the gateway's HTTP surface: a validated middleware chain
// (request ID, access log, panic recovery, body-size limit, API-key auth) in
// front of a net/http ServeMux using Go 1.22 method-based routing. It depends
// on config and nothing else in the gateway; nothing imports httpapi (the
// dependency rule in docs/03-LLD.md §3.1).
package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/compiler"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/config"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/deref"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/offload"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/router"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/toolsel"
)

// ctxKey is unexported so only this package can set these request-scoped
// values; callers read them through the exported accessors below.
type ctxKey int

const (
	ctxRequestID ctxKey = iota
	ctxRoleMask
)

// RequestIDFrom returns the request ID attached by the requestID middleware.
func RequestIDFrom(ctx context.Context) string {
	id, _ := ctx.Value(ctxRequestID).(string)
	return id
}

// RoleMaskFrom returns the authenticated caller's role mask. ok is false on
// public (unauthenticated) routes. The mask comes only from server config
// keyed by API key (D25) — never from a client header.
func RoleMaskFrom(ctx context.Context) (mask uint64, ok bool) {
	mask, ok = ctx.Value(ctxRoleMask).(uint64)
	return
}

// Deps are the request-path dependencies wired into the server. Each may be nil:
// a nil Router drops the chat route (health/auth-only test servers); a nil
// Selector drops /v1/tasks and skips selection; a nil Compiler skips prefix
// compilation; a nil Offloader/DerefLoop skips offloading / runs a single hop.
type Deps struct {
	Router    *router.Router
	Selector  *toolsel.Selector
	Compiler  *compiler.Compiler
	Offloader *offload.Offloader
	DerefLoop *deref.Loop
	// ServeStore records which provider served a compiled prefix, for D28 warmth.
	// nil disables recording (hedging then treats every prefix as cold).
	ServeStore ServeStore
}

// ServeStore is the D28 warmth-recording half of the session store (the read
// half, ServedBy, is consumed by the router's WarmOracle in cmd/gateway).
type ServeStore interface {
	RecordServe(ctx context.Context, prefixHash, provider string, ttl time.Duration) error
}

// Server owns the HTTP server and its dependencies.
type Server struct {
	cfg        *config.Config
	log        *slog.Logger
	rtr        *router.Router
	sel        *toolsel.Selector
	comp       *compiler.Compiler
	off        *offload.Offloader
	loop       *deref.Loop
	serveStore ServeStore
	mux        *http.ServeMux
	ready      []ReadyCheck
	httpSrv    *http.Server
}

// New wires the mux, middleware chain and http.Server. It does not listen.
func New(cfg *config.Config, log *slog.Logger, d Deps) *Server {
	s := &Server{cfg: cfg, log: log, rtr: d.Router, sel: d.Selector, comp: d.Compiler,
		off: d.Offloader, loop: d.DerefLoop, serveStore: d.ServeStore, mux: http.NewServeMux()}
	s.routes()
	s.httpSrv = &http.Server{
		Addr:    cfg.ListenAddr,
		Handler: s.chain(s.mux),
		// Guard against slow-header (slowloris) clients (T5). We deliberately
		// leave Read/WriteTimeout unset because responses stream (SSE); per-
		// request timeouts arrive with the router in a later step.
		ReadHeaderTimeout: 10 * time.Second,
	}
	return s
}

func (s *Server) routes() {
	s.mux.HandleFunc("GET /healthz", s.handleHealthz)
	s.mux.HandleFunc("GET /readyz", s.handleReadyz)
	if s.rtr != nil {
		s.mux.HandleFunc("POST /v1/chat/completions", s.handleChatCompletions)
	}
	// /v1/messages reuses the deref loop, so it needs both the router and a loop.
	if s.rtr != nil && s.loop != nil {
		s.mux.HandleFunc("POST /v1/messages", s.handleMessages)
	}
	if s.sel != nil {
		s.mux.HandleFunc("POST /v1/tasks", s.handleTasks)
	}
	// Breaker introspection, opt-in via FLUX_DEBUG (D23 observability).
	if s.rtr != nil && s.cfg != nil && s.cfg.Debug {
		s.mux.HandleFunc("GET /debug/breakers", s.handleDebugBreakers)
	}
	// Hedge telemetry (D28), opt-in via FLUX_DEBUG_TIMING — fired count + cancel
	// latency percentiles, consumed by the hedge-sweep driver.
	if s.rtr != nil && s.cfg != nil && s.cfg.DebugTiming {
		s.mux.HandleFunc("GET /debug/hedge", s.handleDebugHedge)
	}
}

// handleDebugBreakers reports each provider's breaker state (GET /debug/breakers).
func (s *Server) handleDebugBreakers(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.rtr.Snapshots())
}

func (s *Server) handleDebugHedge(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, s.rtr.HedgeStats())
}

// chain applies middleware outermost-first. Execution order per request:
// traceSpan → requestID → accessLog → recover → bodyLimit → auth → mux.
// traceSpan is outermost so the gateway.request span wraps everything and the
// access log can record its trace_id; auth is innermost so only authenticated
// requests reach the mux.
func (s *Server) chain(h http.Handler) http.Handler {
	return s.traceSpan(s.requestID(s.accessLog(s.recoverer(s.bodyLimit(s.auth(h))))))
}

// Handler exposes the fully wrapped handler (used by tests).
func (s *Server) Handler() http.Handler { return s.httpSrv.Handler }

// Start listens and serves until Shutdown; returns http.ErrServerClosed on a
// clean stop.
func (s *Server) Start() error { return s.httpSrv.ListenAndServe() }

// Shutdown gracefully drains in-flight requests, bounded by ctx.
func (s *Server) Shutdown(ctx context.Context) error { return s.httpSrv.Shutdown(ctx) }

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type errorEnvelope struct {
	Error errorDetail `json:"error"`
}

type errorDetail struct {
	Message  string `json:"message"`
	Type     string `json:"type"`
	FluxCode string `json:"flux_code"`
}

// writeError emits a generic JSON error carrying a flux_code (docs/05 §Errors).
// Per the spec the body will eventually follow the client's wire format
// (OpenAI vs Anthropic); that shaping arrives with the transpilers (STEP-12).
func (s *Server) writeError(w http.ResponseWriter, status int, fluxCode, msg string) {
	writeJSON(w, status, errorEnvelope{Error: errorDetail{Message: msg, Type: "flux_error", FluxCode: fluxCode}})
}

// writeRouteError maps a pre-first-byte router failure to a client response. A
// client-fault 4xx (provider.RejectedError) is returned with the upstream's OWN
// status and reason, so a bad request (e.g. Gemini's "missing thought_signature"
// 400) is not masked as a 503 all_providers_failed (STEP-13: a 4xx is not a
// failover/breaker case). Anything else is a genuine all-providers-failed 503. The
// upstream message reaches the client only; callers log status + attempts, never
// the message (gateway-go CLAUDE.md: no bodies in logs).
func (s *Server) writeRouteError(w http.ResponseWriter, err error, attempts string) {
	if st, msg, ok := rejected(err); ok {
		s.writeError(w, st, "upstream_rejected", msg)
		return
	}
	// Every attempt was a 429 (e.g. a single-provider scenario with no backup):
	// return 429, not 503, so the client flags it as rate-limited and can pace +
	// retry. Pass through the Retry-After hint when the upstream gave one (STEP-17).
	if d, ok := rateLimitedRetryAfter(err); ok {
		setRetryAfter(w, d)
		s.writeError(w, http.StatusTooManyRequests, "rate_limited", "all providers rate limited: "+attempts)
		return
	}
	s.writeError(w, http.StatusServiceUnavailable, "all_providers_failed", "all providers failed: "+attempts)
}

// rateLimitedRetryAfter returns (retry-after, true) when err is an all-429 route
// failure, else (0, false). The duration is 0 when no upstream Retry-After was seen.
func rateLimitedRetryAfter(err error) (time.Duration, bool) {
	if !errors.Is(err, provider.ErrRateLimited) {
		return 0, false
	}
	var rl *provider.RateLimitError
	if errors.As(err, &rl) {
		return rl.RetryAfter, true
	}
	return 0, true
}

// setRetryAfter writes a Retry-After header (seconds, rounded up) when d > 0.
func setRetryAfter(w http.ResponseWriter, d time.Duration) {
	if d > 0 {
		w.Header().Set("Retry-After", strconv.Itoa(int((d+time.Second-1)/time.Second)))
	}
}

// rejectedStatus returns the upstream 4xx carried by a RejectedError, or 0.
func rejectedStatus(err error) int {
	var rej *provider.RejectedError
	if errors.As(err, &rej) {
		return rej.Status
	}
	return 0
}

// rejected returns (status, client-safe message, true) when err is a client-fault
// 4xx rejection, else (0, "", false). Lets format-specific handlers surface the
// real status without importing provider/errors themselves.
func rejected(err error) (int, string, bool) {
	var rej *provider.RejectedError
	if !errors.As(err, &rej) {
		return 0, "", false
	}
	msg := rej.Message
	if msg == "" {
		msg = "upstream rejected the request"
	}
	return rej.Status, msg, true
}
