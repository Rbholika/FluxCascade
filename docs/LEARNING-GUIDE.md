# FluxCascade — Learning Guide

A single document to teach the whole project to someone who will be interviewed on it.
Read it top to bottom once; after that use it as a map. Every component points at the
real files. Author/maintainer: Ritwik.

> **Reading order:** the problem → a request's lifecycle → each component (what / where /
> why) → every decision (D1…D29) → the statistics → a glossary. Each section ends with
> three self-check questions.

---

## 1. The problem, and why it matters

Production agents wire themselves to many MCP (Model Context Protocol) tool servers.
Two things then go wrong:

1. **Token bloat and tool confusion.** The agent resends *every* tool schema on *every*
   turn, and large tool outputs are resent on later turns. With a 258-tool catalog the
   tool block alone is ~42k estimated tokens (docs/18). That inflates cost and latency,
   and a model choosing among hundreds of tools selects worse than one choosing among a
   handful.
2. **429s and TTFT spikes across providers.** Free and cheap tiers rate-limit and have
   latency spikes. Naively failing over to another provider breaks that provider's
   server-side prompt cache and mangles tool-call formats (OpenAI vs Anthropic vs
   Gemini wire shapes differ).

FluxCascade is a **gateway + MCP tool virtualizer** that sits underneath the agent and
fixes both: it **selects the right tools per task** (Tool-RAG), **offloads large tool
outputs** behind content-addressed pointers, keeps a **provider-neutral canonical form**
so it can **fail over only before the first forwarded byte**, and measures all of it with
a benchmark whose numbers trace to committed result files.

Why it matters for an interview: it is a small, honest systems project that takes a
real claim ("selecting tools per task beats sending the whole catalog"), measures it
with pre-registered statistics, and is candid about the limits (N=6 today; N=24
pre-registered and pending).

**Self-check:** (1) Why does resending every schema hurt *selection* and not just cost?
(2) What specifically breaks when you fail over mid-response? (3) What is the unit of
tool selection, and why not the turn?

---

## 2. A request's full lifecycle

The reference agent (`evals/fluxbench/agent/loop.py::run_task`) drives a task. For a
`per_task` run it first opens a task (freezing the tool set), then loops: model → tool
calls → mock MCP tools → model, until a final answer or `max_turns`.

```mermaid
sequenceDiagram
  participant A as Reference agent (evals)
  participant G as Gateway (gateway-go)
  participant R as Retrieval (retrieval-py)
  participant X as Upstream (mock or Groq/Gemini/Ollama)
  A->>G: POST /v1/tasks (intent, strategy) - per_task only
  G->>R: hybrid retrieve (BM25 + vector + RRF + RBAC)
  R-->>G: top-k tool ids
  G-->>A: task_id, session_id (tool set frozen in Redis)
  loop each turn until final answer or max_turns
    A->>G: POST /v1/chat/completions (full history + offered tools)
    Note over G: compile canonical prefix, select tools for the strategy, offload big results
    G->>X: canonical to wire, streamed, failover only before first byte
    X-->>G: assistant turn (text or tool_calls)
    G-->>A: tool_calls or final text (deref pointers, max 2 hops)
    alt tool_calls
      A->>A: run each tool through the mock MCP layer, append results
    end
  end
  A->>A: score deterministically (F1 of tools called, final_state assertions)
```

Notes on the steps (file pointers in §3):
- **Tool selection** happens once per task for `per_task`; `full_catalog` forwards the
  caller's tools unchanged (filtered only by RBAC). The gateway recompiles the
  **canonical** form every request (it is history-stateless — D24), which is exactly
  what makes failover safe.
- **Offloading** replaces any tool result over a byte threshold with a content-addressed
  pointer + a short projection; the model can pull the full value back via a bounded
  `flux_deref` loop (max 2 hops — D12).
- **Scoring** is deterministic ground truth only (D20): selection F1 from the tools the
  model actually called, plus `final_state` assertions checked against the mutated mock
  world.

**Self-check:** (1) Where is the tool set frozen, and for how long? (2) Why recompile
canonical form every request instead of caching it? (3) What are the two things scored
at the end of a task?

---

## 3. The components

### 3.1 Go gateway (`gateway-go/`)
The HTTP gateway and everything on the request path. Entry point
`cmd/gateway/main.go`; HTTP surface in `internal/httpapi/` (`server.go`, `pipeline.go`,
`chat_openai.go`, `messages_anthropic.go`, `tasks.go`, `middleware.go`). Config is loaded
once into `internal/config/config.go` (no global mutable state). The canonical,
provider-neutral request/response types live in `internal/canonical/types.go` — the hub
everything transpiles to and from. **Why Go:** the gateway is the latency-sensitive data
plane; the standard library's HTTP + streaming and predictable GC fit a sidecar.

### 3.2 Tool selection / Tool-RAG (`internal/toolsel/`)
`select.go`, `strategies.go`, `retriever.go`, `catalog.go`. Implements the strategies
`full_catalog`, `per_task`, `per_turn`, `core_plus_search`. For `per_task` it calls the
retrieval service once and freezes the result in Redis for the task's lifetime (stable
prefix = cacheable). **Why:** D1 — the task, not the turn, is the selection unit, because
per-turn re-selection churns the prefix and defeats prompt caching.

### 3.3 Context compiler + offload (`internal/compiler/`, `internal/offload/`)
`compiler/compile.go` canonicalizes and hashes the prefix (prefix stability is a
measured output); `compiler/canonicaljson.go` gives a stable JSON form so the same
logical prefix hashes the same. `offload/offload.go` + `projection.go` replace oversized
tool results with a ref + projection. **Why:** big results resent every turn are the
second half of token bloat; a content-addressed pointer keeps them out of the prompt
until needed.

### 3.4 Deref loop (`internal/deref/`)
`loop.go`, `path.go`. A **bounded** (max 2 hops) in-gateway loop that resolves
`flux_deref` pointer reads the model emits. **Why D12:** bounded so a model can't drive
an unbounded fetch chain; in the gateway so the client stays simple.

### 3.5 Router, breaker, TTFT timer, hedging (`internal/router/`, `internal/breaker/`)
`router/router.go` picks a provider, enforces the TTFT SLA timer, and fails over — but
**only before the first forwarded byte** (D11); `router/hedge.go` is the cache-aware
hedged-request logic (D28/D28.1, shipped OFF for real providers). `breaker/breaker.go` is
the project's **own** circuit breaker (D23) with an injectable clock (`breaker/clock.go`)
so its time-based transitions are unit-testable. **Why own breaker:** to control and test
half-open/closed transitions exactly, not inherit a library's policy.

### 3.6 Transpiler (`internal/transpile/`, `internal/provider/`)
`transpile/openai/` and `transpile/anthropic/` convert **canonical ↔ wire** for requests,
responses, streams, tool calls, tool results, schemas and system prompts (D14). Provider
clients live in `internal/provider/` (`openaicompat/client.go`, `anthropiccompat/client.go`,
`gemini.go`, `groq.go`, `ollama.go`). **Why:** a single canonical hub means failover
across wire formats "just works", and it is where the Gemini **thought-signature**
passthrough lives (F1 bug, §INTERVIEW-PREP).

### 3.7 Chaos decorator (`internal/chaos/`)
`chaos.go` + `trace.go`. Injects faults at the gateway (p429, extra TTFT, mid-stream cut)
from a `FLUX_CHAOS` string, seeded for reproducibility. **Why:** resilience needs a
*deterministic* way to force the failure modes the router must survive — used by the
`chaos-*` bench scenarios and the hedge trace replay.

### 3.8 Mock upstreams (`internal/mock/`, `cmd/mockupstream/`)
`openai.go`, `anthropic.go`, `script.go`, `profile.go`. Serve OpenAI- and
Anthropic-format responses for a task by replaying a scripted turn sequence, so the whole
agent loop runs with **no API keys and $0**. **Why:** the default, offline benchmark path.

### 3.9 Sessions / Redis (`internal/session/redis.go`)
Redis holds only the **working set**: task tool sets, offload refs, the last compiled
prefix snapshot — never the transcript (D22, D24). **Why:** the client owns history;
keeping the gateway stateless is what makes recompiling-per-request (and thus failover)
correct.

### 3.10 Telemetry (`internal/telemetry/`)
`otel.go` exports a span per upstream call to Jaeger (`make up-obs`, `:16686`);
`headers.go` carries the `X-Flux-*` debug/instrumentation headers (tools-sent, attempts,
deref hops, per-component timings). **Why:** a slow turn must be decomposable; the gateway
never logs bodies or keys.

### 3.11 Retrieval service (`retrieval-py/retrieval/`)
FastAPI. `app.py` (HTTP), `embed.py` (fastembed ONNX, `bge-small-en-v1.5`, 384-d, no
PyTorch), `retrieve.py` (hybrid BM25 + vector + RRF + RBAC in SQL), `db.py`, `seed.py`,
`settings.py`. **Why Python here:** embeddings + retrieval are not latency-critical on the
hot path (selection is per-task), and Python's ONNX + FastAPI are the fast way to build
it. **Why RBAC in SQL:** the unauthorized-tool-visibility metric (M10) must be 0 by
construction — the role predicate is in every CTE, not a post-filter.

### 3.12 Postgres / ParadeDB / pgvector (`sql/`)
`001_extensions.sql` … `005_seed_roles.sql`. BM25 via ParadeDB `pg_search`, vectors via
`pgvector`, fused with **RRF (k=60)** (D9); an **exact** vector scan (no ANN) with a
`bigint` role mask (D13). **Why exact scan:** at 10²–10³ tools it's correct and fast, and
filtered-ANN can return < k rows under a selective RBAC filter.

### 3.13 Redis vs Postgres
Postgres is the **system of record** (the tool catalog + embeddings); Redis is the
**ephemeral working set** (D22). That division is why a cold start rebuilds nothing it
shouldn't.

### 3.14 flux-bench (`evals/fluxbench/`)
The harness. `scenarios.py` (scenario config), `runner.py` (owns the stack for a run),
`budget.py` (feasibility + request budget + dry-run — refuses to guess a missing limit),
`results.py` (provenance rows: `git_sha`, `config_hash`, `seed`, `upstream`, `synthetic`),
`stats.py` (Wilson, and the exact Wilcoxon/McNemar/Holm for D29), `analyze.py` (README
tables, regenerated from published files — never hand-typed), `tools/registry.py` (the
mock MCP world + tools), `agent/loop.py` (the reference agent + deterministic scoring).
**Why:** D8 — numbers live only in result files + docs/18; the harness is what produces
them, reproducibly (dirty-tree guard, seeded, byte-equal reruns).

### 3.15 D29 task generation + the confirmatory pipeline (`evals/fluxbench/taskgen.py`, `evals/scripts/`)
`taskgen.py` is the offline core: quotas, schema/semantic validator, **oracle replay**
(run the gold tools through the mock and require `final_state` to pass), the **hard
grounding gate** (E45 — fail any task whose asserted value isn't grounded in the prompt
or a read-tool result), the human-review sheet, and `freeze`. CLIs: `scripts/gen_tasks.py`
(LLM generation, build-only), `scripts/validate_tasks.py`, `scripts/audit_tasks.py`,
`scripts/freeze_tasks.py`, and the D29 scored run `fluxbench/d29.py` +
`scripts/d29_run.py` / `scripts/d29_verdict.py`. **Why:** the central claim must be scored
on *fresh* tasks a *different* model wrote, reviewed blind to any selection output and
frozen in a commit before scoring — otherwise it's circular (E11 is the cautionary case).

**Self-check:** (1) Which language owns the hot path and why? (2) Why is the gateway
history-stateless, and what does Redis hold instead? (3) Why must RBAC be inside the SQL
rather than a filter on the results?

---

## 4. Every decision in one line (D1–D29)

Trade-off in brackets. Full rationale: [`06-DECISIONS.md`](06-DECISIONS.md).

- **D1** Select tools per task, not per turn. [retrieval accuracy vs prefix-cache stability — task is the unit]
- **D2** Failover can't carry a provider's server-side cache. [correctness over a cache claim — measure the "failover tax" instead]
- **D3** Scorer interface with heuristic fallback; Jev optional. [keep scoring swappable without a hard dep]
- **D4** Real speculation with cancellation. [latency vs wasted work — cancel the loser]
- **D5** Retrieval latency includes query embedding. [honest end-to-end latency, not a sub-stage]
- **D6** No semantic cache in v1. [scope — a mutating-safe cache is its own project]
- **D7** Benchmark data = real MCP schemas + labeled synthetic distractors. [realism vs $0/privacy]
- **D8** Integrity rule for numbers. [all figures trace to result files + docs/18; elsewhere `TBD`]
- **D9** BM25 (`pg_search`) + pgvector, fused with RRF (k=60). [IDF matters on short tool text; `ts_rank_cd` isn't BM25]
- **D10** Context compiler in Go; Python only embeds + retrieves. [hot path in Go, ML in Python]
- **D11** Failover only before the first forwarded byte. [a retryable error beats duplicated/garbled output]
- **D12** `flux_deref` is a bounded loop in the gateway (max 2 hops). [bounded so the model can't drive an unbounded fetch chain]
- **D13** Exact vector scan, no ANN, `bigint` role mask. [exact is correct+fast at this scale; filtered-ANN can under-return]
- **D14** Transpiler scope: text, tool calls, tool results, schemas, system prompts. [one canonical hub covers failover across wire formats]
- **D15** Test the caching tradeoff below and above the minimum cacheable size. [a too-small prefix never caches — test both sides]
- **D16** Labeled query set with a human check. [synthetic labels need a human gate]
- **D17** Free-only providers. [$0 budget]
- **D18** What we index per tool. [name + description + params — short-document retrieval]
- **D19** Reference agent as the benchmark client. [one client, deterministic, drives every scenario]
- **D20** No LLM-as-judge for primary metrics. [deterministic ground truth — even caught a model claiming a step it never did]
- **D21** Low-footprint development setup. [native Go/Python, Docker for infra only, no PyTorch]
- **D22** Redis = working set, Postgres = system of record. [clear data lifecycle]
- **D23** Own circuit-breaker implementation. [testable half-open/closed transitions with an injectable clock]
- **D24** History-stateless gateway. [client owns the transcript; recompiling per request is what makes failover correct]
- **D25** API key → role mask on the server side. [role lives in config keyed by the bearer token, not trusted from the client]
- **D26** Go module directive is 1.26 (was planned 1.23). [use the toolchain actually installed]
- **D27** Failover-tax runs must control the backup's prompt-cache state. [cold vs warm never blended — a warm-cache control]
- **D28 / D28.1** Cache-aware hedged requests with cancellation; then gap-aware hedging. [only the gap rule cuts a 10% tail; ships OFF for real providers]
- **D29** Scale the selection benchmark to test D1 under a pre-registration. [N=6 → 24 fresh tasks, different generator, blind review, frozen-before-scoring, two Holm-adjusted paired tests]

**Self-check:** (1) Which decision is the one the whole D29 benchmark exists to test?
(2) Why "own circuit breaker" rather than a library? (3) What does D8 forbid, concretely?

---

## 5. The statistics, plainly

Where each is used and what it's for. Implementations in `evals/fluxbench/stats.py`
(and the hedge/retrieval analysis for the rest).

- **Wilson score interval** (`stats.wilson`): a 95% CI for a rate. Used on every
  completion/exact-match rate, because at small N a raw proportion overstates certainty
  and its normal-approximation interval misbehaves near 0 and 1. *Overlapping Wilson
  intervals are reported as directional, never as a significant difference (E21).*
- **Exact one-sided Wilcoxon signed-rank, Pratt zeros** (`stats.wilcoxon_signed_rank_exact`):
  D29 H1. A *paired* test on per-task selection-F1 differences (per_task − full_catalog).
  "Exact" = the permutation (sign-flip) distribution, not the normal approximation,
  because N is small and many differences tie. "Pratt" = keep zero-difference pairs in the
  ranking (they push the nonzero ranks up) but contribute 0 to the statistic.
- **Exact one-sided McNemar** (`stats.mcnemar_exact`): D29 H2 and the D28.1 hedge verdict.
  A paired test on a **binary** outcome (task completed or not). Only the *discordant*
  pairs (one arm succeeds, the other fails) carry signal; p = P(X ≥ b) for X ~ Binomial(n,
  ½) over the n discordant pairs.
- **Holm step-down** (`stats.holm`): controls the family-wise error across {H1, H2} at
  α=0.05 — compare the smaller p to 0.025 and the larger to 0.05, but only reject the
  larger if the smaller already passed. Used so claiming "better selection" and "better
  completion" together doesn't inflate the false-positive rate.
- **Bootstrap CI**: resample with replacement to get a CI for a percentile (p99 TTFT) with
  no distributional assumption. Used in the D28 hedge analysis; it's also *why* the p99
  gate was unstable at n=1000 (bimodal p99 on the mass boundary — E34), which is why the
  verdict moved to a pre-registered **tail-exceedance proportion** (Wilson-stable).
- **Mann–Whitney U (MWU)**: a rank test for whether two samples' distributions are shifted.
  Used on the real Gemini TTFT trace (cold vs warm medians ≈ equal, p=0.41).
- **Two-sample Kolmogorov–Smirnov (KS)**: whether two distributions differ in *shape*. Same
  trace: p=0.0017 — the warm tail is lighter even though medians match.
- **Censoring / Kaplan–Meier idea**: a hedge's cancelled loser isn't a missing value —
  it's a **lower bound** (the request would have taken *at least* the time until cancel).
  Feeding cancelled losers back as right-censored observations is what fixed the p95
  collapse bug (E34).
- **CRN (Common Random Numbers)**: use the *same* seed/inputs across arms so a paired
  comparison differences out shared noise. The ABBA run order in D29 is the same idea for
  provider time-drift: both arms run back-to-back per task so drift is shared evenly.

**Self-check:** (1) Why exact rather than normal-approximation Wilcoxon at N=24? (2) What
is a "discordant pair" and why is it the only thing McNemar counts? (3) Why did the hedge
verdict move from a bootstrap-p99 gate to a tail-exceedance proportion?

---

## 6. Glossary

- **MCP** — Model Context Protocol; the tool-server protocol agents speak.
- **Tool-RAG** — retrieving the relevant tool schemas per task instead of sending all.
- **full_catalog / per_task / per_turn** — selection strategies: send all tools / freeze a
  retrieved set per task / re-select each turn.
- **Canonical form** — the gateway's provider-neutral request/response representation.
- **Offloading / `flux_deref`** — replacing a big tool result with a content-addressed
  pointer; the bounded loop that resolves it.
- **Failover before first byte** — switching provider only while no response byte has been
  forwarded (D11).
- **Failover tax** — the extra tokens/latency a failover costs because the backup's cache
  is cold (M7).
- **Oracle replay** — running a task's gold tools through the mock to prove its assertions
  pass (the freeze gate).
- **Grounding gate (E45)** — fail a task whose asserted value isn't in the prompt or a
  read-tool result (kills circular gold).
- **Pre-registration** — fixing hypotheses, tests, thresholds and exclusions *before* the
  run (D29), so there's no metric-shopping.
- **M1/M2/M5/M6/M7/M10** — retrieval recall@5 / selection F1 / latency / task completion /
  failover tax / unauthorized-tool visibility.
- **Wilson, Wilcoxon, McNemar, Holm, bootstrap, MWU, KS, censoring, CRN** — see §5.

**Self-check:** (1) Define "failover tax" in one sentence. (2) What does the grounding
gate prevent? (3) What does "pre-registration" buy you that a post-hoc analysis can't?
