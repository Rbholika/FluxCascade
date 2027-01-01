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
