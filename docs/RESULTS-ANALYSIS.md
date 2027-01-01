# Results analysis (STEP-17, first measured numbers)

Every number here comes from a committed result file in `evals/results/published/`,
summarized by `evals/analyze.py` (run it to regenerate the tables). Nothing is
hand-typed from memory (D8). This is a **synthetic 6-task benchmark**; at N=6 the
95% Wilson intervals are wide, so read each rate with its interval, not as a point.

**First run** (commit `195df47`, clean tree, 2026-12-31):
- `2026-12-31_select-full-vs-rag_195df47.jsonl` — Gemini `gemini-3.5-flash-lite`, M2 selection.
- `2026-12-31_real-free-tier_195df47.jsonl` — Groq `openai/gpt-oss-20b`, M6 completion.
- `2026-12-31_real-failover-tax_195df47.jsonl` (+ `.ollama.log`) — Groq→Ollama `llama3.2:3b`, M7.

**Re-run** (commit `d5cf2cf`, 2027-01-01), after the 4xx-surfacing fix and the gateway
thought-signature passthrough landed — `real-failover-tax` was not re-run (M7 stays
at the first run):
- `2027-01-01_select-full-vs-rag_d5cf2cf.jsonl` — M2 selection.
- `2027-01-01_real-free-tier_d5cf2cf.jsonl` — M6 completion.

`analyze.py` shows the re-run (the latest published file per scenario); the first-run
files stay published as the first run. Where a number moved between runs it is called
out below; at N=6 both are directional.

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

So the cause is proven, and the gateway now has the thought-signature passthrough
(golden + mock tests green). But the re-run still shows 0 completion on Gemini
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

## What the numbers do and don't support

- **Support:** RAG tool-selection reduces prompt tokens ~21× and points to better
  selection F1 on a real model (directional, intervals overlap); a cold failover
  carries a measurable (~1.2 s) prompt-cache rebuild tax; the resilience router
  completes chaos-429 runs the no-router baseline cannot (Table D, mock).
- **Don't support (yet):** any ratio or significance claim for M2 at N=6 (the F1
  intervals overlap); any end-to-end completion claim for a free 20B agent model
  (M6 was 1/6 then 2/6 — directional); any cost number (we paid $0, list price TBD);
  anything about Gemini multi-turn completion (every follow-up turn fails — now with
  the real `400 missing thought_signature`; cause proven, agent-side echo pending —
  see §1).
