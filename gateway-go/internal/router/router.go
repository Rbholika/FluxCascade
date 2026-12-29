// Package router picks an upstream and streams from it. This is the STEP-04
// single-provider stub: no breaker, no failover yet (those land in STEP-13),
// but it already establishes the two things D11 depends on — a per-attempt span
// and the rule that the caller only commits to a provider AFTER its first event
// has arrived. The router reads that first event here (the TTFT point) and
// replays it through the returned stream.
package router

import (
	"context"
	"errors"
	"io"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/telemetry"
)

// Candidate pairs a provider with (later) its breaker.
type Candidate struct {
	Provider provider.Provider
}

// Router routes a request to a candidate provider.
type Router struct {
	candidates []Candidate
}

// New builds a router over the given providers, in priority order.
func New(providers ...provider.Provider) *Router {
	cs := make([]Candidate, len(providers))
	for i, p := range providers {
		cs[i] = Candidate{Provider: p}
	}
	return &Router{candidates: cs}
}

// Result is the routing outcome surfaced to the HTTP layer as X-Flux-* headers.
type Result struct {
	Provider string // provider that served the first event
	Failover int    // 0 for now; >0 once failover exists
	Attempts string // e.g. "mock-openai:ok"
}

// Route streams from the first candidate. On success it returns a stream whose
// first Next replays the already-read first event. On failure (before any
// event) it returns an error — the point where failover will hook in later.
func (r *Router) Route(ctx context.Context, req *canonical.Request) (provider.EventStream, Result, error) {
	if len(r.candidates) == 0 {
		return nil, Result{}, errors.New("router: no providers configured")
	}
	cand := r.candidates[0]
	name := cand.Provider.Name()

	_, span := telemetry.Tracer().Start(ctx, "router.attempt")
	span.SetAttributes(attribute.String("flux.provider", name))
	start := time.Now()

	es, err := cand.Provider.Stream(ctx, req)
	if err != nil {
		outcome := outcomeFor(err)
		span.SetAttributes(attribute.String("flux.outcome", outcome))
		span.End()
		return nil, Result{Attempts: name + ":" + outcome}, err
	}

	// Waiting for the first event is the TTFT measurement and the "point of no
	// return" for this upstream call (D11).
	first, ferr := es.Next(ctx)
	span.SetAttributes(attribute.Int64("flux.ttft_ms", time.Since(start).Milliseconds()))
	if ferr != nil && ferr != io.EOF {
		span.SetAttributes(attribute.String("flux.outcome", outcomeFor(ferr)))
		span.End()
		_ = es.Close()
		return nil, Result{Attempts: name + ":" + outcomeFor(ferr)}, ferr
	}
	span.SetAttributes(attribute.String("flux.outcome", "ok"))
	span.End()

	ps := &peekStream{inner: es}
	if ferr == io.EOF {
		ps.eof = true
	} else {
		ev := first
		ps.first = &ev
	}
	return ps, Result{Provider: name, Failover: 0, Attempts: name + ":ok"}, nil
}

// outcomeFor classifies an upstream error for the span attribute / attempts
// string (mirrors the breaker's failure classes, LLD §3.5).
func outcomeFor(err error) string {
	switch {
	case errors.Is(err, provider.ErrRateLimited):
		return "429"
	case errors.Is(err, provider.ErrUpstream):
		return "5xx"
	default:
		return "error"
	}
}

// peekStream replays one already-read first event, then delegates to inner.
type peekStream struct {
	inner provider.EventStream
	first *canonical.Event
	eof   bool
}

func (p *peekStream) Next(ctx context.Context) (canonical.Event, error) {
	if p.first != nil {
		ev := *p.first
		p.first = nil
		return ev, nil
	}
	if p.eof {
		return canonical.Event{}, io.EOF
	}
	return p.inner.Next(ctx)
}

func (p *peekStream) Close() error { return p.inner.Close() }
