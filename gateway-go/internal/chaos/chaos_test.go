package chaos

import (
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand"
	"testing"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/telemetry"
)

// TestCRNUniformityRegression guards E35: crnUnit draws must be ≈uniform. The
// original FNV-1a-only map clustered the draws (weak high-bit avalanche on
// prefix-sharing inputs); the splitmix64 finalizer fixes it. We check a 20-bin
// chi-square over ≥10k pseudo-random nonces and that the PTTFTTail=0.03 tail-hit
// fraction lands within a binomial tolerance of 3%.
func TestCRNUniformityRegression(t *testing.T) {
	const (
		n     = 20000
		bins  = 20
		seed  = 12345
		pTail = 0.03
	)
	var counts [bins]int
	rng := rand.New(rand.NewSource(1)) // fixed ⇒ deterministic test
	tailHits := 0
	for i := 0; i < n; i++ {
		nonce := fmt.Sprintf("req-%d-%x", i, rng.Int63())
		u := crnUnit(seed, nonce, 't')
		if u < 0 || u >= 1 {
			t.Fatalf("draw out of [0,1): %v", u)
		}
		counts[int(u*bins)]++
		if u < pTail {
			tailHits++
		}
	}
	exp := float64(n) / bins
	chi2 := 0.0
	for _, c := range counts {
		d := float64(c) - exp
		chi2 += d * d / exp
	}
	// df = 19; χ²_0.999(19) ≈ 43.82. Above ⇒ clustered (the E35 bug would hit ~thousands).
	if chi2 > 43.82 {
		t.Errorf("chi-square = %.1f over %d bins > 43.82 — draws not uniform (E35)", chi2, bins)
	}
	phat := float64(tailHits) / n
	tol := 4 * math.Sqrt(pTail*(1-pTail)/n) // binomial 4σ
	if math.Abs(phat-pTail) > tol {
		t.Errorf("tail-hit rate %.4f not within %.4f of %.2f", phat, tol, pTail)
	}
}

type fakeStream struct {
	evs []canonical.Event
	i   int
}

func (s *fakeStream) Next(context.Context) (canonical.Event, error) {
	if s.i < len(s.evs) {
		ev := s.evs[s.i]
		s.i++
		return ev, nil
	}
	return canonical.Event{}, io.EOF
}
func (s *fakeStream) Close() error { return nil }

type fakeProvider struct{ calls int }

func (p *fakeProvider) Name() string               { return "inner" }
func (p *fakeProvider) Wire() canonical.WireFormat { return canonical.WireOpenAI }
func (p *fakeProvider) Stream(context.Context, *canonical.Request) (provider.EventStream, error) {
	p.calls++
	return &fakeStream{evs: []canonical.Event{{Type: canonical.EventTextDelta, Text: "ok"}}}, nil
}

func TestDeterministicWithSameSeed(t *testing.T) {
	prof := Profile{P429: 0.5, PMidstreamCut: 0.3}
	runSeq := func() []bool {
		c := New(&fakeProvider{}, prof, 42)
		var got []bool
		for i := 0; i < 20; i++ {
			_, err := c.Stream(context.Background(), &canonical.Request{})
			got = append(got, errors.Is(err, provider.ErrRateLimited))
		}
		return got
	}
	a, b := runSeq(), runSeq()
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("same seed produced different fault sequences at %d", i)
		}
	}
}

func TestInject429(t *testing.T) {
	c := New(&fakeProvider{}, Profile{P429: 1, RetryAfterS: 3}, 1)
	_, err := c.Stream(context.Background(), &canonical.Request{})
	var rl *provider.RateLimitError
	if !errors.As(err, &rl) {
		t.Fatalf("want a RateLimitError, got %v", err)
	}
	if rl.RetryAfter != 3*time.Second {
		t.Fatalf("retry-after = %v, want 3s", rl.RetryAfter)
	}
}

func TestExtraTTFTRespectsCancel(t *testing.T) {
	c := New(&fakeProvider{}, Profile{ExtraTTFTMs: 10_000}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // already cancelled: must not sleep 10s
	start := time.Now()
	_, err := c.Stream(ctx, &canonical.Request{})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("extra-TTFT delay ignored cancellation")
	}
}

func TestTailTTFTRespectsCancel(t *testing.T) {
	// PTTFTTail=1 => every active call gets the tail delay; a cancelled context
	// must still short-circuit it (same contract as ExtraTTFTMs).
	c := New(&fakeProvider{}, Profile{PTTFTTail: 1, TailTTFTMs: 10_000}, 1)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	start := time.Now()
	if _, err := c.Stream(ctx, &canonical.Request{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("want context.Canceled, got %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("tail-TTFT delay ignored cancellation")
	}
}

func TestTailTTFTZeroFractionNoDelay(t *testing.T) {
	// PTTFTTail=0 => the tail never fires; the call opens promptly.
	c := New(&fakeProvider{}, Profile{PTTFTTail: 0, TailTTFTMs: 10_000}, 1)
	start := time.Now()
	if _, err := c.Stream(context.Background(), &canonical.Request{}); err != nil {
		t.Fatalf("stream: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("tail delay fired with PTTFTTail=0")
	}
}

func TestCacheAwareTailOnlyOnMiss(t *testing.T) {
	// PTTFTTail=1 => every active call would tail; CacheAware restricts that to a
	// cache MISS. A warm prefix (System seen before) is a hit and pays no tail.
	c := New(&fakeProvider{}, Profile{PTTFTTail: 1, TailTTFTMs: 10_000, CacheAware: true}, 1)
	cold := &canonical.Request{System: "unique-cold-prefix"}
	warm := &canonical.Request{System: "repeated-warm-prefix"}

	// First warm call is a miss (records the prefix) — would tail; use a cancelled
	// ctx so we don't actually sleep, and confirm the tail path is taken.
	cctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Stream(cctx, warm); !errors.Is(err, context.Canceled) {
		t.Fatalf("first warm (miss) should hit the tail delay; got %v", err)
	}
	if _, err := c.Stream(cctx, cold); !errors.Is(err, context.Canceled) {
		t.Fatalf("cold (miss) should hit the tail delay; got %v", err)
	}
	// Second warm call is a HIT => no tail => opens promptly even with a live ctx.
	start := time.Now()
	if _, err := c.Stream(context.Background(), warm); err != nil {
		t.Fatalf("warm hit stream: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("warm cache hit still paid the tail")
	}
}

func TestCRNDrawsDeterministicAndPure(t *testing.T) {
	seed, nonce := int64(777), "m123"
	tl, jt := crnDraws(seed, nonce)
	tl2, jt2 := crnDraws(seed, nonce)
	if tl != tl2 || jt != jt2 {
		t.Fatalf("crnDraws not deterministic: (%v,%v) vs (%v,%v)", tl, jt, tl2, jt2)
	}
	if tl < 0 || tl >= 1 || jt < 0 || jt >= 1 {
		t.Fatalf("draws out of [0,1): tail=%v jitter=%v", tl, jt)
	}
	if a, _ := crnDraws(seed, "m124"); a == tl {
		t.Errorf("draw insensitive to nonce")
	}
	if a, _ := crnDraws(778, nonce); a == tl {
		t.Errorf("draw insensitive to seed")
	}
	if tl == jt {
		t.Errorf("tail and jitter draws not domain-separated")
	}
}

// The tail DECISION for a nonce must be a function of (seed, nonce) only — not of
// the provider's RNG state. Two providers with the same seed but different call
// histories must agree, which is what lets every sweep arm see the same slow
// requests (common random numbers). The cancelled-ctx trick observes whether the
// (tail) delay path is taken without actually sleeping.
func TestCRNTailDecisionIndependentOfCallOrder(t *testing.T) {
	seed, nonce := int64(99), "m7"
	dtail, _ := crnDraws(seed, nonce)

	nonceCtx := func(cancelled bool) context.Context {
		ctx := context.Background()
		if cancelled {
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			cancel()
		}
		return telemetry.WithRequestNonce(ctx, nonce)
	}
	// Desync a provider's RNG by N calls. roll() (which advances the RNG) runs
	// before any delay, so a cancelled, nonce-less ctx advances the RNG without
	// ever sleeping on an injected delay.
	cancelled := func() context.Context {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		return ctx
	}
	desync := func(p *Provider, n int) {
		for i := 0; i < n; i++ {
			_, _ = p.Stream(cancelled(), &canonical.Request{})
		}
	}

	// Threshold just above the draw ⇒ the tail MUST fire for this nonce on any
	// provider regardless of how many prior calls advanced its RNG.
	profOn := Profile{PTTFTTail: dtail + 1e-6, TailTTFTMs: 10_000}
	p1 := New(&fakeProvider{}, profOn, seed)
	p2 := New(&fakeProvider{}, profOn, seed)
	desync(p2, 37)
	_, e1 := p1.Stream(nonceCtx(true), &canonical.Request{})
	_, e2 := p2.Stream(nonceCtx(true), &canonical.Request{})
	if !errors.Is(e1, context.Canceled) || !errors.Is(e2, context.Canceled) {
		t.Fatalf("tail should fire for the nonce on both arms: e1=%v e2=%v", e1, e2)
	}

	// Threshold just below the draw ⇒ the tail must NOT fire: opens promptly even
	// on a live ctx, again independent of call order.
	if dtail > 1e-6 {
		profOff := Profile{PTTFTTail: dtail - 1e-6, TailTTFTMs: 10_000}
		q1 := New(&fakeProvider{}, profOff, seed)
		q2 := New(&fakeProvider{}, profOff, seed)
		desync(q2, 5)
		start := time.Now()
		if _, err := q1.Stream(nonceCtx(false), &canonical.Request{}); err != nil {
			t.Fatalf("q1 should open (no tail): %v", err)
		}
		if _, err := q2.Stream(nonceCtx(false), &canonical.Request{}); err != nil {
			t.Fatalf("q2 should open (no tail): %v", err)
		}
		if time.Since(start) > time.Second {
			t.Fatal("tail fired below the draw")
		}
	}
}

func TestMidstreamCut(t *testing.T) {
	c := New(&fakeProvider{}, Profile{PMidstreamCut: 1}, 1)
	es, err := c.Stream(context.Background(), &canonical.Request{})
	if err != nil {
		t.Fatalf("stream should open, got %v", err)
	}
	// First event forwarded, then an upstream error mid-stream (no failover).
	if ev, err := es.Next(context.Background()); err != nil || ev.Text != "ok" {
		t.Fatalf("first event: %+v %v", ev, err)
	}
	if _, err := es.Next(context.Background()); !errors.Is(err, provider.ErrUpstream) {
		t.Fatalf("want ErrUpstream mid-stream, got %v", err)
	}
}

func TestWindowLimitsInjection(t *testing.T) {
	// window=1: only the first call injects, later calls pass through clean.
	c := New(&fakeProvider{}, Profile{P429: 1, Window: 1}, 1)
	if _, err := c.Stream(context.Background(), &canonical.Request{}); !errors.Is(err, provider.ErrRateLimited) {
		t.Fatalf("first call should inject 429, got %v", err)
	}
	if _, err := c.Stream(context.Background(), &canonical.Request{}); err != nil {
		t.Fatalf("second call should pass through after the window, got %v", err)
	}
}
