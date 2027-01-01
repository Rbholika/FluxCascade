package router

import (
	"context"
	"io"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
)

// --- hedge-specific fakes ---------------------------------------------------

// delayProvider's stream delays its FIRST event by `delay` (respecting ctx
// cancellation, so a cancelled loser unblocks and leaves no goroutine) and
// counts how many times it was opened.
type delayProvider struct {
	name    string
	delay   time.Duration
	evs     []canonical.Event
	err     error
	started int32
}

func (p *delayProvider) Name() string               { return p.name }
func (p *delayProvider) Wire() canonical.WireFormat { return canonical.WireOpenAI }
func (p *delayProvider) Stream(ctx context.Context, _ *canonical.Request) (provider.EventStream, error) {
	atomic.AddInt32(&p.started, 1)
	if p.err != nil {
		return nil, p.err
	}
	return &delayStream{delay: p.delay, evs: p.evs}, nil
}
func (p *delayProvider) opens() int { return int(atomic.LoadInt32(&p.started)) }

type delayStream struct {
	delay time.Duration
	evs   []canonical.Event
	i     int
	fired bool
}

func (s *delayStream) Next(ctx context.Context) (canonical.Event, error) {
	if !s.fired {
		s.fired = true
		t := time.NewTimer(s.delay)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
			return canonical.Event{}, ctx.Err()
		}
	}
	if s.i < len(s.evs) {
		ev := s.evs[s.i]
		s.i++
		return ev, nil
	}
	return canonical.Event{}, io.EOF
}
func (s *delayStream) Close() error { return nil }

type fakeOracle struct{ warm bool }

func (o fakeOracle) Warm(context.Context, string, string) bool { return o.warm }

// slowOracle simulates a slow warmth backend (e.g. Redis): the lookup must not
// sit on the critical path of a fast primary (E32).
type slowOracle struct {
	delay time.Duration
	warm  bool
}

func (o slowOracle) Warm(context.Context, string, string) bool {
	time.Sleep(o.delay)
	return o.warm
}

// waitLiveZero fails if in-flight hedge attempt goroutines don't drain to zero.
func waitLiveZero(t *testing.T, r *Router) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if atomic.LoadInt64(&r.hedge.live) == 0 {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatalf("hedge attempt goroutines did not drain: live=%d", atomic.LoadInt64(&r.hedge.live))
}

func hedgeOpts(o HedgeOptions) HedgeOptions {
	o.Enabled = true
	if o.Budget == 0 {
		o.Budget = 1.0
	}
	return o
}

// --- tests ------------------------------------------------------------------

// The slow primary is overtaken by the hedge after the delay; the backup wins
// and the result is marked hedged.
func TestHedgeFiresAfterDelayBackupWins(t *testing.T) {
	primary := &delayProvider{name: "primary", delay: 300 * time.Millisecond, evs: []canonical.Event{text("slow")}}
	backup := &delayProvider{name: "backup", evs: []canonical.Event{text("fast-1"), text("fast-2")}}
	r := NewWithOptions(Options{Hedge: hedgeOpts(HedgeOptions{StaticDelay: 15 * time.Millisecond})}, primary, backup)

	es, res, err := r.Route(context.Background(), &canonical.Request{})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if !res.Hedged {
		t.Errorf("Hedged = false, want true")
	}
	if res.Provider != "backup" {
		t.Errorf("Provider = %q, want backup", res.Provider)
	}
	evs, derr := drain(t, es)
	es.Close()
	if derr != nil {
		t.Fatalf("drain: %v", derr)
	}
	if len(evs) != 2 || evs[0].Text != "fast-1" || evs[1].Text != "fast-2" {
		t.Errorf("events = %+v, want fast-1,fast-2", evs)
	}
	if primary.opens() != 1 || backup.opens() != 1 {
		t.Errorf("opens: primary=%d backup=%d, want 1/1", primary.opens(), backup.opens())
	}
	waitLiveZero(t, r) // loser (primary) is cancelled and reaped
}

// The loser's stream is cancelled once the winner produces its first event; no
// attempt goroutine is left behind.
func TestHedgeLoserCancelledNoLeak(t *testing.T) {
	primary := &delayProvider{name: "primary", delay: time.Second, evs: []canonical.Event{text("slow")}}
	backup := &delayProvider{name: "backup", evs: []canonical.Event{text("fast")}}
	r := NewWithOptions(Options{Hedge: hedgeOpts(HedgeOptions{StaticDelay: 10 * time.Millisecond})}, primary, backup)

	es, res, err := r.Route(context.Background(), &canonical.Request{})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	if _, derr := drain(t, es); derr != nil {
		t.Fatalf("drain: %v", derr)
	}
	es.Close()
	if res.Provider != "backup" {
		t.Fatalf("Provider = %q, want backup", res.Provider)
	}
	waitLiveZero(t, r)
}

// When the primary produces its first byte before the hedge delay, no hedge is
// fired and the backup is never opened (D28: never hedge after the first byte).
func TestHedgeNotFiredWhenPrimaryFast(t *testing.T) {
	primary := &delayProvider{name: "primary", evs: []canonical.Event{text("quick")}}
	backup := &delayProvider{name: "backup", evs: []canonical.Event{text("unused")}}
	r := NewWithOptions(Options{Hedge: hedgeOpts(HedgeOptions{StaticDelay: 200 * time.Millisecond})}, primary, backup)

	es, res, err := r.Route(context.Background(), &canonical.Request{})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	drain(t, es)
	es.Close()
	if res.Hedged {
		t.Errorf("Hedged = true, want false (primary was fast)")
	}
	if backup.opens() != 0 {
		t.Errorf("backup opened %d times, want 0", backup.opens())
	}
	waitLiveZero(t, r)
}

// A slow warmth lookup must NOT delay a fast primary's first byte (E32): warmth
// is resolved concurrently and only arms the hedge timer.
func TestHedgeWarmthDoesNotBlockFastPrimary(t *testing.T) {
	primary := &delayProvider{name: "primary", evs: []canonical.Event{text("quick")}}
	backup := &delayProvider{name: "backup", evs: []canonical.Event{text("unused")}}
	r := NewWithOptions(Options{Hedge: hedgeOpts(HedgeOptions{
		StaticDelay: 10 * time.Millisecond,
		Oracle:      slowOracle{delay: 300 * time.Millisecond}, // a slow Redis
	})}, primary, backup)

	ctx := WithHedgePlan(context.Background(), HedgePlan{PrefixHash: "deadbeef"})
	start := time.Now()
	es, res, err := r.Route(ctx, &canonical.Request{})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	elapsed := time.Since(start)
	drain(t, es)
	es.Close()
	if elapsed > 150*time.Millisecond {
		t.Errorf("route took %v; the 300ms warmth lookup was on the critical path", elapsed)
	}
	if res.Hedged {
		t.Errorf("Hedged = true, want false (fast primary)")
	}
	if backup.opens() != 0 {
		t.Errorf("backup opened %d times, want 0", backup.opens())
	}
	waitLiveZero(t, r)
}

// A warm prefix with SkipWarm suppresses the hedge entirely.
func TestHedgeSkipWhenWarm(t *testing.T) {
	primary := &delayProvider{name: "primary", delay: 20 * time.Millisecond, evs: []canonical.Event{text("p")}}
	backup := &delayProvider{name: "backup", evs: []canonical.Event{text("b")}}
	r := NewWithOptions(Options{Hedge: hedgeOpts(HedgeOptions{
		StaticDelay: 5 * time.Millisecond,
		SkipWarm:    true,
		Oracle:      fakeOracle{warm: true},
	})}, primary, backup)

	ctx := WithHedgePlan(context.Background(), HedgePlan{PrefixHash: "deadbeef"})
	es, res, err := r.Route(ctx, &canonical.Request{})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	drain(t, es)
	es.Close()
	if res.Hedged {
		t.Errorf("Hedged = true, want false (skip-when-warm)")
	}
	if backup.opens() != 0 {
		t.Errorf("backup opened %d times, want 0 (warm skip)", backup.opens())
	}
	waitLiveZero(t, r)
}

// No hedge is fired into a provider whose breaker is open.
func TestHedgeNotIntoOpenBreaker(t *testing.T) {
	primary := &delayProvider{name: "primary", delay: 20 * time.Millisecond, evs: []canonical.Event{text("p")}}
	backup := &delayProvider{name: "backup", evs: []canonical.Event{text("b")}}
	r := NewWithOptions(Options{BreakerFailures: 1, Hedge: hedgeOpts(HedgeOptions{StaticDelay: 5 * time.Millisecond})}, primary, backup)
	r.candidates[1].Breaker.Failure(0) // trip the backup's breaker open

	es, res, err := r.Route(context.Background(), &canonical.Request{})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	drain(t, es)
	es.Close()
	if res.Hedged {
		t.Errorf("Hedged = true, want false (backup breaker open)")
	}
	if backup.opens() != 0 {
		t.Errorf("backup opened %d times, want 0 (breaker open)", backup.opens())
	}
	waitLiveZero(t, r)
}

// A primary 429 before the hedge delay fails over to the backup, unchanged.
func TestHedgePrimary429FailsOver(t *testing.T) {
	primary := &delayProvider{name: "primary", err: provider.NewRateLimited(0)}
	backup := &delayProvider{name: "backup", evs: []canonical.Event{text("b")}}
	r := NewWithOptions(Options{BreakerFailures: 5, Hedge: hedgeOpts(HedgeOptions{StaticDelay: 200 * time.Millisecond})}, primary, backup)

	es, res, err := r.Route(context.Background(), &canonical.Request{})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	evs, _ := drain(t, es)
	es.Close()
	if res.Provider != "backup" {
		t.Errorf("Provider = %q, want backup", res.Provider)
	}
	if len(evs) != 1 || evs[0].Text != "b" {
		t.Errorf("events = %+v, want [b]", evs)
	}
	waitLiveZero(t, r)
}

// Budget caps the hedge rate: once the rolling window is full of hedges, further
// routes are suppressed (and do not open the backup).
func TestHedgeBudgetSuppresses(t *testing.T) {
	primary := &delayProvider{name: "primary", delay: 30 * time.Millisecond, evs: []canonical.Event{text("p")}}
	backup := &delayProvider{name: "backup", evs: []canonical.Event{text("b")}}
	r := NewWithOptions(Options{Hedge: hedgeOpts(HedgeOptions{
		StaticDelay:  5 * time.Millisecond,
		Budget:       0.1,
		BudgetWindow: 10, // limit = floor(0.1*10) = 1 hedge per window
	})}, primary, backup)

	// Route 1: hedge fires, backup wins.
	es1, res1, _ := r.Route(context.Background(), &canonical.Request{})
	drain(t, es1)
	es1.Close()
	if !res1.Hedged {
		t.Fatalf("route 1 Hedged = false, want true")
	}
	// Route 2: budget exhausted, hedge suppressed, slow primary wins.
	es2, res2, _ := r.Route(context.Background(), &canonical.Request{})
	drain(t, es2)
	es2.Close()
	if res2.Hedged {
		t.Errorf("route 2 Hedged = true, want false (budget)")
	}
	if res2.Provider != "primary" {
		t.Errorf("route 2 Provider = %q, want primary", res2.Provider)
	}
	if got := backup.opens(); got != 1 {
		t.Errorf("backup opened %d times, want 1 (only route 1)", got)
	}
	waitLiveZero(t, r)
}

// With hedging OFF, the router must behave exactly like the sequential path:
// the primary's scripted events pass through byte-for-byte and nothing is hedged.
func TestHedgingOffByteIdentical(t *testing.T) {
	want := []canonical.Event{text("hello"), text(" world"), {Type: canonical.EventUsage, Usage: &canonical.Usage{InputTokens: 3}}}
	primary := &okProvider{name: "primary", evs: want}
	backup := &okProvider{name: "backup", evs: []canonical.Event{text("nope")}}
	r := NewWithOptions(Options{}, primary, backup) // hedging off

	es, res, err := r.Route(context.Background(), &canonical.Request{})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	got, derr := drain(t, es)
	es.Close()
	if derr != nil {
		t.Fatalf("drain: %v", derr)
	}
	if res.Hedged {
		t.Errorf("Hedged = true with hedging off")
	}
	if res.Provider != "primary" {
		t.Errorf("Provider = %q, want primary", res.Provider)
	}
	if len(got) != len(want) {
		t.Fatalf("got %d events, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i].Type != want[i].Type || got[i].Text != want[i].Text {
			t.Errorf("event %d = %+v, want %+v", i, got[i], want[i])
		}
	}
	if backup.got != nil {
		t.Errorf("backup was called; sequential path should not have failed over")
	}
}

// --- estimator + budget unit tests -----------------------------------------

func TestHedgerDelayWarmColdSplit(t *testing.T) {
	h := newHedger(HedgeOptions{Enabled: true, Budget: 0.5, MinSamples: 10})

	// No samples and no static delay => hedging cannot proceed.
	if _, ok := h.delay(hedgeKey("p", false), false); ok {
		t.Errorf("delay ok with no samples and no static delay, want not ok")
	}

	// Feed 1..100ms to both warm and cold keys.
	for i := 1; i <= 100; i++ {
		d := time.Duration(i) * time.Millisecond
		h.record(hedgeKey("p", false), d)
		h.record(hedgeKey("p", true), d)
	}
	cold, ok := h.delay(hedgeKey("p", false), false)
	if !ok || cold != 95*time.Millisecond {
		t.Errorf("cold delay = %v (ok=%v), want 95ms (p95)", cold, ok)
	}
	warm, ok := h.delay(hedgeKey("p", true), true)
	if !ok || warm != 99*time.Millisecond {
		t.Errorf("warm delay = %v (ok=%v), want 99ms (p99)", warm, ok)
	}
	if warm <= cold {
		t.Errorf("warm delay %v should exceed cold %v", warm, cold)
	}
}

// D28.1: a UNIMODAL distribution yields no qualifying gap, so the gap rule falls
// back to the percentile (cold p95) — unchanged from the default rule.
func TestHedgerGapRuleUnimodalFallsBackToPercentile(t *testing.T) {
	h := newHedger(HedgeOptions{Enabled: true, Budget: 0.5, MinSamples: 10, DelayRule: "gap", GapRatio: 3.0, GapMinSamples: 10})
	for i := 1; i <= 100; i++ { // 1..100ms, smooth — no 3× adjacent jump in the upper half
		h.record(hedgeKey("p", false), time.Duration(i)*time.Millisecond)
	}
	got, ok := h.delay(hedgeKey("p", false), false)
	if !ok || got != 95*time.Millisecond {
		t.Errorf("unimodal gap delay = %v (ok=%v), want 95ms (percentile fallback)", got, ok)
	}
}

// D28.1: a clearly BIMODAL distribution (a fast mode ~10ms, a slow mode ~500ms,
// a >3× gap between them) sets the delay at the upper edge of the FAST mode, not
// the p95 (which at a ~15% slow fraction would sit in the slow mode).
func TestHedgerGapRuleBimodalPicksFastEdge(t *testing.T) {
	h := newHedger(HedgeOptions{Enabled: true, Budget: 0.5, MinSamples: 10, DelayRule: "gap", GapRatio: 3.0, GapMinSamples: 10})
	for i := 0; i < 85; i++ { // fast mode: 8..12ms
		h.record(hedgeKey("p", false), time.Duration(8+i%5)*time.Millisecond)
	}
	for i := 0; i < 15; i++ { // slow mode: 500..514ms (>3× the fast edge)
		h.record(hedgeKey("p", false), time.Duration(500+i)*time.Millisecond)
	}
	got, ok := h.delay(hedgeKey("p", false), false)
	if !ok {
		t.Fatalf("gap delay not ok")
	}
	// Upper edge of the fast mode is ~12ms; must be well below the slow mode and
	// well below the p95 (which sits at ~500ms with 15% slow).
	if got < 8*time.Millisecond || got > 20*time.Millisecond {
		t.Errorf("bimodal gap delay = %v, want the fast-mode edge (~12ms)", got)
	}
	if p95 := h.est[hedgeKey("p", false)].percentile(95); got >= p95 {
		t.Errorf("gap delay %v should be below p95 %v (the point of the gap rule)", got, p95)
	}
}

// D28.1 edge case: when the SLOW mode is the majority (>50%), the median lands
// inside the slow mode, so the fast→slow boundary is BELOW the median and the
// upper-half-only scan never sees it → no gap → percentile fallback. (Documented
// in ADR D28.1.) The gap rule must not then pick a fast-mode edge it can't see.
func TestHedgerGapRuleMajoritySlowFallsBack(t *testing.T) {
	h := newHedger(HedgeOptions{Enabled: true, Budget: 0.5, MinSamples: 10, DelayRule: "gap", GapRatio: 3.0, GapMinSamples: 10})
	for i := 0; i < 40; i++ { // fast mode: 8..12ms (minority)
		h.record(hedgeKey("p", false), time.Duration(8+i%5)*time.Millisecond)
	}
	for i := 0; i < 60; i++ { // slow mode: 500..514ms (MAJORITY ⇒ median is slow)
		h.record(hedgeKey("p", false), time.Duration(500+i%15)*time.Millisecond)
	}
	ring := h.est[hedgeKey("p", false)]
	if _, ok := ring.gapEdge(3.0); ok {
		t.Errorf("gapEdge found a gap with the median inside the slow mode; want fallback")
	}
	got, ok := h.delay(hedgeKey("p", false), false)
	if !ok || got != ring.percentile(coldPercentile) {
		t.Errorf("majority-slow delay = %v (ok=%v), want p95 fallback %v", got, ok, ring.percentile(coldPercentile))
	}
}

func TestHedgerStaticFallback(t *testing.T) {
	h := newHedger(HedgeOptions{Enabled: true, Budget: 0.5, MinSamples: 5, StaticDelay: 42 * time.Millisecond})
	d, ok := h.delay(hedgeKey("p", false), false)
	if !ok || d != 42*time.Millisecond {
		t.Errorf("delay = %v (ok=%v), want 42ms static", d, ok)
	}
}

func TestBudgetWindow(t *testing.T) {
	b := newBudgetWindow(10, 0.2) // limit = 2
	if !b.allow() {
		t.Fatalf("allow() false on empty window")
	}
	b.record(true)
	b.record(true)
	if b.allow() {
		t.Errorf("allow() true after 2 hedges (limit 2)")
	}
	b.record(false)
	if b.allow() {
		t.Errorf("allow() true while 2 hedges still in window")
	}
}

func TestHedgerOffWhenDisabled(t *testing.T) {
	if newHedger(HedgeOptions{Enabled: false, Budget: 0.5}).on() {
		t.Errorf("on() true when disabled")
	}
	if newHedger(HedgeOptions{Enabled: true, Budget: 0}).on() {
		t.Errorf("on() true with zero budget")
	}
	if !newHedger(HedgeOptions{Enabled: true, Budget: 0.05}).on() {
		t.Errorf("on() false when enabled with budget")
	}
}

// --- E33/E34 regression: budget wedge + estimator censoring ------------------

// tailEveryProvider returns a slow ("tail") first event on every everyN-th call
// and a fast ("base") one otherwise — a deterministic 1/everyN tail with no RNG,
// so percentile assertions are stable.
type tailEveryProvider struct {
	name       string
	base, tail time.Duration
	everyN     int
	evs        []canonical.Event
	n          int32
	started    int32
}

func (p *tailEveryProvider) Name() string               { return p.name }
func (p *tailEveryProvider) Wire() canonical.WireFormat { return canonical.WireOpenAI }
func (p *tailEveryProvider) Stream(ctx context.Context, _ *canonical.Request) (provider.EventStream, error) {
	atomic.AddInt32(&p.started, 1)
	n := atomic.AddInt32(&p.n, 1)
	d := p.base
	if int(n)%p.everyN == 0 {
		d = p.tail
	}
	return &delayStream{delay: d, evs: p.evs}, nil
}

// estKey reads one estimator key's sample count and p95 under the hedger lock.
func estKey(h *hedger, key string) (count int, p95 time.Duration) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if ring := h.est[key]; ring != nil {
		return ring.count, ring.percentile(95)
	}
	return 0, 0
}

// waitEstCount polls until a key reaches wantCount (reapLosers records on a
// goroutine after Route returns), or fails.
func waitEstCount(t *testing.T, h *hedger, key string, wantCount int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if c, _ := estKey(h, key); c >= wantCount {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	c, _ := estKey(h, key)
	t.Fatalf("estimator key %q reached count=%d, want >= %d", key, c, wantCount)
}

// E34 (a)+(b): when a hedge wins, the cancelled primary is recorded as a
// CENSORED lower bound under the PRIMARY's own key — never the winner's ttft,
// and never on the winner's key. This is the chosen censoring behaviour
// (time-at-cancel as a lower bound) over dropping the sample.
func TestHedgeBackupWinCensorsPrimaryOwnKey(t *testing.T) {
	primary := &delayProvider{name: "primary", delay: 300 * time.Millisecond, evs: []canonical.Event{text("slow")}}
	backup := &delayProvider{name: "backup", evs: []canonical.Event{text("fast")}}
	r := NewWithOptions(Options{Hedge: hedgeOpts(HedgeOptions{
		StaticDelay: 15 * time.Millisecond,
		Oracle:      fakeOracle{warm: false}, // cold keys
	})}, primary, backup)

	ctx := WithHedgePlan(context.Background(), HedgePlan{PrefixHash: "deadbeef"})
	es, res, err := r.Route(ctx, &canonical.Request{})
	if err != nil {
		t.Fatalf("route: %v", err)
	}
	drain(t, es)
	es.Close()
	if res.Provider != "backup" {
		t.Fatalf("winner = %q, want backup", res.Provider)
	}
	waitLiveZero(t, r)
	waitEstCount(t, r.hedge, "primary|cold", 1)

	// The winner's real (fast) ttft is on the BACKUP key only.
	bc, _ := estKey(r.hedge, "backup|cold")
	if bc != 1 {
		t.Errorf("backup|cold count = %d, want 1 (winner's own sample)", bc)
	}
	// The primary key holds exactly one CENSORED lower bound: at least the hedge
	// delay (it was cancelled no earlier than that) and well under the 300ms it
	// would have taken — proving it is a lower bound, not the real value, and not
	// the backup's tiny ttft leaking onto the primary key.
	pc, pv := estKey(r.hedge, "primary|cold")
	if pc != 1 {
		t.Fatalf("primary|cold count = %d, want 1 (censored lower bound)", pc)
	}
	if pv < 10*time.Millisecond || pv > 250*time.Millisecond {
		t.Errorf("primary|cold censored sample = %v, want in [10ms,250ms) (lower bound at time-at-cancel)", pv)
	}
}

// E34 (c): at a fat (10%) tail the primary's p95 estimate must STAY in the tail
// region. Dropping hedged losers (pre-E34) deletes the tail and collapses p95 to
// the base; feeding the censored lower bound keeps the tail mass, so the delay
// never runs away.
func TestHedgeNoFeedbackCollapseAtFatTail(t *testing.T) {
	primary := &tailEveryProvider{name: "primary", base: 1 * time.Millisecond, tail: 40 * time.Millisecond, everyN: 10, evs: []canonical.Event{text("p")}}
	backup := &delayProvider{name: "backup", evs: []canonical.Event{text("b")}}
	r := NewWithOptions(Options{Hedge: hedgeOpts(HedgeOptions{
		StaticDelay: 10 * time.Millisecond, // between base and tail
		MinSamples:  30,
		Budget:      1.0, // no budget cap: if collapse were possible it would be unconstrained
		Oracle:      fakeOracle{warm: false},
	})}, primary, backup)

	ctx := WithHedgePlan(context.Background(), HedgePlan{PrefixHash: "cold"})
	for i := 0; i < 150; i++ {
		es, _, err := r.Route(ctx, &canonical.Request{})
		if err != nil {
			t.Fatalf("route %d: %v", i, err)
		}
		drain(t, es)
		es.Close()
	}
	waitLiveZero(t, r)

	count, p95 := estKey(r.hedge, "primary|cold")
	if count < 100 {
		t.Fatalf("primary|cold count = %d, want >= 100", count)
	}
	// Base is 1ms; a collapse would pull p95 down to ~1ms. The censored lower
	// bounds (~the 10ms hedge delay) keep it in the tail region.
	if p95 < 8*time.Millisecond {
		t.Errorf("primary|cold p95 = %v, want >= 8ms (tail preserved, no collapse)", p95)
	}
	if atomic.LoadInt64(&r.hedge.firedTotal) == 0 {
		t.Errorf("no hedge ever fired; test did not exercise the censoring path")
	}
}

// D28.1: with the gap rule the delay sits at the fast-mode edge, so EVERY
// slow-mode request wants to hedge. When the slow fraction exceeds the budget,
// the budget must ration hedges to ≈ the budget rate and never above.
func TestHedgeGapRuleRespectsBudget(t *testing.T) {
	primary := &tailEveryProvider{name: "primary", base: 1 * time.Millisecond, tail: 40 * time.Millisecond, everyN: 2, evs: []canonical.Event{text("p")}} // 50% slow ≫ budget
	backup := &delayProvider{name: "backup", evs: []canonical.Event{text("b")}}
	r := NewWithOptions(Options{Hedge: hedgeOpts(HedgeOptions{
		DelayRule:     "gap",
		GapRatio:      3.0,
		GapMinSamples: 20,
		MinSamples:    20,
		Budget:        0.1, // window 20 ⇒ limit 2 ⇒ ≈10% sustained
		BudgetWindow:  20,
		Oracle:        fakeOracle{warm: false},
	})}, primary, backup)

	ctx := WithHedgePlan(context.Background(), HedgePlan{PrefixHash: "cold"})
	const routes = 200
	for i := 0; i < routes; i++ {
		es, _, err := r.Route(ctx, &canonical.Request{})
		if err != nil {
			t.Fatalf("route %d: %v", i, err)
		}
		drain(t, es)
		es.Close()
	}
	waitLiveZero(t, r)

	fired := atomic.LoadInt64(&r.hedge.firedTotal)
	rate := float64(fired) / float64(routes)
	if rate > 0.10+0.03 { // never above budget (small slack for the rolling window)
		t.Errorf("hedge rate %.3f exceeds budget 0.10 — budget did not ration the gap rule", rate)
	}
	if fired < 8 { // but clearly engaged (not wedged / not unimodal-fallback-to-huge-delay)
		t.Errorf("gap rule fired only %d times in %d routes; expected ≈ budget rate", fired, routes)
	}
}

// E33 regression: with many fast-primary routes and a steady minority of slow
// ones, hedging must keep firing at roughly the budget rate and never wedge
// shut. Pre-E33 the budget window recorded only timer-reaching routes, so it
// filled with hedges and allow() jammed after `limit` fires.
func TestHedgeBudgetDoesNotWedge(t *testing.T) {
	primary := &tailEveryProvider{name: "primary", base: 1 * time.Millisecond, tail: 30 * time.Millisecond, everyN: 2, evs: []canonical.Event{text("p")}}
	backup := &delayProvider{name: "backup", evs: []canonical.Event{text("b")}}
	r := NewWithOptions(Options{Hedge: hedgeOpts(HedgeOptions{
		StaticDelay:  8 * time.Millisecond,
		MinSamples:   1 << 30, // never reached ⇒ delay is always the static 8ms, isolating the BUDGET from estimator drift
		Budget:       0.1,     // window 20 => limit 2
		BudgetWindow: 20,
		// Slow oracle (5ms) so the fast primary (1ms) DETERMINISTICALLY wins before
		// the async warmth decision resolves — the E36 path — instead of relying on
		// goroutine scheduling (which made this flaky under CI -race).
		Oracle: slowOracle{delay: 5 * time.Millisecond},
	})}, primary, backup)

	ctx := WithHedgePlan(context.Background(), HedgePlan{PrefixHash: "cold"})
	const routes = 120
	for i := 0; i < routes; i++ {
		es, _, err := r.Route(ctx, &canonical.Request{})
		if err != nil {
			t.Fatalf("route %d: %v", i, err)
		}
		drain(t, es)
		es.Close()
	}
	waitLiveZero(t, r)

	fired := atomic.LoadInt64(&r.hedge.firedTotal)
	// Old wedge bug: stuck at the window limit (2). Healthy: ~budget rate (10% of
	// 120 = ~12), far above the wedge cap and not a runaway.
	if fired < 6 {
		t.Errorf("fired_total = %d over %d routes; budget wedged shut (limit was 2)", fired, routes)
	}
	if fired > 40 {
		t.Errorf("fired_total = %d over %d routes; hedging ran away past the ~10%% budget", fired, routes)
	}
}

// E36 regression (deterministic): with a slow warmth oracle, a fast primary ALWAYS
// wins before the async hedge decision is consumed, so those routes return without
// ever touching the decision/timer. Each such route must still charge the budget
// DENOMINATOR as a non-hedge; if it doesn't, the rolling window fills only with the
// slow routes that hedge and wedges shut after `limit`. No goroutine-ordering luck:
// the 40ms oracle guarantees the 1ms primary wins first on every fast route.
func TestHedgeBudgetChargesWhenPrimaryWinsBeforeDecision(t *testing.T) {
	primary := &tailEveryProvider{name: "primary", base: 1 * time.Millisecond, tail: 60 * time.Millisecond, everyN: 3, evs: []canonical.Event{text("p")}}
	backup := &delayProvider{name: "backup", evs: []canonical.Event{text("b")}}
	r := NewWithOptions(Options{Hedge: hedgeOpts(HedgeOptions{
		StaticDelay:  8 * time.Millisecond,
		MinSamples:   1 << 30, // static delay always ⇒ this tests the budget denominator, not estimator drift
		Budget:       0.1,     // window 20 => limit 2
		BudgetWindow: 20,
		// Decision lands at 40ms: well after the 1ms fast primary wins (the E36 path),
		// but before the 61ms slow primary, so slow routes still hedge.
		Oracle: slowOracle{delay: 40 * time.Millisecond},
	})}, primary, backup)

	ctx := WithHedgePlan(context.Background(), HedgePlan{PrefixHash: "cold"})
	const routes = 120
	for i := 0; i < routes; i++ {
		es, _, err := r.Route(ctx, &canonical.Request{})
		if err != nil {
			t.Fatalf("route %d: %v", i, err)
		}
		drain(t, es)
		es.Close()
	}
	waitLiveZero(t, r)

	fired := atomic.LoadInt64(&r.hedge.firedTotal)
	// ~⅓ of routes are slow and want to hedge, but budget caps at ~10% ⇒ ~15 fires.
	// The wedge bug pinned this at 2 (the window limit). Healthy: clearly above.
	if fired < 6 {
		t.Errorf("fired_total = %d over %d routes; budget wedged (fast-win routes did not charge the denominator)", fired, routes)
	}
	if fired > 40 {
		t.Errorf("fired_total = %d over %d routes; hedging ran away past the ~10%% budget", fired, routes)
	}
}
