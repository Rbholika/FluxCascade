# STEP 13: Circuit breaker, TTFT timer, failover before first byte
**Day 4 · 90 min · depends on: STEP-12**

## a) Goal and why it matters
The resilience core (D11, D23). Interview angle: "Walk me through what happens when the primary returns 429 halfway through a stream." → no failover after the first forwarded byte; error to the client in its format; before that, cancel and switch.

## b) Files
`gateway-go/internal/breaker/{breaker.go,clock.go}` (+ tests), `gateway-go/internal/router/router.go` (replace stub) (+ tests), `GET /debug/breakers`, config for candidates.

## c) CODING-AGENT PROMPT
```
Implement STEP 13 of FluxCascade. Read CLAUDE.md, docs/03-LLD.md §3.5, §3.6, docs/06-DECISIONS.md D11, D23, spikes/ttft/main.go (the proven pattern), docs/10-TEST-STRATEGY.md (router + breaker checklists).

Requirements:
1. breaker: own implementation (no library). States closed/open/half-open; consecutive-failure threshold; cooldown; exactly one half-open probe (atomic); Failure(retryAfter) extends the cooldown to max(cooldown, retryAfter); injected Clock interface; mutex-protected; Snapshot() for /debug/breakers.
2. router.Route per the §3.6 pseudocode: ordered candidates from config (e.g., FLUX_ROUTE="groq,ollama" or "mock-openai,mock-anthropic"); skip open breakers; per-attempt context; TTFT timer from request send to first canonical event; failures before the first forwarded event → cancel, record, next; after the first forwarded event, a stream error → error event to the client, no switch; all failed → 503 all_providers_failed with attempts. 400/401/422 from an upstream are not breaker failures. Transpile per candidate wire format (a failover from an OpenAI-format upstream to an Anthropic-format upstream must work).
3. Headers X-Flux-Provider, X-Flux-Failover, X-Flux-Attempts are written only at the point of no return. Spans router.attempt with outcome ok|ttft_timeout|429|5xx|conn|breaker_open.
4. The deref loop calls Route per hop, so each hop independently may fail over (document this in a code comment referencing D11).
5. Tests (fake clock, mock providers): all checklist items in docs/10 for breaker and router, including: goroutine-leak check after cancellation (runtime.NumGoroutine before/after with a settle loop), and a failover from OpenAI-format to Anthropic-format preserving a pending tool call in history.

Acceptance criteria: tests green with -race; with mock profiles, a TTFT spike on the primary yields X-Flux-Failover: 1 and X-Flux-Attempts listing ttft_timeout; a mid-stream cut yields a client-format error with no failover.
```

## d) Verification
```bash
make test
# primary mock with {"ttft_ms":5000}, SLA 1000 ms → curl shows failover to the second mock
# primary mock with {"p_midstream_cut":1} → curl shows streamed tokens then an error event, X-Flux-Failover: 0
curl -s localhost:8080/debug/breakers   # with FLUX_DEBUG=1
```

## e) Defend-it
- *Why does half-open allow only one probe?* Otherwise a recovering provider gets hit by a thundering herd and trips again.
- *Why is a 400 not a breaker failure?* It's the request's fault; tripping the breaker would punish a healthy provider.
- *Where does the TTFT clock start?* At request send, so connection setup and queueing time count; that's what users feel.

## f) Commit and report
`feat(gateway): circuit breaker and TTFT-guarded failover router` · Paste back: test output + the two curl scenarios.
