# 13 · Build plan and finish plan

About 4-5 focused hours a day; every step ≤ 90 minutes. Prompts live in `prompts/`. **The benchmark must run by the end of Day 5.**

| Day | Step | Title | Time box | Depends on | Deliverable / check |
|---|---|---|---|---|---|
| 1 | 00 | Repo scaffold, Makefile, preflight | 45 min | — | `make preflight` green, first commit |
| 1 | 01 | docker-compose (profiles, limits), Postgres + Redis + Jaeger | 60 min | 00 | `make up`, extensions present |
| 1 | 02 | Gateway skeleton: config, slog, healthz, auth → role mask | 60 min | 00 | `curl /healthz`, 401 test |
| 1 | 03 | Canonical model, Provider interface, mock upstreams (both formats) | 90 min | 02 | mock streams in both formats |
| 1 | 04 | OTel tracing + `X-Flux-*` headers + passthrough route to mock | 45 min | 03 | trace visible in Jaeger |
| 2 | 05 | SQL migrations (roles, servers, tools, indexes) | 45 min | 01 | `make migrate` idempotent |
| 2 | 06 | Datasets: real MCP schemas, distractors, query set (+ human check form) | 90 min | 05 | JSON files + counts |
| 2 | 07 | retrieval-py: fastembed, `/v1/embed`, seed loader | 60 min | 05, 06 | `make seed`, embeddings stored |
| 2 | 08 | Hybrid retrieval with RBAC + four modes + RBAC property test | 90 min | 07 | `/v1/retrieve`, M10 test = 0 |
| 3 | 09 | Tool selection in gateway: `/v1/tasks`, strategies, Redis task sets | 90 min | 04, 08 | headers show strategy + tools sent |
| 3 | 10 | Context compiler: stable prefix + prefix hash | 60 min | 09 | determinism tests |
| 3 | 11 | Pointer offloading + `flux_deref` loop | 90 min | 10 | deref tests, hop cap |
| 4 | 12 | Transpiler OpenAI ↔ canonical ↔ Anthropic (+ streaming) | 90 min | 03 | golden round trips |
| 4 | 13 | Circuit breaker + TTFT timer + router failover | 90 min | 12 | failover tests incl. mid-stream rule |
| 4 | 14 | Real adapters (Groq, Ollama, Gemini) + chaos decorator | 90 min | 13 | `make smoke-real` (budget-guarded) |
| 5 | 15 | Reference agent + mock MCP tools + task scripts | 90 min | 11, 14 | agent completes tasks on mocks |
| 5 | 16 | flux-bench harness, scenarios, result writer, budget guard | 90 min | 15 | `make bench SCENARIO=all-mock` |
| 5 | 17 | Run scenarios, `analyze.py`, first measured tables | 90 min | 16 | rows in `18-MEASUREMENTS-LOG.md` |
| 6 | 18 | Scorer interface, heuristic scorer, concurrent speculation (stretch) | 90 min | 14 | cancellation test, M9 mock |
| 6 | 19 | Ollama scorer; Jev only if free + verified (stretch) | 60 min | 18 | scorer swap by config |
| 6 | 20 | SSE redaction guard (stretch) | 60 min | 12 | split-secret tests |
| 7 | 21 | README with measured tables, diagrams, screenshots | 90 min | 17 | README complete |
| 7 | 22 | Demo script rehearsal, resume bullets, final integrity audit | 60 min | 21 | `14-RESUME-TRACEABILITY.md` complete |

**Buffer:** Day 6 is the buffer if Days 1-5 slip. Then follow the cut order in `01-SCOPE.md`.

## End-of-day ritual (10 minutes)
1. `make test` green, commit, push.
2. Update `18-MEASUREMENTS-LOG.md` and any ADR status changes.
3. Paste the day summary to your mentor chat to get the "Decisions and Measurements log" review.
4. `make down`.

## Finish plan (Day 7 checklist)
- [ ] Fresh clone → `make up migrate seed test bench SCENARIO=all-mock` works
- [ ] README: problem, architecture diagram, how to run, results tables (from `analyze.py`), limitations, future work
- [ ] Every number in the README appears in `18-MEASUREMENTS-LOG.md` with a result file + commit
- [ ] Resume bullets written only from `14-RESUME-TRACEABILITY.md`
- [ ] Demo rehearsed in under 3 minutes (`16-DEMO-SCRIPT.md`)
- [ ] `docs/15-INTERVIEW-PREP.md` answers practiced out loud
- [ ] Repo public, license chosen (check pg_search AGPL implications if you redistribute images), no secrets in history (`git log -p | grep -i key` sanity check)
