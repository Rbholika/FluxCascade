# Claims Audit

Every public claim in the README, [`docs/RESUME.md`](docs/RESUME.md) (and its plain-text
copy [`docs/RESUME.txt`](docs/RESUME.txt), same bullets) and
[`docs/INTERVIEW-PREP.md`](docs/INTERVIEW-PREP.md) mapped to its evidence: a
[`docs/18-MEASUREMENTS-LOG.md`](docs/18-MEASUREMENTS-LOG.md) row, a commit, a test, or a
published result file. A claim with no evidence is not made (see the last section).
Commit SHAs and file names are in `code spans` so the number-checker treats them as
provenance, not result numbers.

## A. Measured claims (numbers traced to docs/18)

<!-- CHECK_NUMBERS:BEGIN -->
| Claim | Value | Evidence (docs/18 row → file · commit) |
|---|---|---|
| Hybrid retrieval is best of four modes | recall@5 0.683, MRR 0.538 | M1 hybrid row · `2026-12-30_retrieval-ablation_d10d584.jsonl` · `d10d584` |
| Unauthorized-tool visibility is zero | 0 (over 150×4 roles×5 modes) | M10 row · same file · `d10d584` |
| per_task selects better than full_catalog (directional) | F1 0.633 vs 0.211 | M2 third-run rows · `2027-01-01_select-full-vs-rag_786ac4b.jsonl` · `786ac4b` |
| Token reduction, per_task vs full_catalog | 14.3× per turn (17.7× per task) | M2 per_task third-run note · same file · `786ac4b` |
| Gemini completion, per_task vs full_catalog | 3/6 = 0.50 [0.19, 0.81] vs 1/6 = 0.17 [0.03, 0.56] | M6 Gemini rows · same file · `786ac4b` |
| Real turn latency (Groq) | p50/p95 515.8 / 1398.5 ms | M5 re-run row · `2027-01-01_real-free-tier_d5cf2cf.jsonl` · `d5cf2cf` |
| Gateway overhead over a zero-TTFT mock (real catalog) | p50 1.13 ms (passthrough) / 2.71 ms (per_task) at 25 rps | "Gateway overhead load test" table · docs/18 · `make loadgen` (E31-corrected rows) |
| Failover-tax cache component (cold−warm prompt-eval) | 1157.3 ms | M7 row · `2026-12-31_real-failover-tax_195df47.jsonl` (+ `.ollama.log`) · `195df47` |
| Failover-tax total-latency Δ (confounded, reported separately) | cold 3561.8 / warm 2109.5 ms | M7 row · same file · `195df47` |
| Gemini implicit cache on the streaming path | warm 94/95 cached, cold 0/103 | Part C row · `2027-01-01_ttft-trace_6cc76fe.jsonl` · `6cc76fe` |
| Gap-aware hedging cuts a 10% synthetic tail | 4.00% → 0.00% (Holm p=2.7e-12) | D28.1 Run 3 row · `2027-01-02_hedge-run3_8b142c5.jsonl` · `8b142c5` |
<!-- CHECK_NUMBERS:END -->

## B. Mechanism / qualitative claims (traced to code + tests)

| Claim | Evidence |
|---|---|
| Failover only before the first forwarded byte | `internal/router/router.go`; D11; router tests |
| Own circuit breaker, testable transitions | `internal/breaker/breaker.go` + `clock.go`; D23 |
| Canonical↔wire transpiler covers text/tool-calls/results/schemas/system | `internal/transpile/{openai,anthropic}/`; D14 |
| History-stateless gateway; Redis = working set only | `internal/session/redis.go`; D22, D24 |
| Bounded deref loop (max 2 hops) | `internal/deref/loop.go`; D12 |
| RBAC predicate in every CTE (not a post-filter) | `retrieval-py/retrieval/retrieve.py`, `sql/`; D13, D25 |
| No LLM-as-judge for primary metrics; deterministic scoring | `evals/fluxbench/agent/loop.py` (`_prf`, `_check`); D20 |
| Numbers trace to result files + docs/18; build fails otherwise | `scripts/check_numbers.py`; D8 |
| Reproducible runs (provenance, dirty-tree guard, seeded) | `evals/fluxbench/results.py`; docs/18 determinism note |
| Gemini thought-signature echoed through gateway + agent | `transpile/openai` + `evals/tests/test_agent.py::test_agent_echoes_extra_content_on_followup`; commits `d5cf2cf`, `176e97d` |
| 4xx no longer masked as 503 | `httpapi/chat_openai_test.go::TestChatUpstream4xxReachesClientAsThat4xx`; commit `2c53068` |
| All-429 returns 429 + Retry-After (not 503) | `router/router_test.go::TestAllAttempts429SurfacesRateLimit`; commit `d2ff746` |
| Circular oracle fixed by a hard grounding gate | `evals/fluxbench/taskgen.py` (`grounding_errors`); `evals/tests/test_taskgen.py`; E45 |
| D29 runner refuses unless frozen + committed; runtime budget guard; ABBA | `evals/fluxbench/d29.py`; `evals/tests/test_d29.py`; D29 |
| D29 verdict: exact Wilcoxon + McNemar + Holm | `evals/fluxbench/stats.py`; `scripts/d29_verdict.py`; `evals/tests/test_d29.py` |

## C. D29 claims — explicitly unmeasured

| Claim | Status |
|---|---|
| per_task improves selection F1 at N=24 (paired Wilcoxon) | **pending D29** — runner/verdict built (`d29.py`), scored run not yet performed |
| per_task improves completion at N=24 (exact McNemar) | **pending D29** |

These appear in RESUME/INTERVIEW-PREP only as templates marked "pending D29"; no value is
asserted.

## D. Claims removed / not made for lack of evidence
- **No cross-gateway comparison.** FluxCascade is not benchmarked against LiteLLM /
  OpenRouter / Portkey; the README makes no feature or performance claim about them.
- **No cost/price figures.** List prices are `TBD` until cited prices are pasted (D8);
  every cost column reads `TBD`, not a guess.
- **No scaled-significance claim** for per_task vs full_catalog — the N=6 result is labelled
  directional (overlapping Wilson intervals), never significant (E21).
- **No causal claim** for the Groq 1/6→2/6 completion change across runs — attributable to
  sampling variance and/or an `answer_variants` match, not distinguishable from the stored
  rows.
