package router

import (
	"context"
	"errors"
	"io"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"go.opentelemetry.io/otel/attribute"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/telemetry"
)

func isEOF(err error) bool { return errors.Is(err, io.EOF) }

// D28 · cache-aware hedged requests. This file holds the OPT-IN concurrent path
// only; with hedging off, Router.Route never calls anything here and runs the
// unchanged sequential loop in router.go. See docs/06-DECISIONS.md D28.

// The hedge delay is a percentile of the primary's observed TTFT, chosen by the
// prefix's cache warmth: a warm prefix is already fast so only its own far tail
// should pay (p99); a cold/unknown prefix uses p95 (Dean & Barroso).
const (
	warmPercentile = 99.0
	coldPercentile = 95.0
)

// WarmOracle answers whether the primary provider served this prefix_hash within
// that provider's prompt-cache TTL (D28). Implemented by the HTTP layer over the
// session store; nil here means "always cold".
type WarmOracle interface {
	Warm(ctx context.Context, prefixHash, provider string) bool
}

// HedgeOptions configure D28. The zero value (Enabled false) is off: the router
// is then byte-for-byte today's sequential router.
type HedgeOptions struct {
	Enabled      bool          // FLUX_HEDGE_ENABLED
	Budget       float64       // FLUX_HEDGE_BUDGET: max fraction of routes hedged in the window; <=0 disables
	BudgetWindow int           // rolling window size (default 200)
	MinSamples   int           // FLUX_HEDGE_MIN_SAMPLES: TTFT samples per key before percentile delay
	StaticDelay  time.Duration // operator fallback before min samples; 0 => no hedging until samples exist
	SkipWarm     bool          // warm prefix suppresses hedging entirely (skip-when-warm arm)
	Oracle       WarmOracle    // nil => everything cold

	// D28.1 (Proposed) gap-aware delay. DelayRule selects how the hedge delay is
	// chosen once there are enough samples: "percentile" (default: cold p95 / warm
	// p99) or "gap" (if the TTFT distribution is clearly bimodal, set the delay at
	// the upper edge of the fast mode and let the budget ration the hedges;
	// otherwise fall back to the percentile). Off unless DelayRule == "gap".
	DelayRule     string  // FLUX_HEDGE_DELAY_RULE: "percentile" (default) | "gap"
	GapRatio      float64 // FLUX_HEDGE_GAP_RATIO: a mode boundary is a consecutive-sample ratio ≥ this (in the upper half); <=1 disables
	GapMinSamples int     // FLUX_HEDGE_GAP_MIN_SAMPLES: min samples before the gap rule engages
}

// Gap-rule defaults (D28.1). A 3× jump between adjacent upper-half samples is a
// clear mode boundary for a multiplicative quantity like TTFT.
const (
	defaultGapRatio      = 3.0
	defaultGapMinSamples = 50
)

// HedgePlan is the per-request hedge input the HTTP layer attaches to the
// context: the compiled prefix hash, used for warmth lookup. (The gateway is
// model-agnostic — each provider candidate pins its own model in config — so the
// estimator keys on provider + warmth, not model.)
type HedgePlan struct {
	PrefixHash string
}

type hedgePlanKey struct{}

// WithHedgePlan attaches a HedgePlan to ctx (HTTP layer → router).
func WithHedgePlan(ctx context.Context, p HedgePlan) context.Context {
	return context.WithValue(ctx, hedgePlanKey{}, p)
}

func hedgePlanFrom(ctx context.Context) HedgePlan {
	if p, ok := ctx.Value(hedgePlanKey{}).(HedgePlan); ok {
		return p
	}
	return HedgePlan{}
}

// hedger holds the enabled config, the per-key TTFT estimators and the rolling
// budget. It is never nil on a Router; on() reports whether it is active.
type hedger struct {
	opts   HedgeOptions
	mu     sync.Mutex
	est    map[string]*ttftRing
	budget *budgetWindow
	live   int64 // in-flight attempt goroutines (leak assertion in tests)

	statMu     sync.Mutex
	firedTotal int64
	cancelLat  *ttftRing // observed loser cancel latencies (reused ring type)
}

func newHedger(o HedgeOptions) *hedger {
	if !o.Enabled || o.Budget <= 0 {
		return &hedger{} // off: on() == false
	}
	if o.BudgetWindow <= 0 {
		o.BudgetWindow = 200
	}
	return &hedger{opts: o, est: map[string]*ttftRing{}, budget: newBudgetWindow(o.BudgetWindow, o.Budget), cancelLat: newTTFTRing(1024)}
}

func (h *hedger) on() bool { return h != nil && h.opts.Enabled }

// recordCancel logs one loser's cancel latency (winner's first event → loser
// goroutine exit) for the debug/hedge endpoint.
func (h *hedger) recordCancel(d time.Duration) {
	if h == nil || h.cancelLat == nil {
		return
	}
	h.statMu.Lock()
	h.cancelLat.add(d)
	h.statMu.Unlock()
}

func (h *hedger) markFired() {
	if h != nil {
		atomic.AddInt64(&h.firedTotal, 1)
	}
}

// HedgeStats is the D28 hedge telemetry exposed at GET /debug/hedge (gated by
// FLUX_DEBUG_TIMING). Durations are milliseconds.
type HedgeStats struct {
	Enabled       bool               `json:"enabled"`
	Budget        float64            `json:"budget"`     // configured extra-request budget (fraction)
	DelayRule     string             `json:"delay_rule"` // configured rule: "percentile" (default) | "gap"
	FiredTotal    int64              `json:"fired_total"`
	CancelSamples int                `json:"cancel_samples"`
	CancelP50Ms   float64            `json:"cancel_p50_ms"`
	CancelP99Ms   float64            `json:"cancel_p99_ms"`
	Keys          map[string]KeyStat `json:"keys"` // per (provider|warm) estimator state
}

// KeyStat is one estimator key's sample count, the delay percentiles, and the
// delay the router WOULD pick right now with the configured rule — including
// which rule decided and the raw gap-probe output (so "gap engaged but unimodal"
// is distinguishable from "gap never ran").
type KeyStat struct {
	Count        int     `json:"count"`
	P95Ms        float64 `json:"p95_ms"`
	P99Ms        float64 `json:"p99_ms"`
	DelaySource  string  `json:"delay_source"` // static | percentile | gap | none
	DelayMs      float64 `json:"delay_ms"`     // the delay the router would arm now
	GapBestRatio float64 `json:"gap_best_ratio"`
	GapEdgeMs    float64 `json:"gap_edge_ms"`
	GapFound     bool    `json:"gap_found"`
}

// HedgeStats returns a snapshot of hedge telemetry (safe to call concurrently).
func (r *Router) HedgeStats() HedgeStats {
	h := r.hedge
	s := HedgeStats{Enabled: h.on()}
	if !h.on() {
		return s
	}
	s.Budget = h.opts.Budget
	s.DelayRule = h.opts.DelayRule
	if s.DelayRule == "" {
		s.DelayRule = "percentile"
	}
	s.FiredTotal = atomic.LoadInt64(&h.firedTotal)
	h.statMu.Lock()
	if h.cancelLat != nil {
		s.CancelSamples = h.cancelLat.count
		s.CancelP50Ms = float64(h.cancelLat.percentile(50).Microseconds()) / 1000.0
		s.CancelP99Ms = float64(h.cancelLat.percentile(99).Microseconds()) / 1000.0
	}
	h.statMu.Unlock()
	s.Keys = map[string]KeyStat{}
	h.mu.Lock()
	for k, ring := range h.est {
		warm := strings.HasSuffix(k, "|warm")
		dec := h.delayFor(ring, warm) // EXACTLY what the routing path would compute
		s.Keys[k] = KeyStat{
			Count:        ring.count,
			P95Ms:        float64(ring.percentile(95).Microseconds()) / 1000.0,
			P99Ms:        float64(ring.percentile(99).Microseconds()) / 1000.0,
			DelaySource:  dec.source,
			DelayMs:      float64(dec.delay.Microseconds()) / 1000.0,
			GapBestRatio: dec.gapRatio,
			GapEdgeMs:    float64(dec.gapEdge.Microseconds()) / 1000.0,
			GapFound:     dec.gapFound,
		}
	}
	h.mu.Unlock()
	return s
}

func (h *hedger) warm(ctx context.Context, plan HedgePlan, primary string) bool {
	return h.opts.Oracle != nil && plan.PrefixHash != "" && h.opts.Oracle.Warm(ctx, plan.PrefixHash, primary)
}

func hedgeKey(provider string, warm bool) string {
	w := "cold"
	if warm {
		w = "warm"
	}
	return provider + "|" + w
}

// delay returns the hedge delay for a key and whether hedging may proceed. Once
// the key has >= MinSamples TTFT samples it uses the warm/cold percentile;
// before that it uses the operator static delay, and if none is set returns
// ok=false so hedging stays off (never hedge on a guessed delay).
func (h *hedger) delay(key string, warm bool) (time.Duration, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	dec := h.delayFor(h.est[key], warm)
	return dec.delay, dec.ok
}

// delayDecision is delayFor's full result: the delay the router picks plus the
// diagnostics the /debug/hedge endpoint exposes (which rule decided, and the gap
// probe's raw output even when it did not fire). It exists so the debug snapshot
// reports EXACTLY what the routing path computes — no separate re-derivation.
type delayDecision struct {
	source   string        // "static" | "percentile" | "gap" | "none"
	delay    time.Duration // the delay the router would arm the timer at
	ok       bool          // false => hedging stays off (no usable delay)
	gapRatio float64       // largest upper-half adjacent ratio the gap probe saw
	gapEdge  time.Duration // the fast-mode edge the probe would pick
	gapFound bool          // probe saw a ratio >= the configured threshold
}

// delayFor computes the delay decision for a ring at the given warmth WITHOUT
// locking (the caller holds h.mu). The gap probe runs whenever the rule is "gap"
// and there are enough samples, so its raw ratio/edge are reported even when it
// does not clear the threshold (that is how we tell "gap engaged but unimodal"
// from "gap never ran").
func (h *hedger) delayFor(ring *ttftRing, warm bool) delayDecision {
	need := h.opts.MinSamples
	if need < 1 {
		need = 1
	}
	if ring != nil && ring.count >= need {
		var d delayDecision
		if h.opts.DelayRule == "gap" {
			gm := h.opts.GapMinSamples
			if gm < 1 {
				gm = defaultGapMinSamples
			}
			ratio := h.opts.GapRatio
			if ratio <= 1 {
				ratio = defaultGapRatio
			}
			if ring.count >= gm {
				d.gapRatio, d.gapEdge, d.gapFound = ring.gapProbe(ratio)
				if d.gapFound {
					d.source, d.delay, d.ok = "gap", d.gapEdge, true
					return d
				}
			}
		}
		p := coldPercentile
		if warm {
			p = warmPercentile
		}
		d.source, d.delay, d.ok = "percentile", ring.percentile(p), true
		return d
	}
	if h.opts.StaticDelay > 0 {
		return delayDecision{source: "static", delay: h.opts.StaticDelay, ok: true}
	}
	return delayDecision{source: "none"}
}

func (h *hedger) record(key string, ttft time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	ring := h.est[key]
	if ring == nil {
		ring = newTTFTRing(256)
		h.est[key] = ring
	}
	ring.add(ttft)
}

// ttftRing is a fixed-size ring of recent TTFT samples with a nearest-rank
// percentile. Not about the clock — just a bounded recent-sample window.
type ttftRing struct {
	buf   []time.Duration
	idx   int
	count int
	size  int
}

func newTTFTRing(size int) *ttftRing { return &ttftRing{buf: make([]time.Duration, size), size: size} }

func (r *ttftRing) add(d time.Duration) {
	r.buf[r.idx] = d
	r.idx = (r.idx + 1) % r.size
	if r.count < r.size {
		r.count++
	}
}

func (r *ttftRing) percentile(p float64) time.Duration {
	if r.count == 0 {
		return 0
	}
	s := make([]time.Duration, r.count)
	copy(s, r.buf[:r.count])
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	rank := int(p/100.0*float64(r.count)+0.9999) - 1
	if rank < 0 {
		rank = 0
	}
	if rank >= r.count {
		rank = r.count - 1
	}
	return s[rank]
}

// gapProbe implements the D28.1 bimodal detector: a 1-D "maximum gap" split (the
// largest-gap / natural-breaks heuristic, applied in log space because TTFT is
// multiplicative — so a "gap" is a RATIO between adjacent samples). It scans the
// upper half of the sorted samples (where a fast-mode→slow-mode boundary would
// be, never below the median) for the largest adjacent ratio. It ALWAYS returns
// the best ratio seen and the sample just below it (the candidate fast-mode edge),
// plus `found` = whether that ratio cleared `ratio`. Reporting the raw ratio even
// when it did not clear lets the debug endpoint distinguish "unimodal" from "gap
// never ran".
func (r *ttftRing) gapProbe(ratio float64) (bestRatio float64, edge time.Duration, found bool) {
	if r.count < 4 || ratio <= 1 {
		return 0, 0, false
	}
	s := make([]time.Duration, r.count)
	copy(s, r.buf[:r.count])
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	median := s[r.count/2]
	for i := 0; i+1 < r.count; i++ {
		lo, hi := s[i], s[i+1]
		if lo < median || lo <= 0 { // only look at the upper half; skip zero/neg
			continue
		}
		if gr := float64(hi) / float64(lo); gr > bestRatio {
			bestRatio, edge = gr, lo
		}
	}
	return bestRatio, edge, bestRatio >= ratio
}

// gapEdge is the boolean wrapper used by the routing decision and unit tests.
func (r *ttftRing) gapEdge(ratio float64) (time.Duration, bool) {
	_, edge, found := r.gapProbe(ratio)
	return edge, found
}

// budgetWindow caps the fraction of routes that may hedge, over a rolling window
// of the last `size` routes. allow() is checked before firing; record() logs the
// actual decision so the fraction tracks reality.
type budgetWindow struct {
	mu     sync.Mutex
	ring   []bool
	idx    int
	filled bool
	hedged int
	size   int
	limit  int
}

func newBudgetWindow(size int, frac float64) *budgetWindow {
	limit := int(frac * float64(size))
	if limit < 1 {
		limit = 1 // always allow at least an occasional hedge
	}
	return &budgetWindow{ring: make([]bool, size), size: size, limit: limit}
}

func (b *budgetWindow) allow() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.hedged < b.limit
}

func (b *budgetWindow) record(hedged bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.filled && b.ring[b.idx] {
		b.hedged--
	}
	b.ring[b.idx] = hedged
	if hedged {
		b.hedged++
	}
	b.idx++
	if b.idx == b.size {
		b.idx = 0
		b.filled = true
	}
}

// isContentBearing reports whether an event is a real first "byte" for the race:
// a non-empty text delta, a tool call, or usage. An empty role-only opener is
// read through until one of these arrives (D28 first-event definition).
func isContentBearing(ev canonical.Event) bool {
	switch ev.Type {
	case canonical.EventTextDelta:
		return ev.Text != ""
	case canonical.EventToolCall, canonical.EventUsage:
		return true
	default:
		return false
	}
}

// attemptResult is one candidate's outcome in the race. On success es is the
// live stream (the caller owns it and cancels via peekStream); on failure the
// goroutine has already cancelled its own context and closed the stream.
type attemptResult struct {
	cand *Candidate
	es   provider.EventStream
	buf  []canonical.Event // events read up to and including the first content-bearing one
	eof  bool
	err  error
	ttft time.Duration
}

// startAttempt launches one candidate's Stream + read-until-content in a
// goroutine, reporting exactly one result on out (buffered by the caller so the
// send never blocks even after a winner is chosen). It returns the attempt's
// cancel so the caller can stop a loser; the goroutine self-cancels on failure.
// live goroutines are counted for the no-leak assertion in tests.
func (r *Router) startAttempt(ctx context.Context, req *canonical.Request, cand *Candidate, out chan<- attemptResult) (context.CancelFunc, time.Time) {
	actx, cancel := context.WithCancel(ctx)
	atomic.AddInt64(&r.hedge.live, 1)
	start := time.Now()
	go func() {
		defer atomic.AddInt64(&r.hedge.live, -1)
		es, err := cand.Provider.Stream(actx, req)
		if err != nil {
			cancel()
			out <- attemptResult{cand: cand, err: err}
			return
		}
		buf, eof, ferr := r.readUntilContent(actx, es, start)
		if ferr != nil {
			cancel()
			_ = es.Close()
			out <- attemptResult{cand: cand, err: ferr}
			return
		}
		out <- attemptResult{cand: cand, es: es, buf: buf, eof: eof, ttft: time.Since(start)}
	}()
	return cancel, start
}

// readUntilContent reads the TTFT-bounded first event (via waitFirst) and, if it
// is an empty opener, keeps reading until the first content-bearing event, an
// EOF or an error. It returns the buffered prefix so peekStream can replay it.
func (r *Router) readUntilContent(ctx context.Context, es provider.EventStream, start time.Time) ([]canonical.Event, bool, error) {
	first, ferr, eof := r.waitFirst(ctx, es, start)
	if ferr != nil {
		return nil, false, ferr
	}
	if eof {
		return nil, true, nil
	}
	buf := []canonical.Event{first}
	last := first
	for !isContentBearing(last) {
		ev, err := es.Next(ctx)
		if err != nil {
			if isEOF(err) {
				return buf, true, nil
			}
			return buf, false, err
		}
		buf = append(buf, ev)
		last = ev
	}
	return buf, false, nil
}

// startedAttempt tracks one launched attempt so the winner can reap the losers.
// start is the attempt's launch time, used to compute the censored lower bound
// (time-at-cancel) fed back to a reaped loser's own estimator (E34).
type startedAttempt struct {
	cand   *Candidate
	cancel context.CancelFunc
	start  time.Time
}

// routeHedged is the D28 concurrent path. It consumes each candidate's breaker
// Allow() exactly once (like the sequential loop), starts the primary, and after
// `delay` may start one hedge on the next eligible provider (subject to budget).
// The first attempt to produce a content-bearing first event wins; the losers
// are cancelled and reaped. On pre-first-byte failures it fails over to the next
// eligible candidate, preserving the all-429 → 429 aggregation.
func (r *Router) routeHedged(ctx context.Context, req *canonical.Request) (provider.EventStream, Result, error) {
	h := r.hedge
	out := make(chan attemptResult, len(r.candidates)) // buffered for every candidate
	var attempts []string
	var started []startedAttempt

	cursor := 0
	nextAllowed := func() *Candidate {
		for cursor < len(r.candidates) {
			c := &r.candidates[cursor]
			cursor++
			if c.Breaker.Allow() {
				return c
			}
			attempts = append(attempts, c.name+":breaker_open")
			spanOutcome(ctx, c.name, "breaker_open")
		}
		return nil
	}
	launch := func(c *Candidate) {
		cancel, start := r.startAttempt(ctx, req, c, out)
		started = append(started, startedAttempt{cand: c, cancel: cancel, start: start})
	}

	primary := nextAllowed()
	if primary == nil { // every candidate's breaker was open
		return nil, Result{Failover: len(attempts), Attempts: join(attempts)}, ErrAllProvidersFailed
	}

	// Launch the primary FIRST (E32). The warmth lookup is a Redis read (~1 ms)
	// that only decides the hedge TIMER, never whether the primary starts, so it
	// runs in a goroutine and never gates the primary's return: if the primary
	// produces its first byte before warmth resolves, we return immediately and
	// the hedge simply never arms. (In the pilot this read ran synchronously
	// before launch and put its latency on every hedged route's p50.)
	t0 := time.Now()
	launch(primary)
	pending := 1

	// hasSecond is read here in the main goroutine, before the timer can fire, so
	// the warmth goroutine below never races nextAllowed()'s cursor writes.
	hasSecond := false
	for j := cursor; j < len(r.candidates); j++ {
		if r.candidates[j].Breaker.Snapshot().State != "open" { // non-consuming peek
			hasSecond = true
			break
		}
	}

	type hedgeDecision struct {
		delay time.Duration
		warm  bool
		on    bool
	}
	decisionCh := make(chan hedgeDecision, 1)
	go func() {
		plan := hedgePlanFrom(ctx)
		warm := h.warm(ctx, plan, primary.name)
		delay, canHedge := h.delay(hedgeKey(primary.name, warm), warm)
		// skip-when-warm arm: a warm prefix is already cache-fast, so don't spend a
		// hedge on it at all (D28 rejected-alternative made a togglable arm).
		on := canHedge && hasSecond && !(warm && h.opts.SkipWarm)
		decisionCh <- hedgeDecision{delay: delay, warm: warm, on: on}
	}()

	var (
		timerC        <-chan time.Time
		timer         *time.Timer
		delay         time.Duration
		warm          bool
		fired         bool
		decided       bool // hedge decision finalized: timer armed, or hedging ruled out
		suppress      string
		budgetCharged bool // this route has recorded its one budget outcome
	)
	defer func() {
		if timer != nil {
			timer.Stop()
		}
		// Every route that enters routeHedged records EXACTLY ONE budget outcome, so
		// the denominator is D28's "fraction of routes", not "fraction of routes that
		// reached the timer". If nothing was charged yet — the primary won, failed
		// over, was suppressed, errored or the client aborted BEFORE the async warmth
		// decision was even consumed — charge a non-hedge here. (E36: gating this on
		// `eligible` reintroduced E33 — on a slow scheduler a fast primary returns
		// before the decision goroutine's send is consumed, so `eligible` stays false,
		// nothing records, the window fills only with hedged routes, and it wedges.)
		if !budgetCharged && h.budget != nil {
			h.budget.record(false)
		}
	}()

	// 429 aggregation across every real attempt (mirrors the sequential tail).
	attempted, rateLimited := 0, 0
	var maxRA time.Duration
	consumed := 0

	for pending > 0 {
		select {
		case d := <-decisionCh:
			decisionCh = nil // consume once
			delay, warm = d.delay, d.warm
			if d.on {
				// Fire at t0+delay; the warmth read already spent some of that, so
				// arm for the remaining time (clamped to 0).
				remaining := delay - time.Since(t0)
				if remaining < 0 {
					remaining = 0
				}
				timer = time.NewTimer(remaining)
				timerC = timer.C
			} else {
				if h.budget != nil {
					h.budget.record(false) // decision was "off": a non-hedge route
					budgetCharged = true
				}
				decided = true
				emitHedgeSpan(ctx, false, "", delay, warm)
			}

		case <-timerC:
			timerC = nil // fire once
			budgetCharged = true
			if !h.budget.allow() {
				h.budget.record(false)
				suppress = "budget"
			} else if tgt := nextAllowed(); tgt == nil {
				h.budget.record(false)
				suppress = "no_target"
			} else {
				h.budget.record(true)
				launch(tgt)
				pending++
				fired = true
				h.markFired()
			}
			decided = true
			emitHedgeSpan(ctx, fired, suppress, delay, warm)

		case res := <-out:
			pending--
			consumed++
			if res.err != nil {
				if ctx.Err() != nil { // client went away
					r.reapLosers(started, nil, out, pending, warm)
					return nil, Result{Failover: len(attempts), Attempts: join(attempts), Hedged: fired}, ctx.Err()
				}
				attempted++
				if !isBreakerFailure(res.err) { // 4xx request fault: hard reject, no failover
					attempts = append(attempts, res.cand.name+":rejected")
					spanOutcome(ctx, res.cand.name, "rejected")
					r.reapLosers(started, nil, out, pending, warm)
					return nil, Result{Failover: len(attempts), Attempts: join(attempts), Hedged: fired}, res.err
				}
				outcome := outcomeFor(res.err)
				ra := retryAfterOf(res.err)
				res.cand.Breaker.Failure(ra)
				if errors.Is(res.err, provider.ErrRateLimited) {
					rateLimited++
					if ra > maxRA {
						maxRA = ra
					}
				}
				attempts = append(attempts, res.cand.name+":"+outcome)
				spanOutcome(ctx, res.cand.name, outcome)
				if pending == 0 { // nothing else racing: fail over to the next eligible
					if nxt := nextAllowed(); nxt != nil {
						launch(nxt)
						pending++
					}
				}
				continue
			}
			// Winner: first content-bearing event (point of no return, D11).
			// If the async warmth decision has already landed but we raced past it
			// (the primary won at about the same time), pick up the true warmth
			// NON-BLOCKINGLY so the estimator and reapLosers record under the right
			// (provider, warm) key. Never block on it — E32 keeps warmth off the
			// critical path — so if it has not resolved we keep warm=false (the
			// sample is then attributed to the cold key, a bounded approximation).
			if decisionCh != nil {
				select {
				case d := <-decisionCh:
					decisionCh = nil
					warm = d.warm
				default:
				}
			}
			res.cand.Breaker.Success()
			attempts = append(attempts, res.cand.name+":ok")
			spanOutcome(ctx, res.cand.name, "ok")
			h.record(hedgeKey(res.cand.name, warm), res.ttft)
			if !decided {
				emitHedgeSpan(ctx, fired, suppress, delay, warm)
			}
			winnerCancel := cancelFor(started, res.cand)
			go r.reapLosers(started, res.cand, out, pending, warm) // cancel + drain losers, measure cancel latency, feed censored samples
			ps := &peekStream{inner: res.es, cancel: winnerCancel, eof: res.eof, buf: res.buf}
			return ps, Result{Provider: res.cand.name, Failover: len(attempts) - 1, Attempts: join(attempts), Hedged: fired}, nil
		}
	}

	// No winner: every attempt failed before the first byte.
	if !decided {
		emitHedgeSpan(ctx, fired, suppress, delay, warm)
	}
	if attempted > 0 && rateLimited == attempted {
		return nil, Result{Failover: len(attempts), Attempts: join(attempts), Hedged: fired}, provider.NewRateLimited(maxRA)
	}
	return nil, Result{Failover: len(attempts), Attempts: join(attempts), Hedged: fired}, ErrAllProvidersFailed
}

// cancelFor returns the cancel func of the started attempt for cand.
func cancelFor(started []startedAttempt, cand *Candidate) context.CancelFunc {
	for _, s := range started {
		if s.cand == cand {
			return s.cancel
		}
	}
	return func() {}
}

// reapLosers cancels every started attempt except the winner, then drains the
// remaining in-flight results (they arrive once their context is cancelled) so
// no goroutine or stream leaks, recording each loser's cancel latency on the
// hedger and the worst on a span. `remaining` is the number of results not yet
// consumed by the caller.
//
// E34 — censored estimator feedback. A loser cancelled by a winning hedge is a
// RIGHT-CENSORED TTFT observation: we stopped it at time-at-cancel, so we only
// know its true TTFT was at least that. We feed that lower bound back into the
// LOSER'S OWN estimator key (never the winner's). This matters because the
// losers a hedge cancels are, by construction, the slow-tail requests that
// triggered the hedge. Dropping them (the pre-E34 behaviour) systematically
// deletes the tail from the primary's distribution, so its p95 drifts below the
// real tail, the delay shrinks, and hedging runs away — a feedback COLLAPSE seen
// at a 10% tail. Recording the lower bound instead preserves the tail mass:
// when the tail is fat the hedge fires at a delay already inside the tail, so
// the lower bound lands in the tail and p95 stays there. (We record the lower
// bound rather than excluding because excluding is exactly the censoring that
// collapses.) A loser that actually produced content before the cancel lost the
// race only by a hair; its ttft is real, so we record that instead. A loser
// that failed for a real reason (429/5xx/cut) yields no latency sample.
func (r *Router) reapLosers(started []startedAttempt, winner *Candidate, out <-chan attemptResult, remaining int, warm bool) {
	cancelAt := time.Now()
	startOf := map[*Candidate]time.Time{}
	for _, s := range started {
		startOf[s.cand] = s.start
		if s.cand != winner {
			s.cancel()
		}
	}
	var worst time.Duration
	for i := 0; i < remaining; i++ {
		res := <-out
		d := time.Since(cancelAt)
		r.hedge.recordCancel(d)
		if d > worst {
			worst = d
		}
		if winner != nil { // only a hedge WIN censors a loser; a failure/abort reap does not
			switch {
			case res.err == nil: // produced content but lost the race: real own-sample
				r.hedge.record(hedgeKey(res.cand.name, warm), res.ttft)
			case errors.Is(res.err, context.Canceled): // cancelled by the winner: censored lower bound
				r.hedge.record(hedgeKey(res.cand.name, warm), cancelAt.Sub(startOf[res.cand]))
			} // a genuine failure (429/5xx/cut) is not a TTFT observation — skip
		}
		if res.es != nil { // a loser that had also produced a stream
			_ = res.es.Close()
		}
	}
	if winner != nil && remaining > 0 {
		_, span := telemetry.Tracer().Start(context.Background(), "router.hedge.reap")
		span.SetAttributes(attribute.Int64("flux.hedge.cancel_latency_ms", worst.Milliseconds()))
		span.End()
	}
}

func spanOutcome(ctx context.Context, name, outcome string) {
	_, span := telemetry.Tracer().Start(ctx, "router.attempt")
	span.SetAttributes(
		attribute.String("flux.provider", name),
		attribute.String("flux.outcome", outcome),
	)
	span.End()
}

func emitHedgeSpan(ctx context.Context, fired bool, suppress string, delay time.Duration, warm bool) {
	_, span := telemetry.Tracer().Start(ctx, "router.hedge")
	span.SetAttributes(
		attribute.Bool("flux.hedge.fired", fired),
		attribute.Bool("flux.hedge.warm", warm),
		attribute.Int64("flux.hedge.delay_ms", delay.Milliseconds()),
	)
	if suppress != "" {
		span.SetAttributes(attribute.String("flux.hedge.suppressed", suppress))
	}
	span.End()
}
