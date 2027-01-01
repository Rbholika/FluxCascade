package chaos

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/canonical"
	"github.com/Rbholika/FluxCascade/gateway-go/internal/telemetry"
)

func writeTrace(t *testing.T, lines []string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "trace.jsonl")
	if err := os.WriteFile(p, []byte(joinLines(lines)), 0o644); err != nil {
		t.Fatalf("write trace: %v", err)
	}
	return p
}

func joinLines(xs []string) string {
	out := ""
	for _, x := range xs {
		out += x + "\n"
	}
	return out
}

func TestLoadTraceBucketsSortsAndValidates(t *testing.T) {
	path := writeTrace(t, []string{
		`{"ttft_ms": 300, "cache": "cold", "status": "ok"}`,
		`{"ttft_ms": 100, "cache": "cold", "status": "ok"}`,
		`{"ttft_ms": 12,  "cache": "warm", "status": "ok"}`,
		`{"ttft_ms": 9,   "warm": true}`,                       // warm via bool, no status
		`{"ttft_ms": 0,   "cache": "cold", "status": "ok"}`,    // skipped: non-positive
		`{"ttft_ms": 999, "cache": "cold", "status": "error"}`, // skipped: errored
		``, // blank line tolerated
	})
	tr, err := LoadTrace(path)
	if err != nil {
		t.Fatalf("LoadTrace: %v", err)
	}
	if len(tr.Cold) != 2 || len(tr.Warm) != 2 {
		t.Fatalf("buckets: cold=%v warm=%v (want 2/2)", tr.Cold, tr.Warm)
	}
	if !sort.Float64sAreSorted(tr.Cold) || !sort.Float64sAreSorted(tr.Warm) {
		t.Fatalf("buckets not sorted: cold=%v warm=%v", tr.Cold, tr.Warm)
	}
	if tr.Cold[0] != 100 || tr.Cold[1] != 300 {
		t.Fatalf("cold bucket wrong: %v", tr.Cold)
	}

	// A file with only one class must be rejected — replay needs both to preserve
	// the cold/warm split.
	coldOnly := writeTrace(t, []string{`{"ttft_ms": 10, "cache": "cold", "status": "ok"}`})
	if _, err := LoadTrace(coldOnly); err == nil {
		t.Fatal("expected an error for a cold-only trace")
	}
	if _, err := LoadTrace(filepath.Join(t.TempDir(), "nope.jsonl")); err == nil {
		t.Fatal("expected an error for a missing file")
	}
}

func pctOf(xs []float64, q float64) float64 {
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	i := int(q * float64(len(s)))
	if i >= len(s) {
		i = len(s) - 1
	}
	return s[i]
}

func TestTraceReplayReproducesQuantiles(t *testing.T) {
	// A cold bucket spanning 0..999 ms and a warm bucket spanning 0..49 ms. Drawing
	// uniformly by nearest-rank index must reproduce each bucket's empirical
	// quantiles over many distinct nonces.
	cold := make([]float64, 1000)
	for i := range cold {
		cold[i] = float64(i)
	}
	warm := make([]float64, 50)
	for i := range warm {
		warm[i] = float64(i)
	}
	tr := &Trace{Cold: cold, Warm: warm}

	const n = 40000
	var dc, dw []float64
	for i := 0; i < n; i++ {
		nonce := fmt.Sprintf("m%d", i)
		dc = append(dc, tr.sampleMs(true, 42, nonce))
		dw = append(dw, tr.sampleMs(false, 42, nonce))
	}
	for _, c := range []struct {
		name       string
		draws, ref []float64
	}{{"cold", dc, cold}, {"warm", dw, warm}} {
		for _, q := range []float64{0.5, 0.9, 0.95, 0.99} {
			got, want := pctOf(c.draws, q), pctOf(c.ref, q)
			span := c.ref[len(c.ref)-1] - c.ref[0]
			if tol := 0.05 * span; abs(got-want) > tol+1 {
				t.Errorf("%s p%.0f: got %.1f want %.1f (tol %.1f)", c.name, q*100, got, want, tol)
			}
		}
	}
}

func abs(x float64) float64 {
	if x < 0 {
		return -x
	}
	return x
}

func TestTraceReplaySampleDeterministicAndPure(t *testing.T) {
	tr := &Trace{Cold: []float64{10, 20, 30, 40, 50}, Warm: []float64{1, 2, 3}}
	// Same (seed, nonce, bucket) => identical sample, every time and on a fresh
	// Trace with the same data (determinism across arms, which load the file
	// separately). Cold and warm draws are independent (different domain byte).
	tr2 := &Trace{Cold: append([]float64(nil), tr.Cold...), Warm: append([]float64(nil), tr.Warm...)}
	for _, nonce := range []string{"m1", "m2", "abc", "m999"} {
		a := tr.sampleMs(true, 7, nonce)
		if b := tr.sampleMs(true, 7, nonce); a != b {
			t.Fatalf("impure: %q cold %.0f != %.0f", nonce, a, b)
		}
		if c := tr2.sampleMs(true, 7, nonce); a != c {
			t.Fatalf("not reproducible across Trace instances: %q %.0f != %.0f", nonce, a, c)
		}
	}
}

func TestTraceReplayStreamPicksColdThenWarm(t *testing.T) {
	// Disjoint buckets: cold = 10 s (so a cancelled ctx proves the long path was
	// taken), warm = 1 ms (opens promptly). Trace replay always tracks warmth even
	// with CacheAware off, so the same prefix is cold on the first call (miss) and
	// warm on the second (hit).
	tr := &Trace{Cold: []float64{10_000}, Warm: []float64{1}}
	c := New(&fakeProvider{}, Profile{TraceReplay: true, Trace: tr}, 1)
	prefix := &canonical.Request{System: "some-prefix"}
	nonceCtx := func(cancelled bool) context.Context {
		ctx := context.Background()
		if cancelled {
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			cancel()
		}
		return telemetry.WithRequestNonce(ctx, "m1")
	}

	// First call (cold miss) draws the 10 s cold sample — a cancelled ctx must
	// short-circuit it, proving the long cold path was chosen.
	start := time.Now()
	if _, err := c.Stream(nonceCtx(true), prefix); !errors.Is(err, context.Canceled) {
		t.Fatalf("cold miss should take the long cold draw; got %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("cold draw ignored cancellation")
	}
	// Second call (warm hit) draws the 1 ms warm sample — opens promptly on a live ctx.
	start = time.Now()
	if _, err := c.Stream(nonceCtx(false), prefix); err != nil {
		t.Fatalf("warm hit stream: %v", err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("warm hit paid the cold draw")
	}
}
