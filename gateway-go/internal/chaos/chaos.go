// Package chaos injects faults in front of any Provider by wrapping it — the
// decorator pattern (D11 chaos). The point: the SAME request path runs in tests
// and in production; chaos is just another Provider, so a real-provider run
// exercises the exact failover code that the mocks exercise. Injected faults go
// through the same error types as real ones (provider.ErrRateLimited,
// provider.ErrUpstream), so the router and breaker cannot tell them apart.
package chaos

import (
	"context"
	"math/rand"
	"sync"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
)

// Profile is a fault-injection profile. Probabilities are in [0,1]. Window>0
// limits injection to the first Window calls (a fault "storm" window); 0 means
// every call is eligible.
type Profile struct {
	P429          float64
	RetryAfterS   int
	ExtraTTFTMs   int
	PMidstreamCut float64
	Window        int

	// Tail latency (D28 hedge-sweep): on a PTTFTTail fraction of active calls, add
	// TailTTFTMs before the first event. This models a provider that is usually
	// fast but has a heavy TTFT tail — the exact case a hedge is meant to cover.
	// Separate from ExtraTTFTMs (which delays EVERY active call); the tail is
	// synthetic and labelled as such in sweep output.
	PTTFTTail  float64
	TailTTFTMs int
}

// Provider wraps an inner Provider and injects faults per a Profile. A seeded
// RNG makes a run reproducible (same seed → same fault sequence), which is what
// the chaos bench scenarios rely on.
type Provider struct {
	inner provider.Provider
	prof  Profile

	mu    sync.Mutex
	rng   *rand.Rand
	calls int
}

// New wraps inner with the given profile and seed.
func New(inner provider.Provider, prof Profile, seed int64) *Provider {
	return &Provider{inner: inner, prof: prof, rng: rand.New(rand.NewSource(seed))}
}

func (p *Provider) Name() string               { return p.inner.Name() }
func (p *Provider) Wire() canonical.WireFormat { return p.inner.Wire() }

// Stream applies the profile, then delegates. Pre-first-event faults (429,
// extra TTFT) are returned the way a real upstream would; a mid-stream cut is
// injected by wrapping the stream so it errors after the first event — which is
// exactly the "no failover after the first byte" case the router must handle.
func (p *Provider) Stream(ctx context.Context, req *canonical.Request) (provider.EventStream, error) {
	active, r429, cut, tail := p.roll()

	if active && r429 {
		// Same error type as a real 429, so the breaker counts it identically.
		return nil, provider.NewRateLimited(time.Duration(p.prof.RetryAfterS) * time.Second)
	}

	// Extra TTFT delay before opening the upstream, respecting cancellation —
	// this is what trips the router's TTFT SLA and forces a failover. The tail
	// component fires on only a fraction of calls (D28 hedge-sweep).
	delayMs := p.prof.ExtraTTFTMs
	if active && tail {
		delayMs += p.prof.TailTTFTMs
	}
	if active && delayMs > 0 {
		select {
		case <-time.After(time.Duration(delayMs) * time.Millisecond):
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}

	es, err := p.inner.Stream(ctx, req)
	if err != nil {
		return nil, err
	}
	if active && cut {
		return &cutStream{inner: es}, nil
	}
	return es, nil
}

// roll advances the deterministic RNG once per call and decides which faults
// fire. It holds the lock so concurrent calls see a well-defined sequence.
func (p *Provider) roll() (active, inject429, injectCut, injectTail bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	if p.prof.Window > 0 && p.calls > p.prof.Window {
		return false, false, false, false
	}
	// Always draw every die so the RNG stream doesn't depend on short-circuiting.
	// The tail draw is appended LAST so existing 429/cut sequences are unchanged.
	d429 := p.rng.Float64()
	dcut := p.rng.Float64()
	dtail := p.rng.Float64()
	return true, d429 < p.prof.P429, dcut < p.prof.PMidstreamCut, dtail < p.prof.PTTFTTail
}

// cutStream forwards the first event, then returns an upstream error — a
// mid-stream failure after bytes were already forwarded.
type cutStream struct {
	inner     provider.EventStream
	forwarded bool
}

func (s *cutStream) Next(ctx context.Context) (canonical.Event, error) {
	if s.forwarded {
		return canonical.Event{}, provider.ErrUpstream
	}
	ev, err := s.inner.Next(ctx)
	if err == nil {
		s.forwarded = true
	}
	return ev, err
}

func (s *cutStream) Close() error { return s.inner.Close() }
