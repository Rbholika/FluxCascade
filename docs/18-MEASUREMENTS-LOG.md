# 18 · Measurements log

Only measured values go here. One row per published number. The README and resume may cite only this table.

| Date | Metric | Value | N | Mock/real (provider, model) | Scenario | Result file | Commit | Notes |
|---|---|---|---|---|---|---|---|---|
| 2026-12-30 | M1 recall@5 — fts_and | 0.013 | 150 | local (no LLM) | retrieval-ablation | `evals/results/published/2026-12-30_retrieval-ablation_d10d584.jsonl` | d10d584 | synthetic; equiv-aware 0.013; MRR 0.013. websearch AND-semantics → weak NL baseline |
| 2026-12-30 | M1 recall@5 — fts_or | 0.527 | 150 | local (no LLM) | retrieval-ablation | same file | d10d584 | synthetic; equiv-aware 0.540; MRR 0.417. OR over query terms (stopwords removed) — fair lexical baseline |
| 2026-12-30 | M1 recall@5 — bm25 | 0.587 | 150 | local (no LLM) | retrieval-ablation | same file | d10d584 | synthetic; equiv-aware 0.603; MRR 0.483 |
| 2026-12-30 | M1 recall@5 — vector | 0.600 | 150 | local (no LLM) | retrieval-ablation | same file | d10d584 | synthetic; equiv-aware 0.617; MRR 0.441 |
| 2026-12-30 | M1 recall@5 — hybrid (RRF k=60) | 0.683 | 150 | local (no LLM) | retrieval-ablation | same file | d10d584 | synthetic; equiv-aware 0.703; MRR 0.538 — best mode |
| 2026-12-30 | M5a retrieval latency total p50/p95 — hybrid | 41.8 / 52.6 ms | 150 | local (no LLM) | retrieval-ablation | same file | d10d584 | synthetic; per-request connect included; bm25 27/31, fts_or 25/29, vector 35/46, fts_and 23/30 ms |
| 2026-12-30 | M10 unauthorized-tool visibility | 0 | 150×4 roles×5 modes | local (no LLM) | retrieval-ablation | same file | d10d584 | synthetic; RBAC predicate in every CTE; must be 0 |

Cited result files live in `evals/results/published/` (tracked in git); scratch runs under `evals/results/*.jsonl` stay ignored. The eval refuses to run on a dirty tree unless `--allow-dirty` is passed (which stamps the rows and filename `dirty`), so a published file's `git_sha` names the exact committed, clean code that produced it; the `Commit` column is that commit. Determinism: on a fixed seeded DB two consecutive runs are byte-identical (750 rows). Standalone `recall@5` (fts_and, fts_or, bm25, vector) is stable across fresh re-seeds; BM25-derived MRR and hybrid (strict and equivalence-aware) vary slightly because ParadeDB re-scores on index rebuild. Observed hybrid across re-seeds: recall@5 0.683–0.690 (equiv 0.703–0.710), MRR 0.538–0.557 — three back-to-back fresh TRUNCATE+re-seed rebuilds were identical at 0.683 / 0.703 / 0.538, and the higher end came from re-seeds via a full container rebuild (a different index-build path). Tie-breaks are `score DESC, name ASC` in every CTE and `-rrf, name` in fusion — see STEP-08 notes.

## Environment facts (measured, not results)
| Date | Fact | Value | How measured |
|---|---|---|---|
| 2026-12-25 | Python env size (fastembed + FastAPI + psycopg, no PyTorch) | 222 MB | `du -sh` on a fresh venv (mentor workspace, Linux) |
| 2026-12-30 | Retrieval service RSS after loading bge-small-en-v1.5 (ONNX, CPU) | 222.4 MiB | `psutil` at startup, logged by `retrieval.app` (Windows, native) |
| 2026-12-30 | Catalog embedding time (258 tools, bge-small-en-v1.5, batch 64) | 3.6–3.7 s | `make seed` self-timer (local, CPU; excludes one-time model load) |
