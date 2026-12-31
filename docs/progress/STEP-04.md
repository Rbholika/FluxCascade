# STEP 04: Traced passthrough route with X-Flux headers

## Built
- `internal/telemetry`: `Init()` installs an OTLP/HTTP tracer provider when `OTEL_EXPORTER_OTLP_ENDPOINT` is set, else a no-op (hermetic tests); W3C propagator always set; `NewTransport` instruments the outbound HTTP client; `TraceIDFromContext` + X-Flux header name constants.
- `internal/httpapi`: new `traceSpan` middleware starts the `gateway.request` span (continuing any incoming traceparent) as the outermost layer; access log now carries `trace_id`; `POST /v1/chat/completions` handler (auth-required) decodes OpenAI → canonical → router → streams back as OpenAI SSE (or a JSON body when `stream=false`). X-Flux headers (`Session-Id`, `Provider`, `Failover:0`, `Attempts`, `Trace-Id`) are written **only after the first upstream event** (the D11 hook). Mid-stream error → client-format error event, no failover.
- `internal/router`: single-provider stub. `Route` opens a `router.attempt` span (attrs `flux.provider`, `flux.outcome`, `flux.ttft_ms`), reads the first event (the TTFT/point-of-no-return), and returns a `peekStream` that replays it. `outcomeFor` classifies 429/5xx/error.
- `internal/config`: `FLUX_PROVIDERS` parsing (`name=,wire=,url=,model=` per provider, `;`-separated); default = one `mock-openai` → `http://127.0.0.1:8081`.
- `cmd/gateway`: wires telemetry + providers + router; outbound client uses the instrumented transport.
- Makefile: `run-gw` already present.

## VERIFY checked (URLs cited in telemetry code)
- **V12 OTel Go** (`opentelemetry.io/docs/languages/go`, `pkg.go.dev/...otlptracehttp`, `...otelhttp`): exporter import path + `otlptracehttp.New(ctx)` (reads `OTEL_EXPORTER_OTLP_ENDPOINT`; `http://` scheme ⇒ plaintext, no `WithInsecure`); `sdktrace.NewTracerProvider`/`WithBatcher`/`WithResource`; `resource.New`+service.name; `otelhttp.NewTransport(base) http.RoundTripper`; Jaeger OTLP HTTP :4318. Jaeger v2 query API is `/api/v3`.

## Verification (trimmed raw output)
- `make lint test` green; `go vet`/gofmt clean.
- Live (gateway + mock + Jaeger, `OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318`):
  - Response headers: `HTTP/1.1 200`, `X-Flux-Provider: mock-openai`, `X-Flux-Failover: 0`, `X-Flux-Attempts: mock-openai:ok`, `X-Flux-Session-Id: s_…`, `X-Flux-Trace-Id: 1b83fc8d…`.
  - Jaeger `/api/v3/traces?query.service_name=flux-gateway` → spans `gateway.request`, `router.attempt`, `POST` (outbound) — the expected tree.
- Unit tests: headers present; `X-Flux-Trace-Id` equals the `gateway.request` span's trace ID (in-memory exporter); client-cancel propagates (handler returns after ctx cancel).

## Deviations / notes
- **D26 (new ADR):** the go.mod directive moved 1.23 → **1.26**. The OTel OTLP exporter transitively requires `grpc-gateway v2.34.0` and `golang.org/x/net v0.63.0`, both needing go 1.26; `go mod tidy` forces it. Ritwik approved the bump (keep current OTel). CI selects Go via `go-version-file`, so it installs 1.26 automatically; preflight (≥1.23) still passes.
- otelhttp v0.73 names its own server span by semconv, not the operation string, so the `gateway.request` span is started explicitly in middleware (also matches docs/11's span tree).
- Router is a single-provider stub; breaker + real failover land in STEP-13.

## Teach-back (3 choices, ≤ 3 lines each)
1. **Headers after the first upstream event.** The router reads the first event before `Route` returns; the handler writes X-Flux-* only then, so `X-Flux-Provider` is always truthful and failover-before-first-byte (D11) stays possible.
2. **No-op tracer without an endpoint.** `telemetry.Init` returns a no-op provider when `OTEL_EXPORTER_OTLP_ENDPOINT` is unset, so tests and CI never need Jaeger; the trace-id test installs its own in-memory exporter.
3. **One toolchain bump absorbs the OTel dep tree (D26).** Rather than freeze observability deps or hand-roll an exporter, the directive moved to 1.26 — a single, explicit, documented decision.

## Defend-it (answered with what we built)
- *Why write headers only after the first upstream event?* `Route` blocks on `es.Next` (the TTFT point) and returns a `peekStream`; the handler sets headers after that, so a pre-first-byte failure would still be swappable for another provider (D11).
- *Why a no-op tracer when no endpoint is set?* `Init` short-circuits to a no-op provider on an empty `OTEL_EXPORTER_OTLP_ENDPOINT`, keeping `go test`/CI hermetic.
- *What does traceparent propagation buy you?* `traceSpan` extracts an incoming traceparent and the instrumented transport injects it outbound, so one trace spans gateway → upstream (and later retrieval-py), as seen in Jaeger (`gateway.request → router.attempt → POST`).

## Numbers produced
None.
