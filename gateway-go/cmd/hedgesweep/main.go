// Command hedgesweep is the D28 hedge A/B driver. It fires a fixed request rate
// at one gateway "arm" (a gateway configured off | hedge | skip-when-warm),
// measures client-observed TTFT (time to first streamed byte), and records the
// raw samples plus the hedge rate (from X-Flux-Hedged) to a JSONL file. In
// -compare mode it reads those rows and prints the arms table plus an
// accept/reject verdict against the D28 pre-registered thresholds.
//
// The latency tail is synthetic (the gateway's chaos decorator injects it, see
// FLUX_CHAOS p_ttft_tail/tail_ttft_ms); every report labels it as such. $0 /
// mock-only (CLAUDE.md): no real provider is ever hit here.
//
// Each arm runs as its own gateway process (its own port) sharing one Redis +
// one mock upstream, so no gateway restart is needed between arms. Arms use
// distinct request bodies (the arm name is in the prompt) so their prefix-hash
// warmth never leaks across arms through the shared Redis.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"math/rand"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
)

type armResult struct {
	Arm        string         `json:"arm"`
	N          int            `json:"n"`
	RPS        int            `json:"rps"`
	P50        float64        `json:"p50_ms"`
	P95        float64        `json:"p95_ms"`
	P99        float64        `json:"p99_ms"`
	HedgedRate float64        `json:"hedged_rate"`
	Winners    map[string]int `json:"winners"`
	Errors     int            `json:"errors"`
	TTFTs      []float64      `json:"ttfts_ms"`
	TailNote   string         `json:"tail_note"`
	TS         string         `json:"ts"`
}

func main() {
	gw := flag.String("gw", "http://127.0.0.1:8080", "gateway base URL for this arm")
	key := flag.String("key", "sk-sre", "gateway API key")
	arm := flag.String("arm", "off", "arm label: off | hedge | skipwarm")
	n := flag.Int("n", 1000, "requests in the measured window")
	rps := flag.Int("rps", 50, "target requests per second")
	out := flag.String("out", "../evals/results/hedge-sweep.jsonl", "JSONL results file to append to")
	compare := flag.String("compare", "", "instead of running, read this JSONL and print the arms table + verdict")
	flag.Parse()

	if *compare != "" {
		if err := printCompare(*compare); err != nil {
			fmt.Fprintln(os.Stderr, "compare:", err)
			os.Exit(1)
		}
		return
	}

	res, err := runArm(*gw, *key, *arm, *n, *rps)
	if err != nil {
		fmt.Fprintln(os.Stderr, "run:", err)
		os.Exit(1)
	}
	if err := appendJSONL(*out, res); err != nil {
		fmt.Fprintln(os.Stderr, "write:", err)
		os.Exit(1)
	}
	fmt.Printf("arm=%s n=%d rps=%d  TTFT p50=%.1f p95=%.1f p99=%.1f ms  hedged=%.1f%%  errors=%d  winners=%v\n",
		res.Arm, res.N, res.RPS, res.P50, res.P95, res.P99, res.HedgedRate*100, res.Errors, res.Winners)
	fmt.Printf("wrote %s (synthetic tail — %s)\n", *out, res.TailNote)
}

func runArm(gw, key, arm string, n, rps int) (armResult, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	url := strings.TrimRight(gw, "/") + "/v1/chat/completions"
	// Arm-scoped, stable body: same prefix every request (so it warms), distinct
	// across arms (so warmth never leaks through the shared Redis).
	body := chatBody(arm)
	hdr := map[string]string{
		"Authorization":     "Bearer " + key,
		"Content-Type":      "application/json",
		"X-Flux-Session-Id": "sweep-" + arm,
	}

	// Warm-up: prime the prefix-warmth + connections (discarded).
	for i := 0; i < 20; i++ {
		_, _, _, _ = doReq(client, url, hdr, body)
	}

	ttfts := make([]float64, 0, n)
	winners := map[string]int{}
	hedged, errs := 0, 0
	interval := time.Second / time.Duration(max(rps, 1))
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for i := 0; i < n; i++ {
		<-ticker.C
		ms, h, winner, err := doReq(client, url, hdr, body)
		if err != nil {
			errs++
			continue
		}
		ttfts = append(ttfts, ms)
		if h {
			hedged++
		}
		if winner != "" {
			winners[winner]++
		}
	}
	sort.Float64s(ttfts)
	total := len(ttfts)
	rate := 0.0
	if total > 0 {
		rate = float64(hedged) / float64(total)
	}
	return armResult{
		Arm: arm, N: n, RPS: rps,
		P50: pctl(ttfts, 50), P95: pctl(ttfts, 95), P99: pctl(ttfts, 99),
		HedgedRate: rate, Winners: winners, Errors: errs, TTFTs: ttfts,
		TailNote: "latency tail injected by chaos decorator (FLUX_CHAOS), not a real provider",
		TS:       time.Now().UTC().Format(time.RFC3339),
	}, nil
}

// doReq sends one streaming request and returns the client-observed TTFT (ms to
// first response byte), whether the route hedged, and the winning provider.
func doReq(c *http.Client, url string, hdr map[string]string, body []byte) (ms float64, hedged bool, winner string, err error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, strings.NewReader(string(body)))
	if err != nil {
		return 0, false, "", err
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	start := time.Now()
	resp, err := c.Do(req)
	if err != nil {
		return 0, false, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, false, "", fmt.Errorf("status %d", resp.StatusCode)
	}
	hedged = resp.Header.Get("X-Flux-Hedged") == "1"
	winner = resp.Header.Get("X-Flux-Provider")
	// TTFT = time until the first body byte is readable.
	br := bufio.NewReader(resp.Body)
	if _, err := br.ReadByte(); err != nil {
		return 0, false, "", err
	}
	ms = float64(time.Since(start).Microseconds()) / 1000.0
	_, _ = br.WriteTo(discard{}) // drain the rest so the connection is reusable
	return ms, hedged, winner, nil
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

// chatBody is a minimal OpenAI chat request. Streaming so TTFT is meaningful.
func chatBody(arm string) []byte {
	b, _ := json.Marshal(map[string]any{
		"model":  "flux",
		"stream": true,
		"messages": []map[string]string{
			{"role": "user", "content": "hedge sweep arm=" + arm + " — say hello"},
		},
	})
	return b
}

func pctl(xs []float64, p float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	// xs must be sorted. Nearest-rank.
	rank := int(math.Ceil(p/100.0*float64(len(xs)))) - 1
	if rank < 0 {
		rank = 0
	}
	if rank >= len(xs) {
		rank = len(xs) - 1
	}
	return xs[rank]
}

func appendJSONL(path string, res armResult) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := json.Marshal(res)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return err
}

// --- compare mode -----------------------------------------------------------

// printCompare reads the JSONL, keeps the LAST row per arm, and prints the arms
// table plus the D28 accept/reject verdict (p99 ↓≥25% vs off, bootstrap 95% CI
// lower bound > 0; extra-request rate ≤ budget; p50 regression ≤ 5%).
func printCompare(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	byArm := map[string]armResult{}
	order := []string{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<24)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var r armResult
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return err
		}
		if _, seen := byArm[r.Arm]; !seen {
			order = append(order, r.Arm)
		}
		byArm[r.Arm] = r
	}
	if err := sc.Err(); err != nil {
		return err
	}

	fmt.Println("D28 hedge sweep — arms (synthetic latency tail; mock-only, $0)")
	fmt.Printf("%-10s %6s %8s %8s %8s %9s %8s\n", "arm", "n", "p50ms", "p95ms", "p99ms", "hedged%", "errors")
	for _, a := range order {
		r := byArm[a]
		fmt.Printf("%-10s %6d %8.1f %8.1f %8.1f %9.1f %8d\n", r.Arm, len(r.TTFTs), r.P50, r.P95, r.P99, r.HedgedRate*100, r.Errors)
	}

	off, haveOff := byArm["off"]
	if !haveOff {
		fmt.Println("\nno 'off' baseline arm present — cannot run the verdict.")
		return nil
	}
	fmt.Println("\nverdict vs off (D28 pre-registered thresholds):")
	for _, a := range order {
		if a == "off" {
			continue
		}
		r := byArm[a]
		p99Drop := (off.P99 - r.P99) / off.P99
		lo, hi := bootstrapP99DropCI(off.TTFTs, r.TTFTs, 2000)
		p50Reg := (r.P50 - off.P50) / off.P50
		accept := p99Drop >= 0.25 && lo > 0 && p50Reg <= 0.05
		verdict := "REJECT"
		if accept {
			verdict = "ACCEPT"
		}
		fmt.Printf("  %-10s p99 drop=%.1f%% (95%% CI [%.1f%%, %.1f%%])  p50 reg=%.1f%%  hedged=%.1f%%  -> %s\n",
			a, p99Drop*100, lo*100, hi*100, p50Reg*100, r.HedgedRate*100, verdict)
	}
	fmt.Println("\nthresholds: p99↓≥25% AND CI-lower>0 AND p50 regression≤5% (extra-request rate is the hedged% column; keep ≤ the configured budget).")
	return nil
}

// bootstrapP99DropCI resamples both arms (percentile bootstrap) and returns the
// 2.5/97.5 quantiles of the fractional p99 drop (off - arm)/off.
func bootstrapP99DropCI(off, arm []float64, iters int) (lo, hi float64) {
	if len(off) == 0 || len(arm) == 0 {
		return 0, 0
	}
	rng := rand.New(rand.NewSource(1))
	drops := make([]float64, iters)
	for i := 0; i < iters; i++ {
		bo := resampleP99(off, rng)
		ba := resampleP99(arm, rng)
		if bo == 0 {
			continue
		}
		drops[i] = (bo - ba) / bo
	}
	sort.Float64s(drops)
	return pctl(drops, 2.5), pctl(drops, 97.5)
}

func resampleP99(xs []float64, rng *rand.Rand) float64 {
	s := make([]float64, len(xs))
	for i := range s {
		s[i] = xs[rng.Intn(len(xs))]
	}
	sort.Float64s(s)
	return pctl(s, 99)
}

func max(a, b int) int {
	if a > b {
		return a
	}
	return b
}
