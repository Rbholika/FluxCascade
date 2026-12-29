# 01 · Scope

## Must-have (v1)
- [ ] Go gateway with OpenAI-compatible `/v1/chat/completions` and Anthropic-compatible `/v1/messages` (subset: text, tools, streaming)
- [ ] Mock upstreams (OpenAI and Anthropic formats) with deterministic chaos knobs
- [ ] Tool registry in Postgres: real public MCP schemas + labeled synthetic distractors
- [ ] Hybrid retrieval (BM25 + pgvector, RRF) with the RBAC bitmask inside the query; ablation modes
- [ ] Per-task tool selection with three strategies: `per_turn`, `per_task`, `core_plus_search`
- [ ] Context compiler: stable-prefix ordering, content-addressed pointer offloading, bounded `flux_deref` loop
- [ ] Circuit breaker (own implementation), TTFT SLA timer, failover before the first byte
- [ ] Canonical model + OpenAI↔Anthropic transpiler (text, tool calls, tool results, schemas, system)
- [ ] Real adapters: Groq (OpenAI format), Ollama (Anthropic format), Gemini (eval only)
- [ ] Chaos decorator around any provider
- [ ] Reference agent + mock MCP tools
- [ ] flux-bench with metrics M1-M10, JSONL results, analysis script
- [ ] README with a measured results table, diagrams, demo script, resume bullets traced to evidence

## Stretch (only if Day 5 is done)
- [ ] Scorer interface + heuristic scorer + concurrent speculation with cancellation
- [ ] Local small-model scorer (Ollama)
- [ ] Jev scorer (only if free access exists and its docs are verified)
- [ ] SSE secret-redaction guard that handles secrets split across chunks

## v2: do not build (refuse politely, log the idea in `17-RISKS.md` → "Future work")
Semantic cache · episodic routing memory · PII vault · multi-tenant policy tables · document-RAG pipeline · agent frameworks (LangGraph etc.) · Prometheus/Grafana stack · Kubernetes · auth beyond static API keys · admin UI.

## Cut order if behind schedule
1. Jev scorer → 2. local-model scorer → 3. SSE redaction guard → 4. `core_plus_search` strategy (keep `per_turn` vs `per_task`) → 5. the Gemini F1 run (use Groq only).
**Never cut:** flux-bench, the RBAC test, failover-tax measurement, the README results table.

## Definition of done (project)
- `make up && make migrate && make seed && make test && make bench SCENARIO=all-mock` works from a fresh clone.
- README table has values for M1-M10 with N, mock/real label and links to result files.
- Every resume bullet is in `14-RESUME-TRACEABILITY.md` with evidence.
- 3-minute demo recorded or rehearsed (`16-DEMO-SCRIPT.md`).
