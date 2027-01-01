// Package chaos injects faults in front of any Provider by wrapping it — the
// decorator pattern (D11 chaos). The point: the SAME request path runs in tests
// and in production; chaos is just another Provider, so a real-provider run
// exercises the exact failover code that the mocks exercise. Injected faults go
// through the same error types as real ones (provider.ErrRateLimited,
// provider.ErrUpstream), so the router and breaker cannot tell them apart.
package chaos

import (
	"context"
	"encoding/binary"
	"hash/fnv"
	"math/rand"
	"strconv"
	"sync"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/provider"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/telemetry"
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

	// JitterTTFTMs (D28 hedge-sweep): add a uniform random delay in [0, JitterTTFTMs)
	// to every active call, so the base TTFT is a spread rather than a constant and
	// percentiles are meaningful. Synthetic, like the tail.
	JitterTTFTMs int

	// CacheAware (D28 hedge-sweep) models a provider prompt cache: the TTFT tail
	// fires only on a cache MISS (a prefix this decorator has not seen recently).
	// A warm prefix (seen before) is a hit and pays no tail — the faithful reason a
	// warm request is fast, so the warm→p99 delay has something to be right about.
	// Keyed on the stable prefix (System + tool names), matching the gateway's
	// Redis warmth oracle. Off → the tail fires regardless of warmth.
	CacheAware bool

	// TraceReplay + Trace (Part C, D28.1): when TraceReplay is set and Trace is
	// loaded, the pre-first-event delay is DRAWN FROM the recorded trace (cold vs
	// warm bucket by prefix warmth, deterministic per CRN nonce) instead of the
	// synthetic ExtraTTFT/jitter/tail model. Replay always tracks warmth (it keys a
	// prefix cache even when CacheAware is off), so the cold/warm split of the trace
	// is preserved. Trace is loaded by the caller (file I/O stays out of config).
	TraceReplay bool
	Trace       *Trace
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
	seed  int64 // kept for common-random-numbers tail/jitter (D28 sweep)

	cache *prefixCache // non-nil only when CacheAware
}

// New wraps inner with the given profile and seed.
func New(inner provider.Provider, prof Profile, seed int64) *Provider {
	p := &Provider{inner: inner, prof: prof, rng: rand.New(rand.NewSource(seed)), seed: seed}
	// Trace replay needs warmth even if CacheAware was not asked for, so it can pick
	// the cold vs warm bucket per request.
	if prof.CacheAware || (prof.TraceReplay && prof.Trace != nil) {
		p.cache = newPrefixCache(4096)
	}
	return p
}

func (p *Provider) Name() string               { return p.inner.Name() }
func (p *Provider) Wire() canonical.WireFormat { return p.inner.Wire() }

// Stream applies the profile, then delegates. Pre-first-event faults (429,
// extra TTFT) are returned the way a real upstream would; a mid-stream cut is
// injected by wrapping the stream so it errors after the first event — which is
// exactly the "no failover after the first byte" case the router must handle.
func (p *Provider) Stream(ctx context.Context, req *canonical.Request) (provider.EventStream, error) {
	active, r429, cut, tail, jitterMs, callIdx := p.roll()
	nonce, hasNonce := telemetry.RequestNonceFrom(ctx)

	// Common random numbers (D28 sweep): if the request carries a nonce, the tail
	// and jitter draws are a deterministic function of (seed, nonce) instead of
	// the sequential RNG. Then every arm — and every retry/hedge — sees the SAME
	// slow requests regardless of call order or concurrency, which is what makes a
	// paired per-request comparison valid. 429/cut stay on the RNG (not varied
	// here). Only overridden when active (a suppressed-window call stays inert).
	if active && hasNonce {
		dtail, djitter := crnDraws(p.seed, nonce)
		tail = dtail < p.prof.PTTFTTail
		jitterMs = 0
		if p.prof.JitterTTFTMs > 0 {
			jitterMs = int(djitter * float64(p.prof.JitterTTFTMs))
		}
	}

	if active && r429 {
		// Same error type as a real 429, so the breaker counts it identically.
		return nil, provider.NewRateLimited(time.Duration(p.prof.RetryAfterS) * time.Second)
	}

	// Extra TTFT delay before opening the upstream, respecting cancellation —
	// this is what trips the router's TTFT SLA and forces a failover. The tail
	// component fires on only a fraction of calls, and jitter spreads the base
	// (D28 hedge-sweep).
	// Cache-aware: record every active prefix and learn whether it is warm. The
	// tail fires only on a cache MISS (cold prefix); a warm prefix pays no tail.
	warm := false
	if active && p.cache != nil {
		warm = p.cache.hitAndRecord(prefixFingerprint(req))
	}
	if warm {
		tail = false
	}
	var delayMs int
	if active && p.prof.TraceReplay && p.prof.Trace != nil {
		// Trace replay (Part C): the whole pre-first-event delay is DRAWN FROM the
		// recorded trace — the cold bucket on a cache miss, the warm bucket on a hit —
		// deterministic per CRN nonce, so replay is paired across arms exactly like
		// the synthetic model. This replaces ExtraTTFT/jitter/tail entirely. Without a
		// nonce (not the bench path) the call index keeps successive draws spread.
		rn := nonce
		if !hasNonce {
			rn = "seq-" + strconv.Itoa(callIdx)
		}
		delayMs = int(p.prof.Trace.sampleMs(!warm, p.seed, rn) + 0.5)
	} else {
		delayMs = p.prof.ExtraTTFTMs + jitterMs
		if active && tail {
			delayMs += p.prof.TailTTFTMs
		}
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
func (p *Provider) roll() (active, inject429, injectCut, injectTail bool, jitterMs, callIdx int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	callIdx = p.calls
	if p.prof.Window > 0 && p.calls > p.prof.Window {
		return false, false, false, false, 0, callIdx
	}
	// Always draw every die so the RNG stream doesn't depend on short-circuiting.
	// The tail and jitter draws are appended LAST so existing 429/cut sequences
	// (which only read d429/dcut) are unchanged.
	d429 := p.rng.Float64()
	dcut := p.rng.Float64()
	dtail := p.rng.Float64()
	djitter := p.rng.Float64()
	if p.prof.JitterTTFTMs > 0 {
		jitterMs = int(djitter * float64(p.prof.JitterTTFTMs))
	}
	return true, d429 < p.prof.P429, dcut < p.prof.PMidstreamCut, dtail < p.prof.PTTFTTail, jitterMs, callIdx
}

// crnDraws derives two independent uniform [0,1) draws (tail, jitter) from the
// seed and a per-request nonce, via FNV-1a over seed‖nonce with a one-byte domain
// separator so the two draws are uncorrelated. Deterministic and order-free: the
// same (seed, nonce) always yields the same pair, so two arms draw identically.
func crnDraws(seed int64, nonce string) (tail, jitter float64) {
	return crnUnit(seed, nonce, 't'), crnUnit(seed, nonce, 'j')
}

func crnUnit(seed int64, nonce string, domain byte) float64 {
	h := fnv.New64a()
	var b [8]byte
	binary.LittleEndian.PutUint64(b[:], uint64(seed))
	_, _ = h.Write(b[:])
	_, _ = h.Write([]byte{domain})
	_, _ = h.Write([]byte(nonce))
	// FNV-1a has weak avalanche on short inputs that share a long common prefix
	// (here seed+domain), and its HIGH bits barely move — taking the top bits
	// directly clusters the draws. Run the hash through a splitmix64 finalizer to
	// diffuse every bit before mapping the top 53 bits to [0,1).
	return float64(mix64(h.Sum64())>>11) / float64(uint64(1)<<53)
}

// mix64 is the splitmix64 finalizer — a strong bijective bit-mixer, so nearby or
// prefix-sharing FNV outputs become well-spread uint64s.
func mix64(x uint64) uint64 {
	x ^= x >> 30
	x *= 0xbf58476d1ce4e5b9
	x ^= x >> 27
	x *= 0x94d049bb133111eb
	x ^= x >> 31
	return x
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

// prefixFingerprint hashes the stable prefix (System + tool names) of a request,
// the same thing the gateway's prompt cache / warmth oracle keys on. The
// volatile user message is deliberately excluded, so repeating a system+tools
// prefix is a cache hit even as the user turn changes.
func prefixFingerprint(req *canonical.Request) uint64 {
	h := fnv.New64a()
	_, _ = h.Write([]byte(req.System))
	for _, t := range req.Tools {
		_, _ = h.Write([]byte{0})
		_, _ = h.Write([]byte(t.Name))
	}
	return h.Sum64()
}

// prefixCache is a bounded recent-prefix set modelling a provider prompt cache:
// the last `size` distinct prefixes count as warm. Not a real LRU — a ring that
// evicts the oldest insert — which is enough for the hedge sweep.
type prefixCache struct {
	mu   sync.Mutex
	seen map[uint64]struct{}
	ring []uint64
	idx  int
	size int
}

func newPrefixCache(size int) *prefixCache {
	return &prefixCache{seen: make(map[uint64]struct{}, size), ring: make([]uint64, size), size: size}
}

// hitAndRecord reports whether fp was already warm, then records it.
func (c *prefixCache) hitAndRecord(fp uint64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	_, hit := c.seen[fp]
	if !hit {
		if old := c.ring[c.idx]; old != 0 {
			delete(c.seen, old)
		}
		c.ring[c.idx] = fp
		c.idx = (c.idx + 1) % c.size
		c.seen[fp] = struct{}{}
	}
	return hit
}
