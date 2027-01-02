# Cost analysis — money, compute, resources

What FluxCascade actually cost to build and run, and what it would cost at scale.

**Rules honored here.** Provider spend is **$0** (free tiers + local Ollama, [D17](06-DECISIONS.md)); only synthetic data went to any free tier. No list price is invented: where a provider's price is not cited from its pricing page with a date, the cost is a **formula with the value `TBD (V14)`**. Every usage number is computed from a committed result file or [docs/18](18-MEASUREMENTS-LOG.md) and says how. No `.env`, keys, username or hostname appear here.

## 1 · Money

| Item | Cost | Basis |
|---|---|---|
| Groq API (primary) | **$0** | free tier, synthetic data only ([D17]) |
| Gemini API (eval) | **$0** | free tier, synthetic data only ([D17]) |
| Ollama (backup) | **$0** | runs locally on the laptop GPU; no API |
| Infra (Postgres/ParadeDB, Redis, Jaeger) | **$0** | local Docker, pinned images |
| AI coding assistant | **not a project cost** | the author's existing subscription — no figure invented |
| **List-price equivalent of the API tokens consumed** | **TBD (V14)** | no price is cited from an official pricing page yet; `limits.yaml` carries `list_price … read_on: TBD` for both Groq and Gemini |

**List-price-equivalent formula** (to be evaluated when a dated price is cited):

```
cost_usd = Σ_provider [ input_tokens  × price_in_per_token(provider, model)
                      + output_tokens × price_out_per_token(provider, model) ]
         − Σ_provider [ cached_input_tokens × (price_in_per_token − price_cached_per_token) ]
```

All `price_*_per_token` are **TBD (V14)** until read from `groq.com/pricing` / `ai.google.dev/pricing` with a date. The token counts to plug in are in §2.

## 2 · API usage actually consumed

Computed by summing `input_tokens` / `output_tokens` / `cached_input_tokens` and counting `latency_ms.p_turn` entries (one per upstream request) over each **published** real-provider result file (a one-off aggregation over `evals/results/published/*.jsonl`, real upstreams only). RPD/TPD are from `evals/config/limits.yaml` (console, read 2026-12-30). Ollama is local → no quota, no price.

| Run (published file) | Date | Provider / model | Requests (turns) | Input tok | Output tok | Cached tok | % of that day's RPD |
|---|---|---|---|---|---|---|---|
| `select-full-vs-rag_195df47` | 2026-12-31 | gemini-3.5-flash-lite | 23 | 200,733 | 378 | 0 | 23 / 500 = 4.6% |
| `real-free-tier_195df47` | 2026-12-31 | groq gpt-oss-20b | 19 | 31,350 | 5,798 | 0 | 19 / 100 = 19% |
| `real-failover-tax_195df47` (ollama) | 2026-12-31 | ollama llama3.2:3b | 12 | 17,832 | 1,174 | 0 | ollama local (no quota) |
| `real-failover-tax_195df47` (groq baseline) | 2026-12-31 | groq gpt-oss-20b | 12 | 14,610 | not recorded | 0 | counted in Groq RPD below; the chaos 429 is gateway-injected and never reaches Groq ([E9]) |
| `select-full-vs-rag_d5cf2cf` | 2027-01-01 | gemini-3.5-flash-lite | 24 | 202,202 | 417 | 0 | 24 / 500 |
| `real-free-tier_d5cf2cf` | 2027-01-01 | groq gpt-oss-20b | 18 | 29,232 | 5,894 | 0 | 18 / 100 = 18% |
| `select-full-vs-rag_786ac4b` | 2027-01-01 | gemini-3.5-flash-lite | 47 | 933,697 | 1,605 | 0 | 47 / 500 |
| cache-probe (manual) | 2027-01-01 | gemini-3.5-flash-lite | 2 | 62,356 | 2 | **29,132** | 2 / 500 |

> **Totals below are a lower bound: bench-recorded calls only.** Excluded because their counts are not in a published file: the `gemini_multiturn_repro.py` multi-turn repro calls and the STEP-14 live-smoke calls (Groq/Ollama/forced-failover, 2026-12-31). The cache-probe is kept because its `usage` was captured ([docs/18](18-MEASUREMENTS-LOG.md)).

**Per-provider, per-day (vs the account cap):**
- **Gemini** `gemini-3.5-flash-lite` (RPD **500**, TPM 250k, no TPD cap): 2026-12-31 = **23 / 500** (4.6%); 2027-01-01 = 24 + 47 + 2(probe) = **73 / 500** (14.6%). Peak day well under cap.
- **Groq** `openai/gpt-oss-20b` (account RPD cap **100**, TPD **200,000**; TPD counts input **+** output): 2026-12-31 = 19 (real-free-tier) + 12 (failover-tax baselines) = **31 / 100 RPD (31%)**; TPD = 45,960 in + 5,798 out (free-tier) + the failover-tax baseline output → **≥ 51,758 / 200,000 ≈ 25.9%, lower bound (baseline output not recorded)**. 2027-01-01 = **18 / 100 RPD (18%)**; TPD = 29,232 in + 5,894 out = **35,126 / 200,000 (17.6%)**. The chaos 429s are gateway-injected and do not hit Groq ([E9]), so they don't consume quota. The **budget guard** flagged a plan of **74 > the default cap 60** for `select-full-vs-rag` before it ran (Guardrails in [INCIDENTS](INCIDENTS.md)).
- **Ollama** (local): no quota; the failover-tax run evaluated 17,832 input / 1,174 output tokens across 12 turns, billed **$0**.
- **Query generation** (STEP-06): the 150-query set was generated with `gemini-3.8-flash` (RPD **20**, a *different* model from the M2-scored lite, the bias guard [B3]); the exact request count is not in a published file, so it is excluded (lower-bound note above).
- **D29 (scored run pending, generation partly spent, $0):** the scored run is the pre-registered **≤ 300** requests (30 tasks × 2 arms × max_turns 5, [D29](06-DECISIONS.md)), not yet run. **Generation deviated from the pre-registered "+6"**: actual generation calls, read from the `*.progress.json` `calls` field (not estimated) — `b69e7cb` = **9** (6 batches; 3 extra were 503-retry + the [E40](INCIDENTS.md) resume), `f2d956e_regen` = **1** = **10 to date**, plus a planned reviewer-driven replacement run (the 16 E45/E43/E44 drops) at **4** (dry-run; worst-case 12) → **≤ 14** generation calls. The two quotas are **separate per-model daily limits, not summed**: generation runs against **`gemini-3.8-flash` RPD 20** (10 used to date, +4 planned, worst-case +12 — each run's ≤9–12 fits one RPD-20 day), the scored run against **`gemini-3.5-flash-lite` RPD 500** (≤300). Both at **$0** (free tier, synthetic only), and the two may run on different days. Generation's `gemini-3.8-flash` is a *different* model from the scored lite, so **the deviation touches only cost/quota, not any scored number**. No D29 scored cost is a measured row yet — **pending D29**.

**Cached tokens.** Every bench row shows `cached=0`: the gateway did not emit `cached_input_tokens` until `61523f7` (after these runs), and these scenarios don't repeat a prompt. The only observed cache hit is the **manual cache-probe** — **29,132 of 31,178** input tokens on the second identical call ([docs/18](18-MEASUREMENTS-LOG.md) cache-probe) — non-streaming, so not yet confirmed on the gateway's streaming path.

## 3 · Local compute & resources (measured)

From [docs/18](18-MEASUREMENTS-LOG.md) Environment facts, the M7 live smoke (`progress/DAY-4.md` / [INCIDENTS](INCIDENTS.md) [D1]) and the load-test output — measured, not estimated.

| Resource | Value | How measured / source |
|---|---|---|
| Ollama `llama3.2:3b` loaded size | ~2.9 GB | live smoke (INCIDENTS [D1]) |
| Ollama context | 4096 | `OLLAMA_CONTEXT_LENGTH`; `limits.yaml` |
| Ollama GPU offload | ~80% GPU, 26/29 layers | live smoke (`progress/DAY-4.md`) |
| Ollama VRAM | ~3.8 GB (3825 MiB) | live smoke (`progress/DAY-4.md`) |
| retrieval-py RSS (ONNX bge-small loaded) | 222.4 MiB | `psutil` at startup ([docs/18](18-MEASUREMENTS-LOG.md)) |
| Python env size (no PyTorch) | 222 MB | `du -sh` on a fresh venv ([docs/18](18-MEASUREMENTS-LOG.md)) |
| Catalog embedding (258 tools) | 3.6–3.7 s | `make seed` self-timer ([docs/18](18-MEASUREMENTS-LOG.md)) |
| Load-test / gateway host | windows/amd64, **16 CPU**, go1.26.4 | `cmd/loadgen` machine string ([docs/18](18-MEASUREMENTS-LOG.md)) |
| Machine (full spec) | 16 logical CPU, RTX 3050 Laptop 4 GB VRAM, ~16 GB RAM | `source: build session` (the 16 CPU is corroborated by the loadgen string) |

**Docker image disk (FluxCascade's own images only — other images on the machine belong to unrelated projects):**

| Image (pinned in `docker-compose.yml`) | Profile | Size | Compose mem limit |
|---|---|---|---|
| `paradedb/paradedb:0.28.4-pg18` | core | 1.16 GB | 512 m |
| `redis:7.4` | core | 113 MB | 128 m |
| `jaegertracing/jaeger:2.23.0` | obs | 123 MB | 256 m |
| **Total** | | **≈ 1.40 GB** | core 640 m / +obs 896 m |

(Sizes from the author's `docker image ls`, 2027-01-01. `pgvector/pgvector:pg16` — 481 MB — is the [D9] fallback image and is not pulled in the normal `core` path.)

## 4 · Time

Wall-clock per real run is not separately logged; the available anchors are the **dry-run ETAs** (printed before each real run) and the git commit timestamps.

| Phase | When | Days / wall-clock | Source |
|---|---|---|---|
| Days 1–5 (STEP-00→17) | 2026-12-25 → 2027-01-01 | 5 logical days | `progress/DAY-1.md` … `DAY-5.md` |
| STEP-17 real runs (dry-run ETA) | 2027-01-01 | select-full-vs-rag planned 74 req, RPM 15 → pacing ETA in `progress/STEP-17.md` | STEP-17 dry-run plan |
| STEP-21 (Day 7 docs/hardening) | 2027-01-01 | commits span 10:43–13:23 (≈2 h 40 m) | `git log` timestamps |

The dominant time cost was not compute but **measurement discipline** — re-runs and fixes (the E-series in [INCIDENTS](INCIDENTS.md)) to make each number defensible.

## 5 · What it would cost at scale (formulas only)

Parameterized by requests/day `R`, input tokens/turn `T_in`, output tokens/turn `T_out`, turns/task `n`, and the measured reductions. **No price is assumed** — every `price_*` is **TBD (V14)**.

**Baseline (full_catalog) daily input-token bill:**
```
input_tokens/day ≈ R × n × T_in(full_catalog)
```
With `T_in(full_catalog) ≈ 33,988` tokens/turn measured ([docs/18](18-MEASUREMENTS-LOG.md) third run).

**With per_task tool virtualization** — the measured per-turn reduction is **14.3×** ([docs/18](18-MEASUREMENTS-LOG.md); `T_in(per_task) ≈ 2,382`/turn):
```
input_tokens/day(per_task) ≈ input_tokens/day(full_catalog) / 14.3
billable_input_saving_fraction ≈ 1 − 1/14.3 ≈ 93.0%
```
So virtualization removes ~93% of the input-token bill *before any price is applied* — the saving is a token-count fact, independent of the (TBD) price.

**With provider prompt caching** on the repeated prefix (observed ≈93% cached on a repeat, [docs/18](18-MEASUREMENTS-LOG.md)):
```
billable_input(per turn) ≈ T_in × (1 − hit_ratio)
                         + T_in × hit_ratio × (price_cached / price_in)
```
with `hit_ratio ≈ 0.93` observed and `price_cached/price_in` = **TBD (V14)**. Caching compounds with virtualization but is **not yet confirmed on the gateway streaming path**, so it is a projection, not a claim.

**Dollar figure:** multiply the token counts above by the per-token prices once cited — **TBD (V14)**; no number is given here because none is cited.

## 6 · Resource guardrails used

- **Compose runs infra only, with memory limits** ([D21](06-DECISIONS.md)): Postgres 512 m, Redis 128 m, Jaeger 256 m; profiles `core` / `obs` so Jaeger is off unless traced. Go/Python run natively.
- **Ollama kept on the GPU:** context pinned to 4096 and GPU layer offload so the 3B backup fits 4 GB VRAM (~3.8 GB) instead of the default 131072-ctx 18 GB blow-up ([INCIDENTS](INCIDENTS.md) [D1]); keep-alive avoids reloads between turns ([E3]).
- **Concurrency 1–2** on real runs; **client-side pacing** against RPM/TPM/RPD windows ([D17]); **budget guard** aborts a plan over `FLUX_BENCH_MAX_REAL_REQUESTS` (default 60).
- **Load-test saturation guard:** `cmd/loadgen` aborts and flags `saturated` if the host can't keep the send schedule, so a CPU-pegged laptop never records a clean-looking number ([docs/18](18-MEASUREMENTS-LOG.md)).
- **No PyTorch:** fastembed ONNX CPU keeps the Python footprint at ~222 MB ([D21]).

---

**Bottom line.** The project cost **$0** in provider spend and runs on one laptop within ~1.4 GB of Docker images and ~0.9 GB of capped infra memory. The headline at-scale lever is a **measured 14.3× per-turn input-token reduction** (a count, not a priced claim); a dollar figure waits on a cited price (**TBD, V14**), and the cache projection waits on a streaming-path confirmation.
