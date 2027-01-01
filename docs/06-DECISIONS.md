# 06 · Architecture decision records (ADRs)

Format: **Status** · Context · Decision · Consequences · Measured by · Interview defense.
Statuses: *Accepted*, *Proposed* (needs Ritwik's OK), *Superseded*.
Any deviation from an Accepted ADR is proposed in chat first and then recorded here as a new ADR.
Incidents that tested these decisions are logged in [`INCIDENTS.md`](INCIDENTS.md); high-value ones are cross-referenced by ID below.

---
### D1 · Select tools per task, not per turn
**Accepted.** Context: Anthropic caches the prefix in the order tools → system → messages, so a tool list that changes every turn invalidates the cache, and other providers' prefix caching works the same way. Decision: tools are selected when a task starts and frozen for it; alternative `core_plus_search` = stable core set + `search_tools` meta-tool. Consequences: a selection miss lasts the whole task; mitigated by `search_tools`. Measured by: M2, M3, M4 across `per_turn` / `per_task` / `core_plus_search` / `full_catalog`. Defense: "Retrieval accuracy and cache stability pull in opposite directions; I chose the task as the unit and measured the tradeoff instead of guessing."

### D2 · Failover can't carry a provider's server-side cache
**Accepted.** Context: a prompt cache lives inside one provider. Decision: canonical state keeps conversation and tool-call semantics correct; the first turn after failover is cold. Consequences: we report a "failover tax" and never claim cache preservation. Measured by: M7. Incidents: [INCIDENTS](INCIDENTS.md) E1 (a failover accidentally hit the warm cache — the reason for D27). Defense: "Correct-but-cold beats fast-but-wrong; I quantified the cost."

### D3 · Scorer interface with heuristic fallback; Jev optional
**Accepted.** Context: an external routing model's API may change or be unavailable. Decision: Go `Scorer` interface; implementations in order: heuristic → local small model (Ollama) → Jev (only if free access exists and its docs are verified). Consequences: the project is complete without any external scorer. Measured by: M9 (stretch). Defense: "Depend on an interface, not a vendor."

### D4 · Real speculation with cancellation
**Accepted (stretch).** Decision: the Tier-1 draft and the scorer run concurrently in goroutines; the draft is cancelled via `context` if the scorer picks the frontier tier; the draft is buffered until the decision. Consequences: wasted draft tokens on a frontier verdict; measured. Measured by: M9. Defense: "Latency hiding with bounded waste, and cancellation propagates to the HTTP request."

### D5 · Retrieval latency includes query embedding
**Accepted.** Decision: report end-to-end retrieval latency (embed + SQL + fusion + network hop), with each component separate. Measured by: M5. Defense: "SQL-only latency hides the dominant cost."

### D6 · No semantic cache in v1
**Accepted.** Context: a semantically similar request can need a different tool call; replaying a cached mutating action is dangerous. Decision: no response caching of any kind. Defense: "The failure mode is a wrong action, not a slow answer."

### D7 · Benchmark data = real MCP schemas + labeled synthetic distractors
**Accepted.** Decision: tools extracted from public MCP servers (with source URL + license) plus generated near-duplicate distractors flagged `synthetic`. Defense: "Real schemas for realism, synthetic distractors for difficulty, and every row says which it is."

### D8 · Integrity rule for numbers
**Accepted.** Decision: every published number comes from flux-bench output and is labeled "on a synthetic N-task benchmark", with mock/real and N. Draft-doc percentages are hypotheses. Defense: "Every number links to a results file and a commit."

### D9 · BM25 via ParadeDB `pg_search` + pgvector, fused with RRF (k = 60)
**Accepted** (confirmed by Ritwik, STEP-01). Image pinned `paradedb/paradedb:0.28.4-pg18`; verified on first boot that it ships both `pg_search` 0.28.4 and `vector` (pgvector) 0.8.7. Note: `pg_search` is AGPL-3.0 — matters only if the image is redistributed (Day-7 README check). The pgvector/pg16 fallback in this ADR remains the documented escape hatch. Context: Postgres `ts_rank_cd` isn't BM25 (no IDF, different length normalization); tool descriptions are short and rare terms matter. Decision: BM25 + vector, fused with RRF; keep `ts_rank_cd` as a mode for the ablation. Fallback if rejected: Postgres 16 + pgvector with `fts` as the lexical mode, and stop calling it BM25. Measured by: M1 four-way ablation (fts, bm25, vector, hybrid). Defense: "IDF is why BM25 wins on short documents, and I measured it."

### D10 · Context compiler in Go; Python only embeds and retrieves
**Accepted.** Decision: compile on the hot path in Go; retrieval-py is called once per task (or on `search_tools`). Defense: "Python for the ML ecosystem off the hot path, Go for the request path."

### D11 · Failover only before the first byte is forwarded
**Accepted.** Decision: failover is allowed until the first event from an upstream call has been written to the client; after that, errors go to the client. Per-upstream-call rule: a later deref hop can fail over again. Proven in `spikes/ttft/` (vet + race clean). Defense: "Duplicate or garbled output is worse than an error the client can retry."

### D12 · `flux_deref` is a bounded loop inside the gateway (max 2 hops)
**Accepted.** Context: the client doesn't know about refs. Decision: the gateway resolves deref calls itself; each hop is a span; there's a hard cap. Defense: "Bounded agency at the infra layer: no unbounded loops on someone else's budget."

### D13 · Exact vector scan, no ANN index, `bigint` role mask
**Accepted.** Context: an HNSW scan applies filters after the index scan, so a selective RBAC filter can return fewer than k rows; the catalog is ~10² to 10³ rows. Decision: exact scan; the RBAC predicate is in every CTE; at most 64 roles. Usable role bits are 0..62: Go holds the mask in `uint64` but Postgres `bigint` is signed, so bit 63 is reserved to keep both representations equal (enforced in config validation). At-scale path: pgvector iterative index scans (VERIFY) or partitioning by role. Proven in `spikes/hybrid_rrf_rbac.sql`. Measured by: M5, M10. Incidents: [INCIDENTS](INCIDENTS.md) C3 (the sign-bit / default-bind fix), B8 (a false "ANN tie-breaking" claim removed — there is no ANN). Defense: "At this N an exact scan is both correct and fast; I know the failure mode of filtered ANN."

### D14 · Transpiler scope: text, tool calls, tool results, schemas, system prompts
**Accepted.** Not supported: images, audio, thinking blocks (dropped, counted in the failover tax), provider caching fields. Unsupported input → 400, never silently dropped. Incidents: [INCIDENTS](INCIDENTS.md) C2 (non-stream tool calls were once dropped), F2 (Groq gpt-oss reasoning structurally dropped — undocumented field, deferred). Defense: "A narrow, fully tested contract beats a wide, leaky one."

### D15 · Test the caching tradeoff below and above the minimum cacheable size
**Accepted.** Decision: bench scenarios at tool-set sizes below and above each provider's minimum cacheable prefix (VERIFY minimums per provider). Measured by: M3, M4, `prefix_hash` stability. Defense: "Small prompts can't be cached at all, so a cache benefit only shows above that threshold."

### D16 · Labeled query set with a human check
**Accepted.** Decision: ~150 LLM-generated queries (Gemini free tier), labeled synthetic, gold tool names attached; Ritwik hand-checks a random 30; agreement rate reported next to M1/M2. Defense: "I validated my labels before trusting my metric."

### D17 · Free-only providers
**Accepted.** Decision: Groq free tier = primary (OpenAI format); Ollama ≥ 0.14.0 local = backup (Anthropic Messages format); Gemini free tier = eval runs. Model names in config. Real free-tier 429s are used as a real chaos source. Only synthetic data goes to free tiers. Cost reported as list-price equivalent. Defense: "$0 and still a real multi-provider, multi-format failover."

### D18 · What we index per tool
**Accepted.** Decision: `search_text = name + description + param names`; embedded once at seed time; queries embedded at request time. Defense: "Parameter names carry intent (`repo`, `bucket`, `query`)."

### D19 · Reference agent as the benchmark client
**Accepted.** Decision: flux-bench drives a minimal agent loop (model → tool calls → mock MCP tools → repeat) against the gateway over HTTP; a baseline run calls the upstream through the gateway with `full_catalog`. Defense: "Same agent, same tasks, one variable."

### D20 · No LLM-as-judge for primary metrics
**Accepted.** Context: all primary metrics have deterministic ground truth. Decision: optional judge only for free-text answer quality: Gemini free tier, a different model family from the agent, calibrated on 30 of Ritwik's labels, agreement reported, never a headline number. Incidents: [INCIDENTS](INCIDENTS.md) E14 (world-state scoring caught a model claiming a manifest check it never performed — answer-text grading would not), E11 (a brittle substring match widened deterministically, no judge). Defense: "A judge adds cost, noise and bias; use it only where ground truth doesn't exist, and calibrate it."

### D21 · Low-footprint development setup
**Accepted.** Decision: Compose runs infra only (profiles `core`, `obs`, memory limits); Go/Python run natively in WSL; fastembed ONNX (measured: a 222 MB Python environment, no PyTorch); Ollama only for real-provider steps; mocks by default. Defense: "Reproducible on an ordinary laptop."

### D22 · Redis = working set, Postgres = system of record
**Accepted.** Decision: task tool sets, refs and snapshots in Redis with TTLs and an LRU cap; catalog, RBAC and embeddings in Postgres. Defense: "Hot, temporary, key-addressed data vs durable, queried data."

### D23 · Own circuit-breaker implementation
**Accepted.** Context: the breaker logic is an interview topic and small (~100 lines). Decision: implement in `internal/breaker` with an injected clock; no library. Defense: "I can explain every state transition because I wrote and tested it."

### D24 · History-stateless gateway; Redis holds session metadata, not the transcript
**Accepted** (Ritwik, STEP-09; refines the original "canonical session state in Redis"). Context: OpenAI chat and Anthropic messages clients send the full history every request. Decision: the gateway converts the history it receives to canonical form on every request (that's what makes failover correct); Redis stores task tool sets, refs and the last compiled snapshot. Consequences: no transcript divergence between client and gateway; failover works even if Redis loses a session (only refs and task sets are lost, and those can be rebuilt). Defense: "The client already owns the transcript; a second copy is a consistency bug waiting to happen."

### D25 · API key → role mask on the server side
**Accepted.** Decision: the role mask comes only from server config keyed by API key (constant-time comparison); no client-supplied role header. Measured by: M10 + an auth test. Defense: "Authorization data never comes from the caller."

### D26 · Go module directive is 1.26 (was planned as 1.23)
**Accepted** (Ritwik, STEP-04). Context: the original plan pinned the `go.mod` directive at 1.23. The OpenTelemetry OTLP/HTTP trace exporter (`otlptracehttp` v1.48) transitively requires `github.com/grpc-ecosystem/grpc-gateway/v2 v2.34.0` and `golang.org/x/net v0.63.0`, both of which declare `go 1.26.0` as their minimum, so `go mod tidy` forces the directive to 1.26 — there is no 1.24/1.25 middle ground with these versions. Decision: bump the directive to 1.26 and keep current OTel. Consequences: contributors and CI need Go ≥ 1.26 (CI already selects it via `go-version-file: gateway-go/go.mod`); preflight still passes (checks ≥ 1.23). Alternatives rejected: pinning an older coordinated OTel/grpc/x-net set (fragile, older OTel), or hand-writing an OTLP/HTTP-JSON exporter to avoid the deps (custom code to maintain). Incidents: [INCIDENTS](INCIDENTS.md) A6 (the forced bump), C4 (OTLP `localhost`→IPv4 loopback fix). Defense: "I kept the tracing stack current and let one explicit toolchain bump absorb its transitive requirements, instead of freezing observability deps or maintaining a bespoke exporter."

### D27 · Failover-tax runs must control the backup's prompt-cache state
**Accepted** (Ritwik, STEP-14 real smoke). Context: in the live smoke the forced Groq→Ollama failover hit Ollama's llama.cpp prompt cache (`f_sim 1.000`, 1094/1095 tokens cached, prompt-eval **36 ms** vs **732 ms** cold) because the immediately-preceding call shared the same prefix. A naive failover-tax number would therefore understate the real cost (a true failover usually lands on a cold backup). Decision: flux-bench failover scenarios **control the backup's cache state explicitly** — measure **cold** (fresh backup slot / distinct prefix) and **warm** (shared prefix) separately and **report both**, never a single blended number. Consequences: the scenario config records `backup_cache: cold|warm`; the budget/latency rows carry it. Incidents: [INCIDENTS](INCIDENTS.md) E1 (the warm-cache hit that motivated this), E3/E4/E5 (model-load, warm-up prefix, nonce placement), E8 (original log capture). Defense: "The failover tax depends on whether the backup is warm; I report cold and warm separately instead of quoting whichever the harness happened to produce."

### D28 · Cache-aware hedged requests with cancellation
**Accepted** (Ritwik, Phase 3). *Reference: Dean & Barroso, "The Tail at Scale", CACM 2013 — hedged requests and tied requests against latency tails.* Implemented off by default; hedging stays **off on real-provider runs until a later ADR** (quota, below).

**Context.** Failover (D11) only fires on an *error* before the first byte. It does nothing for the **gray failure** that dominates a provider's tail: a call that is slow-but-alive — a TTFT far out in the p99 — with no error to trigger anything. A free-tier provider under load produces exactly this. The classic fix is a **hedged request**: after a short delay, start the same request on a second provider and take whichever returns first. But naive hedging fights three things this project already decided: (a) it lands **cold** on another provider, so it can't ride the primary's server-side prompt cache (D2, D27); (b) it spends tokens and free-tier budget/quota on requests it will throw away (D8 cost accounting, $0 budget); (c) done after the first byte it would duplicate or garble output (D11).

**Decision.** Add an *optional*, off-by-default hedging layer in the router, **strictly before the first forwarded byte**, with these rules:
- **Trigger.** Arm a timer at `hedge_delay` after the primary upstream call starts; if the primary has not produced its first event by then, start the same canonical request on the next eligible provider. `hedge_delay` is **cache-aware: it adjusts with the primary's prefix warmth** (it does *not* forbid hedging) — a **warm** prefix uses a longer delay, `hedge_delay = warm-TTFT p99` (the warm path is already fast, so only its own tail should pay), and a **cold/unknown** prefix uses `hedge_delay = TTFT p95` (Dean & Barroso: hedge at ~p95 so only the slow tail pays the extra request). Both percentiles are per provider/model. The concrete millisecond values are **`TBD (flux-bench)`** — measured quantities (no real-provider TTFT distribution is in [18-MEASUREMENTS-LOG](18-MEASUREMENTS-LOG.md) yet), never guessed constants (CLAUDE.md rule 1).
- **Warm, defined.** A prefix is **warm on the primary** iff the primary **served this `prefix_hash` within that provider's prompt-cache TTL** — `prefix_hash` from the compiler (`X-Flux-Prefix-Hash`) and the last-served-provider/time from the session store (D22/D24 Redis session metadata). The cache-TTL is a **per-provider value, `VERIFY`/`TBD`** (read each provider's published cache-retention doc before coding a number — CLAUDE.md rule 2); it is not invented here. Unknown/expired ⇒ treated as cold.
- **Before first byte only (D11).** Hedging is allowed only while no upstream event has been forwarded to the client; once the winner's first event is forwarded the race is over. This keeps the "at most one response reaches the client" invariant and means hedging never duplicates or reorders output.
- **"First event", defined (D11).** The race is decided by the **same first-event the router's TTFT timer already uses** (`router.waitFirst`): the first non-EOF `canonical.Event` a provider yields. To avoid a provider "winning" with an empty role-only opener, the winning event must be **content-bearing** — a text delta, a tool-call, or a usage event — not a zero-content role/empty chunk; an empty opener is read through until the first content-bearing event.
- **Cold start / min samples.** Do **not** hedge until the rolling estimator has **≥ `FLUX_HEDGE_MIN_SAMPLES` TTFT samples for that provider/model**. Before that threshold there is no trustworthy percentile, so hedging uses an **operator-set static delay with NO built-in default** — if the operator hasn't set one, **hedging stays off** (never hedge on a guessed delay).
- **Cancel the loser on the winner's first event.** The moment either call yields its first content-bearing event, the other is cancelled via `context` cancellation, which closes its upstream connection — the same cancellation plumbing proven in `spikes/ttft/` and used for D4's speculative-draft cancel and D11's client-disconnect path. Because the race is on the *generation* call only (read-only), and tool execution happens downstream of the single winner, hedging introduces **no duplicated side effects** (consistent with D6 — we cache nothing and replay nothing).
- **Budget cap.** A hard ceiling on extra requests: `hedge_budget` = max fraction of requests that may be hedged in a rolling window (**default 5%**, a `FLUX_*` knob). Over the cap, hedging is suppressed and counted. This bounds the $0-budget / free-tier blast radius.
- **Quota.** A hedge is a **real extra upstream call** that consumes the backup provider's **RPM / TPM / RPD**; `evals/fluxbench/budget.py` must **plan hedged calls into the budget** (count them against the backup's quota), not just the primary's. Because free-tier quota is scarce and shared, **hedging is off on real-provider runs until a later ADR** decides how to spend it; v1 exercises hedging on the mock only.
- **Interaction with breaker / 429 / Retry-After.** Never hedge *into* a provider that is not eligible: an open circuit breaker (D23), or one currently rate-limited (a live 429 / unexpired `Retry-After`). The hedge target is chosen from the same eligible-provider order failover uses, minus those. A 429 on the *hedge* call trips its breaker like any other call and never reaches the client (the primary is still racing).

**Consequences.** Cuts TTFT p99 on slow-but-alive providers at the cost of ≤`hedge_budget` extra requests and their wasted tokens; both are measured, never hand-waved. Adds one concurrency/cancellation path in the router (designed for `-race`, enforced in CI). Interacts with provider caching by construction — which is why cache-awareness adjusts the delay rather than being bolted on. Strictly additive: **hedging off ⇒ the router keeps today's sequential failover loop, byte-for-byte**; only the hedging-on path takes the concurrent race.

**Measured by.** A **mock-only pre-registered `hedge-sweep` scenario** (decision-level here; concrete config keys and chaos values belong to the implementation step):
- **What it varies:** a synthetic **chaos latency-tail profile** on the mock upstream (the chaos decorator's `extra_ttft_ms` applied, seeded, to a tail fraction of calls — *the tail distribution is synthetic and labeled as such*, not a real provider's tail); the **hedge delay as a percentile of observed TTFT** (warm-p99 vs cold-p95); and a **skip-when-warm arm** (hedge only on cold prefixes) for contrast.
- **Metrics:** TTFT **p50 / p95 / p99** (hedged vs un-hedged), **extra-request rate**, **wasted tokens** (tokens sent on cancelled losers), and **cancel latency** (winner-first-event → loser-connection-closed).
- **Accept/reject criteria, fixed now (pre-registered):** accept the hedging default iff **TTFT p99 reduction ≥ 25 %** with a **95 % bootstrap-CI lower bound > 0**, **extra-request rate ≤ `hedge_budget`**, **wasted tokens ≤ 10 % of input tokens**, **p50 regression ≤ 5 %**, and **N ≥ 1000 requests per arm**. Report every figure with N and percentile-bootstrap CIs. Any miss ⇒ reject or retune the delay. All numbers land in [18-MEASUREMENTS-LOG](18-MEASUREMENTS-LOG.md); until then they are `TBD (flux-bench)` (D8).

**Alternatives rejected.** (1) *Always hedge* — can't ride the primary's warm cache (D2) and blows the free-tier budget/quota; cache-awareness exists precisely to lengthen the delay (or skip) when the primary is warm. (2) *Hedge after the first byte / mid-stream* — violates D11; duplicate or reordered output is worse than a slow one. (3) *Failover only, no hedging* — can't touch the slow-but-alive tail because there is no error to react to. (4) *Client-side hedging* — the client knows neither provider cache state nor breaker/429 state; this belongs at the gateway, which owns both. (5) *Serial timeout-then-retry* — adds latency sequentially instead of overlapping it, so it cannot reduce the tail the way a concurrent hedge does. (6) *Tied requests* (Dean & Barroso: enqueue on both, each dequeues and cancels its twin) — depends on being able to cancel a request already sitting in the *other* server's queue; **an HTTP LLM provider exposes no such queue handle**, so tied requests aren't implementable against these providers; hedged-with-cancel is the realizable form.

**Interview defense.** "Hedging attacks the tail that failover can't — a provider that's slow but not failing. The trap is that a naive hedge can't ride my own prompt cache (D2) and burns a $0 budget, so I make the delay cache-aware (longer when the primary prefix is warm, because a hedge lands cold), gate it behind a min-samples estimator with no guessed default, cap it (≤5 % extra requests), count hedges against the backup's quota, keep it breaker/429-aware, and race strictly before the first byte so it never duplicates output (D11) — off by default it's byte-identical to today, and the win and waste are measured against pre-registered thresholds, not asserted."

---
## Measurements log
Moved to `18-MEASUREMENTS-LOG.md`.
