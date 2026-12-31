# Day 1 summary
- Steps done: STEP-00 (scaffold/Makefile/CI/preflight), STEP-01 (compose core/obs, ParadeDB+Redis+Jaeger), STEP-02 (config/slog/health/API-key auth→role mask), STEP-03 (canonical model, Provider interface, OpenAI+Anthropic mock upstreams), STEP-04 (traced passthrough route with X-Flux headers). Plus a small fix commit (localhost default + role-mask bit-63 rule).
- Tests: `make lint test` → pass (gateway module + both Python packages; pytest green with zero tests). `go vet`/gofmt clean. End-to-end verified live: client → gateway → mock → client, traced in Jaeger (`gateway.request → router.attempt`).
- New/changed ADRs:
  - D9 → **Accepted**: ParadeDB `0.28.4-pg18`, verified ships pg_search 0.28.4 + pgvector 0.8.7.
  - D26 → **Accepted (new)**: go.mod directive 1.23 → **1.26**, forced by the OTel OTLP exporter's transitive deps (grpc-gateway 2.34, x/net 0.63). Ritwik approved.
- Measurements added: none (no benchmark numbers yet; mock token counts are labeled "mock").
- Blockers / risks:
  - CI has not run yet on GitHub — needs a push to confirm green on ubuntu + Go (via `go-version-file`, now 1.26).
  - D26 means contributors need Go ≥ 1.26.
- Plan for tomorrow (Day 2): STEP-05 SQL migrations (roles/servers/tools/indexes, `make migrate`), STEP-06 datasets (MCP schemas + distractors + query set — **HUMAN CHECKPOINT**: approve the MCP server list, then label 30 query rows), STEP-07 retrieval-py embeddings + seed loader, STEP-08 hybrid retrieval + RBAC property test.

## Action for Ritwik (checkpoint)
Please `git push` and confirm CI goes green on GitHub, then say **continue**. Note CI will now install Go 1.26 via `go-version-file` (D26).
