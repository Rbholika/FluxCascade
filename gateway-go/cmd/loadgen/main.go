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
	"sync"
	"time"
)

func main() {
	gw := flag.String("gw", "http://127.0.0.1:8080", "gateway base URL")
	mock := flag.String("mock", "http://127.0.0.1:8081", "mock OpenAI base URL (direct baseline)")
	key := flag.String("key", "sk-sre", "gateway API key (role)")
	rps := flag.Int("rps", 25, "target requests per second")
	dur := flag.Duration("dur", 60*time.Second, "measured duration per phase")
	strategy := flag.String("strategy", "passthrough", "passthrough | per_task")
	ntools := flag.Int("ntools", 40, "number of tools in the request (passthrough sends all upstream)")
	asJSON := flag.Bool("json", false, "emit a JSON result line instead of a table")
	flag.Parse()

	fluxStrategy := "full_catalog"
	if *strategy == "per_task" {
		fluxStrategy = "per_task"
	}
	body := chatBody(*ntools)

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
	base := runPhase("mock-direct", *mock+"/v1/chat/completions", mockHdr, body, *rps, *dur)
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
	gwp := runPhase("gateway", *gw+"/v1/chat/completions", gwHdr, body, *rps, *dur)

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
	lagP99    float64 // send-schedule lag p99, ms (host-saturation signal)
}

func runPhase(name, url string, hdr map[string]string, body []byte, rps int, dur time.Duration) phase {
	interval := time.Second / time.Duration(rps)
	client := &http.Client{Timeout: 30 * time.Second}
	sem := make(chan struct{}, rps*4) // in-flight cap; hitting it means the host is behind
	var mu sync.Mutex
	p := phase{name: name}
	var lags []float64
	var wg sync.WaitGroup

	// 1 s warm-up (discarded) so cold connections/JIT don't skew the first percentiles.
	warm := time.Now().Add(time.Second)
	for time.Now().Before(warm) {
		_, _, _ = doReq(client, url, hdr, body)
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
			ms, ok, _ := doReq(client, url, hdr, body)
			mu.Lock()
			if ok {
				p.lat = append(p.lat, ms)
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

func doReq(c *http.Client, url string, hdr map[string]string, body []byte) (ms float64, ok bool, err error) {
	req, err := http.NewRequestWithContext(context.Background(), http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return 0, false, err
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	t0 := time.Now()
	resp, err := c.Do(req)
	if err != nil {
		return 0, false, err
	}
	_, _ = io.Copy(io.Discard, resp.Body) // read the whole body so timing includes it
	resp.Body.Close()
	return time.Since(t0).Seconds() * 1000.0, resp.StatusCode == http.StatusOK, nil
}

func chatBody(ntools int) []byte {
	type fn struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	}
	type tool struct {
		Type     string `json:"type"`
		Function fn     `json:"function"`
	}
	tools := make([]tool, ntools)
	for i := range tools {
		tools[i] = tool{Type: "function", Function: fn{
			Name: fmt.Sprintf("tool_%d", i), Description: "synthetic load tool",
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
			"errors":          base.errors + gw.errors,
			"saturated":       base.saturated || gw.saturated,
			"send_lag_p99_ms": map[string]float64{"mock": base.lagP99, "gateway": gw.lagP99},
		})
		fmt.Println(string(out))
		return
	}
	fmt.Printf("loadgen — local mock, laptop | strategy=%s rps=%d dur=%s ntools=%d\n", strategy, rps, dur, ntools)
	fmt.Printf("machine: %s\n", specs)
	fmt.Printf("                 p50        p95        p99      n    err\n")
	fmt.Printf("mock-direct  %8.2f   %8.2f   %8.2f  %5d  %5d\n", b50, b95, b99, len(base.lat), base.errors)
	fmt.Printf("gateway      %8.2f   %8.2f   %8.2f  %5d  %5d\n", g50, g95, g99, len(gw.lat), gw.errors)
	fmt.Printf("ADDED (gw-mock) %5.2f   %8.2f   %8.2f   ms (gateway overhead)\n", g50-b50, g95-b95, g99-b99)
	fmt.Printf("send-lag p99: mock=%.2f gateway=%.2f ms | saturated=%v\n", base.lagP99, gw.lagP99, base.saturated || gw.saturated)
	if base.saturated || gw.saturated {
		fmt.Println("WARNING: host saturated — not a clean measurement (rerun at lower rps).")
	}
}
