# FluxCascade

> An AI gateway and MCP **tool virtualizer** that sits underneath production agents: it selects the right tools per task (so agents stop resending every schema), offloads large tool outputs behind content-addressed pointers, and fails over between providers **before the first byte** so tool-call formats stay correct. Every number in this README is traceable to a committed benchmark result file and the commit that produced it.

> **Status: a measured prototype / reference implementation**, not a production service — a 7-day portfolio project built to be defended line by line. Results are from a **synthetic 6-task benchmark** on **free-tier models** — read every rate with its N and its 95% Wilson interval, and treat overlapping intervals as *directional, not significant*. See [Limitations](#limitations-read-this) and [Not production-ready](#not-production-ready-whats-missing).

<!-- Add an exported architecture PNG at docs/img/architecture.png and a Jaeger screenshot
     per the note in "Observability" below; the Mermaid diagram renders inline meanwhile. -->

## The two problems it solves

1. **Token bloat and tool confusion.** An agent wired to many MCP servers resends every tool schema on every turn, and large tool outputs get resent on later turns. That inflates prompt tokens and degrades tool selection.
2. **429s and TTFT spikes across providers.** Naively failing over between providers breaks provider-side prompt caching and mangles tool-call formats. FluxCascade keeps a provider-neutral canonical form and fails over only before any byte is forwarded, so the client never sees duplicated or garbled output.

## Architecture

```mermaid
flowchart TB
  subgraph Client
    RA[Reference agent<br/>Python, evals/]
    FB[flux-bench<br/>Python, evals/]
  end
  subgraph Gateway["gateway-go (Go)"]
    API[HTTP API<br/>/v1/chat/completions<br/>/v1/messages /v1/tasks]
    TS[Tool selection client]
    CC[Context compiler<br/>stable prefix + offload]
    DR[Deref loop<br/>max 2 hops]
    RT[Router<br/>breaker + TTFT timer]
    TP[Transpiler<br/>canonical ↔ wire]
    CH[Chaos decorator]
    SC[Scorer / cascade<br/>stretch]
  end
  subgraph Retrieval["retrieval-py (FastAPI)"]
    EMB[fastembed ONNX<br/>bge-small 384-d]
    HYB[Hybrid query<br/>BM25 + vector + RRF + RBAC]
  end
  PG[(Postgres<br/>ParadeDB: pg_search + pgvector)]
  RD[(Redis<br/>sessions, refs, task tool sets)]
  JG[Jaeger<br/>OTel traces]
  MU[Mock upstreams<br/>OpenAI + Anthropic formats]
  UP[(Groq / Ollama / Gemini)]

  FB --> RA --> API
  API --> TS --> HYB
  HYB --> EMB
  HYB --> PG
  API --> CC --> DR --> RT --> CH --> TP
  TP --> MU
  TP --> UP
  CC <--> RD
  TS <--> RD
  RT -.-> SC
  API -.-> JG
  HYB -.-> JG
```

(C4 level-2 containers, from [`docs/02-HLD.md`](docs/02-HLD.md) §2.2.)

## What it does

- **Tool-RAG per task** — hybrid **BM25 + vector** retrieval fused with **RRF (k=60)**, RBAC enforced inside the SQL, tools frozen for the duration of a task so the cacheable prefix is stable ([D1](docs/06-DECISIONS.md), [D9](docs/06-DECISIONS.md)).
- **Context compiler** — stable prefix + **content-addressed pointer offloading** for large tool results, resolved by a **bounded `flux_deref` loop (max 2 hops)** inside the gateway ([D12](docs/06-DECISIONS.md)).
- **Resilient routing** — own circuit breaker ([D23](docs/06-DECISIONS.md)), TTFT SLA timer, **failover only before the first forwarded byte** ([D11](docs/06-DECISIONS.md)), and an **OpenAI ↔ canonical ↔ Anthropic** transpiler so failover across wire formats just works ([D24](docs/06-DECISIONS.md)).
- **flux-bench** — a chaos + benchmark harness (mock and real providers), with a budget guard, per-turn feasibility checks, and deterministic world-state scoring (**no LLM-as-judge for primary metrics**, [D20](docs/06-DECISIONS.md)).

## Quickstart

Works on **native Windows (Git Bash)** and **Linux**. The default path is **mock mode: $0, no API keys**. Real providers are optional (see below).

**Prerequisites:** Go 1.23+, Python 3.12, Docker (for Postgres + Redis only), GNU Make. On Windows use **Git Bash** (the repo's shell scripts and Makefile assume POSIX `sh`).

```bash
# 1. Infra only (Postgres + Redis) in Docker; the Go/Python services run natively.
make up          # starts compose profile `core`, waits for healthy
make migrate     # apply sql/ migrations (idempotent)
make seed        # load tool catalog + embeddings (fastembed ONNX, ~3.7 s, CPU)

# 2. Start retrieval-py — the ONLY long-running service the benchmark needs by hand.
#    Leave it running in its own Git Bash / terminal:
make run-ret     # retrieval-py (FastAPI, :8090)

# 3. Run the mock benchmark ($0) and regenerate the tables:
make bench SCENARIO=all-mock
python evals/analyze.py --markdown
```

> **Do not start `make run-gw` or `make run-mock` for the benchmark.** flux-bench owns
> the gateway + mock upstreams: it starts a fresh gateway (`GatewayStack`) and a shared
> mock (`MockServer`) itself, once per condition, on `:8080` / `:8081` / `:8082`. If you
> also run them by hand they collide on those ports and the agent's role key hits the
> wrong gateway (a 401). `make bench` needs only **infra (`make up`) + retrieval
> (`make run-ret`)** up.

**Poking the gateway by hand (optional, not for the benchmark).** To `curl` the gateway directly against mocks, start the two it needs in their own terminals — this is a separate path from `make bench`, which manages its own:

```bash
make run-mock    # mock upstreams (:8081 OpenAI, :8082 Anthropic) — no keys needed
make run-gw      # gateway        (:8080)
```

Tests: `make test` (Go `go test ./...` + `pytest`). **Note:** Go's `-race` build needs a C toolchain (cgo/gcc); on a machine without one, `make test` runs Go tests without `-race`. CI runs the race build.

**Real mode (optional, still $0 on free tiers).** Copy `.env.example` to `.env`, add free-tier keys (Groq, Gemini) and/or run Ollama locally, then run a real scenario behind the human `--go` gate. Real runs check a request budget first and abort if a run would exceed it. Only synthetic data is ever sent to a provider. See [`docs/08-PROVIDERS.md`](docs/08-PROVIDERS.md).

## Results

**Synthetic benchmark.** Retrieval (M1/M10) is N=150; the real-model task metrics (M2/M5/M6/M7) are **N=6 tasks** — the 95% Wilson intervals are wide, so read each rate with its interval and treat overlapping intervals as **directional, not significant**. Every row cites its [`docs/18-MEASUREMENTS-LOG.md`](docs/18-MEASUREMENTS-LOG.md) source: published result file → commit SHA. The numbers below are hand-cited and guarded by `scripts/check_numbers.py`; the complete auto-generated tables (which also include mock/scratch scenarios) are in the collapsible section that follows.

<!-- CHECK_NUMBERS:BEGIN -->

### Retrieval (local, no LLM) — N=150, `2026-12-30_retrieval-ablation_d10d584.jsonl` (`d10d584`)

| metric | value | note |
|---|---|---|
| M1 recall@5 — hybrid (RRF k=60) | 0.683 | best of four modes; MRR 0.538 |
| M10 unauthorized-tool visibility | 0 | RBAC predicate in every CTE; must be 0 |

### M2 tool selection — Gemini `gemini-3.5-flash-lite`, N=6, first **full-run** (`786ac4b`)

`2027-01-01_select-full-vs-rag_786ac4b.jsonl`. F1 is computed over the whole multi-turn trajectory. *Runs 1–2 were turn-1 snapshots* (follow-ups died at turn 2 before the thought-signature fix) — **do not trend runs 1→2→3**; the basis changed.

| condition | mean F1 | exact-match [95% Wilson] | mean input tokens (per turn) |
|---|---|---|---|
| full_catalog | 0.211 | 1/6 = 0.17 [0.03, 0.56] | 147280 (33988) |
| per_task (RAG, k≈9) | 0.633 | 3/6 = 0.50 [0.19, 0.81] | 8336 (2382) |

per_task selected better (directional; the intervals [0.03, 0.56] and [0.19, 0.81] overlap, so **no ratio is claimed**). **Token reduction: 14.3× per turn** (33988 / 2382) — the apples-to-apples figure, since it divides out how many turns each strategy took. The **per-task** figure is **17.7×** (147280 / 8336), larger partly because full_catalog ran *more* turns, and some of those extra turns are failure loops (wrong/repeated tool calls), not useful work — so per-turn is the more honest headline. One full_catalog row hit a provider rate limit (no backup in this scenario); excluding it as `rate_limited` gives full_catalog mean F1 0.253, exact 1/5 = 0.20 [0.04, 0.62] (both scorings are in the log).

### M6 task completion — N=6

| model / scenario | completion | run |
|---|---|---|
| Gemini `gemini-3.5-flash-lite` — full_catalog | 1/6 = 0.17 [0.03, 0.56] | `786ac4b` |
| Gemini `gemini-3.5-flash-lite` — per_task | 3/6 = 0.50 [0.19, 0.81] | `786ac4b` |
| Groq `openai/gpt-oss-20b` — per_task | 2/6 = 0.33 [0.10, 0.70] | `d5cf2cf` |

Gemini completion is measurable for the first time in run `786ac4b` (the thought-signature chain now works end to end). `2027-01-01_real-free-tier_d5cf2cf.jsonl` for Groq. **Caveat on the Groq 2/6:** this is the `d5cf2cf` re-run (up from 1/6 in the first run `195df47`); the extra pass is attributable to sampling variance and/or an `answer_variants` formatting match (rule (c), e.g. p95 ↔ "95th percentile", active in `d5cf2cf` but not `195df47`) — the two are **not distinguishable** from the stored rows (they predate the `final_answer` field), so no causal claim.

### M5 latency / M7 failover tax

| metric | value | run |
|---|---|---|
| M5 turn latency p50 / p95 — Groq real-free-tier | 515.8 / 1398.5 ms | `d5cf2cf` |
| gateway overhead added p50 / p99 @ 50 req/s — passthrough · per_task (local mock, zero-TTFT, real catalog) | 1.14 / 1.79 · 2.68 / 3.89 ms | `make loadgen` |
| M7 failover-tax cache component (cold−warm prompt-eval) | 1157.3 ms | `195df47` + Ollama log |
| M7 failover-tax total-latency Δ cold / warm | 3561.8 / 2109.5 ms | `195df47` |

M7 is Groq→Ollama `llama3.2:3b`, `2026-12-31_real-failover-tax_195df47.jsonl` (+ `.ollama.log`). The total-latency Δ is confounded by output length at temp 0.8 — the cache component uses prompt-eval time only, and cold/warm are reported separately, never blended ([D27](docs/06-DECISIONS.md)). FluxCascade **does not** preserve a provider's server-side cache across failover; it measures the tax instead ([D2](docs/06-DECISIONS.md)).

Per-turn latency on Gemini is not explained by gateway overhead (no extra upstream calls per turn) or prompt size; it is partly the turn mix (full_catalog has many short wrong-tool turns), and the remainder is not explainable at row granularity. Per-turn instrumentation + tracing were added for the next real run.

**Hedging** (`D28`, mock-only, synthetic tail, OFF by default): a pre-registered tail-exceedance metric `P(TTFT>100ms)` fell 1.1% → 0.0% at a 3% tail (ACCEPT) but did not improve at a 10% tail (4.0% vs 3.0%, REJECT); the originally pre-registered p99 gate was REJECT at both tails (bimodal-CI instability, `E34`). The 10%-tail percentile cells are possibly confounded by shared warmth state (`E37`); the "percentile can't help at a 10% tail" reading is confirmed on clean state, where an exploratory gap-aware delay does cut it. **Gap-aware hedging** (`D28.1`) was then confirmed by a pre-registered, guarded Run 3 (`8b142c5`, unseen seed 90125, exact one-sided McNemar + Holm): at a 10% tail the gap rule cut exceedance 4.00% → 0.00% (Holm p=2.7e-12) while percentile stayed 4.00%; at 3% gap went 0.90% → 0.00% — **ACCEPT** (D28.1 mechanism validated on a synthetic tail; still OFF for real providers). **Part C** (one ~13-min real Gemini TTFT trace, `6cc76fe`) confirmed implicit caching on the gateway streaming path (warm 94/95 cached, cold 0/103) and found the real TTFT **unimodal right-skewed** (gap ratio 1.22 cold / 1.25 warm), with warm's tail lighter but not absent (KS p=0.0017, medians equal by Mann–Whitney p=0.41) — so the p95 rule, not the gap rule, is what would apply there.

<!-- CHECK_NUMBERS:END -->

### D29 — scaled, pre-registered selection benchmark (per_task vs full_catalog)

| metric | value | status |
|---|---|---|
| M2 selection F1, paired one-sided Wilcoxon (H1) | — | **pending D29** |
| M6 completion, paired exact McNemar (H2) | — | **pending D29** |

The N=6 numbers above sit at overlapping Wilson intervals (directional only), and the
6 tasks are the set the scorer's `answer_variants` list was tuned on — so the central
claim (D1) is restated at scale under a pre-registration. **24 fresh synthetic tasks**
were generated by a *different* model (`gemini-3.8-flash`, not the scored
`gemini-3.5-flash-lite`), oracle-checked and human-reviewed **blind to any selection
output**, with a **hard grounding gate** ([E45](docs/INCIDENTS.md)) that fails any task
whose gold isn't grounded in the fixture. Two co-primary tests (one-sided Wilcoxon on
selection F1, exact McNemar on completion, Holm-adjusted) with the accept rule and
exclusions fixed up front. The runner and verdict are built and committed **before any
data** (`make d29-run` / `make d29-verdict`); the task set is frozen in a commit before
scoring. Power is honest: at 24 pairs each test catches only a large, consistent effect,
so a null is inconclusive. Numbers are **pending D29** — see [`docs/06-DECISIONS.md`](docs/06-DECISIONS.md) D29.

<details>
<summary><b>Full auto-generated tables</b> (<code>python evals/analyze.py --markdown</code>; includes mock/scratch scenarios not cited above)</summary>

These are regenerated from the published result files, not hand-typed — regenerate to audit (`python evals/analyze.py --markdown`). They include mock-token numbers (labeled `(mock)`) and scratch scenarios that are intentionally **not** headline metrics, so `check_numbers.py` does not scan this section. Generated from the published result files (mock scenarios re-run clean at sha `96d3e3e`).

### Table A — Retrieval & selection _(synthetic benchmark; N per row)_

| mode / condition | recall@5 | MRR | F1 strict | F1 equiv | exact-match [95% Wilson] | N | excl | upstream |
|---|---|---|---|---|---|---|---|---|
| fts_and | 0.013 | 0.013 | – | – | – | 150 | – | local |
| fts_or | 0.527 | 0.417 | – | – | – | 150 | – | local |
| bm25 | 0.587 | 0.483 | – | – | – | 150 | – | local |
| vector | 0.600 | 0.441 | – | – | – | 150 | – | local |
| hybrid | 0.683 | 0.538 | – | – | – | 150 | – | local |
| select-full-vs-rag:full_catalog | – | – | 0.211 | 0.211 | 0.17 [0.03, 0.56] | 6 | 0 | gemini |
| select-full-vs-rag:per_task | – | – | 0.633 | 0.633 | 0.50 [0.19, 0.81] | 6 | 0 | gemini |
| strategy-sweep:full_catalog | – | – | 1.000 | 1.000 | 1.00 [0.61, 1.00] | 6 | 0 | mock |
| strategy-sweep:per_turn | – | – | 1.000 | 1.000 | 1.00 [0.61, 1.00] | 6 | 0 | mock |
| strategy-sweep:per_task | – | – | 1.000 | 1.000 | 1.00 [0.61, 1.00] | 6 | 0 | mock |
| strategy-sweep:core_plus_search | – | – | 1.000 | 1.000 | 1.00 [0.61, 1.00] | 6 | 0 | mock |

### Table B — Tokens & cost per task

| scenario:condition | input tokens (mean) | prefix-change turns (mean) | offloaded bytes (mean) | list price | N | upstream |
|---|---|---|---|---|---|---|
| strategy-sweep:full_catalog | 92465 (mock) | 0.0 | 26995 | TBD | 6 | mock |
| strategy-sweep:per_turn | 5345 (mock) | 0.0 | 26995 | TBD | 6 | mock |
| strategy-sweep:per_task | 4680 (mock) | 0.0 | 26995 | TBD | 6 | mock |
| strategy-sweep:core_plus_search | 3255 (mock) | 0.0 | 26995 | TBD | 6 | mock |
| offload-on-off:offload_on | 4680 (mock) | 0.0 | 26995 | TBD | 6 | mock |
| offload-on-off:offload_off | 12253 (mock) | 0.0 | 0 | TBD | 6 | mock |
| cache-threshold:k_small | 1769 (mock) | 0.0 | 26995 | TBD | 6 | mock |
| cache-threshold:k_large | 4680 (mock) | 0.0 | 26995 | TBD | 6 | mock |
| select-full-vs-rag:full_catalog | 147280 | 0.0 | 9375 | TBD | 6 | gemini |
| select-full-vs-rag:per_task | 8336 | 0.0 | 9375 | TBD | 6 | gemini |

### Table C — Latency (ms)

| scenario:condition | turn P50 | turn P95 | N turns | upstream |
|---|---|---|---|---|
| strategy-sweep:full_catalog | 22.2 | 40.1 | 16 | mock |
| strategy-sweep:per_turn | 52.4 | 64.0 | 16 | mock |
| strategy-sweep:per_task | 8.7 | 13.8 | 16 | mock |
| strategy-sweep:core_plus_search | 8.8 | 32.2 | 16 | mock |
| select-full-vs-rag:full_catalog | 1474.1 | 3923.5 | 26 | gemini |
| select-full-vs-rag:per_task | 1970.6 | 2518.7 | 21 | gemini |
| real-free-tier:per_task | 515.8 | 1398.5 | 18 | groq |

### Table D — Resilience & failover tax _(synthetic benchmark; completion = M6)_

| scenario:condition | completion | 95% Wilson | N | excl | upstream |
|---|---|---|---|---|---|
| chaos-429-storm:with_router | 1.00 | [0.61, 1.00] | 6 | 0 | mock |
| chaos-429-storm:without_router | 0.00 | [0.00, 0.39] | 6 | 0 | mock |
| chaos-ttft-spike:with_router | 1.00 | [0.61, 1.00] | 6 | 0 | mock |
| chaos-ttft-spike:without_router | 1.00 | [0.61, 1.00] | 6 | 0 | mock |
| chaos-midstream:single | 0.00 | [0.00, 0.39] | 6 | 0 | mock |
| real-free-tier:per_task | 0.33 | [0.10, 0.70] | 6 | 0 | groq |

**failover-tax** — provider tax vs baseline (same nonce prefix), per cache state. Δ ms is TOTAL request latency (Groq baseline → Ollama failover), which at temp 0.8 is confounded by output length; the cache component below uses prompt-eval ms only:

| tax | backup cache | Δ tokens (mean) | Δ ms total-latency (mean) | Δ usd | N tasks | upstream |
|---|---|---|---|---|---|---|
| M7 | cold | -64 | 0.1 | TBD | 6 | mock |
| M7 | warm | -64 | 0.2 | TBD | 6 | mock |
| M7 cache (cold−warm total-latency) | Ollama only | 0 | -0.0 | – | 6 | ollama |

**real-failover-tax** — provider tax vs baseline (same nonce prefix), per cache state. Δ ms is TOTAL request latency (Groq baseline → Ollama failover), which at temp 0.8 is confounded by output length; the cache component below uses prompt-eval ms only:

| tax | backup cache | Δ tokens (mean) | Δ ms total-latency (mean) | Δ usd | N tasks | upstream |
|---|---|---|---|---|---|---|
| M7 | cold | 268 | 3561.8 | TBD | 6 | ollama |
| M7 | warm | 268 | 2109.5 | TBD | 6 | ollama |
| M7 cache (cold−warm prompt-eval, from log) | Ollama only | – | 1157.3 | – | 6 | ollama |

_Excluded from the pairs — warm-up request total: warmup_ms=7016.9 (one unrelated request, includes ~4.5 s model load per the log's 'llama-server started in 4.53 seconds'; not a per-request cost)._

### Table E — Cascade (stretch)

_Not run (stretch, STEP-18+)._

_On a synthetic benchmark. Sources: `2026-12-30_retrieval-ablation_d10d584.jsonl` sha=d10d584; `2027-01-01_cache-threshold_96d3e3e.jsonl` sha=96d3e3e; `2027-01-01_chaos-429-storm_bfebe9c.jsonl` sha=bfebe9c; `2027-01-01_chaos-midstream_96d3e3e.jsonl` sha=96d3e3e; `2027-01-01_chaos-ttft-spike_96d3e3e.jsonl` sha=96d3e3e; `2027-01-01_failover-tax_96d3e3e.jsonl` sha=96d3e3e; `2027-01-01_offload-on-off_96d3e3e.jsonl` sha=96d3e3e; `2027-01-01_strategy-sweep_96d3e3e.jsonl` sha=96d3e3e; `2026-12-31_real-failover-tax_195df47.jsonl` sha=195df47; `2027-01-01_real-free-tier_d5cf2cf.jsonl` sha=d5cf2cf; `2027-01-01_select-full-vs-rag_786ac4b.jsonl` sha=786ac4b._

_Table A retrieval cites the published run. Published (d10d584): hybrid recall@5=0.683, MRR=0.538. STEP-17 re-run (96d3e3e): recall@5=0.693, MRR=0.554. Both computed from the files; retrieval is an exact scan (no ANN)._

</details>

Full narrative and the pre-registered-vs-revised scoring: [`docs/RESULTS-ANALYSIS.md`](docs/RESULTS-ANALYSIS.md).

## Bugs the benchmark found

Running real providers surfaced real defects. Each is fixed, committed, and tested.

1. **Gemini 3 requires the thought-signature echoed on multi-turn tool calls.** A follow-up turn that drops the opaque `thought_signature` gets a `400`. Reproduced with `evals/scripts/gemini_multiturn_repro.py`; carried the opaque field through the gateway canonical→wire path (commit `d5cf2cf`, tests `transpile/openai/openai_test.go::TestThoughtSignaturePassthrough`, `provider/openaicompat/client_test.go::TestThoughtSignatureEchoedOnFollowup`); then made the reference agent echo it (commit `176e97d`, tests `httpapi/signature_e2e_test.go::TestSignatureE2E_AgentGatewayMock`, `mock/signature_test.go::TestRequireSignature`, `evals/tests/test_agent.py::test_agent_echoes_extra_content_on_followup`). Run `786ac4b` is the first where Gemini completes tasks.
2. **Upstream 4xx was masked as a 503.** A client-fault `400` (e.g. the Gemini signature error) was surfaced as `503 all_providers_failed`, hiding the real cause. Now a 4xx reaches the client as that 4xx with the upstream reason (commit `2c53068`, tests `provider/openaicompat/client_test.go::TestStream4xxNotFailover`, `httpapi/chat_openai_test.go::TestChatUpstream4xxReachesClientAsThat4xx`).
3. **An all-429 failure was masked as a 503.** When every route attempt failed with a 429 (single-provider scenario, no backup), the gateway returned `503` and the bench miscounted a rate limit as a task failure. Now it returns **429 + Retry-After** so the client flags `rate_limited` and a future run self-excludes it (commit `d2ff746`, tests `router/router_test.go::TestAllAttempts429SurfacesRateLimit`, `router/router_test.go::TestMixed429AndUpstreamStaysAllProvidersFailed`, `httpapi/chat_openai_test.go::TestChatAll429ReturnsRateLimitNot503`).
4. **Cap-truncation detector gap.** A single-turn output that hit the provider `max_tokens` cap (no `finish_reason=length`) was scored as a model miss. The revised scoring excludes it as a cap/harness artifact, with a count (commit `003eaf0`, test `evals/tests/test_bench.py::test_analyze_revised_excludes_pipeline_error_and_cap_truncation`).
5. **A model-retyped log was replaced by the original capture.** The M7 Ollama timing came from the operator's original server-log capture, not a retyped copy; the parser re-pairs it to the 12 rows and asserts cold ≤32 / warm = n−1 prefix reuse, failing loudly otherwise (commit `e1a4114`, parser `evals/fluxbench/ollama_log.py`). All M7 numbers were unchanged by the re-pairing.

The **full incident log** — every incident with symptom, root cause, fix commit + test, and an interview-ready lesson — is in [`docs/INCIDENTS.md`](docs/INCIDENTS.md).

## Comparison with other gateways

**Not compared.** FluxCascade has not been benchmarked against other AI gateways (e.g. LiteLLM, OpenRouter, Portkey), and this README makes **no feature or performance claims about them** — doing so responsibly would require citing their official docs and running them on the same harness, which this project has not done. Treat FluxCascade's numbers as self-relative (per_task vs full_catalog, with-router vs without-router), not as a cross-product comparison.

## Design decisions

The full set with rationale and how each is measured is in [`docs/06-DECISIONS.md`](docs/06-DECISIONS.md). Highlights:

- **[D1] Select tools per task, not per turn** — retrieval accuracy and prefix-cache stability pull opposite ways; the task is the unit, and the tradeoff is measured (M2/M3/M4).
- **[D2] Failover can't carry a provider's server-side cache** — keep semantics correct, report a "failover tax" (M7), never claim cache preservation.
- **[D9] BM25 (ParadeDB `pg_search`) + pgvector, fused with RRF (k=60)** — `ts_rank_cd` isn't BM25; IDF is why BM25 wins on short tool descriptions, and it's measured in a four-way ablation.
- **[D11] Failover only before the first forwarded byte** — duplicate/garbled output is worse than a retryable error.
- **[D13] Exact vector scan, no ANN, `bigint` role mask** — at ~10²–10³ tools an exact scan is correct and fast, and avoids filtered-ANN returning < k rows under a selective RBAC filter.
- **[D20] No LLM-as-judge for primary metrics** — all primary metrics have deterministic ground truth; world-state scoring even caught a model claiming a step it never performed (see `docs/RESULTS-ANALYSIS.md`).
- **[D24] History-stateless gateway** — the client owns the transcript; the gateway recompiles canonical form each request (that's what makes failover correct); Redis holds only task tool sets, refs, and the last compiled snapshot.

## Observability

Every upstream call is a traced OTel span. Run `make up-obs` for Jaeger (`:16686`).

> **TODO (add screenshots):** export two Jaeger traces to `docs/img/` — a **normal turn** (`docs/img/trace-normal.png`) and a **failover turn** (`docs/img/trace-failover.png`) — and reference them here.

## Limitations (read this)

- **N=6 synthetic tasks** for the real-model metrics (retrieval is N=150). 95% Wilson intervals are wide; overlapping intervals are **directional, not significant**.
- **Synthetic tasks + labeled distractors**, not production traffic.
- **Sampling temperature is not controlled** (Ollama temp 0.8), so whole-request latency deltas are confounded by output length — hence the prompt-eval-only cache component for M7.
- **Single gateway instance**, single laptop; no horizontal-scale or concurrency-at-load numbers.
- **Free-tier models** (`gemini-3.5-flash-lite`, Groq `openai/gpt-oss-20b`, Ollama `llama3.2:3b`) — a weak model is still weak; FluxCascade removes token bloat and selection confusion, it does not make a model competent.
- **List prices are `TBD`** (no cited prices pasted yet), so every cost column is TBD.
- Some mock-path token counts are **mock tokens** (chars/4 stand-in), labeled `(mock)` wherever they appear.

## Not production-ready: what's missing

FluxCascade is a measured prototype. Running it as a real service would need, at least:

- **High availability** — it's a single gateway instance with no replication, leader election, or graceful rolling restart; a crash drops in-flight requests.
- **AuthN / multi-tenancy** — auth is a static API-key → role-mask map; there's no identity provider, per-tenant isolation, quotas, or audit of who called what.
- **Secrets management** — provider keys come from a local `.env`; there's no vault/KMS, rotation, or leak detection.
- **Redis data lifecycle** — task tool sets, refs and snapshots are stored without enforced TTLs-at-scale or encryption at rest/in transit; eviction and PII handling aren't addressed.
- **Load / soak testing** — no concurrency-at-load, sustained-throughput, or memory-over-time numbers; all latency figures are single-client.
- **SLOs and alerting** — traces exist, but there are no defined SLOs, error budgets, dashboards, or paging.
- **Real-workload evaluation** — the benchmark is N=6 synthetic tasks with labeled distractors, not production traffic; nothing here is validated against real agent workloads.

## Future work

See [`docs/17-RISKS.md`](docs/17-RISKS.md). Still open: **running** the pre-registered 24-task D29 benchmark (the runner + paired Wilcoxon/McNemar verdict are built and committed — `make d29-run` / `make d29-verdict` — pending the scored run, by Ritwik, from Git Bash); the stretch scorer/cascade (STEP-18+). (Done since the first cut: the history-aware pacer estimate, commit `70b5635`; controlled sampling temperature on real runs, `c897ed2`; and confirming Gemini's implicit prompt cache on the gateway streaming path — Part C, `6cc76fe`.)

## Project docs

Beyond the design set (start at [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md), then `02-HLD` → `05-API-SPEC`, decisions in [`docs/06-DECISIONS.md`](docs/06-DECISIONS.md)):

- **[`docs/INCIDENTS.md`](docs/INCIDENTS.md)** — incident log & postmortems: every bug that cost debugging time, with root cause, fix commit + test, and the guardrail added.
- **[`docs/CONCEPTS.md`](docs/CONCEPTS.md)** — concept mastery: each idea (retrieval, virtualization, caching, resilience, eval methodology, …) tied to where it lives, why it was chosen, how it was measured, and interview Q&As, plus a cheat sheet.
- **[`docs/COST-ANALYSIS.md`](docs/COST-ANALYSIS.md)** — money, compute and resources: $0 provider spend, measured API usage, local footprint, and at-scale formulas (prices `TBD`).
- **[`docs/RESULTS-ANALYSIS.md`](docs/RESULTS-ANALYSIS.md)** — the full results narrative with pre-registered-vs-revised scoring.
- **[`docs/LEARNING-GUIDE.md`](docs/LEARNING-GUIDE.md)** — teaches the whole project end to end: the problem, a request's lifecycle, every component (with file paths and key functions) and why it was built that way, every ADR in a line, the statistics used, and a glossary.
- **[`docs/INTERVIEW-PREP.md`](docs/INTERVIEW-PREP.md)** — 60-second and 5-minute pitches, 25+ likely questions with grounded answers, six STAR stories from real incidents, and honest limitations.
- **[`docs/DEMO.md`](docs/DEMO.md)** — 5-minute and 15-minute demo scripts with exact mock-only, offline commands and expected output.
- **[`docs/RESUME.md`](docs/RESUME.md)** — two résumé framings (Backend, AI Engineer), every number traced to its `docs/18` row.
- **[`AUDIT.md`](AUDIT.md)** — every public claim mapped to its evidence (a `docs/18` row, commit, test, or published file).

**Diagrams (Mermaid, code-traceable).** System context / containers / deployment / data-flow (L0+L1): [`docs/02-HLD.md`](docs/02-HLD.md). Gateway component diagram, class/UML (Provider, Router, `RejectedError`/`RateLimitError`, transpiler, stores), circuit-breaker state, and sequences (task start, offloading, failover, **all-429 → 429**, **Gemini thought_signature**, deref): [`docs/03-LLD.md`](docs/03-LLD.md). ER diagram + indexes: [`docs/04-DATABASE-SCHEMA.md`](docs/04-DATABASE-SCHEMA.md). Bench run lifecycle + row-classification state machine: [`docs/07-BENCHMARK-SPEC.md`](docs/07-BENCHMARK-SPEC.md). Request pipeline: [`docs/ARCHITECTURE.md`](docs/ARCHITECTURE.md).

## Reproducing the numbers

1. `make up migrate seed`, start retrieval (`make run-ret`), then `make bench SCENARIO=<name>` — the harness starts its own gateway + mock per condition, so nothing else is started by hand for a mock run.
2. Every published file is under `evals/results/published/` and carries `git_sha`, `scenario`, `config_hash`, `seed`, `upstream` and the `synthetic` label. A file's SHA names the exact committed, clean code that produced it (the eval refuses to run on a dirty tree unless `--allow-dirty`, which stamps the rows and filename `dirty`).
3. `python evals/analyze.py --markdown` regenerates the tables; `python scripts/check_numbers.py` asserts every hand-cited README number is in `docs/18-MEASUREMENTS-LOG.md`.

> **Infra images are pinned by digest** (`tag@sha256:…`) for byte-reproducible infra: `paradedb/paradedb:0.28.4-pg18@sha256:b02c2d1c…`, `redis:7.4@sha256:19f8c410…`, `jaegertracing/jaeger:2.23.0@sha256:38238299…`. The digests come from `docker image inspect` on the locally pulled images; the tag is kept alongside the digest for readability. `FLUX_PG_IMAGE` can override the Postgres image.

## Repository layout

| Path | What lives there | Language |
|---|---|---|
| `gateway-go/` | HTTP gateway, router, breaker, TTFT timer, transpiler, context compiler, deref loop, chaos decorator, mock upstreams | Go 1.23+ |
| `retrieval-py/` | Embedding (fastembed ONNX, bge-small-en-v1.5, 384-d) + hybrid retrieval API | Python 3.12, FastAPI |
| `sql/` | Numbered migrations, seed loaders | SQL |
| `evals/` | flux-bench harness, reference agent, mock MCP tools, datasets, results | Python 3.12 |
| `docs/` | Design source of truth, decisions (ADRs), measurements log, results analysis | Markdown |
| `infra/` | Compose and infra config | YAML |

## License

**Apache-2.0** — see [`LICENSE`](LICENSE) and [`NOTICE`](NOTICE). FluxCascade's own code is Apache-2.0. Infrastructure dependencies run as **separate, unmodified Docker containers** (not linked or redistributed): ParadeDB `pg_search` is **AGPL-3.0** (relevant only if that image is redistributed — [D9](docs/06-DECISIONS.md)); Redis 7.4 is **RSALv2/SSPLv1** (Redis 8+ adds an AGPLv3 option; Valkey is a BSD-3 drop-in alternative users may choose — Redis 7.4 stays the default). See [`NOTICE`](NOTICE) for the full third-party summary. Contributions: [`CONTRIBUTING.md`](CONTRIBUTING.md); conduct: [`CODE_OF_CONDUCT.md`](CODE_OF_CONDUCT.md); security: [`SECURITY.md`](SECURITY.md).
