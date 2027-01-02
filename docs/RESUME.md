# FluxCascade — Résumé material

Two framings of the same project. Every bullet follows the **XYZ** form — *accomplished
[X] as measured by [Y] by doing [Z]* — and leads with a distinct higher-order verb. Every
measured number sits in the guarded block of its version and traces to a
[`18-MEASUREMENTS-LOG.md`](18-MEASUREMENTS-LOG.md) row (result file + commit). The D29
bullet is a **template with "pending D29"** — fill it only after the scored run. Plain-text
ATS copy: [`RESUME.txt`](RESUME.txt). Name: Ritwik.

**One-line project summary.** FluxCascade — an AI gateway and MCP tool virtualizer (Go +
Python) that selects tools per task, offloads large tool outputs, and fails over between
providers before the first byte, with a pre-registered, reproducible benchmark.

**ATS keyword line.** Go · Python · FastAPI · PostgreSQL · pgvector · BM25 (ParadeDB
`pg_search`) · Reciprocal Rank Fusion · Redis · Docker · OpenTelemetry · Jaeger · ONNX
embeddings · LLM · RAG · MCP · circuit breaker · streaming/SSE · CI / GitHub Actions ·
A/B testing · applied statistics (Wilcoxon, McNemar, Holm, Wilson, bootstrap).

---

## Version A — Backend / Systems Engineer

<!-- CHECK_NUMBERS:BEGIN -->
- Architected a history-stateless Go AI gateway (HTTP streaming, hand-written circuit breaker with an injectable clock, TTFT SLA timer, canonical↔wire transpiler) that fails over between providers only before the first forwarded byte, as measured by p50 gateway overhead of **1.13 ms** (passthrough) and **2.71 ms** (per_task) at **25** rps over a zero-TTFT mock, by recompiling canonical form per request so any upstream can serve the next turn [docs/18].
- Reduced agent prompt size **14.3×** per turn (per_task vs full_catalog) as measured on a synthetic benchmark, by selecting tools per task with hybrid BM25 + pgvector + RRF retrieval instead of sending the full **258**-tool catalog [`786ac4b`, docs/18].
- Engineered role-based access control into retrieval, as measured by unauthorized-tool visibility of **0** across **150**×**4** roles×**5** modes, by making the role-mask a predicate in every SQL CTE rather than a post-filter [`d10d584`, docs/18].
- Diagnosed the cost of cross-provider failover, as measured by a **1157.3 ms** cold−warm prompt-eval tax on a real Groq→Ollama pair, by isolating the cache-rebuild component and reporting cold and warm separately rather than blending them [`195df47`, docs/18].
- Optimized tail latency, as measured by synthetic tail-exceedance P(TTFT>100ms) falling **4.00%** to **0.00%** (Holm p=2.7e-12), by adding a cache-aware gap-rule hedged-request delay and validating it in a pre-registered, guarded run [`8b142c5`, docs/18].
<!-- CHECK_NUMBERS:END -->
- **[D29 template, pending D29]** "Scaled the central tool-selection claim from N=6 to a
  pre-registered 24-task paired benchmark (exact Wilcoxon + McNemar, Holm-adjusted), as
  measured by selection F1 improving by __ and completion by __ (p=__), by freezing fresh
  tasks from a different model before any scoring." — **pending D29**.

## Version B — AI / ML Engineer

<!-- CHECK_NUMBERS:BEGIN -->
- Designed a Tool-RAG retrieval layer (fastembed ONNX `bge-small-en-v1.5`, no PyTorch; BM25 via ParadeDB `pg_search` + pgvector; Reciprocal Rank Fusion), as measured by hybrid recall@5 **0.683** and MRR **0.538** — best of a four-way ablation — by fusing lexical and vector rankings [`d10d584`, docs/18].
- Evaluated per-task vs full-catalog tool selection, as measured by selection F1 **0.633** vs **0.211** at N=6 (directional — Wilson intervals overlap, scaled test pending D29), by scoring the tools the model actually called against equivalence-aware gold [`786ac4b`, docs/18].
- Validated end-to-end task completion on a free-tier model, as measured by Gemini per_task **3/6** (**0.50**) vs full_catalog **1/6** (**0.17**), by deterministic world-state assertions (no LLM-as-judge) that caught a model narrating a read it never performed [`786ac4b`, docs/18].
- Quantified a real provider's implicit prompt cache on the streaming path, as measured by warm **94/95** prompt tokens cached vs cold **0/103**, by capturing `cached_input_tokens` through `stream_options` over the OpenAI-compat endpoint [`6cc76fe`, docs/18].
- Developed a pre-registered statistics layer (exact Wilcoxon, McNemar, Holm; Wilson intervals; bootstrap; censoring), as measured by a tail-exceedance metric showing **4.00%** to **0.00%** (Holm p=2.7e-12) for the gap-aware hedge rule, by pairing arms on common random numbers and right-censoring cancelled probes [`8b142c5`, docs/18].
<!-- CHECK_NUMBERS:END -->
- **[D29 template, pending D29]** "Confirmed (or refuted) the per-task selection advantage
  at N=24 with a pre-registered paired design, as measured by selection-F1 p=__ and
  completion p=__ (Holm-adjusted), by scoring fresh tasks blind to any selection output."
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
