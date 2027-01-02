# 18 · Measurements log

Only measured values go here. One row per published number. The README and resume may cite only this table. Methodology incidents behind these numbers (warm-cache control, pacing, exclusions, the chars/4 over-count) are cross-referenced by ID in [`INCIDENTS.md`](INCIDENTS.md) §E.

| Date | Metric | Value | N | Mock/real (provider, model) | Scenario | Result file | Commit | Notes |
|---|---|---|---|---|---|---|---|---|
| 2026-12-30 | M1 recall@5 — fts_and | 0.013 | 150 | local (no LLM) | retrieval-ablation | `evals/results/published/2026-12-30_retrieval-ablation_d10d584.jsonl` | d10d584 | synthetic; equiv-aware 0.013; MRR 0.013. websearch AND-semantics → weak NL baseline |
| 2026-12-30 | M1 recall@5 — fts_or | 0.527 | 150 | local (no LLM) | retrieval-ablation | same file | d10d584 | synthetic; equiv-aware 0.540; MRR 0.417. OR over query terms (stopwords removed) — fair lexical baseline |
| 2026-12-30 | M1 recall@5 — bm25 | 0.587 | 150 | local (no LLM) | retrieval-ablation | same file | d10d584 | synthetic; equiv-aware 0.603; MRR 0.483 |
| 2026-12-30 | M1 recall@5 — vector | 0.600 | 150 | local (no LLM) | retrieval-ablation | same file | d10d584 | synthetic; equiv-aware 0.617; MRR 0.441 |
| 2026-12-30 | M1 recall@5 — hybrid (RRF k=60) | 0.683 | 150 | local (no LLM) | retrieval-ablation | same file | d10d584 | synthetic; equiv-aware 0.703; MRR 0.538 — best mode |
| 2026-12-30 | M5a retrieval latency total p50/p95 — hybrid | 41.8 / 52.6 ms | 150 | local (no LLM) | retrieval-ablation | same file | d10d584 | synthetic; per-request connect included; bm25 27/31, fts_or 25/29, vector 35/46, fts_and 23/30 ms |
| 2026-12-30 | M10 unauthorized-tool visibility | 0 | 150×4 roles×5 modes | local (no LLM) | retrieval-ablation | same file | d10d584 | synthetic; RBAC predicate in every CTE; must be 0 |
| 2026-12-31 | M2 tool-selection F1 — full_catalog (first run) | 0.167 | 6 | real (gemini, gemini-3.5-flash-lite) | select-full-vs-rag | `evals/results/published/2026-12-31_select-full-vs-rag_195df47.jsonl` | 195df47 | synthetic 6-task; exact-match 1/6 = 0.17 [0.03, 0.56 Wilson]; 186–248 tool schemas sent, 5.3k–42k input tok; 0 excluded |
| 2026-12-31 | M2 tool-selection F1 — per_task (RAG), first run / pre-registered | 0.467 | 6 | real (gemini, gemini-3.5-flash-lite) | select-full-vs-rag | same file | 195df47 | synthetic 6-task; exact-match 2/6 = 0.33 [0.10, 0.70 Wilson]; 9 tool schemas sent, ~1.3k input tok. **No ratio claimed** — full_catalog/per_task CIs overlap (directional). Token reduction ~21× = mean(full 32177)/mean(per_task 1534, revised N=5); 25× if the 0-token row kept |
| 2026-12-31 | M2 tool-selection F1 — per_task (RAG), first run / revised after run | 0.560 | 5 | real (gemini, gemini-3.5-flash-lite) | select-full-vs-rag | same file | 195df47 | synthetic; reason: excludes 1 pipeline-error row (`post_deploy_note`, empty/malformed body, in=0/out=0 — no usable model turn, not a retrieval miss). exact-match 2/5 = 0.40 [0.12, 0.77 Wilson]. Caveat: all 12 select rows errored (11× 503 gemini:rejected on the follow-up turn); F1 is a valid turn-1 selection snapshot |
| 2026-12-31 | M6 task completion — per_task, first run / pre-registered | 0.17 | 6 | real (groq, openai/gpt-oss-20b) | real-free-tier | `evals/results/published/2026-12-31_real-free-tier_195df47.jsonl` | 195df47 | synthetic 6-task; 1/6 [0.03, 0.56 Wilson]; 0 rate_limited / truncated / ctx_risk; no row errored; selection often right (3/6 F1=1.0) but the 20B model rarely finishes; find_pr_for_file hit the 1024 cap (single turn) — kept here |
| 2026-12-31 | M6 task completion — per_task, first run / revised after run | 0.20 | 5 | real (groq, openai/gpt-oss-20b) | real-free-tier | same file | 195df47 | synthetic; 1/5 [0.04, 0.62 Wilson]; reason: excludes 1 cap-truncated row (`find_pr_for_file`, 1 turn, out=1024=Groq max_tokens, no finish_reason=length — detector gap, a cap/harness artifact not a model miss). No mock-arg-strictness failures; two misses were strict answer_contains (equiv list added, affects next run only) |
| 2026-12-31 | M5 turn latency p50/p95 — real-free-tier | 651.7 / 1513.4 ms | 19 turns | real (groq, openai/gpt-oss-20b) | real-free-tier | same file | 195df47 | synthetic 6-task; client RPM+TPM paced (pacing wait excluded from per-turn ms) |
| 2026-12-31 | M7 failover-tax cache component (cold−warm prompt-eval) | 1157.3 ms | 6 tasks/state | real (groq→ollama, llama3.2:3b) | real-failover-tax | `evals/results/published/2026-12-31_real-failover-tax_195df47.jsonl` (+ `.ollama.log`) | 195df47 | synthetic 6-task; Ollama prompt-cache rebuild cost from the server log: cold prompt-eval ≈1329 ms vs warm ≈172 ms; warm-up request total 7016.9 ms (one unrelated request, includes ~4.5 s model load — log: `llama-server started in 4.53 seconds`) measured once and excluded; cold reused ≤28 prefix tok, warm reused the whole prefix; temp 0.8 |
| 2026-12-31 | M7 failover-tax total-latency Δ cold / warm | 3561.8 / 2109.5 ms | 6 tasks/state | real (groq→ollama, llama3.2:3b) | real-failover-tax | same file | 195df47 | synthetic 6-task; whole-request Δ vs the Groq baseline turn, confounded by output length at temp 0.8 (hence the prompt-eval component above); Δ input tokens +268; D27 — cold and warm recorded separately, never blended |
| 2027-01-01 | M2 tool-selection F1 — full_catalog (re-run) | 0.167 | 6 | real (gemini, gemini-3.5-flash-lite) | select-full-vs-rag | `evals/results/published/2027-01-01_select-full-vs-rag_d5cf2cf.jsonl` | d5cf2cf | synthetic 6-task; exact-match 1/6 = 0.17 [0.03, 0.56 Wilson]; same central value as the first run |
| 2027-01-01 | M2 tool-selection F1 — per_task (RAG) (re-run) | 0.467 | 6 | real (gemini, gemini-3.5-flash-lite) | select-full-vs-rag | same file | d5cf2cf | synthetic 6-task; exact-match 2/6 = 0.33 [0.10, 0.70 Wilson]; token reduction ~21× (mean full 32177 / per_task 1523). No pre-registered/revised split this run: every row had a real model turn and none hit the cap, so no exclusions. **All 12 follow-up turns now fail with the real Gemini `400 "Function call is missing a thought_signature"`** (not `503 gemini:rejected`) — the 4xx-surfacing fix works; F1 is still a valid turn-1 snapshot; no task completed on Gemini (agent-side signature echo still pending) |
| 2027-01-01 | M6 task completion — per_task (re-run) | 0.33 | 6 | real (groq, openai/gpt-oss-20b) | real-free-tier | `evals/results/published/2027-01-01_real-free-tier_d5cf2cf.jsonl` | d5cf2cf | synthetic 6-task; 2/6 [0.10, 0.70 Wilson] (check_commit + offload_logs completed); 0 excluded (find_pr_for_file out=960 < 1024, so no cap-truncation this run; no pipeline error). Up from 1/6 first run — attributable to sampling variance and/or an `answer_variants` match (rule (c), p95 ↔ "95th percentile", was active this run but not in the 195df47 first run); the two are **not distinguishable** from the stored rows (these d5cf2cf rows predate the `final_answer` field), so no causal claim |
| 2027-01-01 | M5 turn latency p50/p95 — real-free-tier (re-run) | 515.8 / 1398.5 ms | 18 turns | real (groq, openai/gpt-oss-20b) | real-free-tier | same file | d5cf2cf | synthetic 6-task; client RPM+TPM paced (pacing wait excluded) |
| 2027-01-01 | M2 tool-selection F1 — full_catalog (third run, first FULL-run M2) | 0.211 | 6 | real (gemini, gemini-3.5-flash-lite) | select-full-vs-rag | `evals/results/published/2027-01-01_select-full-vs-rag_786ac4b.jsonl` | 786ac4b | synthetic 6-task; **first full-run M2** — F1 over all tools called across all turns (runs 1–2 were turn-1 snapshots; don't trend 1→2→3). exact-match 1/6 = 0.17 [0.03, 0.56 Wilson]; mean input 147280 (33988/turn). Includes the 429 row as a miss (pre-registered). Revised excludes 1 `rate_limited` row (`post_deploy_note`; reason: "429 surfaced as 503 because the select scenario has no backup") → mean F1 0.253, exact 1/5 = 0.20 [0.04, 0.62] |
| 2027-01-01 | M2 tool-selection F1 — per_task (RAG) (third run) | 0.633 | 6 | real (gemini, gemini-3.5-flash-lite) | select-full-vs-rag | same file | 786ac4b | synthetic 6-task; exact-match 3/6 = 0.50 [0.19, 0.81 Wilson]; mean input 8336 (2382/turn). **No ratio claimed** — full/per_task Wilson CIs overlap (directional). Token reduction **17.7×** per-task (147280/8336) and **14.3×** per-turn (33988/2382), both from the file |
| 2027-01-01 | M6 task completion — Gemini full_catalog (third run, first Gemini M6) | 0.17 | 6 | real (gemini, gemini-3.5-flash-lite) | select-full-vs-rag | same file | 786ac4b | synthetic 6-task; 1/6 [0.03, 0.56 Wilson] (`summarize_incident`). First time Gemini completion is measurable — **signature chain works end to end, zero `thought_signature` 400s in the file**. Pre-registered counts the 429 row as a miss; revised excludes it (rate_limited) → 1/5 [0.04, 0.62] |
| 2027-01-01 | M6 task completion — Gemini per_task (third run, first Gemini M6) | 0.50 | 6 | real (gemini, gemini-3.5-flash-lite) | select-full-vs-rag | same file | 786ac4b | synthetic 6-task; 3/6 [0.19, 0.81 Wilson] (`check_commit`, `offload_logs`, `summarize_incident`); 0 excluded. Mirrors the Groq M6 story on a second real model (directional at N=6) |
| 2027-01-01 | D28 hedge TTFT p50/p95/p99 — off vs default, 3% **synthetic** tail | off 19.0 / 30.2 / 413.4 · default 18.5 / 29.8 / 31.4 ms | 1000/arm | mock (chaos synthetic tail+jitter) | hedge-confirmatory run 1 | `evals/results/published/2027-01-01_hedge-confirmatory_3e6b713.jsonl` | 3e6b713 | synthetic tail, not a real provider; hedged 3.1%; **mechanical verdict REJECT** — p99 point drop ~92% but bootstrap-95%-CI-lower ≤ 0 at n=1000 (bimodal p99 on the mass boundary, [E34](INCIDENTS.md)). Validates the mechanism, not D28's warm⇒no-tail assumption |
| 2027-01-01 | D28 hedge TTFT p50/p95/p99 — off vs default, 10% **synthetic** tail | off 19.3 / 407.2 / 424.8 · default 19.2 / 406.4 / 418.7 ms | 1000/arm | mock (chaos synthetic tail+jitter) | hedge-confirmatory run 1 | same file | 3e6b713 | synthetic tail; hedged 2.1%; **mechanical verdict REJECT** — p99 unchanged (percentile delay sits in the tail; "p95 can't help past a ~5% tail"). No p95 collapse (E34 fixed: cancelled losers fed back as censored lower bounds). **default & skipwarm at this 10% tail are possibly confounded ([E37](INCIDENTS.md))** — warmth state was shared with the 3% batch <5 min earlier, so these cold requests were likely keyed warm and the estimator-driven delay starved (skipwarm fired 0, the tell). `off` and the estimator-independent `static` arm are unaffected. The "p95 can't help at a 10% tail" reading is **independently confirmed on clean (flushed) state** (exploratory grid: p95 exceedance 5.1%→5.1%, delay ≈414 ms in the slow mode), pending a pre-registered Run 3 |
| 2027-01-01 | D28 hedge run-2 tail-exceedance P(TTFT>100ms) — off vs default, 3% **synthetic** tail | off 1.1% → default 0.0% | 1000/arm | mock (chaos synthetic tail+jitter) | hedge-run2-exceedance | `evals/results/published/2027-01-01_hedge-run2-exceedance_e8e6180.jsonl` | e8e6180 | pre-registered proportion metric (Wilson 95% CI), stable where the run-1 bootstrap-p99 CI was not. off exceedance 1.1% [0.6,2.0] → default 0.0% [0.0,0.4]; **ACCEPT** (≤½off, non-overlapping; p50 −2.0%, extra-req 2.7%≤5%, waste PROXY 2.7%). skipwarm/static also ACCEPT. Validates the mechanism, not D28's warm⇒no-tail assumption |
| 2027-01-01 | D28 hedge run-2 tail-exceedance P(TTFT>100ms) — off vs default, 10% **synthetic** tail | off 4.0% vs default 3.0% | 1000/arm | mock (chaos synthetic tail+jitter) | hedge-run2-exceedance | same file | e8e6180 | off 4.0% [3.0,5.4] vs default 3.0% [2.1,4.3]; **REJECT** (not ≤½off, CIs overlap — percentile delay sits in the tail). Secondary: the fixed-delay `static` arm DID halve it (0.9% [0.5,1.7], ACCEPT), a post-hoc note, not the default. Prediction (helps at 3%, not at 10% for the default) **hit**. Does **not** overturn run 1 (REJECT stands); hedging still ships OFF. **The `default` (percentile) & `skipwarm` arms here are possibly confounded ([E37](INCIDENTS.md))** — cold prefixes were warm in Redis from the 3% batch <5 min earlier, starving the cold estimator (skipwarm fired 0). This does not change the REJECT (which still holds on clean state). `static` (estimator-independent) and `off` are unaffected, so the `static` halving and the "default can't help at 10%" reading are **not** confounded; the latter is confirmed on clean (flushed) state |
| 2027-01-02 | D28.1 Run 3 (confirmatory, pre-registered `8b142c5`) tail-exceedance P(TTFT>100ms) — off vs p95 vs gap, 3% **synthetic** tail | off 0.90% · p95 0.00% · gap 0.00% | 1000/arm | mock (chaos synthetic tail+jitter, seed 90125, Redis flushed + gateway restarted per cell) | hedge-run3 | `evals/results/published/2027-01-02_hedge-run3_8b142c5.jsonl` | 8b142c5 | seed 90125 (unseen — not 1/2/42/777); off 0.90% [0.47,1.70] → gap 0.00% [0.00,0.38] (paired b/c 9/0, exact 1-sided McNemar p=0.00195, Holm 0.00391); p95 also 0.00%. **H2 PASS** (gap ≤ ½off, Holm p<0.05), **H3 PASS** (gap 0.00% ≤ p95 0.00% + 0.5pp). Side constraints ok (p50 −1.1%, extra-req 1.9%≤10%, waste PROXY 1.9%, errors 0). Validates the mechanism on a synthetic tail, not D28's warm⇒no-tail assumption |
| 2027-01-02 | D28.1 Run 3 (confirmatory, pre-registered `8b142c5`) tail-exceedance P(TTFT>100ms) — off vs p95 vs gap, 10% **synthetic** tail | off 4.00% · p95 4.00% · gap 0.00% | 1000/arm | mock (chaos synthetic tail+jitter, seed 90125, Redis flushed + gateway restarted per cell) | hedge-run3 | same file | 8b142c5 | the decisive cell: off 4.00% [2.95,5.40] → gap 0.00% [0.00,0.38] (paired b/c 40/0, exact 1-sided McNemar p=9.1e-13, Holm 2.7e-12) — **H1 PASS** (gap ≤ ½off, Holm p<0.05). p95 stays 4.00% [2.95,5.40] (net +0.00pp, the percentile delay sits in the tail) — prediction hit. Side constraints ok (p50 −2.0%, extra-req 4.3%≤10%, waste PROXY 4.3%, errors 0). On a flushed, guarded run this confirms both the exploratory reading and that **only the gap rule cuts a 10% tail** |
| 2027-01-01 | Part C — Gemini implicit prompt cache **CONFIRMED on the gateway streaming path** (`cached_input_tokens` via `stream_options.include_usage`) | warm **94/95** cached = 98.9% [94.3, 99.8]; cold **0/103** = 0.0% [0.0, 3.6] | 200 (n≈100/class) | real Gemini `gemini-3.5-flash-lite`, 2048-token prefix, **synthetic** prompts | ttft-trace | `evals/results/published/2027-01-01_ttft-trace_6cc76fe.jsonl` | 6cc76fe | a repeated (warm) 2048-token prefix caches over the OpenAI-compat **streaming** endpoint; the single uncached warm row is the first warm request (it populated the cache). Closes the "streaming-path confirmation pending" finding ([C8](INCIDENTS.md)/Findings). Wilson 95% CIs |
| 2027-01-01 | Part C — real **TTFT distribution** cold vs warm, client-observed **through the gateway** (incl. ~1–3 ms overhead) | cold p50 **1012** / p95 **2163** / p99 **3352** ms; warm p50 **979** / p95 **1458** / p99 **1943** ms | n cold 103 / warm 95 | real Gemini `gemini-3.5-flash-lite`, **synthetic** prompts | ttft-trace | same file | 6cc76fe | **one ~13-min window, one day (2027-01-01), n≈100/class** — not a time-of-day distribution. Bootstrap 95% CIs (B=10000): cold p50 [960, 1154], p95 [1833, 2765]; warm p50 [967, 1007], p95 [1235, 1718]. Cold-vs-warm: **Mann–Whitney U p=0.41** (medians ≈ equal: cold 1012 vs warm 979 ms), **two-sample KS p=0.0017** (distributions differ — the warm **tail** is lighter, not absent). Gap probe best ratio **cold 1.22 / warm 1.25** (< 3.0) → **unimodal, right-skewed** both classes. Min-TTFT oddity: warm min **866** ms > cold min **592** ms (reported, unexplained). **p99 is indicative only**: at n≈100 the p99 sits on the top one or two order statistics, so its bootstrap-95% CI upper bound is pinned at the observed max (cold CI-hi = 3481 = max, warm CI-hi = 2395 = max) — not a stable tail estimate; the p50/p95 CIs above are the load-bearing figures |

Cited result files live in `evals/results/published/` (tracked in git); scratch runs under `evals/results/*.jsonl` stay ignored. The eval refuses to run on a dirty tree unless `--allow-dirty` is passed (which stamps the rows and filename `dirty`), so a published file's `git_sha` names the exact committed, clean code that produced it; the `Commit` column is that commit. Determinism: on a fixed seeded DB two consecutive runs produce byte-equal row files (750 rows). `fts_and`, `fts_or` and `vector` recall@5 are stable across re-seeds; `bm25` recall@5 varied 0.580–0.587 and hybrid likewise, due to ParadeDB re-scoring on index rebuild. Observed hybrid across re-seeds: recall@5 **0.683–0.693** (equiv 0.703–0.713), MRR 0.538–0.557 — the low end came from back-to-back fresh TRUNCATE+re-seed rebuilds (0.683 / 0.703 / 0.538) and the high end from re-seeds via a full container rebuild (a different index-build path); the published row (d10d584) is recall@5 0.683 / MRR 0.538 and a STEP-17 re-run measured 0.693 / 0.545 (both computed from the result files). Tie-breaks are `score DESC, name ASC` in every CTE and `-rrf, name` in fusion — see STEP-08 notes.

**STEP-17 real-provider runs (2026-12-31, commit `195df47`, clean tree).** Three real-upstream scenarios ran after the human "run" gate: `select-full-vs-rag` (Gemini `gemini-3.5-flash-lite`, the M2 scored model — distinct from the query generator `gemini-3.8-flash`, so the M2 bias guard holds), `real-free-tier` (Groq `openai/gpt-oss-20b`, Ollama `llama3.2:3b` as the natural-failover backup), and `real-failover-tax` (Groq→Ollama, chaos-forced 429). All data is synthetic (N=6 tasks). Rates carry a 95% Wilson interval; at N=6 the intervals are wide and every number must be read with its N. The M7 cache component is the cold−warm **prompt-eval** time read from the Ollama server log (`2026-12-31_real-failover-tax_195df47.ollama.log`), paired to the rows in order by `evals/fluxbench/ollama_log.py`, which asserts a cold request reused ≤32 prefix tokens and a warm request reused the whole prefix (it fails loudly otherwise). The whole-request latency Δ is kept separately and labelled, because at Ollama sampling temp 0.8 it is confounded by output length. The retrieval service serving all three runs was unchanged from `195df47` (`git diff <session-start sha> 195df47 -- retrieval-py/` is empty; retrieval-py last changed at `68f6705`). The Ollama log is the user's original capture (names redacted USER / user@host; no timing/token line changed). **Scoring:** the rows above show both the **pre-registered** scoring and a **revised-after-run** scoring (labeled, with the reason); the revision excludes only a transport cut (empty/malformed body, rule a) and a single-turn output that hit the provider `max_tokens` cap (rule b), and adds an `answer_contains` formatting-variant equivalence (rule c) that affects only future runs — no LLM judge (D20). **Gemini caveat:** every `select-full-vs-rag` follow-up turn returned `503 gemini:rejected`, so M2 F1 is a valid turn-1 selection snapshot but no task completed on Gemini (tracked for a fix). See `docs/progress/STEP-17.md` §Scoring, `docs/RESULTS-ANALYSIS.md` for the narrative and `evals/analyze.py` for the tables.

**STEP-17 re-run (2027-01-01, commit `d5cf2cf`).** `select-full-vs-rag` and `real-free-tier` were re-run after the 4xx-surfacing fix and the gateway thought-signature passthrough landed (`real-failover-tax` was not re-run, so its M7 rows stay at `195df47`, the first run). The re-run is the latest published file per scenario, so `analyze.py`'s tables now show it; the first-run files stay published as the first run. Two findings from the files: (1) **the 4xx fix is confirmed in production** — every `select` follow-up turn now returns the real Gemini `400 "Function call is missing a thought_signature in functionCall parts … Please refer to https://aistudio.google.com/docs/thought-signatures"` instead of `503 gemini:rejected`, and the per-condition gateway log (`evals/results/logs/`, gitignored) recorded `route failed … rejected_status:400` (status only, no body); (2) **the follow-up still fails end-to-end** because the reference agent rebuilds the assistant message from its parsed `ChatResult` and drops `extra_content` — the gateway passthrough (golden + mock tests green) is not yet exercised, so Gemini completion is still 0. M2 central values are unchanged (full_catalog 0.167, per_task 0.467); M6 rose to 2/6 vs 1/6 — sampling variance and/or an `answer_variants` match (rule (c) active this run, not in the first run), not distinguishable from the stored rows. No pre-registered/revised split was needed this run: no empty-body and no cap-truncation. Remaining: carry `extra_content` through the reference agent client, then re-run for a true Gemini multi-turn completion.

**STEP-17 third run (2027-01-01, commit `786ac4b`, clean tree).** `select-full-vs-rag` was re-run after the agent-side `extra_content` fix (the reference agent now echoes Gemini's thought signature); `real-free-tier` / `real-failover-tax` were not re-run (M6/Groq + M7 stay at their earlier runs). Retrieval was served by an already-running process; `git diff 68f6705 786ac4b -- retrieval-py/ sql/` is empty, so retrieval-py is unchanged and behaviorally identical. Findings from the file: (1) **the signature chain works end to end** — zero `thought_signature` 400s; every follow-up turn succeeded and Gemini ran tasks to completion for the first time (full_catalog 1/6, per_task 3/6). (2) This is the **first full-run M2** (F1 over the whole trajectory); runs 1–2 were turn-1 snapshots, so the three runs are not one trend. (3) One row errored: `full_catalog/post_deploy_note` hit `503 all_providers_failed: gemini:429` on turn 2 — a rate limit with no backup in the select scenario, not a model miss; reported **both** pre-registered (counted as a failure) and revised (excluded as `rate_limited`). A gateway fix now returns **429 + Retry-After** instead of 503 for an all-429 failure, so the client flags `rate_limited` and a future run excludes such a row automatically. (4) **Pacing check:** the captured gateway log shows exactly one 429 (no Retry-After / pacer estimate recorded — the pacer is client-side). The static per-turn pacer estimate (`est_prompt_tokens(strategy)+80`) ignores growing history; it under-estimates **per_task** multi-turn (e.g. `offload_logs` 7299/turn actual vs 1416 est, ~5×) but per_task's tiny absolute size (≤7.3k/turn vs 250k TPM) keeps it safe, and it is **not** low for full_catalog (est 43179 ≥ actual mean 33988), so the 429 is rolling-window/RPM burstiness, not a prompt under-estimate. See `docs/RESULTS-ANALYSIS.md` §"Third run" and `docs/progress/STEP-17.md`.

## Environment facts (measured, not results)
| Date | Fact | Value | How measured |
|---|---|---|---|
| 2026-12-25 | Python env size (fastembed + FastAPI + psycopg, no PyTorch) | 222 MB | `du -sh` on a fresh venv (mentor workspace, Linux) |
| 2026-12-30 | Retrieval service RSS after loading bge-small-en-v1.5 (ONNX, CPU) | 222.4 MiB | `psutil` at startup, logged by `retrieval.app` (Windows, native) |
| 2026-12-30 | Catalog embedding time (258 tools, bge-small-en-v1.5, batch 64) | 3.6–3.7 s | `make seed` self-timer (local, CPU; excludes one-time model load) |
| 2026-12-30 | full_catalog prompt size (258 tool schemas, OpenAI tools[].function) | ~42,426 estimated tokens | chars/4 (project stand-in, mock/profile.go) over compact-JSON tool objects from evals/data/{mcp_real,distractors}; 258 tools, ~164 tok/tool |
| 2026-12-30 | per_task k=8 prompt size (8 tool schemas) | ~1,316 estimated tokens | chars/4 over 8× average tool object; vs Groq TPM 8000 → fits (full_catalog does not) |

## Gateway overhead load test (local mock, laptop)

The gateway's **added latency** over a zero-TTFT mock upstream, from the stdlib Go load
generator `gateway-go/cmd/loadgen` (`make loadgen ARGS='-rps <r> -dur 60s -strategy <s>'`).
It drives the *same* chat request at a fixed rate against the mock directly and against
the gateway, and reports the p50/p95/p99 **difference** (gateway − mock direct) = pure
gateway overhead. Mock only, $0. The run **aborts / is flagged SATURATED** (and exits
non-zero) if the host can't keep the send schedule (send-lag p99 over one interval) or
hits the in-flight cap, so a CPU-pegged laptop is never recorded as a clean number.
`passthrough` uses the `full_catalog` strategy (no retrieval, no Redis) — it forwards
the client's tools filtered by the caller's role; `per_task` opens one task (one-time
selection excluded) and reuses the frozen set from Redis per turn. loadgen draws its
request's tools from the **real catalog** (visible to the key's role), so `full_catalog`
keeps them and passthrough truly forwards N (`-synthetic-tools` restores the old
non-catalog behaviour). Values below are p50/p95/p99 ms of the gateway−mock difference,
measured 2027-01-01 on the machine in the last column. This table is append-only; a row
superseded by a later method fix is kept and marked, not overwritten.

| Date | Metric (added latency = gateway − mock-direct) | p50 | p95 | p99 | rps | N | Label | Machine |
|---|---|---|---|---|---|---|---|---|
| 2027-01-01 | gateway overhead — passthrough ⚠︎ superseded (E31: harness sent non-catalog tools → forwarded 1, not 40) | 0.81 | 1.23 | 1.33 | 25 | 1500 | local mock, laptop | windows/amd64, 16 CPU, go1.26.4 |
| 2027-01-01 | gateway overhead — passthrough ⚠︎ superseded (E31) | 0.77 | 1.10 | 1.35 | 50 | 3000 | local mock, laptop | windows/amd64, 16 CPU, go1.26.4 |
| 2027-01-01 | gateway overhead — per_task ⚠︎ superseded (E31: paired baseline invalid) | 2.72 | 3.50 | 3.95 | 25 | 1500 | local mock, laptop | windows/amd64, 16 CPU, go1.26.4 |
| 2027-01-01 | gateway overhead — per_task ⚠︎ superseded (E31) | 2.62 | 3.09 | 3.64 | 50 | 3000 | local mock, laptop | windows/amd64, 16 CPU, go1.26.4 |
| 2027-01-01 | gateway overhead — passthrough (real catalog, 41 tools forwarded) | 1.13 | 1.62 | 1.71 | 25 | 1500 | local mock, laptop | windows/amd64, 16 CPU, go1.26.4 |
| 2027-01-01 | gateway overhead — passthrough (real catalog, 41 tools) | 1.14 | 1.69 | 1.79 | 50 | 3000 | local mock, laptop | windows/amd64, 16 CPU, go1.26.4 |
| 2027-01-01 | gateway overhead — per_task (real catalog, 9 tools forwarded) | 2.71 | 3.50 | 3.94 | 25 | 1500 | local mock, laptop | windows/amd64, 16 CPU, go1.26.4 |
| 2027-01-01 | gateway overhead — per_task (real catalog, 9 tools) | 2.68 | 3.43 | 3.89 | 50 | 3000 | local mock, laptop | windows/amd64, 16 CPU, go1.26.4 |

(Real-catalog runs: mock-direct baseline p50 ≈ 0.5 ms; gateway absolute p50 ≈ 1.6 ms
passthrough / 3.2 ms per_task; all four **0 errors, not saturated**; `tools_sent` from
`X-Flux-Tools-Sent` = 41 passthrough / 9 per_task, confirming RBAC now keeps the set.)

per_task's extra ~1.6 ms over passthrough (2.71−1.13 at 25 rps; 2.68−1.14 at 50 rps) is
**the Redis `GetTaskTools` lookup** — now measured, not inferred (resolves
[INCIDENTS](INCIDENTS.md) E28). Start the gateway with `FLUX_DEBUG_TIMING=1` and run
`make loadgen ARGS='… -timings'`: the gateway then echoes per-component `prepare()`
timings as `X-Flux-T-*-Ms` headers (gated by both that config and the request's
`X-Flux-Debug-Timing: 1`, so production never leaks internals) and loadgen reports their
p50/p95/p99. Server-side p50 (ms), real-catalog runs:

| strategy | rps | tools_sent | store_get (Redis) | sel total | compile (p50 / p95) | prepare() total | added (gw−mock) p50 |
|---|---|---|---|---|---|---|---|
| passthrough | 25 | 41 | 0.000 | 0.000 | 0.363 / 0.778 | 0.514 | 1.13 |
| passthrough | 50 | 41 | 0.000 | 0.000 | 0.449 / 0.790 | 0.515 | 1.14 |
| per_task | 25 | 9 | 1.685 | 1.690 | 0.000 / 0.681 | 1.819 | 2.71 |
| per_task | 50 | 9 | 1.713 | 1.719 | 0.000 / 0.770 | 1.858 | 2.68 |

The split is clean, and with real tools the two strategies now trade the *same* work:
- **passthrough** does no Redis (`store_get` = 0); its `prepare()` is dominated by
  **compiling 40 real schemas** — `compile` p50 0.36–0.45 ms, `prepare()` p50 ≈ 0.51 ms.
- **per_task** does the **Redis `GetTaskTools` round-trip** — `store_get` p50 1.69–1.71
  ms ≈ all of `sel` — and then compiles only the 9 reused tools.

So the ~1.6 ms gap is the Redis loopback hop (Windows loopback TCP; a unix socket or
pipelining would cut it), *partly offset* because per_task compiles 9 tools instead of
41. The "shrink" (policy role re-check + stable sort) is `sel − store_get` ≈
0.005–0.006 ms — **negligible**, and it actually *reduces* downstream compile. So the old
"Redis lookup **+ shrink**" attribution was wrong twice: the shrink costs ~nothing and
even saves compile time; the cost is purely the Redis hop. The rest of each strategy's
added latency (~0.6 ms passthrough, ~0.9 ms per_task) is the common gateway path outside
`prepare()` (request decode of the client's 40 tools, router, deref-loop wrap, response
encode, HTTP) — similar in magnitude for both.

**Why per_task `compile` p50 reads 0.000 ms** (investigated, not guessed). It is **not a
cache**: `compiler.Compile` has no memoization — it re-clones the request, canonicalizes
every tool schema and re-hashes the prefix on every call (`internal/compiler/compile.go`).
It is **not free work** either: `BenchmarkCompile` (`internal/compiler/compile_bench_test.go`)
measures the real cost at **~0.087 ms for 9 tools** and **~0.41 ms for 40** on this host.
The reading is a **per-call timer-resolution artifact**: a single `time.Since` around the
benchmarked 0.087 ms compile returns `0s` on this Windows box, so the 9-tool compile (per_task)
falls below the handler's effective per-call wall-clock floor and reports 0.000 at p50; the
40-tool compile (passthrough) is larger and registers (p50 0.36–0.45 ms). So read per_task
`compile` p50 as "below timer resolution (true cost ~0.09 ms, benchmarked)", not a true zero.
What is **not determined**: the exact per-call floor and why the longer `store_get` intervals
(0.5–2.7 ms) still resolve into many distinct values while a sub-0.1 ms compile does not — the
handler numbers are wall-clock-resolution-bound at the sub-0.1 ms scale, so the benchmark, not
the header, is the source of truth for compile cost. `store_get` itself is unaffected: its
values (0.5–2.7 ms) sit well above that scale and are real. Overhead is flat 25→50 req/s (no
queueing at these rates on this laptop). Mock only, so upstream TTFT is ~0 by
construction; this isolates gateway work, not provider time.

## Gemini implicit prompt caching (OpenAI-compat, observed)

Manual probe (`evals/scripts/gemini_multiturn_repro.py --cache-probe`, 2027-01-01): the
SAME **~160,000-char** prompt (our chars/4 estimator → ~40,000 est tokens) sent twice to
Gemini's OpenAI-compat endpoint, `gemini-3.5-flash-lite`, `temperature=0`, non-streaming,
raw `usage` captured. Gemini's tokenizer counted **31,178** prompt tokens, so our chars/4
stand-in **over-counted this text by ~28%** (40,000 vs 31,178) — a reminder that chars/4
is a rough estimator, not a token count (it sets pacing/feasibility margins, not billed
figures). Logged as [INCIDENTS](INCIDENTS.md) E16; the implicit-cache discovery is the
Findings entry there (mapped at `61523f7`).

| Call | prompt_tokens | prompt_tokens_details.cached_tokens | completion_tokens |
|---|---|---|---|
| 1 (cold) | 31178 | (field absent → 0) | 1 |
| 2 (repeat) | 31178 | 29132 | 1 |

**Observed:** Gemini **does** report implicit prompt caching over the OpenAI-compat
endpoint — the second identical call reported `usage.prompt_tokens_details.cached_tokens
= 29132` of 31178 prompt tokens (≈93%); the first had no `prompt_tokens_details`. No
cache was requested or configured; it is implicit. Field shape per V7 (usage object,
https://platform.openai.com/docs/api-reference/chat/object). The gateway now maps
`prompt_tokens_details.cached_tokens` → `cached_input_tokens` (transpile/openai), which
the reference agent already records per row. **Caveat:** this probe was non-streaming and
direct to Gemini; the gateway forces streaming upstream, so a gateway run is needed to
confirm Gemini's streaming usage chunk carries the same field before citing a cached
number from a bench row (no such number is claimed here beyond this probe observation).

**Next real run (Phase 4) — plan:** record **per-turn `cached_input_tokens`** (the
per-turn instrumentation already carries the shape) and report a **cache-hit ratio
(cached ÷ prompt tokens) per strategy**, which first **confirms the streaming usage chunk
carries `prompt_tokens_details.cached_tokens`** end to end through the gateway. Only then
cite a cached figure from a bench row.