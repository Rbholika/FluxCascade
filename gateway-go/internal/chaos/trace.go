package chaos

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"sort"
)

// Trace is a recorded TTFT distribution, split by prefix warmth, that the chaos
// decorator can REPLAY instead of its synthetic tail model (Part C, D28.1). Replay
// lets a sweep run against the empirical TTFT of a real provider (collected by the
// flux-bench `ttft-trace` scenario) rather than a hand-made tail — so we can ask
// whether a real provider's TTFT is even bimodal before pre-registering a Run 4.
//
// Each bucket holds the recorded TTFT samples (milliseconds), sorted ascending so a
// draw is a nearest-rank pick and the empirical quantiles are reproduced in
// expectation. Cold and warm are kept separate so the cold/warm split of the
// original trace is preserved at replay (a cold request draws only from cold
// samples, a warm request only from warm).
type Trace struct {
	Cold []float64 // sorted ascending; cache-miss TTFTs (ms)
	Warm []float64 // sorted ascending; cache-hit TTFTs (ms)
}

// traceRow is one line of a trace file. The format is the flux-bench ttft-trace
// row: a TTFT in ms plus a warmth label. Either `cache` ("cold"|"warm") or the
// boolean `warm` is accepted; rows without a usable TTFT (errors, non-positive)
// are skipped. Extra fields are ignored, so a raw ttft-trace result file replays
// directly.
type traceRow struct {
	TTFTMs float64 `json:"ttft_ms"`
	Cache  string  `json:"cache"` // "cold" | "warm"
	Warm   *bool   `json:"warm"`  // alternative to Cache
	Status string  `json:"status"`
}

// LoadTrace reads a JSONL trace file into sorted cold/warm buckets. It errors if
// the file cannot be read, if no usable sample is found, or if either bucket is
// empty (replay needs both a cold and a warm distribution to preserve the split).
func LoadTrace(path string) (*Trace, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open trace %q: %w", path, err)
	}
	defer f.Close()

	t := &Trace{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20) // trace rows can be long
	n := 0
	for sc.Scan() {
		line := sc.Bytes()
		if len(line) == 0 {
			continue
		}
		var r traceRow
		if err := json.Unmarshal(line, &r); err != nil {
			return nil, fmt.Errorf("trace %q line %d: %w", path, n+1, err)
		}
		n++
		if r.TTFTMs <= 0 || (r.Status != "" && r.Status != "ok") {
			continue // skip errored / unmeasured rows
		}
		if r.isWarm() {
			t.Warm = append(t.Warm, r.TTFTMs)
		} else {
			t.Cold = append(t.Cold, r.TTFTMs)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("read trace %q: %w", path, err)
	}
	if len(t.Cold) == 0 || len(t.Warm) == 0 {
		return nil, fmt.Errorf("trace %q: need both cold and warm samples, got cold=%d warm=%d", path, len(t.Cold), len(t.Warm))
	}
	sort.Float64s(t.Cold)
	sort.Float64s(t.Warm)
	return t, nil
}

func (r traceRow) isWarm() bool {
	if r.Warm != nil {
		return *r.Warm
	}
	return r.Cache == "warm"
}

// sampleMs returns a deterministic TTFT (ms) drawn from the cold or warm bucket for
// the given (seed, nonce). The same (seed, nonce) always yields the same sample —
// independent of call order or which arm draws it — reusing the CRN unit draw that
// the synthetic tail uses, so trace replay is paired across arms exactly like the
// synthetic model. The draw is a nearest-rank index into the sorted bucket, so over
// many distinct nonces the empirical quantiles of the bucket are reproduced.
func (t *Trace) sampleMs(cold bool, seed int64, nonce string) float64 {
	bucket := t.Warm
	domain := byte('W')
	if cold {
		bucket, domain = t.Cold, byte('C')
	}
	if len(bucket) == 0 {
		return 0
	}
	u := crnUnit(seed, nonce, domain) // [0,1)
	i := int(u * float64(len(bucket)))
	if i >= len(bucket) {
		i = len(bucket) - 1
	}
	return bucket[i]
}
