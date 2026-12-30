# 18 · Measurements log

Only measured values go here. One row per published number. The README and resume may cite only this table.

| Date | Metric | Value | N | Mock/real (provider, model) | Scenario | Result file | Commit | Notes |
|---|---|---|---|---|---|---|---|---|
| 2026-12-30 | M1 recall@5 — fts_and | 0.013 | 150 | local (no LLM) | retrieval-ablation | `evals/results/published/2026-12-30_retrieval-ablation_34fe59a.jsonl` | 34fe59a | synthetic; equiv-aware 0.013; MRR 0.013. websearch AND-semantics → weak NL baseline |
| 2026-12-30 | M1 recall@5 — fts_or | 0.527 | 150 | local (no LLM) | retrieval-ablation | same file | 34fe59a | synthetic; equiv-aware 0.540; MRR 0.417. OR over query terms (stopwords removed) — fair lexical baseline |
| 2026-12-30 | M1 recall@5 — bm25 | 0.587 | 150 | local (no LLM) | retrieval-ablation | same file | 34fe59a | synthetic; equiv-aware 0.603; MRR 0.485 |
| 2026-12-30 | M1 recall@5 — vector | 0.600 | 150 | local (no LLM) | retrieval-ablation | same file | 34fe59a | synthetic; equiv-aware 0.617; MRR 0.441 |
| 2026-12-30 | M1 recall@5 — hybrid (RRF k=60) | 0.690 | 150 | local (no LLM) | retrieval-ablation | same file | 34fe59a | synthetic; equiv-aware 0.710; MRR 0.542 — best mode |
| 2026-12-30 | M5a retrieval latency total p50/p95 — hybrid | 41.2 / 50.4 ms | 150 | local (no LLM) | retrieval-ablation | same file | 34fe59a | synthetic; per-request connect included; bm25 27/30, fts_or 25/28, vector 33/39, fts_and 23/25 ms |
| 2026-12-30 | M10 unauthorized-tool visibility | 0 | 150×4 roles×5 modes | local (no LLM) | retrieval-ablation | same file | 34fe59a | synthetic; RBAC predicate in every CTE; must be 0 |

Cited result files live in `evals/results/published/` (tracked in git); scratch runs under `evals/results/*.jsonl` stay ignored. A result file's rows carry the `git_sha` of the code commit the run was generated against (a file cannot contain its own commit hash), so the `Commit` column names that run-time commit.

## Environment facts (measured, not results)
| Date | Fact | Value | How measured |
|---|---|---|---|
| 2026-12-25 | Python env size (fastembed + FastAPI + psycopg, no PyTorch) | 222 MB | `du -sh` on a fresh venv (mentor workspace, Linux) |
| 2026-12-30 | Retrieval service RSS after loading bge-small-en-v1.5 (ONNX, CPU) | 222.4 MiB | `psutil` at startup, logged by `retrieval.app` (Windows, native) |
| 2026-12-30 | Catalog embedding time (258 tools, bge-small-en-v1.5, batch 64) | 3.6–3.7 s | `make seed` self-timer (local, CPU; excludes one-time model load) |
