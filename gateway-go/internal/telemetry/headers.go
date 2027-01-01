package telemetry

import (
	"context"
	"net/http"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/trace"
)

// NewTransport wraps an HTTP RoundTripper so outbound calls become child spans
// and carry the W3C traceparent header. Used by provider clients.
func NewTransport(base http.RoundTripper) http.RoundTripper {
	return otelhttp.NewTransport(base)
}

// X-Flux-* response header names (docs/05-API-SPEC.md §5.1). Later steps fill in
// the remaining ones (prefix hash, offloaded bytes, tools sent).
const (
	HdrSessionID      = "X-Flux-Session-Id"
	HdrTaskID         = "X-Flux-Task-Id" // request: task boundary for per_task/core_plus_search
	HdrProvider       = "X-Flux-Provider"
	HdrFailover       = "X-Flux-Failover"
	HdrAttempts       = "X-Flux-Attempts"
	HdrStrategy       = "X-Flux-Strategy" // request: override (guarded); response: strategy applied
	HdrToolsSent      = "X-Flux-Tools-Sent"
	HdrPrefixHash     = "X-Flux-Prefix-Hash"     // first 12 hex of the stable prefix hash
	HdrOffloadedBytes = "X-Flux-Offloaded-Bytes" // total tool-output bytes replaced by refs
	HdrDerefHops      = "X-Flux-Deref-Hops"      // gateway deref/search loop hops (non-stream; stream reports it as an SSE comment)
	HdrTraceID        = "X-Flux-Trace-Id"
	HdrHedged         = "X-Flux-Hedged"        // "1" when this route raced a hedge request (D28)
	HdrHedgeWinner    = "X-Flux-Hedge-Winner"  // provider whose first byte won the race (set only when hedged)
	HdrRequestNonce   = "X-Flux-Request-Nonce" // request: a per-logical-request id for common-random-numbers chaos (D28 sweep); identical across arms ⇒ same injected tail/jitter

	// Per-component prepare() timings, echoed only when the server is configured
	// for it (FLUX_DEBUG_TIMING) AND the request carries HdrDebugTiming: "1". They
	// measure the format-independent pipeline stages so the per_task-vs-passthrough
	// overhead can be attributed to a real component instead of inferred (INCIDENTS
	// E28). Off the debug path they are never set, so the production response is
	// unchanged. Values are milliseconds, 3 dp.
	HdrDebugTiming = "X-Flux-Debug-Timing"   // request: "1" to echo the timings below
	HdrTSelMs      = "X-Flux-T-Sel-Ms"       // tool selection total (includes the store get below)
	HdrTStoreGetMs = "X-Flux-T-Store-Get-Ms" // Redis GetTaskTools for per_task/core_plus_search (subset of sel; 0 for full_catalog)
	HdrTOffloadMs  = "X-Flux-T-Offload-Ms"   // pointer offloading
	HdrTCompileMs  = "X-Flux-T-Compile-Ms"   // context compiler
	HdrTPrepMs     = "X-Flux-T-Prep-Ms"      // whole prepare() pipeline (sel + offload + compile + glue)
)

// requestNonceKey carries the HdrRequestNonce value down the request context so
// the chaos decorator can derive a deterministic (common-random-numbers) fault
// decision from it, independent of call order or concurrency. It lives here (a
// leaf package) so httpapi can set it and chaos can read it without a new import
// edge between them.
type requestNonceKey struct{}

// WithRequestNonce returns ctx carrying a per-request nonce (empty is a no-op).
func WithRequestNonce(ctx context.Context, nonce string) context.Context {
	if nonce == "" {
		return ctx
	}
	return context.WithValue(ctx, requestNonceKey{}, nonce)
}

// RequestNonceFrom returns the request nonce and whether one was set.
func RequestNonceFrom(ctx context.Context) (string, bool) {
	s, ok := ctx.Value(requestNonceKey{}).(string)
	return s, ok && s != ""
}

// TraceIDFromContext returns the active span's trace ID as hex, or "" if there
// is no sampled span (e.g. no-op provider). flux-bench stores this per row so
// any number links back to a trace.
func TraceIDFromContext(ctx context.Context) string {
	sc := trace.SpanContextFromContext(ctx)
	if sc.HasTraceID() {
		return sc.TraceID().String()
	}
	return ""
}
