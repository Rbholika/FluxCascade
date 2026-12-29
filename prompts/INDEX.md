# Prompt index

Start every new Claude Code session by pasting `SESSION-PREAMBLE.md`, then the current step's section **(c)**.

| Day | Step file | Title | Time box |
|---|---|---|---|
| 1 | STEP-00-scaffold.md | Repo scaffold, Makefile, CI, preflight | 45 min |
| 1 | STEP-01-compose.md | docker-compose with profiles + limits | 60 min |
| 1 | STEP-02-gateway-skeleton.md | Config, slog, health, auth → role mask | 60 min |
| 1 | STEP-03-canonical-and-mocks.md | Canonical model, Provider interface, mock upstreams | 90 min |
| 1 | STEP-04-otel-and-passthrough.md | Passthrough route, OTel, X-Flux headers | 45 min |
| 2 | STEP-05-sql-migrations.md | Migrations + migrate runner | 45 min |
| 2 | STEP-06-datasets.md | Real MCP schemas, distractors, query set | 90 min |
| 2 | STEP-07-embeddings-seed.md | fastembed service + seed loader | 60 min |
| 2 | STEP-08-hybrid-retrieval.md | Hybrid RRF + RBAC + 4 modes + first M1 | 90 min |
| 3 | STEP-09-tool-selection.md | /v1/tasks, strategies, Redis task sets | 90 min |
| 3 | STEP-10-context-compiler.md | Stable prefix + prefix hash | 60 min |
| 3 | STEP-11-offload-deref.md | Pointer offloading + flux_deref loop | 90 min |
| 4 | STEP-12-transpiler.md | OpenAI ↔ canonical ↔ Anthropic + /v1/messages | 90 min |
| 4 | STEP-13-breaker-router.md | Circuit breaker, TTFT timer, failover | 90 min |
| 4 | STEP-14-real-providers-chaos.md | Groq, Ollama, Gemini adapters + chaos decorator | 90 min |
| 5 | STEP-15-reference-agent.md | Reference agent + mock MCP tools + tasks | 90 min |
| 5 | STEP-16-flux-bench.md | Harness, scenarios, budget guard | 90 min |
| 5 | STEP-17-run-and-analyze.md | Run scenarios, analyze, first tables | 90 min |
| 6 | STEP-18-scorer-speculation.md | Scorer + concurrent speculation (stretch) | 90 min |
| 6 | STEP-19-model-scorers.md | Ollama scorer; Jev if free + verified (stretch) | 60 min |
| 6 | STEP-20-sse-redaction.md | Cross-chunk SSE redaction (stretch) | 60 min |
| 7 | STEP-21-readme.md | README with measured tables | 90 min |
| 7 | STEP-22-demo-resume-audit.md | Demo, resume bullets, integrity audit | 60 min |
