# Results analysis (STEP-17, first measured numbers)

Every number here comes from a committed result file in `evals/results/published/`,
summarized by `evals/analyze.py` (run it to regenerate the tables). Nothing is
hand-typed from memory (D8). This is a **synthetic 6-task benchmark**; at N=6 the
95% Wilson intervals are wide, so read each rate with its interval, not as a point.

Sources (all at commit `195df47`, clean tree, 2026-12-31):
- `2026-12-31_select-full-vs-rag_195df47.jsonl` — Gemini `gemini-3.5-flash-lite`, M2 selection.
- `2026-12-31_real-free-tier_195df47.jsonl` — Groq `openai/gpt-oss-20b`, M6 completion.
- `2026-12-31_real-failover-tax_195df47.jsonl` (+ `.ollama.log`) — Groq→Ollama `llama3.2:3b`, M7.

## 1. Tool selection: RAG beats the full catalog on a real model (M2)

This is the project's central claim — that handing an agent every tool schema
each turn causes *tool confusion* — and it holds on a real model.

| condition | tool schemas sent | input tokens (mean) | selection F1 (mean) | exact-match | 95% Wilson |
|---|---|---|---|---|---|
| full_catalog | 186–248 | ~32,177 | 0.167 | 1/6 | [0.03, 0.56] |
| per_task (RAG, k≈9) | 9 | ~1,278 | 0.467 | 2/6 | [0.10, 0.70] |

Retrieving ~9 relevant tools per task roughly **tripled** selection F1
(0.167 → 0.467) while cutting the prompt by about **25×** (~32k → ~1.3k input
tokens). On `full_catalog`, `gemini-3.5-flash-lite` picked the right tool set on
only 1 of 6 tasks; the larger the catalog in the prompt, the worse it chose.

Caveats: N=6, wide intervals that still overlap, so this is directional, not a
significance claim. One `per_task` row retrieved 0 tools (`in=0`) and scored 0 —
a real miss that is counted, not excluded. `full_catalog` here means 186–248 tool
schemas (the real + distractor catalog filtered by the task's role mask), not the
full 258.

## 2. Completion on a free 20B model (M6)

| scenario | completion | 95% Wilson | N | excluded |
|---|---|---|---|---|
| real-free-tier (Groq `openai/gpt-oss-20b`, per_task) | 0.17 | [0.03, 0.56] | 6 | 0 |

The gateway and retrieval did their job: tool **selection** was correct on 3 of 6
tasks (F1 = 1.0 on `check_commit`, `offload_logs`, `summarize_incident`). But the
free 20B model completed only 1 of 6 tasks end-to-end — it picked the right tools,
then failed to produce a correct final answer or looped to the turn cap. Nothing
was rate-limited, truncated, or context-risked (0 excluded), so this is a model-
capability result, not a harness artifact. One caveat: `max_tokens` was 1024 and
`find_pr_for_file` emitted exactly 1024 output tokens (hit the cap) — the cap can
cut off a borderline completion. The honest read: **FluxCascade removes the token
bloat and selection confusion, but it cannot make a weak agent model competent.**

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
one-time model load (7016.9 ms) is measured by a throwaway warm-up call that shares
no prefix with any task and is excluded from every pair.

This is what the gateway is for: a failover that breaks the backend's prompt cache
costs ~1.2 s of prompt re-evaluation per turn until it re-warms — a concrete,
measured reason to keep the prefix stable across providers.

## What the numbers do and don't support

- **Support:** RAG tool-selection reduces prompt tokens ~25× and improves selection
  F1 on a real model; a cold failover carries a measurable (~1.2 s) prompt-cache
  rebuild tax; the resilience router completes chaos-429 runs the no-router baseline
  cannot (Table D, mock). 
- **Don't support (yet):** any significance claim at N=6; any end-to-end completion
  claim for a free 20B agent model; any cost number (we paid $0, list price TBD).
