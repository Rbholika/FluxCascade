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
)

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
