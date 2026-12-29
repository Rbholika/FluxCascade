# 11 · Observability

OpenTelemetry traces → OTLP/HTTP → Jaeger (profile `obs`). No metrics stack in v1 (benchmarks are the metrics). Logs: `log/slog` JSON with `trace_id`; never bodies, keys or tool outputs.

## Span tree (one chat turn)
```
gateway.request                      attrs: client_format, session_id, task_id, strategy
├─ auth.resolve_role                 attrs: role_mask (number only)
├─ toolsel.select                    attrs: strategy, tools_sent, cache_hit(task set)
│  └─ retrieval.http                 → retrieval-py: retrieve (embed, sql child spans; traceparent propagated)
├─ compiler.compile                  attrs: prefix_hash, prefix_bytes
├─ offload.apply                     attrs: refs_created, bytes_offloaded
├─ deref.loop                        attrs: hops, limit_hit
│  └─ router.route (per hop)
│     ├─ router.attempt              attrs: provider, outcome(ok|ttft_timeout|429|5xx|breaker_open), ttft_ms
│     └─ router.attempt …
└─ response.stream                   attrs: events, midstream_error
```
## Conventions
- Span names `component.action`; attribute keys `flux.*` for ours.
- The trace ID is returned in `X-Flux-Trace-Id`; flux-bench stores it per row so any number links to a trace.
- Sampling: always-on in dev (low volume).
- README gets two Jaeger screenshots: a normal turn and a failover turn.
