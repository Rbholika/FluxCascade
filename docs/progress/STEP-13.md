# STEP 13: Circuit breaker, TTFT timer, failover before the first byte

## Built
- **`breaker/` (own impl, D23 — no library)** — `Closed/Open/HalfOpen`. Trips after N consecutive failures; `Open` rejects until the cooldown elapses; the `Open→HalfOpen` transition admits **exactly one** probe (guarded by a `probing` flag so a recovering provider isn't stampeded); a failed probe re-opens, a success closes. `Failure(retryAfter)` sets the window to `max(cooldown, retryAfter)`. All state under one `sync.Mutex`; the `Clock` is injected so tests drive cooldowns without sleeping. `Snapshot()` feeds `/debug/breakers`.
- **`router.Route` (replaced the stub)** — tries candidates in config order:
  - skips a provider whose breaker is `Open` (`attempts += name:breaker_open`, no call);
  - gives each attempt its own `context.WithCancel`; the provider transpiles `req` to its own wire format, so **failover across formats just works**;
  - **TTFT SLA**: the first event is read in a goroutine raced against a timer from request send; on timeout the attempt ctx is cancelled (unblocking the read → the goroutine exits, no leak);
  - a failure **before the first event** (TTFT / 429 / 5xx / conn) trips the breaker and moves to the next candidate; **nothing was forwarded**, so this is safe (D11);
  - a **4xx request fault** is *not* a breaker failure and does *not* fail over — it would just be rejected again and would punish a healthy provider; it returns immediately;
  - on the first event the breaker is marked `Success` — the **point of no return** for this upstream call; a later stream error goes to the client, the router does not switch;
  - all candidates exhausted → `ErrAllProvidersFailed` with the attempts string.
  Spans `router.attempt` carry `flux.provider`, `flux.outcome` (ok / ttft_timeout / 429 / 5xx / breaker_open / rejected / cancelled), `flux.ttft_ms`.
- **Point of no return is per upstream call** — the deref loop calls `Route` each hop, so a later hop is a fresh call that may fail over again even after the client has bytes (text is never duplicated because each hop is a new turn). Documented in `router.go` referencing D11.
- **Headers** `X-Flux-Provider` / `X-Flux-Failover` / `X-Flux-Attempts` are set only from the first-event result, i.e. at the point of no return, so they are always truthful.
- **`GET /debug/breakers`** (opt-in via `FLUX_DEBUG`) returns each provider's breaker snapshot.
- **Config**: `FLUX_TTFT_SLA_MS` (default 10s; 0 disables), `FLUX_BREAKER_FAILURES` (5), `FLUX_BREAKER_COOLDOWN_MS` (10s). Provider order in `FLUX_PROVIDERS` is the route order.

## Verification
```
make test → all Go packages ok (breaker + router + httpapi), pytest unaffected
breaker (fake clock): closed→open after threshold; success resets the run; open→half-open one
  probe; failed probe re-opens; Retry-After extends the cooldown past the base.
router (mock providers): TTFT timeout → failover (Failover=1, attempts "…:ttft_timeout,…:ok");
  429 → failover + breaker opens; mid-stream error after first byte → surfaced to client, backup
  NOT called; all fail → ErrAllProvidersFailed with attempts; open breaker skipped (no Stream call);
  4xx → no trip, no failover; cross-format failover preserves a pending tool call in history;
  NO goroutine leak after a TTFT-timeout cancellation (NumGoroutine settles).
httpapi: TTFT spike → X-Flux-Provider: backup, X-Flux-Failover: 1, X-Flux-Attempts lists
  ttft_timeout; /debug/breakers 200 with FLUX_DEBUG, hidden without it.
```
Note: `-race` needs cgo; on this Windows box the Makefile runs tests without it (GORACE empty). CI runs `-race` on Linux.

## Defend-it
- *429 halfway through a stream?* No failover after the first forwarded byte — a client-format error event, stream ends. Before the first byte: cancel, trip, switch.
- *Why one half-open probe?* A thundering herd on a just-recovering provider would trip it straight back.
- *Why isn't a 400 a breaker failure?* It's the request's fault; tripping would punish a healthy provider.
- *Where does the TTFT clock start?* At request send, so connect + queue time counts — that's what users feel.

## Numbers produced
None. TTFT distributions and failover rates are chaos-scenario bench outputs (STEP-16/17).
