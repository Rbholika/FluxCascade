# Results analysis (STEP-17, first measured numbers)

Every number here comes from a committed result file in `evals/results/published/`,
summarized by `evals/analyze.py` (run it to regenerate the tables). Nothing is
hand-typed from memory (D8). This is a **synthetic 6-task benchmark**; at N=6 the
95% Wilson intervals are wide, so read each rate with its interval, not as a point.
Measurement pitfalls corrected along the way are logged in [`INCIDENTS.md`](INCIDENTS.md)
§E and cross-referenced inline below.

**First run** (commit `195df47`, clean tree, 2026-12-31):
- `2026-12-31_select-full-vs-rag_195df47.jsonl` — Gemini `gemini-3.5-flash-lite`, M2 selection.
- `2026-12-31_real-free-tier_195df47.jsonl` — Groq `openai/gpt-oss-20b`, M6 completion.
- `2026-12-31_real-failover-tax_195df47.jsonl` (+ `.ollama.log`) — Groq→Ollama `llama3.2:3b`, M7.

**Re-run** (commit `d5cf2cf`, 2027-01-01), after the 4xx-surfacing fix and the gateway
thought-signature passthrough landed — `real-failover-tax` was not re-run (M7 stays
at the first run):
- `2027-01-01_select-full-vs-rag_d5cf2cf.jsonl` — M2 selection.
- `2027-01-01_real-free-tier_d5cf2cf.jsonl` — M6 completion.

**Third run** (commit `786ac4b`, clean tree, 2027-01-01), after the agent-side
`extra_content` fix (the reference agent now echoes Gemini's thought signature), so
follow-up turns no longer die at turn 2:
- `2027-01-01_select-full-vs-rag_786ac4b.jsonl` — M2 selection **and**, for the first
  time, Gemini task completion (runs 1–2 never got past turn 2). `real-free-tier` /
  `real-failover-tax` were not re-run (M6/Groq + M7 stay at their earlier runs).

`analyze.py` shows the latest published file per scenario (now the third run for
`select-full-vs-rag`); earlier files stay published as the first/second run. Where a
number moved between runs it is called out below; at N=6 all are directional.

> **M2 comparability (read before comparing runs).** Run 3 (`786ac4b`) is the **first
> full-run M2**: F1 is computed over *all* tools the model called across *all* turns,
> because the signature chain now lets a task run to completion. Runs 1–2 were
> **turn-1 snapshots** — every Gemini follow-up 4xx'd at turn 2 (first a 503-masked
> `gemini:rejected`, then the real `thought_signature` 400), so their F1 only ever saw
> the first turn's calls. **Do not plot runs 1→2→3 as one trend**; the measurement
> basis changed. The run-1/2 exact-match 1/6 and 2/6 happen to match run 3's 1/6 and
> 3/6, but that is a coincidence of small N, not a stable quantity.

## 1. Tool selection: RAG beats the full catalog on a real model (M2)

This is the project's central claim — that handing an agent every tool schema
each turn causes *tool confusion* — and it points the right way on a real model.

Two scorings are reported. **Pre-registered** is the scoring declared before the
run. **Revised after run** additionally excludes one row that was not a selection
at all (see below); every revised number is labelled with its reason, never folded
silently into the pre-registered figure.

First run (195df47):

| condition | tool schemas sent | input tokens (mean) | F1 (mean) | exact-match | 95% Wilson |
|---|---|---|---|---|---|
| full_catalog | 186–248 | ~32,177 | 0.167 | 1/6 | [0.03, 0.56] |
| per_task (RAG, k≈9) — pre-registered | 9 | ~1,278 | 0.467 | 2/6 | [0.10, 0.70] |
| per_task (RAG, k≈9) — revised after run | 9 | ~1,534 | 0.560 | 2/5 | [0.12, 0.77] |

Re-run (d5cf2cf) — same central values, and this time **no** revised split was
needed (no empty-body row, no cap hit):

| condition | input tokens (mean) | F1 (mean) | exact-match | 95% Wilson |
|---|---|---|---|---|
| full_catalog | ~32,177 | 0.167 | 1/6 | [0.03, 0.56] |
| per_task (RAG, k≈9) | ~1,523 | 0.467 | 2/6 | [0.10, 0.70] |

per_task selected a better tool set than full_catalog (F1 0.167 vs 0.467; the first
run's revised per_task was 0.560). **No ratio is claimed**: at N=6 the 95% Wilson
intervals are wide and overlap (full_catalog [0.03, 0.56] vs per_task [0.10, 0.70]),
so this is **directional only**, not a significant difference. Token reduction is
~21× in both runs (re-run: mean full 32,177 / per_task 1,523).

**Token reduction ≈ 21×**, computed as mean(full_catalog input, 32,177, N=6) /
mean(per_task input, 1,534, N=5 — the revised set, excluding the 0-token pipeline-
error row that would deflate the mean). Including that row the per_task mean is
1,278 and the ratio is 25×; 21× is the honest figure.

### Third run (786ac4b) — first full-run M2, and Gemini completes tasks

With the agent echoing the thought signature, **every follow-up turn succeeded — zero
`thought_signature` 400s in the file** (the chain works end to end), and Gemini ran
tasks to completion for the first time. F1 is now measured over the whole multi-turn
trajectory, not a turn-1 snapshot (see the comparability note above).

| condition | input tokens (mean) | input tokens (mean/turn) | F1 (mean) | exact-match | 95% Wilson | completion (M6) | 95% Wilson |
|---|---|---|---|---|---|---|---|
| full_catalog | 147,280 | 33,988 | 0.211 | 1/6 | [0.03, 0.56] | 1/6 | [0.03, 0.56] |
| per_task (RAG, k≈9) | 8,336 | 2,382 | 0.633 | 3/6 | [0.19, 0.81] | 3/6 | [0.19, 0.81] |

- **M2.** per_task again selects better (mean F1 0.211 vs 0.633; exact-match 1/6 vs
  3/6). **No ratio claimed** — the Wilson intervals overlap ([0.03, 0.56] vs
  [0.19, 0.81]); directional at N=6. The exact-match and completion task sets are
  identical here (`summarize_incident` for full_catalog; `check_commit`,
  `offload_logs`, `summarize_incident` for per_task) — a coincidence at N=6, not a law.
- **M6 on Gemini, first time measurable.** Completion = 1/6 full_catalog, 3/6 per_task
  — the same story M6 tells on Groq, now on a second real model.
- **Token reduction, two bases (both from the file):**
  - *per task:* mean input full 147,280 / per_task 8,336 = **17.7×**.
  - *per turn:* mean input/turn full 33,988 / per_task 2,382 = **14.3×**.
  The absolute inputs are far higher than runs 1–2 (which stopped at turn 1); with
  multi-turn running, full_catalog resends the whole catalog every turn, so its cost
  compounds with turn count — exactly the bloat the project targets.

**The one error row — a 429, reported two ways.** `full_catalog / post_deploy_note`
hit `503 all_providers_failed: gemini:429` on turn 2 (turn 1 had already spent 42,057
input tokens). It is a rate limit, not a model miss and not a signature failure.
- *Pre-registered* (the scoring in the file as published): **counted as a failure**
  — `success=False`, F1=0.0 — because the row has `rate_limited=False` (the client
  saw a 503, not a 429) and does not match the empty-body or cap-hit exclusion rules.
  So the table above counts it: full_catalog completion is 1/6 with this row as a miss.
- *Revised* (excluded as `rate_limited`, count=1, reason: **"429 surfaced as 503
  because the select scenario has no backup"**): with it excluded, full_catalog M2 is
  1/5 exact-match [0.04, 0.62] and completion 1/5 [0.04, 0.62]; per_task is unchanged.
- *Code fix (committed this step).* The gateway now returns **429 + Retry-After** (not
  503) when every attempt was a 429, so the client flags `rate_limited` and a future
  run excludes such a row automatically — no manual revision needed next time.

**Gateway-log + pacing check (did TPM pacing under-estimate full_catalog?).** The
captured gateway log (`evals/results/logs/select-full-vs-rag_full_catalog.log`,
gitignored) records **exactly one** `route failed … attempts:"gemini:429"
rejected_status:0` (request `351f0eea…`) and nothing else failed; it does **not**
record the upstream Retry-After or the client pacer's estimate (the pacer is
client-side, and the pre-fix code logged neither). The pacer uses a **static**
per-turn estimate — `est_prompt_tokens(strategy)+80`, the turn-1 catalog size, for
*every* turn (runner.py) — so it ignores growing history. Comparing that estimate to
the file's actual per-turn tokens:
- **full_catalog: not under-estimated.** Static est **43,179/turn** ≥ actual mean
  **33,988/turn**; the row that 429'd (`post_deploy_note`) ran at only **21,028/turn**.
  The catalog schema dominates each full_catalog turn, so history growth barely moves
  it and the static figure stays an over-estimate. The single 429 is therefore **not**
  a prompt under-estimate — it is rolling-window/RPM burstiness (or Gemini's momentary
  per-minute budget); one 429 in 26 full_catalog turns. ([INCIDENTS](INCIDENTS.md) E24.)
- **per_task: under-estimated, but harmless.** Static est **1,416/turn**, yet three
  per_task tasks exceeded it as history grew (`offload_logs` **7,299/turn**, ~5×;
  `triage_5xx` 1,954; `post_deploy_note` 1,593) — the static catalog-only estimate
  misses accumulated tool-result history. But per_task's absolute size is tiny
  (≤7.3k/turn vs the 250,000 TPM), so the under-estimate never risks a 429.
- *Follow-up (done, STEP-21 Phase 2c):* the pacer estimate is now **history-aware** —
  `run_task` recomputes the per-turn estimate from the live messages
  (`_est_upstream_turn_tokens` = tool schemas + grown history, the same decomposition as
  `est_task_turn_tokens`) instead of reusing the flat turn-1 figure, so a long-history
  turn reserves more TPM. Harmless on the 250k-TPM providers measured here; it would
  matter on a tighter-TPM provider.

**Per-turn latency (select, `786ac4b`).** Per-turn latency on Gemini is not explained
by gateway overhead (no extra upstream calls per turn) or prompt size; it is partly the
turn mix (full_catalog has many short wrong-tool turns), and the remainder is not
explainable at row granularity. Per-turn instrumentation + tracing were added for the
next real run.

**Gemini implicit prompt caching (observed, OpenAI-compat).** A manual probe
(`gemini_multiturn_repro.py --cache-probe`) sent the same ~160k-char prompt twice to
`gemini-3.5-flash-lite`: the second call reported `usage.prompt_tokens_details.cached_tokens
= 29132` of 31178 prompt tokens (≈93%); the first reported none. So Gemini **does**
implicitly cache a repeated prompt over its OpenAI-compat endpoint — no cache configured.
The gateway now maps that field to `cached_input_tokens` (already recorded per row).
(Aside: Gemini counted 31,178 tokens for the ~160k-char text; our chars/4 stand-in
estimated ~40k, **over-counting ~28%** — chars/4 is a pacing margin, not a token count.)
Caveat: the probe was non-streaming and direct; the gateway streams upstream, so a
gateway run must confirm the streaming usage chunk carries the field before any cached
number is cited from a bench row. **Next real run (Phase 4):** record per-turn
`cached_input_tokens` and report a cache-hit ratio (cached ÷ prompt) per strategy,
confirming the streaming usage chunk carries the field end to end. Numbers in docs/18.

**The model claimed a step it never performed; world-state scoring caught it, answer-
text grading would not (D20).** `per_task / post_deploy_note`: the final answer says
*"I have checked the deploy manifest and posted a status update to `#deploys`"*, and
the `answer_contains` assertion **passed** on that text. But the model **never called
`filesystem__read_file`** (it made no filesystem call at all), so the "checked the
deploy manifest" claim is unsupported — `tool_called: filesystem__read_file`
**failed**. It *did* call `slack__slack_post_message` (along with
`gitforge__upload_files` / `sourcebin__provision_or_update_blob`), so a post happened;
the `message_posted` assertion still **failed** because the post did not match the
expected channel/content (`#deploys` containing "canary"). The `786ac4b` row stores
tool-call *names* only — the posted message's args are **not recorded** there — so for
that run we can't show what was posted, only that it didn't satisfy the assertion. (From
STEP-21 on, per-call arguments **are** recorded in `row.per_turn.tool_calls`, so a
future run makes exactly this case auditable; the `786ac4b` row predates it.) Net: F1
0.40, `success=False`.
Answer-text grading would have scored the manifest claim a success; deterministic,
side-effect-based scoring (the tool-call and world-state assertions) caught it. This
is the concrete case for deterministic scoring over an answer-text or LLM judge (D20).
(Logged as [INCIDENTS](INCIDENTS.md) E14 — the "hallucinated Slack post" was reworded to
"claimed a manifest check it never performed"; tool-call args are now recorded per turn.)

The revised exclusion: one `per_task` row (`post_deploy_note`) shows `in=0, out=0,
turns=1` with the error `empty or malformed body (mid-stream cut?)`. That is a
**transport failure — no usable model turn happened**, not a retrieval miss and
not a wrong selection, so scoring it F1=0 would blame the model for a cut stream.
It is excluded as a pipeline error (count=1) in the revised number and kept in the
pre-registered one.

**Gemini follow-up-turn failure — root cause confirmed.** Every select row errors on
the *follow-up* turn (turn 2, after the tool result is sent back); the F1 values are
valid **turn-1 selection snapshots** (captured before the error), but **no task
completed on Gemini** in either run. What changed between runs is the *diagnosis*:
- First run (195df47): the gateway returned a blanket `503 "all providers failed:
  gemini:rejected"` (11 rows) + one empty-body transport cut — cause opaque.
- Re-run (d5cf2cf), after the 4xx-surfacing fix: the gateway now returns Gemini's
  **real `400`**: *"Function call is missing a thought_signature in functionCall
  parts … Please refer to https://aistudio.google.com/docs/thought-signatures"* on
  all 12 rows. Gemini 3 requires the `thought_signature` (carried on
  `tool_calls[].extra_content`) echoed on the follow-up turn or it 400s.

So the cause is proven ([INCIDENTS](INCIDENTS.md) F1, with the before/after result files),
and the gateway now has the thought-signature passthrough (golden + mock tests green). But the re-run still shows 0 completion on Gemini
because the **reference agent** rebuilds the assistant message from its parsed
`ChatResult` and drops `extra_content` — so the signature never reaches the
follow-up request. Remaining work: carry `extra_content` through the agent client,
then re-run for a true Gemini multi-turn completion. This is an agent-harness gap,
not a model limitation, and it does not bias the turn-1 selection comparison.

`full_catalog` here means 186–248 tool schemas (the real + distractor catalog
filtered by the task's role mask), not the full 258.

## 2. Completion on a free 20B model (M6)

| run | scenario | completion | 95% Wilson | N | excluded |
|---|---|---|---|---|---|
| first (195df47) | real-free-tier per_task — pre-registered | 0.17 | [0.03, 0.56] | 6 | 0 |
| first (195df47) | real-free-tier per_task — revised after run | 0.20 | [0.04, 0.62] | 5 | 1 (cap_truncated) |
| re-run (d5cf2cf) | real-free-tier per_task | 0.33 | [0.10, 0.70] | 6 | 0 |

The re-run completed **2 of 6** (`check_commit`, `offload_logs`) vs 1 of 6 first run.
The extra completion is `offload_logs`, whose strict `answer_contains "p95"` missed in
the first run (noted below) — so the rise is attributable to the `answer_variants`
equivalence (rule (c), p95 ↔ "95th percentile") being **active this run but not in the
195df47 first run**, and/or to temp-0.8 sampling variance at N=6. The two are **not
distinguishable** from the stored rows: these d5cf2cf rows predate the `final_answer`
field, so we cannot see which surface form the model wrote. No causal claim. No exclusions this run:
`find_pr_for_file` emitted 960 output tokens (under the 1024 cap, so no
cap-truncation), and there was no empty-body row. The gateway and retrieval did
their job: tool **selection** was correct on ≥3 of 6 tasks (F1 = 1.0) in both runs —
none of the six errored. The per-task breakdown (in STEP-17.md §M6) attributes each
miss; the headline points (from the first run, where the cap hit occurred):

- `find_pr_for_file` emitted exactly **1024 output tokens on a single turn** — the
  Groq `max_tokens` cap — and never produced a tool call. The loop only flags
  `truncated_output` on `finish_reason=length`, which gpt-oss did not return here,
  so the cap hit was missed. The **revised** number excludes it as `cap_truncated`
  (a cap/harness artifact, **not** a model-competence miss), count=1.
- Two tasks selected the right tools (F1=1.0) and failed only a strict literal
  `answer_contains` substring (`offload_logs` on "p95", `summarize_incident` on
  "INC-42"). A formatting-variant equivalence list now covers those surface forms
  (config/equivalences.yaml, listed in STEP-17.md); it is D20-safe (no LLM judge)
  and takes effect on the next run — it changes **no** published number here,
  because the stored rows keep no answer text to re-score. (In the d5cf2cf re-run
  the list **was** active, and is the likely reason `offload_logs` flips to a pass;
  see the re-run note above. From that same STEP-17 agent change, every new row now
  records `final_answer` + a per-assertion pass/fail list, so future runs are
  re-scorable and a variance-vs-equivalence flip becomes distinguishable.)
- The remaining misses (`post_deploy_note` no tool call, `triage_5xx` chose
  distractor tools) are genuine model selection/behaviour misses, kept in both.

None of the six were mock-arg-strictness failures: every tool the model actually
called executed against the mock registry without rejection. The honest read:
**FluxCascade removes the token bloat and selection confusion, but it cannot make a
weak agent model competent** — and one of the six "failures" was our own cap/
detector, now corrected in the revised scoring.

## 3. Failover tax, cold vs warm (M7, D27)

A Groq→Ollama failover was forced (chaos 429 on Groq) for each task, measured once
cold (Ollama has never seen this run's nonce prefix) and once warm (same prefix
re-sent), against a Groq baseline turn that shares the identical nonce prefix. Cold
and warm are **never blended** (D27).

| metric | cold | warm | component |
|---|---|---|---|
| server prompt-eval ms (Ollama, from log) | ~1329 | ~172 | **cold−warm = 1157.3 ms** |
| whole-request latency Δ vs Groq baseline | 3561.8 | 2109.5 | (confounded by output) |
| Δ input tokens | +268 | +268 | — |

The clean number is the **1157 ms prompt-cache rebuild**: cold, Ollama re-evaluates
the whole prompt prefix (the server log shows it reused only ≤28 tokens); warm, it
reuses the whole cached prefix and prompt-eval drops to ~172 ms. The whole-request
latency Δ (3562 cold / 2110 warm) is reported separately and labelled because at
sampling temp 0.8 the generation length varies per call and dominates total time —
e.g. `triage_5xx` and `offload_logs` generated 170–290 tokens, inflating both. The
**warm-up request total** (`warmup_ms` = 7016.9 ms) is one throwaway request that
shares no prefix with any task; it **includes the ~4.5 s model load** (the log
reads `llama-server started in 4.53 seconds`) and is excluded from every pair. It
is a one-off request cost, not a per-request model-load cost.

This is what the gateway is for: a failover that breaks the backend's prompt cache
costs ~1.2 s of prompt re-evaluation per turn until it re-warms — a concrete,
measured reason to keep the prefix stable across providers.

## 4. Hedged requests against the tail (D28, mock-only, OFF by default)

**What hedging is for.** Failover (D11) only fires on an *error* before the first
byte. It does nothing for the **gray failure** that dominates a provider's tail — a
call that is slow-but-alive, a TTFT far out in the p99, with no error to react to.
A hedged request arms a timer after the primary starts and, if the primary is still
silent, races the same request on a second provider, taking whichever answers first
and cancelling the loser (strictly before the first forwarded byte, D11).

The D28 mechanism is built and tested but ships **disabled**, because the
pre-registered accept criteria were not met on the mock sweep. Two pre-registered
runs, both reported:

- **Run 1 (`3e6b713`) — REJECT at both tails.** At a 3 % synthetic tail the point
  p99 drops ~92 % (413 → 31 ms) with p50 ≈ off and extra-requests within budget, but
  the **95 % bootstrap p99-drop CI lower bound is ≤ 0**, so the p99 gate fails. At a
  10 % tail p99 is unchanged: the percentile hedge-delay sits *inside* the tail, so
  hedging rarely fires (the pre-registered "p95 can't help past a ~5 % tail"). The
  CI is unstable because TTFT here is **bimodal** and p99 lands on the mass boundary
  (~1.5 % of requests are the slow mode at a 3 % cold tail) — see INCIDENTS E34.
- **Run 2 (`e8e6180`) — pre-registered BEFORE running, a proportion metric.**
  Tail-exceedance `P(TTFT > 100 ms)` with a Wilson 95 % CI has no mass-boundary
  discontinuity. The default **ACCEPTs at 3 %** (exceedance 1.1 % → 0.0 %,
  non-overlapping CIs) and **REJECTs at 10 %** (4.0 % → 3.0 %, overlapping) —
  prediction hit. A fixed-delay `static` arm halves exceedance even at 10 % (a
  labelled post-hoc observation, not the default).

Run 2 does **not** overturn Run 1; the originally pre-registered p99 criterion stands,
so hedging stays off. The honest read: the mechanism works against a modest tail,
two pre-registered metrics disagree at 3 % only because the percentile CI is the
unstable one on bimodal data, and the whole thing rests on a **synthetic** tail.

**Possibly confounded (E37).** In both runs the **10 %-tail `default` and `skipwarm`
cells** are possibly confounded: the sweep shared warmth state (Redis) across cells,
so these cold requests were likely keyed *warm*, starving the cold estimator
(`skipwarm` fired 0 — the tell). The 3 % cells, the `off` baseline, and the
estimator-independent `static` arm are unaffected. The "percentile can't help at a
10 % tail" reading does not rest on those cells alone — it is **independently
confirmed on clean (flushed) state** by the D28.1 exploratory grid (percentile
exceedance 5.1 %→5.1 %, hedge delay ≈ 414 ms, inside the slow mode), where the
**gap-aware delay does cut it** (→ 0.0 % at budget ≥ 0.10). That is exploratory, not a
verdict, and awaits a pre-registered Run 3. See INCIDENTS E37.

**Run 3 (`8b142c5`, D28.1 confirmatory, pre-registered BEFORE running) — ACCEPT.**
A single guarded run on an **unseen seed (90125)**, arms `off | p95 | gap`, budget
0.10, tails 3 % and 10 %, Redis flushed and the gateway restarted per cell (so E37
cannot recur), paired per request vs `off` on common CRN nonces, **exact one-sided
McNemar** (binomial on discordant pairs), **Holm-adjusted** across the three
hypotheses. At a **10 % tail the gap rule drove exceedance 4.00 % → 0.00 %**
(discordant 40/0, Holm p = 2.7e-12) while `p95` did nothing (4.00 % → 4.00 %, net
+0.00 pp — the percentile delay sits in the tail); at **3 % gap went 0.90 % → 0.00 %**
(Holm p = 0.00391) and was non-inferior to `p95` (both 0.00 %). All side constraints
held (p50 improved, extra-request ≤ budget, errors 0); every locked prediction hit.
D28.1 is now **Accepted (mechanism validated on a synthetic tail)** — it stays OFF for
real providers pending a separate real-trace pre-registration. Reproduce:
`python scripts/hedge_run3_verdict.py evals/results/published/2027-01-02_hedge-run3_8b142c5.jsonl`.

**Part C — a real TTFT trace (`6cc76fe`, one ~13-min window on 2027-01-01, n≈100/class,
client-observed through the gateway).** Two results. (1) Gemini implicit caching is
**confirmed on the gateway streaming path**: with a 2048-token prefix, warm rows
cached 94/95 (98.9%, Wilson [94.3, 99.8]) and cold 0/103 — closing the long-open
"streaming-path confirmation pending" finding. (2) The real TTFT is **unimodal and
right-skewed, not bimodal** (gap-probe best ratio 1.22 cold / 1.25 warm, < 3.0), so
D28.1's gap rule correctly falls back to percentile and D28's **p95** rule is what
would apply here; and D28's "warm ⇒ no tail" is only **partly** supported — medians
are indistinguishable (Mann–Whitney U p=0.41) but the warm **tail is lighter, not
absent** (KS p=0.0017; cold p95/p99 2163/3352 ms vs warm 1458/1943 ms). Hedging stays
**off** for real providers because of D28's quota rule and because no real-provider run
has validated it (Run 4 is roadmap); this trace only shows **which** rule would apply
(p95, not gap), not that hedging should or should not fire. Stats:
`python scripts/ttft_stats.py evals/results/published/2027-01-01_ttft-trace_6cc76fe.jsonl`.

**Caveat — mechanism, not assumption.** The chaos mock injects the tail *and* encodes
D28's own premise that a warm prefix has no tail (tail fires only on cold/miss
prefixes). So the sweep validates that the hedging **mechanism** cuts a tail it is
given; it does **not** validate that real providers behave this way. Turning hedging
on for real providers waits on a later ADR (quota, D28) and a real-tail measurement.

## What the numbers do and don't support

- **Support:** RAG tool-selection reduces prompt tokens **14.3× per turn** (headline; 17.7× per task) on the first full-run M2 (`786ac4b`) and points to better
  selection F1 on a real model (directional, intervals overlap); a cold failover
  carries a measurable (~1.2 s) prompt-cache rebuild tax; the resilience router
  completes chaos-429 runs the no-router baseline cannot (Table D, mock).
- **Don't support (yet):** any ratio or significance claim for M2 at N=6 (the F1
  intervals overlap); any end-to-end completion claim for a free 20B agent model
  (M6 was 1/6 then 2/6 — directional); any cost number (we paid $0, list price TBD).
  (Gemini multi-turn completion now **works**: as of run `786ac4b` the thought-signature
  chain runs end to end, zero `thought_signature` 400s, and Gemini completed tasks for the
  first time — full_catalog 1/6, per_task 3/6 — see §1.)

## 5. D29 — the scaled re-test (built, pending the scored run)

The M2/M6 results above are N=6 with overlapping Wilson intervals (directional), and the
6 tasks are the set the scorer's `answer_variants` list was tuned on — so the central
claim is being re-tested at scale under the pre-registration in [D29](06-DECISIONS.md).
**24 fresh confirmatory tasks** are generated by a *different* model (`gemini-3.8-flash`),
oracle-checked and reviewed **blind to any selection output**, with a **hard grounding
gate** ([E45]) that rejects fabricated gold, and frozen in a commit before scoring. Two
co-primary paired tests — exact one-sided **Wilcoxon** on selection F1 (H1) and exact
one-sided **McNemar** on completion (H2), **Holm**-adjusted — with the accept rule and
exclusions fixed in advance; a run is **INVALID** if >20% of either arm is excluded. The
runner (`make d29-run`, ABBA order, frozen-set + committed + runtime-budget guards) and
the verdict (`make d29-verdict`) are built, tested and committed **before any data**.
Power is stated honestly: at 24 pairs each test catches only a large, consistent effect,
so a null is inconclusive. The scored numbers are **pending D29**.
