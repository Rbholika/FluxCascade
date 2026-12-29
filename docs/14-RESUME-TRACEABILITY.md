# 14 · Resume traceability matrix

**Rule:** a resume bullet exists only if every number in it has a row here with a result file and a commit. Bullets use the label "on a synthetic N-task benchmark" (or "N-query" for retrieval).

## Bullet templates (fill only from measured values; keep or drop each)
| ID | Bullet template | Metric IDs | Evidence (results file · commit · trace) | Status |
|---|---|---|---|---|
| B1 | Built **FluxCascade**, a Go AI gateway that virtualizes MCP tools via hybrid BM25 + vector retrieval (RRF) with RBAC enforced inside SQL, cutting input tokens per task by **[M3 Δ]** vs sending the full catalog on a synthetic [N]-task benchmark, with 0 unauthorized-tool exposures | M3, M10 | TBD | ☐ |
| B2 | Improved tool-selection F1 from **[M2 base] → [M2 flux]** by retrieving per task instead of prompting with [catalog size] tools (synthetic [N]-task benchmark, [model] free tier) | M2 | TBD | ☐ |
| B3 | Designed provider failover with a circuit breaker and TTFT SLA timer that fails over only before the first streamed byte; held task completion at **[M6]** under injected 429 storms vs **[M6 baseline]** without routing | M6 | TBD | ☐ |
| B4 | Quantified the "failover tax" of OpenAI → Anthropic-format failover (canonical transpiler): **+[M7 tokens] tokens, +[M7 ms] ms** on the first post-failover turn | M7 | TBD | ☐ |
| B5 | Measured a four-way retrieval ablation (Postgres FTS, BM25, vector, hybrid RRF): recall@5 **[M1 hybrid]** vs **[M1 best single]**, with end-to-end retrieval P95 **[M5a]** ms including local ONNX embedding | M1, M5 | TBD | ☐ |
| B6 | Cut resent tool-output bytes by **[M8]** with content-addressed pointer offloading to Redis and a bounded gateway-side dereference loop | M8 | TBD | ☐ |
| B7 | (stretch) Implemented a speculative model cascade in Go (concurrent draft + scorer with context cancellation), routing **[M9]%** of turns to the cheap tier with task assertions held | M9 | TBD | ☐ |
| B8 | Built flux-bench, a chaos + benchmark harness (mock upstreams, fault injection, budget guard) producing every published number; $0 total spend on free tiers | all | repo link | ☐ |

## Skills keywords (for ATS; true by construction once built)
Go, goroutines, context cancellation, circuit breaker, streaming SSE proxy, Python, FastAPI, PostgreSQL, pgvector, BM25, hybrid search, RRF, RBAC, Redis, OpenTelemetry, Jaeger, Docker Compose, MCP, tool calling, RAG, embeddings, context engineering, prompt caching, LLM routing, failover, chaos engineering, evals, benchmarking.

## Integrity checks before sending a resume
- [ ] Each bracket replaced by a value from `18-MEASUREMENTS-LOG.md`
- [ ] "synthetic" and N present wherever a number is
- [ ] No claim of cache preservation across providers (D2)
- [ ] No "BM25" if D9 fell back to `ts_rank_cd`
- [ ] You can walk through the trace and the code for each bullet
