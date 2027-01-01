// Package router picks an upstream and streams from it, failing over before the
// first forwarded byte (D11) and guarding each provider with its own circuit
// breaker (D23). The resilience core: it tries candidates in priority order,
// skips tripped breakers, enforces a TTFT SLA, and commits to a provider only
// once that provider has produced its first event — the point of no return for
// that upstream call. See docs/03 §3.6. The pattern (first-event race +
// context cancel) is the one proven in spikes/ttft/main.go.
package router

import (
	"context"
	"errors"
	"io"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/breaker"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/telemetry"
)

// errTTFT marks a provider that didn't produce its first event within the SLA.
var errTTFT = errors.New("ttft sla exceeded")

// ErrAllProvidersFailed is returned when every candidate failed or was skipped.
var ErrAllProvidersFailed = errors.New("all providers failed")

// Candidate is one upstream and its breaker.
type Candidate struct {
	Provider provider.Provider
	Breaker  *breaker.Breaker
	name     string
}

// Options configure the router's resilience knobs. Zero values give sensible
// defaults; a zero TTFTSLA disables the first-event timeout (wait on ctx only).
type Options struct {
	TTFTSLA         time.Duration
	BreakerFailures int
	BreakerCooldown time.Duration
	Clock           breaker.Clock
	Hedge           HedgeOptions // D28; zero value = off (identical to today)
}

// Router routes a request to a candidate provider, in priority order.
type Router struct {
	candidates []Candidate
	ttftSLA    time.Duration
	hedge      *hedger // D28; never nil (off when not enabled)
}

// New builds a router over the given providers in priority order, with default
// breaker settings and no TTFT timeout (used by tests and simple wiring).
func New(providers ...provider.Provider) *Router {
	return NewWithOptions(Options{}, providers...)
}

// NewWithOptions builds a router with explicit resilience settings. Each
// provider gets its own breaker.
func NewWithOptions(opts Options, providers ...provider.Provider) *Router {
	failures := opts.BreakerFailures
	if failures < 1 {
		failures = 5
	}
	cooldown := opts.BreakerCooldown
	if cooldown <= 0 {
		cooldown = 10 * time.Second
	}
	cs := make([]Candidate, len(providers))
	for i, p := range providers {
		cs[i] = Candidate{Provider: p, name: p.Name(), Breaker: breaker.New(failures, cooldown, opts.Clock)}
	}
	return &Router{candidates: cs, ttftSLA: opts.TTFTSLA, hedge: newHedger(opts.Hedge)}
}

// Result is the routing outcome surfaced to the HTTP layer as X-Flux-* headers.
type Result struct {
	Provider string // provider that served the first event
	Failover int    // number of prior attempts that failed or were skipped
	Attempts string // e.g. "mock-openai:ttft_timeout,mock-anthropic:ok"
	Hedged   bool   // a hedge request was fired for this route (D28)
}

// Snapshots returns each provider's breaker state (for GET /debug/breakers).
func (r *Router) Snapshots() map[string]breaker.Snapshot {
	out := make(map[string]breaker.Snapshot, len(r.candidates))
	for _, c := range r.candidates {
		out[c.name] = c.Breaker.Snapshot()
	}
	return out
}

// Route tries candidates until one produces its first event, then returns a
// stream whose first Next replays that event. Failover only happens before any
// event is forwarded (D11). In a deref loop each hop calls Route again, so a
// later hop is a fresh upstream call that may itself fail over even though the
// client already has bytes — text is never duplicated because each hop is a new
// upstream turn (§3.6 note).
func (r *Router) Route(ctx context.Context, req *canonical.Request) (provider.EventStream, Result, error) {
	if len(r.candidates) == 0 {
		return nil, Result{}, errors.New("router: no providers configured")
	}
	// Hedging (D28) is a separate, opt-in concurrent path. When it is off — the
	// default — the router runs exactly today's sequential failover loop below,
	// byte for byte. routeHedged falls back to routeSequential for anything it
	// can't or shouldn't hedge, so the sequential code stays the single source of
	// failover / all-429 behaviour.
	if r.hedge.on() {
		return r.routeHedged(ctx, req)
	}
	return r.routeSequential(ctx, req, r.candidates, seqSeed{})
}

// seqSeed lets routeHedged resume the sequential loop over the remaining
// candidates while preserving the 429-aggregation and attempts trail it had
// already accumulated (so all-429 → 429 still holds across a hedge + fallback).
type seqSeed struct {
	attempts      []string
	attempted     int
	rateLimited   int
	maxRetryAfter time.Duration
}

// routeSequential is the original Route loop, unchanged in behaviour. It runs
// over cands (normally all candidates) seeded with any attempts a prior hedge
// phase already made.
func (r *Router) routeSequential(ctx context.Context, req *canonical.Request, cands []Candidate, seed seqSeed) (provider.EventStream, Result, error) {
	attempts := seed.attempts
	// Track whether EVERY attempt we actually made failed with a 429, and the
	// longest Retry-After seen. If so, the aggregate failure is a rate limit, not a
	// generic outage — the gateway returns 429 (+ Retry-After) rather than a 503
	// all_providers_failed, so a client can pace and retry (STEP-17). A breaker_open
	// candidate is not an attempt, so it neither sets nor clears this.
	attempted, rateLimited := seed.attempted, seed.rateLimited
	maxRetryAfter := seed.maxRetryAfter

	for _, cand := range cands {
		if !cand.Breaker.Allow() {
			attempts = append(attempts, cand.name+":breaker_open")
			_, span := telemetry.Tracer().Start(ctx, "router.attempt")
			span.SetAttributes(attribute.String("flux.provider", cand.name), attribute.String("flux.outcome", "breaker_open"))
			span.End()
			continue
		}

		// Per-attempt context: cancelling it stops this upstream call (and its
		// goroutine) without touching other candidates or the parent request.
		actx, cancel := context.WithCancel(ctx)
		_, span := telemetry.Tracer().Start(ctx, "router.attempt")
		span.SetAttributes(attribute.String("flux.provider", cand.name))
		start := time.Now()
		attempted++

		// The provider transpiles req to its own wire format, so a failover from
		// an OpenAI-format upstream to an Anthropic-format one just works.
		es, err := cand.Provider.Stream(actx, req)
		if err != nil {
			cancel()
			if ctx.Err() != nil { // the client went away: don't fail over or trip
				span.SetAttributes(attribute.String("flux.outcome", "cancelled"))
				span.End()
				return nil, Result{Failover: len(attempts), Attempts: join(attempts)}, ctx.Err()
			}
			if !isBreakerFailure(err) { // 4xx request fault: not the provider's fault
				span.SetAttributes(attribute.String("flux.outcome", "rejected"))
				span.End()
				attempts = append(attempts, cand.name+":rejected")
				return nil, Result{Failover: len(attempts), Attempts: join(attempts)}, err
			}
			outcome := outcomeFor(err)
			span.SetAttributes(attribute.String("flux.outcome", outcome))
			span.End()
			ra := retryAfterOf(err)
			cand.Breaker.Failure(ra)
			if errors.Is(err, provider.ErrRateLimited) {
				rateLimited++
				if ra > maxRetryAfter {
					maxRetryAfter = ra
				}
			}
			attempts = append(attempts, cand.name+":"+outcome)
			continue
		}

		first, ferr, eof := r.waitFirst(actx, es, start)
		span.SetAttributes(attribute.Int64("flux.ttft_ms", time.Since(start).Milliseconds()))
		if ferr != nil {
			cancel()
			_ = es.Close()
			if ctx.Err() != nil {
				span.SetAttributes(attribute.String("flux.outcome", "cancelled"))
				span.End()
				return nil, Result{Failover: len(attempts), Attempts: join(attempts)}, ctx.Err()
			}
			if !isBreakerFailure(ferr) {
				span.SetAttributes(attribute.String("flux.outcome", "rejected"))
				span.End()
				attempts = append(attempts, cand.name+":rejected")
				return nil, Result{Failover: len(attempts), Attempts: join(attempts)}, ferr
			}
			outcome := outcomeFor(ferr)
			span.SetAttributes(attribute.String("flux.outcome", outcome))
			span.End()
			ra := retryAfterOf(ferr)
			cand.Breaker.Failure(ra)
			if errors.Is(ferr, provider.ErrRateLimited) {
				rateLimited++
				if ra > maxRetryAfter {
					maxRetryAfter = ra
				}
			}
			attempts = append(attempts, cand.name+":"+outcome)
			continue
		}

		// Point of no return for this upstream call: a provider produced its
		// first event. A mid-stream error from here on goes to the client (D11);
		// the router does not switch.
		cand.Breaker.Success()
		span.SetAttributes(attribute.String("flux.outcome", "ok"))
		span.End()
		attempts = append(attempts, cand.name+":ok")

		ps := &peekStream{inner: es, cancel: cancel, eof: eof}
		if !eof {
			ps.buf = []canonical.Event{first}
		}
		return ps, Result{Provider: cand.name, Failover: len(attempts) - 1, Attempts: join(attempts)}, nil
	}

	// Every attempt we made was a 429: surface it as a rate limit (with the longest
	// Retry-After seen), so the gateway returns 429 instead of 503 and the client
	// can pace + retry. Requires at least one real attempt (not only breaker_open).
	if attempted > 0 && rateLimited == attempted {
		return nil, Result{Failover: len(attempts), Attempts: join(attempts)}, provider.NewRateLimited(maxRetryAfter)
	}
	return nil, Result{Failover: len(attempts), Attempts: join(attempts)}, ErrAllProvidersFailed
}

// waitFirst reads the first event, enforcing the TTFT SLA. The read runs in a
// goroutine so the SLA timer can win; on timeout the caller cancels the attempt
// context, which unblocks the read and lets the goroutine exit (no leak). A
// buffered channel means the goroutine never blocks on send even if we've moved
// on. io.EOF is a (empty) success, reported via the eof return.
func (r *Router) waitFirst(ctx context.Context, es provider.EventStream, start time.Time) (canonical.Event, error, bool) {
	type res struct {
		ev  canonical.Event
		err error
	}
	ch := make(chan res, 1)
	go func() {
		ev, err := es.Next(ctx)
		ch <- res{ev, err}
	}()

	var timer <-chan time.Time
	if r.ttftSLA > 0 {
		t := time.NewTimer(r.ttftSLA)
		defer t.Stop()
		timer = t.C
	}
	select {
	case got := <-ch:
		if got.err == io.EOF {
			return canonical.Event{}, nil, true
		}
		if got.err != nil {
			return canonical.Event{}, got.err, false
		}
		return got.ev, nil, false
	case <-timer:
		return canonical.Event{}, errTTFT, false
	}
}

// isBreakerFailure reports whether err should trip the breaker and allow
// failover. 429/5xx/conn/TTFT do; a 4xx request fault (any other provider error)
// does not — tripping the breaker on a bad request would punish a healthy
// provider (Defend-it).
func isBreakerFailure(err error) bool {
	return errors.Is(err, provider.ErrRateLimited) ||
		errors.Is(err, provider.ErrUpstream) ||
		errors.Is(err, errTTFT)
}

func retryAfterOf(err error) time.Duration {
	var rl *provider.RateLimitError
	if errors.As(err, &rl) {
		return rl.RetryAfter
	}
	return 0
}

// outcomeFor classifies a failure for the span attribute / attempts string.
func outcomeFor(err error) string {
	switch {
	case errors.Is(err, errTTFT):
		return "ttft_timeout"
	case errors.Is(err, provider.ErrRateLimited):
		return "429"
	case errors.Is(err, provider.ErrUpstream):
		return "5xx"
	default:
		return "error"
	}
}

func join(attempts []string) string {
	out := ""
	for i, a := range attempts {
		if i > 0 {
			out += ","
		}
		out += a
	}
	return out
}

// peekStream replays already-read event(s), then delegates to inner. The buffer
// is one event on the sequential path; on the hedge path it may hold an empty
// opener read through before the first content-bearing event (D28). Close
// cancels the attempt context, releasing the upstream connection.
type peekStream struct {
	inner  provider.EventStream
	buf    []canonical.Event
	eof    bool
	cancel context.CancelFunc
}

func (p *peekStream) Next(ctx context.Context) (canonical.Event, error) {
	if len(p.buf) > 0 {
		ev := p.buf[0]
		p.buf = p.buf[1:]
		return ev, nil
	}
	if p.eof {
		return canonical.Event{}, io.EOF
	}
	return p.inner.Next(ctx)
}

func (p *peekStream) Close() error {
	err := p.inner.Close()
	if p.cancel != nil {
		p.cancel()
	}
	return err
}
