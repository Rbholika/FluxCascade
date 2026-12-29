# STEP 04: Passthrough route, OpenTelemetry, X-Flux headers
**Day 1 · 45 min · depends on: STEP-03, STEP-01 (obs) · VERIFY: V12**

## a) Goal and why it matters
The first end-to-end path (client → gateway → mock → client), traced. Every later feature hangs off this path, and every benchmark row will link to a trace. Interview angle: "How would you debug a slow request across services?" → one trace with child spans per hop.

## b) Files
`gateway-go/internal/telemetry/{otel.go,headers.go}`, `gateway-go/internal/httpapi/chat_openai.go` (+ test), `gateway-go/internal/router/router.go` (single-provider stub), `cmd/gateway/main.go` wiring, `.env.example` (OTEL endpoint already there).

## c) CODING-AGENT PROMPT
```
Implement STEP 04 of FluxCascade. Read CLAUDE.md, docs/11-OBSERVABILITY.md, docs/05-API-SPEC.md §5.1 (response headers), docs/03-LLD.md §3.6. Check V12 (OpenTelemetry Go SDK, OTLP HTTP exporter) and cite the URLs.

Requirements:
1. internal/telemetry: init a tracer provider with the OTLP HTTP exporter to OTEL_EXPORTER_OTLP_ENDPOINT; service.name=flux-gateway; if the endpoint is empty, use a no-op provider (tests must not need Jaeger). Shutdown flushes.
2. Wrap the HTTP server so each request gets a gateway.request span; propagate W3C traceparent on outbound calls (provider HTTP client) using the OTel HTTP instrumentation or manual propagation.
3. POST /v1/chat/completions (auth required): decode with transpile/openai (text only) → canonical → router stub that calls ONE configured provider (openaicompat → mock :8081, from FLUX_PROVIDERS config) → stream back to the client as OpenAI SSE (or a JSON body if stream=false).
   Write headers only after the first upstream event arrives (this is the hook that D11 uses later): X-Flux-Session-Id (generate if absent), X-Flux-Provider, X-Flux-Failover: 0, X-Flux-Attempts, X-Flux-Trace-Id.
   Spans: router.attempt with attrs flux.provider, flux.outcome, flux.ttft_ms.
4. Client disconnect cancels the upstream request (r.Context()).
5. Tests: handler with an httptest mock provider; headers present; trace ID header matches the span; client cancel propagates.

Acceptance criteria: with make up-obs, a curl through the gateway shows a trace with gateway.request → router.attempt in Jaeger.
```

## d) Verification
```bash
make test && make up-obs
make run-mock & FLUX_API_KEYS="devkey:1" OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318 make run-gw &
sleep 2
curl -sN -D - localhost:8080/v1/chat/completions -H "Authorization: Bearer devkey" \
  -H 'content-type: application/json' -d '{"model":"flux-auto","stream":true,"messages":[{"role":"user","content":"hello"}]}'
# expect X-Flux-Provider: mock-openai, X-Flux-Trace-Id: <id>; then open http://localhost:16686 and find the trace
kill %1 %2; make down
```

## e) Defend-it
- *Why write headers only after the first upstream event?* Headers can't change once sent; waiting until a provider has actually answered makes `X-Flux-Provider` truthful and enables failover before the first byte (D11).
- *Why a no-op tracer when no endpoint is set?* Tests and CI stay hermetic.
- *What does traceparent propagation buy you?* One trace across gateway, retrieval-py and providers.

## f) Commit and report
`feat(gateway): traced passthrough route with X-Flux headers` · Paste back: curl headers + a screenshot or text description of the Jaeger trace.
