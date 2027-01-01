// Command loadgen measures the gateway's ADDED latency over a zero-TTFT mock
// upstream. It drives the same chat request at a fixed rate against (a) the mock
// directly and (b) the gateway, then reports p50/p95/p99 for each and their
// difference (gateway - mock) = gateway overhead. Mock only, $0, laptop-light.
//
// Stdlib only (gateway-go CLAUDE.md: standard library first; no installs). It does
// NOT start anything — bring up the mock (and, for per_task, the gateway + retrieval)
// yourself, e.g. `make run-mock` and `make run-gw` + `make run-ret`.
//
// Laptop-light guard: sends are scheduled on a fixed-interval ticker and each runs in
// its own goroutine bounded by a semaphore. If the host can't keep the schedule
// (send-lag p99 over one interval) or in-flight hits the cap, the phase is marked
// SATURATED and the tool exits non-zero — so a CPU-pegged run is never reported as a
// clean measurement.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"runtime"
	"sort"
	"strconv"
	"sync"
	"time"
)

func main() {
	gw := flag.String("gw", "http://127.0.0.1:8080", "gateway base URL")
	mock := flag.String("mock", "http://127.0.0.1:8081", "mock OpenAI base URL (direct baseline)")
	ret := flag.String("ret", "http://127.0.0.1:8090", "retrieval base URL (for real catalog tool ids)")
	key := flag.String("key", "sk-sre", "gateway API key (role)")
	roleMask := flag.Uint64("role-mask", 2, "role mask for -key, used to pick catalog tools the role may see (sre=2); must match the key's server-side mask")
	rps := flag.Int("rps", 25, "target requests per second")
	dur := flag.Duration("dur", 60*time.Second, "measured duration per phase")
	strategy := flag.String("strategy", "passthrough", "passthrough | per_task")
	ntools := flag.Int("ntools", 40, "number of tools in the request (passthrough forwards all the role may see)")
	syntheticTools := flag.Bool("synthetic-tools", false, "send synthetic tools not in the catalog (the old behaviour; full_catalog RBAC strips them so passthrough forwards ~1 — see INCIDENTS E31)")
	asJSON := flag.Bool("json", false, "emit a JSON result line instead of a table")
	timings := flag.Bool("timings", false, "ask the gateway for per-component prepare() timings (needs the gateway started with FLUX_DEBUG_TIMING=1) and report their p50/p95 (E28 breakdown)")
	flag.Parse()

	fluxStrategy := "full_catalog"
	if *strategy == "per_task" {
		fluxStrategy = "per_task"
	}

	// Build the request's tool list. Real catalog ids (default) are visible to the
	// role, so full_catalog's RBAC policy keeps them and passthrough truly forwards
	// N tools (INCIDENTS E31). -synthetic-tools restores the old non-catalog tools.
	var toolNames []string
	if *syntheticTools {
		toolNames = syntheticToolNames(*ntools)
	} else {
		names, err := catalogToolNames(*ret, *roleMask, *ntools)
		if err != nil {
			fmt.Fprintf(os.Stderr, "fetch catalog tools failed (is retrieval up at %s?): %v\n", *ret, err)
			os.Exit(2)
		}
		toolNames = names
	}
	body := chatBody(toolNames)

	// per_task freezes a tool set once via /v1/tasks; that one-time call is excluded
	// from the per-request latency (we measure the steady-state chat turn).
	taskID, sessionID := "", "loadgen-session"
	if fluxStrategy == "per_task" {
		id, err := openTask(*gw, *key, sessionID)
		if err != nil {
			fmt.Fprintf(os.Stderr, "open_task failed (is the gateway + retrieval up?): %v\n", err)
			os.Exit(2)
		}
		taskID = id
	}

	// Baseline: the mock directly, no gateway, no flux headers.
	mockHdr := map[string]string{"Content-Type": "application/json"}
	base := runPhase("mock-direct", *mock+"/v1/chat/completions", mockHdr, body, *rps, *dur, false)
	// Gateway: same request, with the strategy (and task id for per_task).
	gwHdr := map[string]string{
		"Content-Type":      "application/json",
		"Authorization":     "Bearer " + *key,
		"X-Flux-Strategy":   fluxStrategy,
		"X-Flux-Session-Id": sessionID,
	}
	if taskID != "" {
		gwHdr["X-Flux-Task-Id"] = taskID
	}
	if *timings {
		gwHdr["X-Flux-Debug-Timing"] = "1" // gateway echoes per-component prep timings
	}
	gwp := runPhase("gateway", *gw+"/v1/chat/completions", gwHdr, body, *rps, *dur, *timings)

	report(*strategy, *rps, *dur, *ntools, base, gwp, *asJSON)
	if base.saturated || gwp.saturated || base.errors > 0 || gwp.errors > 0 {
		os.Exit(1) // not a clean measurement
	}
}

// phase holds one phase's measured latencies (ms) and health signals.
type phase struct {
	name      string
	lat       []float64 // request latency, ms
	errors    int
	saturated bool
	lagP99    float64              // send-schedule lag p99, ms (host-saturation signal)
	comp      map[string][]float64 // per-component server timings (ms), when -timings is on
	toolsSent string               // last X-Flux-Tools-Sent seen (gateway phase; how many tools were forwarded)
}

func runPhase(name, url string, hdr map[string]string, body []byte, rps int, dur time.Duration, collectTimings bool) phase {
	interval := time.Second / time.Duration(rps)
	client := &http.Client{Timeout: 30 * time.Second}
	sem := make(chan struct{}, rps*4) // in-flight cap; hitting it means the host is behind
	var mu sync.Mutex
	p := phase{name: name}
	if collectTimings {
		p.comp = make(map[string][]float64)
	}
	var lags []float64
	var wg sync.WaitGroup

	// 1 s warm-up (discarded) so cold connections/JIT don't skew the first percentiles.
	warm := time.Now().Add(time.Second)
	for time.Now().Before(warm) {
		_, _, _, _ = doReq(client, url, hdr, body)
		time.Sleep(interval)
	}

	start := time.Now()
	deadline := start.Add(dur)
	tick := 0
	for now := time.Now(); now.Before(deadline); now = time.Now() {
		expected := start.Add(time.Duration(tick) * interval)
		lag := now.Sub(expected).Seconds() * 1000.0
		mu.Lock()
		lags = append(lags, lag)
		mu.Unlock()
		select {
		case sem <- struct{}{}:
		default: // in-flight cap hit: host can't keep up
			mu.Lock()
			p.saturated = true
			mu.Unlock()
			sem <- struct{}{} // block until a slot frees, then continue
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			defer func() { <-sem }()
			ms, ok, rh, _ := doReq(client, url, hdr, body)
			mu.Lock()
			if ok {
				p.lat = append(p.lat, ms)
				if rh != nil {
					if ts := rh.Get("X-Flux-Tools-Sent"); ts != "" {
						p.toolsSent = ts
					}
				}
				if collectTimings && rh != nil {
					for _, c := range timingComponents {
						if v := rh.Get(c.header); v != "" {
							if f, perr := strconv.ParseFloat(v, 64); perr == nil {
								p.comp[c.name] = append(p.comp[c.name], f)
							}
						}
					}
				}
			} else {
				p.errors++
			}
			mu.Unlock()
		}()
		tick++
		if sleep := time.Until(start.Add(time.Duration(tick) * interval)); sleep > 0 {
			time.Sleep(sleep)
		}
	}
	wg.Wait()
	p.lagP99 = pctl(lags, 99)
	if p.lagP99 > interval.Seconds()*1000.0 { // p99 send-lag over one interval => saturated
		p.saturated = true
	}
	return p
}

func doReq(c *http.Client, url string, hdr map[string]string, body []byte) (ms float64, ok bool, respHdr http.Header, err error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, false, nil, err
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	t0 := time.Now()
	resp, err := c.Do(req)
	if err != nil {
		return 0, false, nil, err
	}
	_, _ = io.Copy(io.Discard, resp.Body) // read the whole body so timing includes it
	resp.Body.Close()
	return time.Since(t0).Seconds() * 1000.0, resp.StatusCode == http.StatusOK, resp.Header, nil
}

// timingComponents maps a short name to the gateway's per-component debug header
// (X-Flux-Debug-Timing path). Order is the render order in the report.
var timingComponents = []struct{ name, header string }{
	{"sel", "X-Flux-T-Sel-Ms"},
	{"store_get", "X-Flux-T-Store-Get-Ms"},
	{"offload", "X-Flux-T-Offload-Ms"},
	{"compile", "X-Flux-T-Compile-Ms"},
	{"prep", "X-Flux-T-Prep-Ms"},
}

// syntheticToolNames returns tool_0..tool_{n-1} — names that are NOT in the
// catalog, so full_catalog's RBAC policy strips them (the old behaviour; E31).
func syntheticToolNames(n int) []string {
	names := make([]string, n)
	for i := range names {
		names[i] = fmt.Sprintf("tool_%d", i)
	}
	return names
}

// catalogToolNames fetches the real catalog from retrieval and returns the first
// n tool names the role mask may see (sorted for a deterministic set). These are
// real ids, so passthrough (full_catalog) forwards them instead of having RBAC
// strip them (INCIDENTS E31). Same source the gateway loads its catalog from.
func catalogToolNames(retURL string, mask uint64, n int) ([]string, error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodGet, retURL+"/v1/catalog", nil)
	if err != nil {
		return nil, err
	}
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("catalog status %d", resp.StatusCode)
	}
	var cat struct {
		Tools []struct {
			Name     string `json:"name"`
			RoleMask uint64 `json:"role_mask"`
		} `json:"tools"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&cat); err != nil {
		return nil, err
	}
	var names []string
	for _, t := range cat.Tools {
		if t.RoleMask&mask != 0 { // same bit test as the gateway's RBAC policy
			names = append(names, t.Name)
		}
	}
	sort.Strings(names)
	if len(names) < n {
		return nil, fmt.Errorf("catalog has only %d tools visible to role mask %d, need %d", len(names), mask, n)
	}
	return names[:n], nil
}

// chatBody builds the fixed chat request driven at the target rate. Each tool
// carries a minimal object schema; the gateway compiles the role-authorized
// subset (all of them, for real catalog ids).
func chatBody(toolNames []string) []byte {
	type fn struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	}
	type tool struct {
		Type     string `json:"type"`
		Function fn     `json:"function"`
	}
	tools := make([]tool, len(toolNames))
	for i, name := range toolNames {
		tools[i] = tool{Type: "function", Function: fn{
			Name: name, Description: "load tool",
			Parameters: map[string]any{"type": "object",
				"properties": map[string]any{"x": map[string]any{"type": "string"}}},
		}}
	}
	b, _ := json.Marshal(map[string]any{
		"model":  "flux",
		"stream": false,
		"messages": []map[string]string{
			{"role": "system", "content": "You are a load-test assistant."},
			{"role": "user", "content": "ping"},
		},
		"tools": tools,
	})
	return b
}

func openTask(gw, key, sessionID string) (string, error) {
	b, _ := json.Marshal(map[string]string{"session_id": sessionID, "intent": "load test", "strategy": "per_task"})
	req, _ := http.NewRequestWithContext(context.Background(), http.MethodPost, gw+"/v1/tasks", bytes.NewReader(b))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("X-Flux-Strategy", "per_task")
	req.Header.Set("X-Flux-Session-Id", sessionID)
	resp, err := (&http.Client{Timeout: 30 * time.Second}).Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("status %d", resp.StatusCode)
	}
	var out struct {
		TaskID string `json:"task_id"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", err
	}
	return out.TaskID, nil
}

// pctl returns the nearest-rank percentile (0..100) of xs, in xs's units. 0 for empty.
func pctl(xs []float64, p float64) float64 {
	if len(xs) == 0 {
		return 0
	}
	s := append([]float64(nil), xs...)
	sort.Float64s(s)
	rank := int(math.Ceil(p/100.0*float64(len(s)))) - 1
	if rank < 0 {
		rank = 0
	}
	if rank >= len(s) {
		rank = len(s) - 1
	}
	return s[rank]
}

func report(strategy string, rps int, dur time.Duration, ntools int, base, gw phase, asJSON bool) {
	b50, b95, b99 := pctl(base.lat, 50), pctl(base.lat, 95), pctl(base.lat, 99)
	g50, g95, g99 := pctl(gw.lat, 50), pctl(gw.lat, 95), pctl(gw.lat, 99)
	specs := fmt.Sprintf("%s/%s, %d CPU, %s", runtime.GOOS, runtime.GOARCH, runtime.NumCPU(), runtime.Version())
	if asJSON {
		out, _ := json.Marshal(map[string]any{
			"label": "local mock, laptop", "strategy": strategy, "rps": rps,
			"dur_s": dur.Seconds(), "ntools": ntools, "machine": specs,
			"mock_direct_ms": map[string]float64{"p50": b50, "p95": b95, "p99": b99},
			"gateway_ms":     map[string]float64{"p50": g50, "p95": g95, "p99": g99},
			"added_ms":       map[string]float64{"p50": g50 - b50, "p95": g95 - b95, "p99": g99 - b99},
			"n_mock":         len(base.lat), "n_gw": len(gw.lat),
			"tools_sent":      gw.toolsSent,
			"errors":          base.errors + gw.errors,
			"saturated":       base.saturated || gw.saturated,
			"send_lag_p99_ms": map[string]float64{"mock": base.lagP99, "gateway": gw.lagP99},
			"components_ms":   componentStats(gw),
		})
		fmt.Println(string(out))
		return
	}
	fmt.Printf("loadgen — local mock, laptop | strategy=%s rps=%d dur=%s ntools=%d\n", strategy, rps, dur, ntools)
	fmt.Printf("machine: %s\n", specs)
	fmt.Printf("                 p50        p95        p99      n    err\n")
	fmt.Printf("mock-direct  %8.2f   %8.2f   %8.2f  %5d  %5d\n", b50, b95, b99, len(base.lat), base.errors)
	fmt.Printf("gateway      %8.2f   %8.2f   %8.2f  %5d  %5d  (tools_sent=%s)\n", g50, g95, g99, len(gw.lat), gw.errors, gw.toolsSent)
	fmt.Printf("ADDED (gw-mock) %5.2f   %8.2f   %8.2f   ms (gateway overhead)\n", g50-b50, g95-b95, g99-b99)
	fmt.Printf("send-lag p99: mock=%.2f gateway=%.2f ms | saturated=%v\n", base.lagP99, gw.lagP99, base.saturated || gw.saturated)
	if base.saturated || gw.saturated {
		fmt.Println("WARNING: host saturated — not a clean measurement (rerun at lower rps).")
	}
	if len(gw.comp) > 0 {
		fmt.Printf("\nper-component gateway timing (server-side, ms)   n    p50        p95        p99\n")
		for _, c := range timingComponents {
			xs := gw.comp[c.name]
			if len(xs) == 0 {
				continue
			}
			fmt.Printf("  %-12s                             %5d  %8.3f   %8.3f   %8.3f\n",
				c.name, len(xs), pctl(xs, 50), pctl(xs, 95), pctl(xs, 99))
		}
		fmt.Println("  (sel includes store_get; prep = whole prepare() pipeline; offload≈0 when no tool outputs)")
	}
}

// componentStats turns a phase's per-component samples into a JSON-friendly
// p50/p95/p99 map (E28 breakdown); nil when -timings was off.
func componentStats(p phase) map[string]map[string]float64 {
	if len(p.comp) == 0 {
		return nil
	}
	out := make(map[string]map[string]float64, len(p.comp))
	for _, c := range timingComponents {
		xs := p.comp[c.name]
		if len(xs) == 0 {
			continue
		}
		out[c.name] = map[string]float64{"p50": pctl(xs, 50), "p95": pctl(xs, 95), "p99": pctl(xs, 99), "n": float64(len(xs))}
	}
	return out
}
