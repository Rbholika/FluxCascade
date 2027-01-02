# 07 · flux-bench specification

flux-bench produces **every** number FluxCascade claims. Nothing in README or resume comes from anywhere else (D8).

## 7.1 Metrics
> Full **metric catalogue** — definition, why, formula, test/interval and current value per metric (M1–M10 plus recall@k, MRR, TTFT percentiles, tail exceedance, gateway overhead, unauthorized-visibility, cached-token count): [CONCEPTS.md → Metric catalogue](CONCEPTS.md#metric-catalogue).

| ID | Metric | Definition | Ground truth | Upstream | Fills |
|---|---|---|---|---|---|
| M1 | Retrieval recall@5 (+ MRR) | share of queries whose gold tool(s) appear in top-5; five modes: `fts_and`, `fts_or`, `bm25`, `vector`, `hybrid` | `queries.jsonl` gold_tools | none (local) | Table A |
| M2 | Tool-selection F1 | precision/recall of the tool calls the model makes vs gold calls, `full_catalog` vs Tool-RAG (`per_task`) | task scripts' expected calls | Gemini or Groq free tier (small N) | Table A |
| M3 | Input tokens per task | sum of provider-reported input tokens over all turns; secondary: prefix-hash change rate (share of turns whose prefix changed) | usage fields | mock (mock tokens) + real subset | Table B |
| M4 | Cost per task (list-price equivalent) | Σ tokens × published paid price per model, **labeled list-price equivalent, $0 actually spent** | usage fields + price table in config with source URL and date | same as M3 | Table B |
| M5 | Latency P50/P95 | (a) retrieval end-to-end incl. embedding, with components; (b) gateway overhead (gateway total minus upstream time); (c) end-to-end turn | timers + spans | mock for (a)(b), real for (c) | Table C |
| M6 | Task completion under chaos | share of tasks reaching their final-state assertion under each chaos profile, with vs without the router (breaker + failover) | task assertions | mock chaos + one small real Groq run | Table D |
| M7 | Failover tax | on the first turn after failover vs the same turn without failover: Δ input tokens, Δ latency, Δ list-price cost, dropped-block count | paired runs | mock + one real pair (Groq → Ollama) | Table D |
| M8 | Offloading effect | bytes and tokens removed by refs; deref hops per task; completion with vs without offloading | usage + span attrs | mock + real subset | Table B |
| M9 | Cascade (stretch) | share routed cheap; wasted draft tokens; latency vs always-frontier; quality held (task assertions) | assertions | mock + small real | Table E |
| M10 | Unauthorized-tool visibility | count of tools returned or sent upstream that the caller's role can't see. **Must be 0** | role masks | none | Table A + CI test |

Report N, mean and (for rates) a 95% Wilson interval; for latency, percentiles over at least 200 samples where possible (mock), and state N when smaller.

**Equivalence groups (M1, M2).** `github-archived` and `github-official` expose
functionally identical tools (17 bare names overlap), and queries are server-agnostic
— they never name a server. So M1 (recall@k) and M2 (F1) are reported **twice, both
labeled**: *strict* (the retrieved/called id equals a gold id) and *equivalence-aware*
(a hit when the id shares an equivalence group with a gold id). Groups are declared
explicitly in `evals/config/equivalences.yaml` (one group per overlapping bare name with
the same purpose, verified from the tool descriptions); scorers use
`fluxbench/datasets/equivalences.py` (`canonical`, `recall_at_k`, `selection_prf`). A
tool in no group is its own singleton, so equivalence-aware equals strict everywhere
except the GitHub twins. The headline retrieval number is the strict score; the
equivalence-aware score is reported alongside it so the GitHub overlap is not scored as
error.

## 7.2 Datasets
| Dataset | Source | Size target (config) | Label |
|---|---|---|---|
| Real MCP tools | public MCP servers' tool definitions (see STEP-06 for the list and how to extract) | all tools from ~8-12 servers | `synthetic: false`, source_url, license |
| Distractors | template generator, near-duplicates of real tools (similar names/verbs/params), seeded | enough to reach a catalog of a few hundred tools | `synthetic: true` |
| Query set | Gemini free tier generation in small batches → gold tools; 30 hand-checked | ~150 | `synthetic: true`, `human_checked` |

**Query-set label provenance.** Labels LLM-generated (generator model recorded);
30-row seeded sample drafted by an LLM (Claude) and fully reviewed by Ritwik with gold-tool descriptions and
look-alikes side by side. Human-check agreement: **30/30 = 1.000 (95% Wilson
[0.886, 1.000])**, reported next to M1/M2 so the reader knows the gold labels were
audited, not taken on faith.
| Agent tasks | hand-written DevIntel-style scenarios (log triage, PR lookup, incident notes), scripted mock MCP tool outputs incl. large outputs | 20-40 tasks, 3-8 turns each | `synthetic: true` |

**Bias guard (M2).** The query set is written by a generator LLM (recorded in
`queries.jsonl`'s metadata line: `generator_model`, as of STEP-06 `gemini-3.8-flash`,
2026-12-30). M2 (tool-selection F1) scores the tool calls a model *makes* against the
gold tools. That scored model MUST be different from the generator — a different Gemini
model or Groq — so the benchmark never rewards a model for picking tools from queries it
wrote for itself. If only one real provider is reachable, hold M2 for a run where a
distinct model is available rather than scoring the generator against its own queries.

## 7.3 Scenarios
| Scenario | Strategy | Chaos | Upstream | Metrics |
|---|---|---|---|---|
| `retrieval-ablation` | n/a | none | none | M1, M5a, M10 |
| `select-full-vs-rag` | full_catalog vs per_task | none | real (Gemini/Groq) | M2, M3, M4 |
| `strategy-sweep` | full_catalog, per_turn, per_task, core_plus_search | none | mock + real subset | M3, M4, M8 |
| `cache-threshold` | per_task at tool-set sizes below/above the provider minimum | none | mock + real subset | M3 prefix stability |
| `chaos-429-storm` | per_task | p429 high on primary | mock | M6 |
| `chaos-ttft-spike` | per_task | primary TTFT > SLA for a window | mock | M6, M7 |
| `chaos-midstream` | per_task | cuts after first byte | mock | M6 (shows no-failover rule) |
| `real-free-tier` | per_task | real Groq 429s | Groq → Ollama | M6, M7 |
| `offload-on-off` | per_task | none | mock + real subset | M8 |
| `cascade` (stretch) | per_task | none | mock + small real | M9 |
| `all-mock` | every mock scenario above | — | mock | CI smoke |

## 7.4 Result row schema (`evals/results/*.jsonl`)
```json
{ "ts": "ISO-8601", "git_sha": "abc1234", "scenario": "chaos-ttft-spike",
  "config_hash": "sha256-12", "seed": 42, "upstream": "mock|groq|gemini|ollama",
  "synthetic": true, "item_id": "task_017", "strategy": "per_task",
  "turns": 5, "input_tokens": 0, "output_tokens": 0, "cached_input_tokens": 0,
  "list_price_usd": 0.0, "latency_ms": {"p_turn": [], "retrieval": {"embed": 0, "sql": 0, "total": 0}},
  "failover": {"happened": false, "from": null, "to": null, "tax": {"tokens": 0, "ms": 0, "usd": 0, "dropped_blocks": 0}},
  "tools_sent": 0, "prefix_changes": 0, "offloaded_bytes": 0, "deref_hops": 0,
  "success": true, "assertion_failures": [], "unauthorized_visible": 0,
  "errors": [] }
```
Values above are placeholders showing types, not results.

## 7.5 Request budget for real runs (free tiers)
- Before any real run, `flux-bench` computes the planned request count (items × turns × conditions) and **aborts if it exceeds `FLUX_BENCH_MAX_REAL_REQUESTS`** or the per-provider daily caps you copy from each console into config.
- Spread real runs over two days if needed. Failed requests count toward provider limits.
- Respect `Retry-After`; never retry policy errors (401/403).

### Free-tier budget findings (2026-12-30; limits in `evals/config/limits.yaml`)
- **Groq TPM = 8000** (`openai/gpt-oss-20b`). A `full_catalog` request (all 258 tool schemas) is **≈ 42,426 estimated tokens** (chars/4 over the serialized OpenAI tool objects; docs/18) — it **cannot fit** one minute's token budget. A `per_task` k=8 request is **≈ 1,316 estimated tokens** and fits comfortably.
- Therefore the **`full_catalog` vs Tool-RAG comparison (M2) runs on a Gemini Flash-Lite model** (`gemini-3.5-flash-lite`, TPM 250000), **not Groq**. Groq runs only small `per_task` scenarios and the real-429 / failover runs.
- **Groq RPD = 100** caps *all* Groq calls per day on this account. The bench budget guard reads `rpd_account_cap` and per-model `rpd`/`tpm`/`rpd` from `limits.yaml` and aborts before exceeding them (not hard-coded).
- M2's scored model (`gemini-3.5-flash-lite`) differs from the query generator (`gemini-3.8-flash`), per the §7.2 bias guard.

## 7.6 Reproducibility
Fixed seeds; config hash in every row; result file name `<date>_<scenario>_<sha>.jsonl`; raw rows kept and only summarized by `evals/analyze.py`, which emits the README tables in Markdown with N and labels.

## 7.7 README tables (templates; all TBD until measured)
**Table A — Retrieval & selection** (on a synthetic N-query / N-task benchmark)
| Mode / condition | recall@5 | MRR | F1 | unauthorized visible |
|---|---|---|---|---|
| fts_and (ts_rank_cd, AND) | TBD | TBD | – | TBD |
| fts_or (ts_rank_cd, OR) | TBD | TBD | – | TBD |
| bm25 | TBD | TBD | – | TBD |
| vector | TBD | TBD | – | TBD |
| hybrid RRF | TBD | TBD | – | TBD |
| full catalog prompt | – | – | TBD | – |
| Tool-RAG per task | – | – | TBD | TBD |

**Table B — Tokens & cost per task** · **Table C — Latency** · **Table D — Resilience & failover tax** · **Table E — Cascade (stretch)**: same pattern, every cell TBD, labeled mock/real and N.

## 7.8 Run lifecycle (dry-run → budget guard → --go → rows → analyze)
```mermaid
sequenceDiagram
  participant Op as Operator
  participant FB as flux-bench
  participant BG as Budget guard
  participant GW as Gateway + provider/mock
  participant RES as results/*.jsonl
  participant AZ as analyze.py
  Op->>FB: make bench SCENARIO=... (dry-run, default)
  FB->>BG: plan real requests vs limits.yaml
  alt plan > FLUX_BENCH_MAX_REAL_REQUESTS (e.g. 74 > 60)
    BG-->>Op: ABORT, nothing sent (budget guard)
  else within budget
    Op->>FB: re-run with --go
    Note over FB: dirty-tree guard — refuse unless clean (or --allow-dirty ⇒ sha "dirty")
    loop each task / turn
      FB->>GW: chat request
      GW-->>FB: response + X-Flux headers
      FB->>RES: append git_sha-stamped row
    end
    Op->>AZ: analyze.py (clean tree)
    AZ->>RES: read rows, classify (see 7.9)
    AZ-->>Op: README tables + counts → results/published/ → docs/18
  end
```

## 7.9 Result-row classification (what gets scored)
`evals/analyze.py` splits rows before computing M2/M6. Pre-registered exclusions first, then the revised post-hoc pass; an **injected**-chaos 429 is the treatment and stays scored.
```mermaid
stateDiagram-v2
  [*] --> Received
  Received --> Infeasible: cell over token budget
  Received --> RateLimited: genuine provider 429 (not injected chaos)
  Received --> CtxRisk: Ollama context-shift risk
  Received --> TruncatedOutput: finish_reason=length
  Received --> Candidate: none of the above
  Candidate --> PipelineError: 200 empty/partial body (mid-stream cut)
  Candidate --> CapTruncated: output==max_tokens, no length flag
  Candidate --> Scored: counts toward M2/M6 (injected-chaos 429 lands here)
  Infeasible --> [*]: counted, excluded
  RateLimited --> [*]: counted, excluded
  CtxRisk --> [*]: counted, excluded
  TruncatedOutput --> [*]: counted, excluded
  PipelineError --> [*]: counted, excluded (revised)
  CapTruncated --> [*]: counted, excluded (revised)
  Scored --> [*]
```
Incidents behind these branches: [E10] (cap-truncation), [E13] (injected-chaos must stay scored), [D2]/[E2] (ctx_risk), [C7] (pipeline_error).

## 7.10 D29 — pre-registered selection benchmark (build only; run by Ritwik)

The central claim ([D1], per_task > full_catalog) is re-tested at scale under the
pre-registration in [D29](06-DECISIONS.md). The pipeline is **offline and deterministic
up to the two LLM calls Ritwik makes** (generation, then the scored run); every stage is
a `make` target.

**Pipeline.**
1. **Generate** — `make gen-tasks` (dry-run; `ARGS=--go` to call the generator
   `gemini-3.8-flash`, a *different* model from the scored `gemini-3.5-flash-lite`, B3).
   The prompt embeds the **verbatim fixture data** + the list of files that exist, and
   forbids inventing data or naming a tool/server in the user text. `evals/scripts/gen_tasks.py`.
2. **Validate + oracle + grounding** — `make validate-tasks FILE=…`. Schema + semantic
   checks, **oracle replay** (run the gold tools through the mock; `final_state` must
   pass), and the **hard grounding gate** ([E45]): FAIL if any oracle step returned a mock
   error, or if any `answer_contains` / `message_posted.text_contains` / `sql_row_exists`
   value is grounded in neither the prompt nor a **read**-tool result (write-tool echoes
   excluded — that echo was the circularity). Writes a human-review sheet.
3. **Audit (report-only)** — `make audit-tasks FILES="…"`. Blind-to-selection checks:
   unseeded-memory reads, brave-search paraphrase coverage, overlapping catalog tools,
   value/minimality risks. Findings only; the reviewer decides.
4. **Freeze** — `make freeze-tasks FILE=… REVIEW=…`. Copies every `keep` task to
   `evals/tasks/confirmatory/`, writes `drops.jsonl` with a reason per drop, and re-checks
   the 24 / 8-12-4 / per-server quota. **Committed before any scored run.**
5. **Scored run** — `make d29-run` (dry-run; `ARGS=--go`). `full_catalog` vs `per_task` on
   `gemini-3.5-flash-lite`, temperature 0, 1 repeat, max_turns 5; both arms back-to-back
   per task in **ABBA** order. Refuses unless the confirmatory set exists, holds 24 tasks,
   and the tree is clean; runtime budget guard stops at `FLUX_BENCH_MAX_REAL_REQUESTS` and
   marks the run INCOMPLETE (invalid, not published). `evals/fluxbench/d29.py`.
6. **Verdict** — `make d29-verdict FILE=…`. Per-task selection F1 from the tools actually
   CALLED (equivalence-aware) + M6 completion; paired, dropping a pair if either arm is
   excluded; **INVALID** if >20% excluded in either arm. H1 exact one-sided **Wilcoxon**
   (Pratt zeros), H2 exact one-sided **McNemar**, **Holm** over {H1, H2}; a secondary
   labelled 30-task line (24 confirmatory + 6 dev). `evals/scripts/d29_verdict.py`, exact
   stats in `evals/fluxbench/stats.py`.

**Budget.** Pre-registered plan = 30 tasks × 2 arms × max_turns 5 = 300 scored requests
(on `gemini-3.5-flash-lite`, RPD 500, under the ~350 scored ceiling) + 6 generation (on
`gemini-3.8-flash`, RPD 20) — two models, two daily limits, never summed (D29).
**Deviation (logged):** the
"+6 generation" term was exceeded — actual generation from the `*.progress.json` `calls`
field is 9 (`b69e7cb`, 3 extra = 503-retry + E40 resume) + 1 (`f2d956e_regen`) = 10 to
date, plus a planned 4 for the 16 E45/E43/E44 replacement tasks (≤14 total). The two quotas are
**separate per-model daily limits, not summed**: generation vs `gemini-3.8-flash` RPD 20
(≤14 across runs, ≤9–12 per run), the scored run vs `gemini-3.5-flash-lite` RPD 500
(≤300, unchanged). The deviation affects only cost/quota, never a scored number
(generation uses a *different* model). See [D29](06-DECISIONS.md) "Deviations (logged)"
and COST-ANALYSIS.

**Status.** Runner + verdict are built, tested (`evals/tests/test_d29.py`) and committed
**before any data**; the scored numbers are **pending D29**.
