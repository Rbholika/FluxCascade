# STEP 17: first measured results (HUMAN CHECKPOINT)

## Built
- **`evals/analyze.py`** — summarizes the published result files into Tables A–E
  (Markdown), every cell with its N, a 95% Wilson interval for rates, a mock/real
  label and excluded counts; a published file wins over any scratch re-run. It
  measures nothing and invents nothing (D8).
- **Real-provider execution path** (`runner.py`) behind the human "run" gate:
  dry-run always printed, runs only with `--go`, budget guard first. RPM+TPM-paced
  client, per-turn/per-task feasibility, rate-limited / truncated / ctx-risk turns
  recorded and excluded (not failures). M7 real cold/warm with a unique per-run
  nonce, a shared-prefix baseline, and an unrelated warm-up that loads the model.
- **`evals/fluxbench/ollama_log.py`** — parses the Ollama (llama.cpp) server log
  into per-request timings (`task.n_tokens`, cached prefix, prompt-eval ms, eval
  ms) and pairs them, in order, with the M7 rows (after the warm-up). It asserts a
  cold request reused ≤32 prefix tokens and a warm request reused the whole prefix,
  and **fails loudly** if the pairing doesn't line up — so a mismatched log can
  never be reported as valid M7 data. Unit-tested on a snippet.

## Results (all synthetic, N=6; see docs/18 + docs/RESULTS-ANALYSIS.md)
- **M2 selection (real Gemini):** per_task RAG F1 **0.467** vs full_catalog **0.167**
  — ≈2.8× the F1 at ≈25× fewer prompt tokens (~1.3k vs ~32k).
- **M6 completion (real Groq 20B):** **0.17** [0.03, 0.56] — selection often right
  (3/6 F1=1.0), but the free 20B model rarely finishes the multi-turn task.
- **M7 failover tax (real Groq→Ollama):** cold−warm **prompt-eval** cache component
  **1157.3 ms**; whole-request latency Δ 3561.8 (cold) / 2109.5 (warm) ms, labelled
  as confounded; model load 7016.9 ms excluded. Cold/warm never blended (D27).

## Teach-back (3 choices, ≤3 lines each)
1. **Separate the cache component from the speed component.** The honest M7 number
   is cold−warm *prompt-eval* ms (the KV-prefix rebuild), not total latency, which
   at temp 0.8 is dominated by how many tokens the model happened to generate.
2. **Pair the log to the rows and assert the signal.** The parser doesn't trust
   order alone: it checks each cold row reused ≤32 tokens and each warm row reused
   the whole prefix, and refuses to pair otherwise — the data validates itself.
3. **Count real misses, don't launder them.** The 0-tool per_task row and the 1024-
   token cap hit are kept in the numbers; only rate-limited / truncated / ctx-risk /
   infeasible / model-unloaded rows are excluded, each with a count.

## Defend-it
- *Why is M6 so low if the gateway works?* Selection (3/6 F1=1.0) shows the gateway
  picked the right tools; completion is the model's job, and a free 20B model is a
  weak agent. The gateway removes bloat and confusion; it can't add capability.
- *Why trust the M7 cache number at N=6?* The mechanism is deterministic and the log
  shows it directly (cold reuses ≤28 tokens, warm reuses all ~1200–2000); the N=6 is
  the spread across tasks, not evidence of the effect's existence.

## Limitations
- **N = 6 tasks.** Every rate has a wide 95% Wilson interval; treat all of these as
  directional, not significant. Intervals for full_catalog vs per_task F1 overlap.
- **Ollama sampling temp 0.8 (not controlled).** Output length varies per call, so
  total-latency deltas (and M6 generations) carry that noise; we isolate the cache
  effect via prompt-eval ms, but a controlled temp 0 run would tighten M7 total Δ.
- **max_tokens caps.** Groq 1024 / Ollama 512 — one M6 task (`find_pr_for_file`) hit
  the 1024 cap, which can cut a borderline completion. Recorded, not excluded.
- **Dry-run plan formula (now fixed).** The earlier plan counted every failover_tax
  turn against Groq's RPD/TPD/RPM. In reality the chaos 429 is injected at the
  gateway *before* the upstream call, so the forced-failover turns (and the warm-up)
  never reach Groq — only the per-task baseline does. `budget._plan_failover_tax`
  now counts baselines only (6 Groq requests, ~7% TPD) and reports the 13 backup
  turns separately as unlimited. This changed the dry-run, not any measured row.

## Provenance / checks
- **Ollama log** (`2026-12-31_real-failover-tax_195df47.ollama.log`) is the user's
  original capture; an earlier model-retyped copy was replaced because it was
  incomplete (the retype dropped ~62 lines). Names redacted (USER / user@host via
  sed); no timing or token line touched. Re-pairing the original changed no number:
  M7 cache component 1157.3 ms, cold 3561.8 / warm 2109.5 ms, warm-up 7016.9 ms all
  unchanged. The log's own line `llama-server started in 4.53 seconds` is the model
  load inside that warm-up total.
- retrieval-py serving the runs = `195df47` (unchanged since `68f6705`;
  `git diff <session-start sha> 195df47 -- retrieval-py/` empty).
- Three result files moved to `evals/results/published/`; `analyze.py` green;
  `make test` green. Not pushed (Ritwik pushes).
