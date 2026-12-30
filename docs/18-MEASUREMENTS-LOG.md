# 18 · Measurements log

Only measured values go here. One row per published number. The README and resume may cite only this table.

| Date | Metric | Value | N | Mock/real (provider, model) | Scenario | Result file | Commit | Notes |
|---|---|---|---|---|---|---|---|---|
| | | | | | | | | |

## Environment facts (measured, not results)
| Date | Fact | Value | How measured |
|---|---|---|---|
| 2026-12-25 | Python env size (fastembed + FastAPI + psycopg, no PyTorch) | 222 MB | `du -sh` on a fresh venv (mentor workspace, Linux) |
| 2026-12-30 | Retrieval service RSS after loading bge-small-en-v1.5 (ONNX, CPU) | 222.4 MiB | `psutil` at startup, logged by `retrieval.app` (Windows, native) |
| 2026-12-30 | Catalog embedding time (258 tools, bge-small-en-v1.5, batch 64) | 3.6–3.7 s | `make seed` self-timer (local, CPU; excludes one-time model load) |
