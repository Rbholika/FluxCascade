# FluxCascade — Résumé material

Two framings of the same project. Every measured number is in the guarded block of its
version and traces to a [`18-MEASUREMENTS-LOG.md`](18-MEASUREMENTS-LOG.md) row (result
file + commit). The D29 bullet is a **template with "pending D29"** — fill it only after
the scored run. Name: Ritwik.

**One-line project summary.** FluxCascade — an AI gateway and MCP tool virtualizer (Go +
Python) that selects tools per task, offloads large tool outputs, and fails over between
providers before the first byte, with a pre-registered, reproducible benchmark.

---

## Version A — Backend / Systems Engineer

<!-- CHECK_NUMBERS:BEGIN -->
- Built a Go AI gateway (HTTP, streaming, own circuit breaker with an injectable clock, TTFT SLA timer) that fails over between providers **only before the first forwarded byte**, keeping tool-call output correct across OpenAI/Anthropic/Gemini wire formats via a canonical↔wire transpiler; measured gateway overhead p50 **1.13 ms** (passthrough) / **2.71 ms** (per_task) at 25 rps over a zero-TTFT mock [`make loadgen`, docs/18].
- Cut agent prompt size by selecting tools per task (hybrid BM25 + pgvector + RRF retrieval, RBAC enforced in SQL) instead of sending the full 258-tool catalog: **14.3× per-turn input-token reduction** (per_task vs full_catalog) on a synthetic benchmark [`786ac4b`, docs/18].
- Designed a history-stateless gateway (client owns the transcript; Redis holds only the working set) so canonical form is recompiled per request — the property that makes cross-provider failover correct.
- Enforced unauthorized-tool visibility of **0** across 150×4 roles×5 retrieval modes by putting the role-mask predicate in every SQL CTE (not a post-filter) [`d10d584`, docs/18].
- Built flux-bench: a reproducible chaos + benchmark harness with a request-budget guard, dirty-tree guard, and byte-equal seeded reruns; provenance (`git_sha`, `config_hash`, `seed`) on every result row.
- Found and fixed real defects under load — a 4xx masked as 503, an all-429 masked as 503 (now 429 + Retry-After), a cap-truncation scoring gap — each committed with a regression test.
<!-- CHECK_NUMBERS:END -->
- **[D29 template, pending D29]** "Scaled the central tool-selection claim from N=6 to a
  pre-registered 24-task paired benchmark (exact Wilcoxon + McNemar, Holm-adjusted); per_task
  improved selection F1 by __ and completion by __ (p=__, __)." — **pending D29**.

## Version B — AI / ML Engineer

<!-- CHECK_NUMBERS:BEGIN -->
- Built a Tool-RAG layer (fastembed ONNX `bge-small-en-v1.5`, no PyTorch; BM25 via ParadeDB `pg_search` + pgvector, fused with RRF) that retrieves the right tools per task; hybrid recall@5 **0.683** (MRR **0.538**), best of a four-way ablation [`d10d584`, docs/18].
- Measured per-task vs full-catalog selection F1 **0.633** vs **0.211** at N=6 on a free-tier model (`gemini-3.5-flash-lite`) — directional (95% Wilson intervals overlap; scaled test pending D29) — with a **14.3×** per-turn token reduction [`786ac4b`, docs/18].
- Designed a deterministic evaluation (no LLM-as-judge): per-task F1 over tools actually called + world-state assertions; world-state scoring caught a model claiming a step it never performed.
- Pre-registered a scaled benchmark (D29): a fresh synthetic task set written by a *different* model than the one scored, oracle-checked and reviewed blind to any selection output, frozen in a commit before scoring, with a hard grounding gate that rejects fabricated gold.
- Ran disciplined statistics: 95% Wilson intervals on every rate, exact paired tests for the scaled claim, and right-censoring of cancelled hedge probes. A pre-registered tail-exceedance metric, P(TTFT>100ms), **measured** the gap-aware hedge **delay rule** cutting a synthetic 10% injected tail from **4.00%** to **0.00%** (Holm p=2.7e-12) — the metric measured the effect; the delay rule caused it [`8b142c5`, docs/18].
- Measured a real provider's implicit prompt cache end-to-end over the streaming path (warm **94/95** cached vs cold **0/103**) [`6cc76fe`, docs/18].
<!-- CHECK_NUMBERS:END -->
- **[D29 template, pending D29]** "Confirmed (or refuted) the per-task selection advantage
  at N=24 with a pre-registered paired design: selection F1 p=__, completion p=__, Holm-adjusted."
  — **pending D29**.

---

## Skills / tech (only what the repo actually uses)

- **Languages:** Go (1.26), Python (3.12), SQL.
- **Go:** net/http streaming, `log/slog`, `context`, table-driven tests, `go test -race`,
  OpenTelemetry (OTLP/HTTP).
- **Python:** FastAPI, httpx, pydantic, pytest, ruff, fastembed (ONNX Runtime).
- **Data / retrieval:** PostgreSQL, ParadeDB `pg_search` (BM25), pgvector, RRF fusion,
  exact vector scan, Redis.
- **Infra / ops:** Docker Compose (infra only), Makefile, Jaeger; free-tier LLM providers
  (Groq, Gemini) + local Ollama; GitHub Actions CI.
- **Methodology:** pre-registration, paired non-parametric tests (Wilcoxon, McNemar, Holm),
  Wilson intervals, bootstrap, KS/Mann–Whitney, censoring, reproducible provenance.
