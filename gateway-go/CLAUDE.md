# gateway-go
**Owns:** request path. HTTP API (OpenAI-compatible `/v1/chat/completions`, Anthropic-compatible `/v1/messages`, `/v1/tasks`), canonical model, transpilers, providers + mock upstreams, router (breaker, TTFT timer, failover), context compiler, pointer offloading, `flux_deref` loop, tool selection client, chaos decorator, scorer/cascade (stretch), SSE redaction (stretch).
**Decisions:** D1, D2, D4, D10, D11, D12, D14, D15, D19, D23, D24, D25.
**Layout:** `cmd/gateway`, `cmd/mockupstream`, `internal/{config,httpapi,canonical,transpile,provider,router,breaker,compiler,offload,deref,toolsel,session,chaos,scorer,redact,telemetry}`. See `docs/03-LLD.md`.
**Tests:** `go test -race ./...`; golden files in `testdata/` for transpilers.
**Must not live here:** embeddings or retrieval SQL (that's `retrieval-py`), benchmark logic (`evals`).
**Rules:** no third-party circuit-breaker library (D23); every upstream call is a traced span; no request bodies in logs.
