# Day 5 summary
- Steps done: STEP-15 (reference agent + mock MCP registry + 6 scripted tasks), STEP-16 (flux-bench harness: scenarios, runner/stack, budget guard, Wilson stats, pricing TBD, dirty-tree guard), STEP-17 (**first measured results — HUMAN CHECKPOINT, run and analysed**).
- Tests: `make test` green (Go + Python); `ruff` clean; the Ollama-log parser and the budget/plan changes are unit-tested.
- STEP-15 (`c937227`): reference agent (D19) as the bench client; mock MCP registry (11 tools, fixtures, deliberately large logs for offloading); 6 scripted SRE tasks; mock multi-turn script mode; `X-Flux-Deref-Hops`; 6/6 tasks pass e2e on mocks (per_task, F1=1.0).
- STEP-16 (`126f4c4`): flux-bench. `scenarios.yaml` (conditions resolve to gateway env + provider set + chaos); runner builds a fresh gateway per condition; budget guard (feasibility: `full_catalog` ≈43k est tok is infeasible on Groq TPM 8000 / Ollama ctx 4096, never truncated; request plan + dry-run; M2 bias guard); Wilson stats; pricing TBD until cited; dirty-tree guard; `make bench`.
- STEP-17 (chain `c69b95a → 171ef98 → a0bbaf7 → 917b3df → a566c9a → 576a70a → ae6e925 → 195df47`, then the results commit): `analyze.py` (Tables A–E, N + Wilson + excluded counts, published-wins); real-provider execution path behind the `--go` human gate (RPM+TPM pacing, per-turn feasibility, rate-limit/truncation/ctx-risk exclusions, valid M7 cold/warm with a per-run nonce + unrelated warm-up); the whole path is correct-by-construction and tested at the mock/unit level because it can't be executed in-session (no keys/Ollama).
- **Real runs (2026-12-31, `195df47`, clean tree)** — Ritwik ran the three real scenarios after the "run" gate. First committed, commit-pinned real numbers (synthetic, N=6):
  - **M2 selection (Gemini `gemini-3.5-flash-lite`):** per_task RAG F1 0.467 vs full_catalog 0.167 — ≈2.8× F1, ≈25× fewer prompt tokens. The tool-confusion thesis holds on a real model.
  - **M6 completion (Groq `openai/gpt-oss-20b`):** 0.17 [0.03, 0.56]; selection right on 3/6 but the free 20B model rarely completes the task. 0 excluded.
  - **M7 failover tax (Groq→Ollama `llama3.2:3b`):** cold−warm prompt-eval cache component 1157.3 ms; total-latency Δ 3561.8/2109.5 ms (labelled, temp-0.8-confounded); model load 7016.9 ms excluded; D27 cold/warm never blended.
  - Post-run tooling added this checkpoint: `evals/fluxbench/ollama_log.py` (parse the Ollama server log, pair to the 12 rows, assert cold≤32 / warm≥n−1 prefix reuse, fail loudly); `analyze.py` now reports the M7 cache component from prompt-eval ms; fixed the dry-run plan formula for `failover_tax` (chaos 429s never reach Groq → count baselines only).
  - Provenance: retrieval-py serving the runs was unchanged from `195df47` (empty diff vs session start; last touched `68f6705`). Three result files + the Ollama log are in `evals/results/published/`.
- Measurements added (docs/18): 6 real rows (M2 ×2, M6, M5 latency, M7 ×2) + a STEP-17 provenance note. Narrative in `docs/RESULTS-ANALYSIS.md`.
- New/changed ADRs: none. Applied D1, D8, D11, D17, D19, D20, D25, D27.
- Blockers / risks:
  - **Not pushed from here** — auto-mode blocks `git push`; Ritwik must push. CI has not run on GitHub for Day-5 commits.
  - Numbers are N=6 synthetic with wide Wilson intervals (directional, not significant); Ollama temp 0.8 is uncontrolled; list prices remain `TBD (V14)` so all cost columns are TBD.
- Plan for tomorrow: STEP-18+ are stretch (only on "do stretch").

## Action for Ritwik (Day-5 checkpoint)
Please `git push` and confirm CI goes green on GitHub. The real runs are done, analysed, and committed; docs/18, RESULTS-ANALYSIS, STEP-17 and this summary are written from the result files only. Say **continue** (or **do stretch**) for next steps.
