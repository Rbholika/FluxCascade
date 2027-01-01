// Command hedgesweep is the D28 hedge A/B driver. It fires a fixed request rate
// at one gateway "arm" (a gateway configured off | default | skip-when-warm |
// static), measures client-observed TTFT (time to first streamed byte), and
// records the raw samples plus the hedge rate (X-Flux-Hedged) and cancel-latency
// percentiles (GET /debug/hedge) to a JSONL file. In -compare mode it groups by
// tail fraction and prints, per fraction, the arms table and a verdict read
// MECHANICALLY from the D28 pre-registered thresholds — no reinterpretation.
//
// The latency tail + base jitter are synthetic (the gateway's chaos decorator
// injects them; cache-aware so only cold prefixes tail) and every report labels
// them as such. $0 / mock-only (CLAUDE.md): no real provider is ever hit.
//
// Each arm runs as its own gateway process (its own port) sharing one Redis +
// one mock upstream, so no gateway restart is needed between arms. Cold requests
// carry a unique system prompt (fresh prefix_hash → always cold); warm requests
// share a fixed system prompt (stable prefix_hash → warm after the first serve),
// and the arm name is in the prompt so warmth never leaks across arms.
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
	"os/exec"
	"sort"
	"strings"
	"time"

	"github.com/Rbholika/FluxCascade/gateway-go/internal/telemetry"
)

type armResult struct {
	Arm         string             `json:"arm"`
	Tail        float64            `json:"tail_frac"`
	ColdFrac    float64            `json:"cold_frac"`
	Budget      float64            `json:"budget"`
	GitSha      string             `json:"git_sha"`                // short HEAD at run time (provenance; mirrors flux-bench results.py)
	Dirty       bool               `json:"dirty,omitempty"`        // true if the tracked tree was dirty (only with -allow-dirty)
	Seed        int64              `json:"seed,omitempty"`         // chaos seed the gateway ran with (provenance; pooled in -pareto)
	Rule        string             `json:"rule,omitempty"`         // hedge delay rule label: "p95" | "gap"
	GatewayRule string             `json:"gateway_rule,omitempty"` // delay_rule read back from /debug/hedge (guard)
	DelaySource string             `json:"delay_source,omitempty"` // cold-key delay source at end of run: static|percentile|gap
	DelayMs     float64            `json:"delay_ms,omitempty"`     // cold-key delay the router would arm at end of run
	N           int                `json:"n"`
	RPS         int                `json:"rps"`
	P50         float64            `json:"p50_ms"`
	P95         float64            `json:"p95_ms"`
	P99         float64            `json:"p99_ms"`
	HedgedRate  float64            `json:"hedged_rate"` // extra-request rate (also the wasted-input fraction)
	CancelP50Ms float64            `json:"cancel_p50_ms"`
	CancelP99Ms float64            `json:"cancel_p99_ms"`
	FiredTotal  int64              `json:"fired_total"` // cumulative, incl. warmup
	Winners     map[string]int     `json:"winners"`
	Errors      int                `json:"errors"`
	TTFTs       []float64          `json:"ttfts_ms"`
	Paired      map[string]float64 `json:"paired,omitempty"` // nonce → TTFT ms (unsorted), for the CRN paired analysis
	Note        string             `json:"note"`
	TS          string             `json:"ts"`
}

func main() {
	gw := flag.String("gw", "http://127.0.0.1:8080", "gateway base URL for this arm")
	key := flag.String("key", "sk-sre", "gateway API key")
	arm := flag.String("arm", "off", "arm label: off | default | skipwarm | static")
	tail := flag.Float64("tail", 0, "tail fraction the gateway is configured with (label, recorded in the row)")
	coldFrac := flag.Float64("cold-frac", 0.5, "fraction of requests using a unique (cold) prefix; the rest share a warm prefix")
	budget := flag.Float64("budget", 0.05, "the gateway arm's hedge budget (label, used by -compare for the extra-request check)")
	n := flag.Int("n", 1000, "requests in the measured window")
	warmup := flag.Int("warmup", 600, "warm-up requests (discarded) — must exceed min-samples per prefix class so the percentile path engages")
	rps := flag.Int("rps", 40, "target requests per second")
	out := flag.String("out", "../evals/results/hedge-sweep.jsonl", "JSONL results file to append to")
	compare := flag.String("compare", "", "instead of running, read this JSONL and print the per-tail arms tables + verdicts")
	metric := flag.String("metric", "p99", "verdict metric for -compare: p99 (run 1, bootstrap p99-drop) | exceedance (run 2, P(TTFT>exceed-ms) with Wilson CIs)")
	exceedMs := flag.Float64("exceed-ms", 100, "exceedance threshold in ms for -metric exceedance (run-2 pre-registered value = 100)")
	paired := flag.Bool("paired", false, "with -compare: print the CRN paired per-request analysis (McNemar on exceedance + paired bootstrap p99, variance reduction vs unpaired)")
	seed := flag.Int64("seed", 0, "chaos seed the gateway ran with (label, recorded in the row; pooled across seeds by -pareto)")
	rule := flag.String("rule", "", "hedge delay rule label recorded in the row: p95 | gap")
	pareto := flag.Bool("pareto", false, "with -compare: print the EXPLORATORY per-tail Pareto table (pools seeds by tail×budget×rule; no verdicts)")
	snap := flag.Bool("snap", false, "print /debug/hedge cold-key snapshots before/mid/after the measured window (delay source, delay, gap probe)")
	allowDirty := flag.Bool("allow-dirty", false, "run on a dirty tracked tree; the rows and the provenance are stamped dirty (mirrors flux-bench --allow-dirty)")
	flag.Parse()

	if *compare != "" {
		if *pareto {
			if err := printPareto(*compare, *exceedMs); err != nil {
				fmt.Fprintln(os.Stderr, "pareto:", err)
				os.Exit(1)
			}
			return
		}
		if *paired {
			if err := printPairedAnalysis(*compare, *exceedMs); err != nil {
				fmt.Fprintln(os.Stderr, "paired:", err)
				os.Exit(1)
			}
			return
		}
		if err := printCompare(*compare, *metric, *exceedMs); err != nil {
			fmt.Fprintln(os.Stderr, "compare:", err)
			os.Exit(1)
		}
		return
	}

	// Provenance + dirty-tree guard, same contract as flux-bench (evals/fluxbench/
	// results.py): a published row's git_sha must name the exact committed, clean
	// code that produced it, so refuse a dirty tree unless -allow-dirty (which stamps
	// the rows and is never published clean).
	sha := gitSha()
	dirty := treeDirty()
	if dirty && !*allowDirty {
		fmt.Fprintln(os.Stderr, "refusing to run on a dirty tree; commit or pass -allow-dirty")
		os.Exit(1)
	}

	res, err := runArm(*gw, *key, *arm, *rule, *tail, *coldFrac, *budget, *n, *warmup, *rps, *snap)
	if err != nil {
		fmt.Fprintln(os.Stderr, "run:", err)
		os.Exit(1)
	}
	res.Seed = *seed
	res.Rule = *rule
	res.GitSha = sha
	res.Dirty = dirty
	if err := appendJSONL(*out, res); err != nil {
		fmt.Fprintln(os.Stderr, "write:", err)
		os.Exit(1)
	}
	fmt.Printf("arm=%s tail=%.0f%% cold=%.0f%% n=%d  TTFT p50=%.1f p95=%.1f p99=%.1f ms  hedged=%.1f%%  cancel p50/p99=%.2f/%.2f ms  errors=%d  winners=%v\n",
		res.Arm, res.Tail*100, res.ColdFrac*100, res.N, res.P50, res.P95, res.P99, res.HedgedRate*100, res.CancelP50Ms, res.CancelP99Ms, res.Errors, res.Winners)
	fmt.Printf("wrote %s (synthetic tail+jitter — %s)\n", *out, res.Note)
}

func runArm(gw, key, arm, rule string, tail, coldFrac, budget float64, n, warmup, rps int, snap bool) (armResult, error) {
	client := &http.Client{Timeout: 30 * time.Second}
	url := strings.TrimRight(gw, "/") + "/v1/chat/completions"
	hdr := map[string]string{
		"Authorization":     "Bearer " + key,
		"Content-Type":      "application/json",
		"X-Flux-Session-Id": "sweep-" + arm,
	}
	// Seeded identically for every arm, so the cold/warm pattern is the SAME across
	// arms (part of common random numbers — the other part is the nonce below).
	rng := rand.New(rand.NewSource(99))
	isCold := func() bool { return rng.Float64() < coldFrac }
	// doReq with a per-request nonce header: identical across arms for the same
	// logical request, so the chaos decorator injects the same tail/jitter (CRN).
	req := func(cold bool, nonce string) (float64, bool, string, error) {
		h := map[string]string{telemetry.HdrRequestNonce: nonce}
		for k, v := range hdr {
			h[k] = v
		}
		return doReq(client, url, h, chatBodyFor(arm, cold, nonce))
	}

	// Warm-up (discarded): primes connections, the prefix-warmth records, AND the
	// per-(provider,warm) TTFT estimator so the percentile path is engaged before
	// the measured window.
	for i := 0; i < warmup; i++ {
		_, _, _, _ = req(isCold(), fmt.Sprintf("w%d", i))
	}

	// GUARD (E37): read the delay rule back from the gateway and refuse to run if
	// it disagrees with the -rule label, so a mislabelled row can never be published.
	pre, err := fetchHedge(client, gw, key)
	if err != nil {
		return armResult{}, fmt.Errorf("debug/hedge: %w", err)
	}
	if rule != "" && arm != "off" {
		want := "percentile"
		if rule == "gap" {
			want = "gap"
		}
		if pre.DelayRule != want {
			return armResult{}, fmt.Errorf("rule mismatch: -rule=%q expects gateway delay_rule=%q but gateway reports %q (refusing to publish a mislabelled row)", rule, want, pre.DelayRule)
		}
	}
	// GUARD (E37): after warmup the cold estimator should hold roughly one sample
	// per cold request. If it is far short, the warmth oracle mis-keyed cold
	// requests as warm — its state was not reset between cells and this cell's cold
	// prefixes are already warm from an earlier identical cell. That starves the
	// cold key and silently defeats hedging, so refuse rather than publish a row
	// whose delay rule never had data to act on.
	if arm != "off" {
		expect := int(float64(warmup) * coldFrac * 0.3)
		if expect < 10 {
			expect = 10
		}
		if ck := pre.coldKey(); ck.Count < expect {
			return armResult{}, fmt.Errorf("cold estimator starved after warmup: primary|cold count=%d < %d expected — warmth state polluted across cells (reset the warmth store before each cell)", ck.Count, expect)
		}
	}
	if snap {
		ck := pre.coldKey()
		fmt.Printf("  [snap BEFORE] arm=%s rule=%s gw_rule=%s | cold: n=%d source=%s delay=%.1fms p95=%.1f p99=%.1f gap{ratio=%.1f edge=%.1f found=%v}\n",
			arm, rule, pre.DelayRule, ck.Count, ck.DelaySource, ck.DelayMs, ck.P95Ms, ck.P99Ms, ck.GapBestRatio, ck.GapEdgeMs, ck.GapFound)
	}

	ttfts := make([]float64, 0, n)
	paired := make(map[string]float64, n)
	winners := map[string]int{}
	hedged, errs := 0, 0
	interval := time.Second / time.Duration(maxi(rps, 1))
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for i := 0; i < n; i++ {
		<-ticker.C
		if snap && i == n/2 {
			mid, _ := fetchHedge(client, gw, key)
			ck := mid.coldKey()
			fmt.Printf("  [snap MID   ] i=%d | cold: n=%d source=%s delay=%.1fms p95=%.1f p99=%.1f gap{ratio=%.1f edge=%.1f found=%v} fired=%d\n",
				i, ck.Count, ck.DelaySource, ck.DelayMs, ck.P95Ms, ck.P99Ms, ck.GapBestRatio, ck.GapEdgeMs, ck.GapFound, mid.FiredTotal)
		}
		nonce := fmt.Sprintf("m%d", i) // identical across arms ⇒ paired
		ms, h, winner, err := req(isCold(), nonce)
		if err != nil {
			errs++
			continue
		}
		ttfts = append(ttfts, ms)
		paired[nonce] = ms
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
	post, _ := fetchHedge(client, gw, key)
	ck := post.coldKey()
	if snap {
		fmt.Printf("  [snap AFTER ] arm=%s | cold: n=%d source=%s delay=%.1fms p95=%.1f p99=%.1f gap{ratio=%.1f edge=%.1f found=%v} fired=%d budget=%.2f\n",
			arm, ck.Count, ck.DelaySource, ck.DelayMs, ck.P95Ms, ck.P99Ms, ck.GapBestRatio, ck.GapEdgeMs, ck.GapFound, post.FiredTotal, post.Budget)
	}
	effBudget := budget  // the -budget flag is only a fallback label
	if post.Budget > 0 { // the gateway's own configured budget (authoritative)
		effBudget = post.Budget
	}
	return armResult{
		Arm: arm, Tail: tail, ColdFrac: coldFrac, Budget: effBudget, N: n, RPS: rps,
		P50: pctl(ttfts, 50), P95: pctl(ttfts, 95), P99: pctl(ttfts, 99),
		HedgedRate: rate, CancelP50Ms: post.CancelP50Ms, CancelP99Ms: post.CancelP99Ms, FiredTotal: post.FiredTotal,
		Winners: winners, Errors: errs, TTFTs: ttfts, Paired: paired,
		GatewayRule: post.DelayRule, DelaySource: ck.DelaySource, DelayMs: ck.DelayMs,
		Note: "tail+jitter injected by chaos decorator (cache-aware: cold prefixes only), not a real provider",
		TS:   time.Now().UTC().Format(time.RFC3339),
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
	br := bufio.NewReader(resp.Body)
	if _, err := br.ReadByte(); err != nil { // first body byte = TTFT
		return 0, false, "", err
	}
	ms = float64(time.Since(start).Microseconds()) / 1000.0
	_, _ = br.WriteTo(discard{}) // drain the rest so the connection is reusable
	return ms, hedged, winner, nil
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

// keyStat / hedgeSnapshot mirror the gateway's /debug/hedge payload, including
// the D28.1 delay diagnostics (which rule decided, the delay it would arm, and
// the raw gap-probe output). We read these back so the sweep records what the
// gateway ACTUALLY computed — not what the -rule label claims.
type keyStat struct {
	Count        int     `json:"count"`
	P95Ms        float64 `json:"p95_ms"`
	P99Ms        float64 `json:"p99_ms"`
	DelaySource  string  `json:"delay_source"`
	DelayMs      float64 `json:"delay_ms"`
	GapBestRatio float64 `json:"gap_best_ratio"`
	GapEdgeMs    float64 `json:"gap_edge_ms"`
	GapFound     bool    `json:"gap_found"`
}

type hedgeSnapshot struct {
	Budget      float64            `json:"budget"`
	DelayRule   string             `json:"delay_rule"`
	FiredTotal  int64              `json:"fired_total"`
	CancelP50Ms float64            `json:"cancel_p50_ms"`
	CancelP99Ms float64            `json:"cancel_p99_ms"`
	Keys        map[string]keyStat `json:"keys"`
}

// fetchHedge reads GET /debug/hedge into a full snapshot.
func fetchHedge(c *http.Client, gw, key string) (hedgeSnapshot, error) {
	var s hedgeSnapshot
	req, err := http.NewRequest(http.MethodGet, strings.TrimRight(gw, "/")+"/debug/hedge", nil)
	if err != nil {
		return s, err
	}
	req.Header.Set("Authorization", "Bearer "+key)
	resp, err := c.Do(req)
	if err != nil {
		return s, err
	}
	defer resp.Body.Close()
	err = json.NewDecoder(resp.Body).Decode(&s)
	return s, err
}

// coldKey returns the cold estimator key that drives the tail: the HIGHEST-count
// "|cold" key. (There are several — primary|cold and backup|cold — and Go map
// iteration is randomised, so "first match" would flip between them. The primary
// handles all traffic, so its cold key dominates; picking max-count is robust to
// provider naming.)
func (s hedgeSnapshot) coldKey() keyStat {
	var best keyStat
	found := false
	for k, v := range s.Keys {
		if strings.HasSuffix(k, "|cold") && (!found || v.Count > best.Count) {
			best, found = v, true
		}
	}
	return best
}

// chatBodyFor builds a streaming OpenAI chat request. The system prompt is the
// stable prefix the gateway hashes: unique per request when cold (via the nonce),
// fixed when warm. The arm name keeps arms' prefixes disjoint; the nonce is in
// the COLD system prompt only, so cold prefixes stay unique while the nonce
// header (which drives CRN) is the same string across arms.
func chatBodyFor(arm string, cold bool, nonce string) []byte {
	sys := "flux hedge sweep arm=" + arm + " warm"
	if cold {
		sys = "flux hedge sweep arm=" + arm + " cold " + nonce
	}
	b, _ := json.Marshal(map[string]any{
		"model":  "flux",
		"stream": true,
		"messages": []map[string]string{
			{"role": "system", "content": sys},
			{"role": "user", "content": "say hello"},
		},
	})
	return b
}

func pctl(xs []float64, p float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	rank := int(math.Ceil(p/100.0*float64(len(xs)))) - 1 // xs sorted; nearest-rank
	if rank < 0 {
		rank = 0
	}
	if rank >= len(xs) {
		rank = len(xs) - 1
	}
	return xs[rank]
}

// gitSha returns the short HEAD sha, or "unknown" if git is unavailable (mirrors
// flux-bench results.git_sha). Provenance only — never drives behaviour.
func gitSha() string {
	out, err := exec.Command("git", "rev-parse", "--short", "HEAD").Output()
	if err != nil {
		return "unknown"
	}
	if s := strings.TrimSpace(string(out)); s != "" {
		return s
	}
	return "unknown"
}

// treeDirty reports whether tracked files have uncommitted changes. Ignored paths
// (evals/results/*.jsonl scratch) don't count — git status --porcelain hides them
// (mirrors flux-bench results.tree_dirty).
func treeDirty() bool {
	out, err := exec.Command("git", "status", "--porcelain").Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) != ""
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

type rowKey struct {
	tail float64
	arm  string
}

// loadRows reads the JSONL and keeps the LAST row per (tail, arm).
func loadRows(path string) (map[rowKey]armResult, []float64, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	rows := map[rowKey]armResult{}
	var tails []float64
	seenTail := map[float64]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<26)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var r armResult
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return nil, nil, err
		}
		rows[rowKey{r.Tail, r.Arm}] = r
		if !seenTail[r.Tail] {
			seenTail[r.Tail] = true
			tails = append(tails, r.Tail)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, nil, err
	}
	sort.Float64s(tails)
	return rows, tails, nil
}

// printCompare keeps the LAST row per (tail, arm) and prints one arms table +
// verdict per tail fraction. The verdict is read mechanically from the D28
// thresholds.
func printCompare(path, metric string, exceedMs float64) error {
	rows, tails, err := loadRows(path)
	if err != nil {
		return err
	}
	key := func(tf float64, arm string) rowKey { return rowKey{tf, arm} }

	armOrder := []string{"off", "default", "skipwarm", "static"}
	exceedance := metric == "exceedance"
	fmt.Println("D28 hedge confirmatory sweep — synthetic tail+jitter, mock-only, $0")
	if exceedance {
		fmt.Printf("RUN 2 (pre-registered): metric = tail-exceedance P(TTFT>%.0fms) per arm, Wilson 95%% CI\n", exceedMs)
		fmt.Println("accept iff exceedance(arm) ≤ 0.5×exceedance(off) AND Wilson CIs non-overlapping AND p50 reg≤5% AND extra-req≤budget AND wasted-input(PROXY)≤10%")
	} else {
		fmt.Println("RUN 1: thresholds (unchanged) — p99↓≥25% AND bootstrap-95%-CI-lower>0 AND p50 regression≤5% AND extra-request-rate≤budget AND wasted-input≤10%")
	}
	for _, tf := range tails {
		off, haveOff := rows[key(tf, "off")]
		fmt.Printf("\n=== tail = %.0f%% ===\n", tf*100)
		fmt.Printf("%-9s %6s %8s %8s %8s %9s %10s %9s\n", "arm", "n", "p50ms", "p95ms", "p99ms", "hedged%", "cancelp99", "errors")
		for _, a := range armOrder {
			r, ok := rows[key(tf, a)]
			if !ok {
				continue
			}
			fmt.Printf("%-9s %6d %8.1f %8.1f %8.1f %9.1f %10.2f %9d\n", r.Arm, len(r.TTFTs), r.P50, r.P95, r.P99, r.HedgedRate*100, r.CancelP99Ms, r.Errors)
		}
		if !haveOff {
			fmt.Println("(no off baseline for this tail — skipping verdict)")
			continue
		}
		for _, a := range armOrder {
			if a == "off" {
				continue
			}
			r, ok := rows[key(tf, a)]
			if !ok {
				continue
			}
			if exceedance {
				printExceedanceVerdict(off, r, exceedMs)
			} else {
				printVerdict(off, r)
			}
		}
	}
	fmt.Println("\npost-hoc interpretation (NOT part of the verdict) goes in a separate labelled section of the report.")
	return nil
}

func printVerdict(off, r armResult) {
	p99Drop := (off.P99 - r.P99) / off.P99
	lo, hi := bootstrapP99DropCI(off.TTFTs, r.TTFTs, 2000)
	p50Reg := (r.P50 - off.P50) / off.P50
	// wasted-input is a PROXY: cancelled upstream calls report no usage, so we
	// cannot measure the loser's real input tokens. We approximate it as the
	// hedged (extra-request) rate, assuming each hedge duplicates an equal-size
	// prompt on the cancelled loser. Upper bound on true waste for equal prompts.
	wasted := r.HedgedRate
	cP99 := p99Drop >= 0.25
	cCI := lo > 0
	cP50 := p50Reg <= 0.05
	cBudget := r.HedgedRate <= r.Budget+1e-9
	cWaste := wasted <= 0.10
	accept := cP99 && cCI && cP50 && cBudget && cWaste
	verdict := "REJECT"
	if accept {
		verdict = "ACCEPT"
	}
	fmt.Printf("  %-9s -> %s\n", r.Arm, verdict)
	fmt.Printf("      p99 drop=%.1f%% [%s]  CI95=[%.1f%%,%.1f%%] [%s]  p50 reg=%.1f%% [%s]  extra-req=%.1f%% vs budget %.1f%% [%s]  wasted-input=%.1f%% [%s]\n",
		p99Drop*100, pass(cP99), lo*100, hi*100, pass(cCI), p50Reg*100, pass(cP50), r.HedgedRate*100, r.Budget*100, pass(cBudget), wasted*100, pass(cWaste))
	fmt.Printf("      (budget read from /debug/hedge; wasted-input is a PROXY = hedged-rate × equal-size prompt — cancelled calls report no usage)\n")
}

// wilson returns the Wilson score 95% CI (z=1.96) for a binomial proportion:
// k successes in n trials. Chosen over the normal approximation because it
// behaves for the small exceedance proportions here (a few % of n=1000).
func wilson(k, n int) (p, lo, hi float64) {
	if n == 0 {
		return 0, 0, 0
	}
	const z = 1.96
	p = float64(k) / float64(n)
	nf := float64(n)
	den := 1 + z*z/nf
	center := (p + z*z/(2*nf)) / den
	half := (z * math.Sqrt(p*(1-p)/nf+z*z/(4*nf*nf))) / den
	return p, center - half, center + half
}

// exceedCount counts TTFT samples strictly above thr (ms).
func exceedCount(ttfts []float64, thr float64) int {
	c := 0
	for _, v := range ttfts {
		if v > thr {
			c++
		}
	}
	return c
}

// printExceedanceVerdict is run 2's pre-registered rule: tail-exceedance
// P(TTFT > exceedMs) with Wilson 95% CIs. Accept iff exceedance(arm) is at most
// half of off's AND the Wilson intervals do not overlap (arm upper < off lower),
// with the same p50 / budget / wasted-PROXY side constraints as run 1.
func printExceedanceVerdict(off, r armResult, exceedMs float64) {
	kOff, nOff := exceedCount(off.TTFTs, exceedMs), len(off.TTFTs)
	kR, nR := exceedCount(r.TTFTs, exceedMs), len(r.TTFTs)
	eOff, offLo, offHi := wilson(kOff, nOff)
	eR, rLo, rHi := wilson(kR, nR)
	p50Reg := (r.P50 - off.P50) / off.P50
	wasted := r.HedgedRate

	cHalf := eR <= 0.5*eOff+1e-12
	cNonOverlap := rHi < offLo // arm's upper CI below off's lower CI
	cP50 := p50Reg <= 0.05
	cBudget := r.HedgedRate <= r.Budget+1e-9
	cWaste := wasted <= 0.10
	accept := cHalf && cNonOverlap && cP50 && cBudget && cWaste
	verdict := "REJECT"
	if accept {
		verdict = "ACCEPT"
	}
	fmt.Printf("  %-9s -> %s\n", r.Arm, verdict)
	fmt.Printf("      exceed(off)=%.1f%% [%.1f,%.1f]  exceed(%s)=%.1f%% [%.1f,%.1f]  ≤½off [%s]  CIs non-overlap [%s]\n",
		eOff*100, offLo*100, offHi*100, r.Arm, eR*100, rLo*100, rHi*100, pass(cHalf), pass(cNonOverlap))
	fmt.Printf("      p50 reg=%.1f%% [%s]  extra-req=%.1f%% vs budget %.1f%% [%s]  wasted-input(PROXY)=%.1f%% [%s]\n",
		p50Reg*100, pass(cP50), r.HedgedRate*100, r.Budget*100, pass(cBudget), wasted*100, pass(cWaste))
}

// printPairedAnalysis is the CRN payoff (EXPLORATORY — no accept/reject): because
// every arm saw the same injected tail/jitter per nonce, off and each arm can be
// compared request-by-request. It reports McNemar on the exceedance indicator and
// a PAIRED bootstrap for the p99 drop, alongside the unpaired bootstrap, so the
// variance reduction from pairing is visible.
func printPairedAnalysis(path string, exceedMs float64) error {
	rows, tails, err := loadRows(path)
	if err != nil {
		return err
	}
	fmt.Println("D28 hedge — CRN PAIRED analysis (EXPLORATORY, no verdicts)")
	fmt.Printf("exceedance indicator = TTFT > %.0f ms; McNemar on discordant pairs; paired vs unpaired bootstrap p99-drop CI\n", exceedMs)
	for _, tf := range tails {
		off, ok := rows[rowKey{tf, "off"}]
		fmt.Printf("\n=== tail = %.0f%% ===\n", tf*100)
		if !ok || len(off.Paired) == 0 {
			fmt.Println("(no off baseline with paired samples — skipping)")
			continue
		}
		for _, a := range []string{"default", "skipwarm", "static"} {
			r, ok := rows[rowKey{tf, a}]
			if !ok || len(r.Paired) == 0 {
				continue
			}
			offA, armA := pairedArrays(off, r)
			if len(offA) == 0 {
				fmt.Printf("  %-9s (no common nonces)\n", a)
				continue
			}
			// McNemar on the exceedance indicator.
			b, c := 0, 0 // b: off slow & arm fast (improvement); c: off fast & arm slow (regression)
			for i := range offA {
				os, as := offA[i] > exceedMs, armA[i] > exceedMs
				switch {
				case os && !as:
					b++
				case !os && as:
					c++
				}
			}
			chi2, p := 0.0, 1.0
			if b+c > 0 {
				chi2 = math.Pow(math.Abs(float64(b-c))-1, 2) / float64(b+c) // continuity-corrected
				p = math.Erfc(math.Sqrt(chi2 / 2))                          // χ²₁ survival
			}
			net := float64(b-c) / float64(len(offA))
			// Paired vs unpaired bootstrap p99-drop CI.
			plo, phi := pairedBootstrapP99DropCI(offA, armA, 2000)
			ulo, uhi := bootstrapP99DropCI(sortedCopy(offA), sortedCopy(armA), 2000)
			pw, uw := phi-plo, uhi-ulo
			redux := 0.0
			if pw > 0 {
				redux = uw / pw
			}
			fmt.Printf("  %-9s (paired n=%d common)\n", a, len(offA))
			fmt.Printf("      exceedance McNemar: off-slow/arm-fast b=%d, off-fast/arm-slow c=%d, χ²=%.1f, p=%.4g, net improvement=%.1f%%\n",
				b, c, chi2, p, net*100)
			fmt.Printf("      p99 drop: paired CI95=[%.1f%%,%.1f%%] (w=%.1f) · unpaired CI95=[%.1f%%,%.1f%%] (w=%.1f) → variance reduction ×%.2f\n",
				plo*100, phi*100, pw*100, ulo*100, uhi*100, uw*100, redux)
		}
	}
	fmt.Println("\n(EXPLORATORY: Part-B tuning, seeds 1–2 only, no ACCEPT/REJECT — the verdict waits for a pre-registered Run 3 on an unseen seed.)")
	return nil
}

// pairedArrays returns off and arm TTFTs aligned over their common nonces, in a
// deterministic (nonce-sorted) order so the bootstrap is reproducible.
func pairedArrays(off, arm armResult) (offA, armA []float64) {
	nonces := make([]string, 0, len(off.Paired))
	for nonce := range off.Paired {
		if _, ok := arm.Paired[nonce]; ok {
			nonces = append(nonces, nonce)
		}
	}
	sort.Strings(nonces)
	for _, nonce := range nonces {
		offA = append(offA, off.Paired[nonce])
		armA = append(armA, arm.Paired[nonce])
	}
	return
}

// pairedBootstrapP99DropCI resamples request INDICES (the same index into off and
// arm each draw) so the pairing is preserved — the common-random-numbers payoff.
func pairedBootstrapP99DropCI(offA, armA []float64, iters int) (lo, hi float64) {
	n := len(offA)
	if n == 0 {
		return 0, 0
	}
	rng := rand.New(rand.NewSource(1))
	drops := make([]float64, iters)
	bo, ba := make([]float64, n), make([]float64, n)
	for it := 0; it < iters; it++ {
		for i := 0; i < n; i++ {
			idx := rng.Intn(n)
			bo[i], ba[i] = offA[idx], armA[idx] // SAME idx → paired resample
		}
		so, sa := sortedCopy(bo), sortedCopy(ba)
		o99 := pctl(so, 99)
		if o99 == 0 {
			continue
		}
		drops[it] = (o99 - pctl(sa, 99)) / o99
	}
	sort.Float64s(drops)
	return pctl(drops, 2.5), pctl(drops, 97.5)
}

// printPareto is the EXPLORATORY Part-B sweep table (NO verdicts). It reads every
// row, pools the measured TTFTs across seeds by (tail, budget, rule) for arms and
// by tail for off, and prints a per-tail Pareto table: exceedance P(TTFT>thr)
// off→arm with Wilson 95% CIs, the p50 delta, the extra-request rate and the
// wasted-input PROXY. Rows are ordered by arm exceedance (best tail first).
func printPareto(path string, exceedMs float64) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	type cell struct {
		ttfts  []float64
		hedged []float64 // per-seed extra-request rates, to average
		budget float64
		paired map[int64]map[string]float64 // seed → (nonce → TTFT ms); for the within-seed CRN pairing
	}
	type armK struct {
		tail   float64
		budget float64
		rule   string
	}
	offByTail := map[float64]*cell{}
	arms := map[armK]*cell{}
	var tails []float64
	seenTail := map[float64]bool{}

	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 1<<20), 1<<26)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var r armResult
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			return err
		}
		if !seenTail[r.Tail] {
			seenTail[r.Tail] = true
			tails = append(tails, r.Tail)
		}
		addPaired := func(c *cell) {
			if len(r.Paired) == 0 {
				return
			}
			if c.paired == nil {
				c.paired = map[int64]map[string]float64{}
			}
			m := c.paired[r.Seed]
			if m == nil {
				m = map[string]float64{}
				c.paired[r.Seed] = m
			}
			for nonce, ms := range r.Paired {
				m[nonce] = ms
			}
		}
		if r.Arm == "off" {
			c := offByTail[r.Tail]
			if c == nil {
				c = &cell{}
				offByTail[r.Tail] = c
			}
			c.ttfts = append(c.ttfts, r.TTFTs...)
			addPaired(c)
			continue
		}
		rule := r.Rule
		if rule == "" {
			rule = "p95" // default percentile rule
		}
		k := armK{r.Tail, r.Budget, rule}
		c := arms[k]
		if c == nil {
			c = &cell{budget: r.Budget}
			arms[k] = c
		}
		c.ttfts = append(c.ttfts, r.TTFTs...)
		c.hedged = append(c.hedged, r.HedgedRate)
		addPaired(c)
	}
	if err := sc.Err(); err != nil {
		return err
	}
	sort.Float64s(tails)

	fmt.Printf("D28.1 hedge — EXPLORATORY Pareto sweep (seeds pooled; NO accept/reject)\n")
	fmt.Printf("exceedance = P(TTFT > %.0f ms), Wilson 95%% CI; extra-req & wasted-input are the hedge rate (PROXY);\n", exceedMs)
	fmt.Printf("CRN net = paired (b-c)/n on the exceedance indicator over common nonces (within seed, pooled), McNemar p\n\n")

	for _, tf := range tails {
		off := offByTail[tf]
		if off == nil {
			continue
		}
		offT := sortedCopy(off.ttfts)
		kOff, nOff := exceedCount(offT, exceedMs), len(offT)
		pOff, _, _ := wilson(kOff, nOff)
		offP50 := pctl(offT, 50)
		fmt.Printf("=== tail = %.0f%% ===  off: exceedance=%.2f%% (n=%d)  p50=%.1fms\n", tf*100, pOff*100, nOff, offP50)
		fmt.Printf("  %-7s %-5s  %-22s  %-8s  %-9s  %-9s  %-18s\n", "budget", "rule", "exceedance arm [95% CI]", "p50 Δ", "extra-req", "wasted*", "CRN net [McNemar p]")

		// collect this tail's arm cells, order by arm exceedance (Pareto: lowest first)
		type row struct {
			budget             float64
			rule               string
			pArm, loArm, hiArm float64
			p50d, extra        float64
			net, mcp           float64 // CRN paired: net (b-c)/n improvement + McNemar p (pooled over seeds)
			pairN              int
		}
		var rows []row
		for k, c := range arms {
			if k.tail != tf {
				continue
			}
			armT := sortedCopy(c.ttfts)
			kArm, nArm := exceedCount(armT, exceedMs), len(armT)
			pArm, lo, hi := wilson(kArm, nArm)
			p50d := 0.0
			if offP50 > 0 {
				p50d = (pctl(armT, 50) - offP50) / offP50 * 100
			}
			// CRN paired: for each seed, align off vs arm over COMMON nonces (same
			// logical request, same injected slow-ness); pool discordant counts.
			var b, c2, ntot int
			for seed, am := range c.paired {
				om := off.paired[seed]
				if om == nil {
					continue
				}
				for nonce, ams := range am {
					oms, ok := om[nonce]
					if !ok {
						continue
					}
					ntot++
					offSlow, armSlow := oms > exceedMs, ams > exceedMs
					if offSlow && !armSlow {
						b++ // off slow, arm fast ⇒ improvement
					} else if !offSlow && armSlow {
						c2++ // off fast, arm slow ⇒ regression
					}
				}
			}
			net, mcp := 0.0, 1.0
			if ntot > 0 {
				net = float64(b-c2) / float64(ntot)
			}
			if b+c2 > 0 {
				chi2 := math.Pow(math.Abs(float64(b-c2))-1, 2) / float64(b+c2) // continuity-corrected
				mcp = math.Erfc(math.Sqrt(chi2 / 2))
			}
			rows = append(rows, row{k.budget, k.rule, pArm, lo, hi, p50d, mean(c.hedged), net, mcp, ntot})
		}
		sort.Slice(rows, func(i, j int) bool {
			if rows[i].pArm != rows[j].pArm {
				return rows[i].pArm < rows[j].pArm
			}
			return rows[i].budget < rows[j].budget
		})
		for _, r := range rows {
			ci := fmt.Sprintf("%.2f%% [%.2f,%.2f]", r.pArm*100, r.loArm*100, r.hiArm*100)
			paired := fmt.Sprintf("%+.2f%% [p=%.3g]", r.net*100, r.mcp)
			fmt.Printf("  %-7.2f %-5s  %-22s  %+7.1f%%  %8.2f%%  %8.2f%%  %-18s\n",
				r.budget, r.rule, ci, r.p50d, r.extra*100, r.extra*100, paired)
		}
		fmt.Println()
	}
	fmt.Printf("(EXPLORATORY: Part-B tuning, seeds 1–2 only, no ACCEPT/REJECT — the verdict waits for a pre-registered Run 3 on an unseen seed.)\n")
	return nil
}

func mean(xs []float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := 0.0
	for _, v := range xs {
		s += v
	}
	return s / float64(len(xs))
}

func sortedCopy(xs []float64) []float64 {
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	return s
}

func pass(ok bool) string {
	if ok {
		return "PASS"
	}
	return "FAIL"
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

func maxi(a, b int) int {
	if a > b {
		return a
	}
	return b
}
