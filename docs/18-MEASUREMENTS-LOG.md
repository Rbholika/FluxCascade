# 18 · Measurements log

Only measured values go here. One row per published number. The README and resume may cite only this table.

| Date | Metric | Value | N | Mock/real (provider, model) | Scenario | Result file | Commit | Notes |
|---|---|---|---|---|---|---|---|---|
| 2026-12-30 | M1 recall@5 — fts | 0.013 | 150 | local (no LLM) | retrieval-ablation | `evals/results/2026-12-30_retrieval-ablation_9627365.jsonl` | 9627365 | synthetic; equiv-aware 0.013. fts uses websearch AND-semantics → weak NL baseline |
| 2026-12-30 | M1 recall@5 — bm25 | 0.580 | 150 | local (no LLM) | retrieval-ablation | same file | 9627365 | synthetic; equiv-aware 0.603; MRR 0.495 |
| 2026-12-30 | M1 recall@5 — vector | 0.600 | 150 | local (no LLM) | retrieval-ablation | same file | 9627365 | synthetic; equiv-aware 0.617; MRR 0.441 |
| 2026-12-30 | M1 recall@5 — hybrid (RRF k=60) | 0.687 | 150 | local (no LLM) | retrieval-ablation | same file | 9627365 | synthetic; equiv-aware 0.707; MRR 0.547 — best mode |
| 2026-12-30 | M5a retrieval latency total p50/p95 — hybrid | 40.2 / 50.3 ms | 150 | local (no LLM) | retrieval-ablation | same file | 9627365 | synthetic; per-request connect included; bm25 28/38, vector 34/43, fts 23/25 ms |
| 2026-12-30 | M10 unauthorized-tool visibility | 0 | 150×4 roles×4 modes | local (no LLM) | retrieval-ablation | same file | 9627365 | synthetic; RBAC predicate in every CTE; must be 0 |

## Environment facts (measured, not results)
| Date | Fact | Value | How measured |
|---|---|---|---|
| 2026-12-25 | Python env size (fastembed + FastAPI + psycopg, no PyTorch) | 222 MB | `du -sh` on a fresh venv (mentor workspace, Linux) |
| 2026-12-30 | Retrieval service RSS after loading bge-small-en-v1.5 (ONNX, CPU) | 222.4 MiB | `psutil` at startup, logged by `retrieval.app` (Windows, native) |
| 2026-12-30 | Catalog embedding time (258 tools, bge-small-en-v1.5, batch 64) | 3.6–3.7 s | `make seed` self-timer (local, CPU; excludes one-time model load) |
