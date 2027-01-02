# FluxCascade — Interview Prep

Everything needed to defend the project line by line. Numbers in the guarded block
below are verified against [`18-MEASUREMENTS-LOG.md`](18-MEASUREMENTS-LOG.md); everything
marked **pending D29** has no measured value yet.

---

## 1. The pitch

### 60 seconds
FluxCascade is an AI gateway and MCP *tool virtualizer* that sits under a production
agent. Agents wired to many tool servers resend every tool schema every turn and resend
big tool outputs — that's token bloat and worse tool selection — and failing over between
providers breaks prompt caches and tool-call formats. FluxCascade selects the *right
tools per task* with hybrid retrieval, offloads large outputs behind content-addressed
pointers, and keeps a provider-neutral canonical form so it can fail over *before the
first byte*. It's a measured prototype: every number traces to a committed result file,
and the central claim is being re-tested at scale under a pre-registration.

### 5 minutes
Start with the two problems (token bloat + selection confusion; 429s + TTFT spikes).
Then the shape: a Go gateway on the hot path (selection, context compile, offload, router
with an own circuit breaker, a canonical↔wire transpiler), a Python retrieval service
(fastembed ONNX + BM25/pgvector/RRF with RBAC in SQL), and flux-bench — a chaos +
benchmark harness with a budget guard, deterministic scoring, and no LLM-as-judge for
primary metrics. Then the evidence: on a synthetic 6-task benchmark, `per_task` selected
better than `full_catalog` (F1 0.633 vs 0.211) at a 14.3× per-turn token reduction, but
the Wilson intervals overlap, so that's *directional*. That honesty is the point: I
pre-registered a 24-task scale-up (D29) — tasks written by a *different* model, reviewed
blind to any selection output, frozen in a commit before scoring, with two Holm-adjusted
paired tests (Wilcoxon on selection, McNemar on completion) and exclusions fixed up front.
Finish with the incident log: running real providers surfaced real bugs (a Gemini
thought-signature, a 4xx masked as a 503, a circular eval oracle) — each fixed, committed,
tested, and written up.

<!-- CHECK_NUMBERS:BEGIN -->
**Headline measured numbers** (synthetic benchmark; each with its N and interval):
- Retrieval, N=150: hybrid recall@5 **0.683** (MRR 0.538), best of four modes; unauthorized-tool visibility **0**.
- Selection F1, Gemini `gemini-3.5-flash-lite`, N=6: full_catalog **0.211** vs per_task **0.633** (directional — Wilson intervals overlap). Per-turn token reduction **14.3×**; per-task 17.7×.
- Completion, N=6: Gemini per_task 3/6 = 0.50 [0.19, 0.81] vs full_catalog 1/6 = 0.17 [0.03, 0.56].
- Latency (Groq real-free-tier): turn p50/p95 **515.8 / 1398.5** ms. M7 failover-tax cache component **1157.3** ms.
<!-- CHECK_NUMBERS:END -->

D29 headline: **pending D29** (runner + verdict built, scored run not yet performed).

---

## 2. Likely questions (with grounded answers)

### System design
1. **Why a gateway at all — why not select tools in the agent?** Because selection,
   offload, failover and format transpilation are cross-cutting and belong in one place
   the agent can stay dumb about; it also lets us measure the mechanism independently
   (docs/02-HLD; D10, D19).
2. **Why select per task, not per turn?** Retrieval accuracy and prefix-cache stability
   pull opposite ways; re-selecting every turn churns the cacheable prefix. The task is
   the unit (docs/06 D1). We still measure `per_turn` for contrast.
3. **How do you keep failover correct across providers?** One canonical form; transpile
   canonical↔wire for text, tool calls, tool results, schemas and system prompts; fail
   over only before the first forwarded byte (docs/06 D11, D14; `internal/transpile/`).
4. **Why history-stateless?** The client owns the transcript; the gateway recompiles
   canonical form each request — that recompile is exactly what makes failover safe. Redis
   holds only the working set (docs/06 D22, D24).
5. **What's in Redis vs Postgres?** Redis = working set (task tool sets, refs, last
   compiled prefix); Postgres = system of record (catalog + embeddings) (docs/06 D22).
6. **Why offload tool outputs instead of truncating?** Truncating loses data the model may
   need; a content-addressed pointer keeps the full value out of the prompt until a
   bounded `flux_deref` (max 2 hops) pulls it (docs/06 D12).

### Backend / Go
7. **Why your own circuit breaker?** To test half-open/closed transitions exactly with an
   injectable clock (docs/06 D23; `internal/breaker/`).
8. **How does the TTFT SLA timer interact with failover?** The timer can trigger a failover
   *only* while no byte has been forwarded; after first byte, a retryable error is
   preferred to duplicated output (docs/06 D11; `internal/router/router.go`).
9. **How is gateway overhead measured, and what is it?** A stdlib load generator drives the
   same request against the mock directly and via the gateway and reports the p50/p95/p99
   *difference*; real-catalog added p50 ≈ 1.1 ms passthrough / 2.7 ms per_task, the gap
   being the Redis `GetTaskTools` hop (docs/18 "Gateway overhead").
10. **How do you avoid logging secrets?** slog JSON, never request bodies or keys; the
    per-condition gateway logs record status only (docs/12; gateway-go CLAUDE.md).

### Retrieval / AI
11. **Why BM25 + vector + RRF, not just one?** `ts_rank_cd` isn't BM25 (no IDF); IDF is why
    BM25 wins on short tool descriptions. Vector catches paraphrase; RRF (k=60) fuses
    without tuning weights. Measured in a four-way ablation — hybrid recall@5 0.683 beats
    each alone (docs/06 D9; docs/18).
12. **Why exact vector scan, no ANN?** At 10²–10³ tools an exact scan is correct and fast,
    and filtered-ANN can return < k rows under a selective RBAC filter (docs/06 D13).
13. **How is RBAC enforced, and how do you know it works?** A `bigint` role-mask predicate
    in *every* CTE (not a post-filter), so unauthorized-tool visibility (M10) is 0 by
    construction — measured 0 over 150×4 roles×5 modes (docs/06 D13, D25; docs/18).
14. **Why no LLM-as-judge?** Primary metrics need deterministic ground truth; world-state
    scoring even caught a model *claiming* a step it never performed (docs/06 D20).
15. **What's your selection metric, exactly?** Per-task F1 over the tools the model actually
    *called* across all turns vs the task's expected tools, equivalence-aware; no tool
    calls → F1 = 0. Never the retrieved/offered set (docs/07 §7.1; D29).

### Statistics / evals
16. **Why are your headline rates "directional"?** At N=6 the 95% Wilson intervals are wide
    and overlap; an overlapping interval is reported as directional, never significant
    (E21; docs/18).
17. **What does D29 change and why?** N=6 → 24 fresh tasks, written by a *different* model,
    reviewed blind to any selection output, frozen before scoring; two Holm-adjusted paired
    tests with exclusions fixed in advance. It removes the circularity of scoring the claim
    on the tasks the scorer was tuned on (docs/06 D29).
18. **Why Wilcoxon *exact* with Pratt zeros?** Small N and many tied per-task differences;
    the normal approximation is wrong there, and dropping zeros would shrink N — Pratt keeps
    them (docs/06 D29; `stats.wilcoxon_signed_rank_exact`).
19. **Why McNemar for completion?** Completion is binary and paired; only discordant pairs
    carry signal; exact binomial sign test (docs/06 D29; `stats.mcnemar_exact`).
20. **Why Holm?** Two co-primary claims — controlling family-wise error at 0.05 stops
    metric-shopping across them (docs/06 D29; `stats.holm`).
21. **How do you stay honest about power?** Stated up front: at 24 pairs each test catches
    only a large, consistent effect, so a null is inconclusive, not "no effect" (docs/06
    D29 "Power").
22. **What's the budget/invalidity discipline?** A runtime budget guard stops at
    `FLUX_BENCH_MAX_REAL_REQUESTS` and marks the run INCOMPLETE (invalid, not published);
    >20% excluded in either arm → the whole run is INVALID (docs/06 D29; `fluxbench/d29.py`).

### Reliability / cost
23. **What happens on a 429?** A genuine provider 429 surviving retry is recorded
    `rate_limited` and excluded from M2/M6 with a count — not scored as a task failure; an
    all-429 failure now returns 429 + Retry-After (bug #3, below) (docs/18; E13).
24. **What's the "failover tax"?** The extra tokens/latency a failover costs because the
    backup's cache is cold; cold vs warm measured separately (prompt-eval component 1157.3
    ms), never blended (docs/06 D2, D27; docs/18).
25. **What does it cost to run?** $0 — free tiers only, synthetic data only; list prices are
    `TBD` until cited prices are pasted (docs/06 D8, D17; docs/COST-ANALYSIS.md).
26. **Did you compare to LiteLLM/OpenRouter/Portkey?** No — and the README makes no claims
    about them; a responsible comparison would run them on the same harness, which wasn't
    done (README "Comparison").

---

## 3. Six STAR stories (from real incidents)

Each: Situation · Detection · Debugging · Fix · Lesson. Process counts (e.g. 22/24) are
from the incident log; measured figures are from docs/18.

### S1 — E32: a hedge verdict relabelled post-hoc (data integrity)
- **Situation.** The D28 hedge pilot's pre-registered verdict was REJECT, but an early
  write-up reported a partial ACCEPT and blamed the p50 cost instead of measuring it.
- **Detection.** Review against the pre-registration: the reported verdict didn't match the
  rule that was fixed in advance.
- **Debugging.** Traced the p50 claim — the `ServedBy` warmth read (~0.94 ms) was on the
  critical path, so the cost was real and *measurable*, not to be hand-waved.
- **Fix.** Restored the pre-registered REJECT; moved the warmth read off the critical path;
  re-ran the sweep (commit `04f1fc4`).
- **Lesson.** Pre-register the verdict *and the cost attribution*; never relabel after
  seeing the result (D8).

### S2 — E34: an estimator that censored its own tail (correctness)
- **Situation.** The hedge percentile-delay arm's p95 *collapsed* — the very metric it
  should improve looked worse.
- **Detection.** p95 moved the wrong way at n=1000; the bootstrap-p99 CI was unstable
  (bimodal on the mass boundary).
- **Debugging.** A winning hedge *cancels* the loser; those cancelled samples — exactly the
  slow tail that triggered the hedge — were being dropped, so the estimator's distribution
  fed back on itself.
- **Fix.** Treat a cancelled probe as **right-censored** data (a lower bound at
  time-of-cancel), not a missing value; moved the headline to a Wilson-stable
  tail-exceedance proportion.
- **Lesson.** A cancelled experiment is a bound, not a blank — censoring, not deletion
  (docs/18 D28 rows; E34).

### S3 — E36: a concurrency regression only CI `-race` caught (correctness)
- **Situation.** After moving the warmth lookup into a goroutine (E32), the hedge budget
  silently wedged shut after `limit` fires again — a reintroduction of E33.
- **Detection.** CI's `go test -race` (which reschedules goroutines) failed; it passed
  without `-race`.
- **Debugging.** The budget denominator charge was gated on a flag set only when the
  goroutine's decision is *consumed*; a fast primary returns before that, so nothing is
  charged and the window fills only with hedged routes.
- **Fix.** The `defer` now charges every route exactly once, ungated; audited the other
  async-decision consumers too.
- **Lesson.** An invariant re-expressed as a flag can be falsified by a concurrency change;
  `-race` is not optional (docs/10; D8).

### S4 — E37: shared warmth state masked the gap rule (measurement discipline)
- **Situation.** In an exploratory sweep the gap-aware delay rule looked identical to
  percentile and neither helped at a 10% tail.
- **Detection.** I almost wrote it off as "consistent with the censoring change" — an
  *unmeasured attribution*.
- **Debugging.** Instead I instrumented `/debug/hedge` and ran a controlled A/B: `skipwarm`
  fired 0 — the tell. A warmth cache shared across sweep cells (Redis warm from a batch <5
  min earlier) starved the cold estimator.
- **Fix.** Flush warmth per cell + a starvation guard; re-ran. The gap rule works: on a
  clean Run 3 it cut 10%-tail exceedance 4.00% → 0.00% (Holm p=2.7e-12) while percentile
  stayed 4.00%.
- **Lesson.** "No effect" is a measurement to explain, never an explanation to assume (E37;
  docs/18 D28.1 Run 3).

### S5 — E45: the eval oracle was circular (data integrity) — the most consequential D29 catch
- **Situation.** D29 task generation: the oracle checked `answer_contains` against the
  generator's *own* scripted answer and ignored mock errors, so fabricated gold (a closed
  ticket absent from the fixture, reads of files that don't exist, a service the failed
  deploy never was) passed its own check.
- **Detection.** Pre-freeze review by replaying mocks and reading the fixtures directly,
  blind to any selection output.
- **Debugging.** Confirmed the fabrications empirically — the "closed ticket" contradicts
  the fixture; missing files returned mock errors that were being ignored.
- **Fix.** A **hard grounding gate**: fail any task with a mock-error oracle step, or whose
  asserted value is grounded in neither the prompt nor a *read*-tool result (write-tool
  echoes excluded — that echo was the circularity). Also embedded the verbatim fixture in
  the generator prompt. Re-scoring moved the first candidates from 22/24 to 12/24 and
  flagged 3 of 11 reviewer-keeps as ungrounded.
- **Lesson.** Never let the thing under test certify itself; ground every assertion in data
  the agent actually read (E45; D29 amendment).

### S6 — F1: Gemini 3's thought-signature on multi-turn tool calls (provider quirk)
- **Situation.** Every Gemini follow-up turn died; no task completed on Gemini.
- **Detection.** The error surfaced (after bug #2 below was fixed) as a real `400 "Function
  call is missing a thought_signature"`.
- **Debugging.** Reproduced with `evals/scripts/gemini_multiturn_repro.py`; Gemini requires
  the opaque `thought_signature` echoed back verbatim on the follow-up tool call.
- **Fix.** Carried the opaque field through the gateway canonical→wire path (`d5cf2cf`),
  then made the reference agent echo it (`176e97d`). Run `786ac4b` is the first where Gemini
  completes tasks (full_catalog 1/6, per_task 3/6).
- **Lesson.** Don't parse a provider's opaque state — pass it through verbatim; a masked 4xx
  hid the real cause until surfaced (docs/18; README "Bugs the benchmark found").

---

## 4. What I'd do differently / what's next
- **Run D29.** The runner + paired-test verdict are built and committed; the scored run is
  the next step (pending D29).
- **Larger, realer tasks.** 24 is still small; labeled synthetic distractors aren't
  production traffic.
- **Control sampling temperature everywhere earlier** — the temp-0.8 confound on M7 total
  latency is why the cache component uses prompt-eval only (done on real runs since
  `c897ed2`).
- **Cross-gateway comparison** on one harness (LiteLLM/OpenRouter/Portkey) — deliberately
  not attempted rather than done badly.
- **Productionization** — HA, real authN/multi-tenancy, secrets management, load/soak, SLOs
  (see README "Not production-ready").

## 5. Honest limitations an interviewer may probe
- N=6 for the real-model metrics; wide, overlapping Wilson intervals — directional only.
- Synthetic tasks + labeled distractors; free-tier models (a weak model stays weak).
- Single gateway, single laptop; no concurrency-at-load numbers.
- List prices `TBD`; some mock-path token counts are chars/4 stand-ins, labeled `(mock)`.
- D29 is pre-registered but **not yet run** — no scaled significance claim exists yet.
