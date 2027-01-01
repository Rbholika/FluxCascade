# 05 · API specification

## 5.1 Gateway (gateway-go, :8080)

### Authentication → role mask (D25)
`Authorization: Bearer <flux-api-key>` (OpenAI clients) or `x-api-key: <flux-api-key>` (Anthropic clients). Keys map to role masks in config (`FLUX_API_KEYS="key1:1,key2:6"`, compared in constant time). **The role mask is never taken from a client header.** Unknown key → 401.

### Request headers (optional)
| Header | Meaning |
|---|---|
| `X-Flux-Session-Id` | groups turns; generated if missing and returned |
| `X-Flux-Task-Id` | task boundary for `per_task` / `core_plus_search` |
| `X-Flux-Strategy` | override: `full_catalog` / `per_turn` / `per_task` / `core_plus_search` (bench only; ignored unless `FLUX_ALLOW_OVERRIDES=1`) |
| `X-Flux-Chaos` | bench only, same guard: chaos profile name |

### Response headers
| Header | Meaning |
|---|---|
| `X-Flux-Session-Id` | session used |
| `X-Flux-Task-Id` | task id used (per_task / core_plus_search) |
| `X-Flux-Role` | caller's resolved role name(s) |
| `X-Flux-Provider` | provider that served the first token |
| `X-Flux-Failover` | `0` or `1` |
| `X-Flux-Attempts` | e.g. `groq:ttft_timeout,ollama:ok` |
| `X-Flux-Strategy` | strategy applied |
| `X-Flux-Tools-Sent` | number of tool schemas sent upstream |
| `X-Flux-Prefix-Hash` | first 12 hex chars of the stable prefix hash |
| `X-Flux-Offloaded-Bytes` | bytes replaced by refs in this request |
| `X-Flux-Deref-Hops` | deref hops taken (see note) |
| `X-Flux-Trace-Id` | OTel trace ID |
| `X-Flux-Hedged` | `1` when the route raced a hedged request (D28); absent otherwise |
| `X-Flux-Hedge-Winner` | provider whose first byte won the race (set only when hedged) |

That is the full set of response headers the gateway writes (`X-Flux-Chaos` and `X-Flux-Debug-Timing` are *request* headers only). The last two rows appear only when cache-aware hedging is enabled (D28, off by default) and a hedge actually fired. Deref hops happen after the response headers are sent, so the **final** count is also emitted in a closing SSE comment line `: flux deref_hops=N` and on the trace; the `X-Flux-Deref-Hops` header carries the count known at header-flush time.

### Cache-aware hedged requests (D28, opt-in)
Off by default. When `FLUX_HEDGE_ENABLED=1`, a route may start a second attempt on the next eligible provider if the primary has not produced its first byte within a delay. The delay is a percentile of the primary's observed TTFT, chosen by whether the request's `prefix_hash` is *warm* (the same provider served that prefix within `FLUX_HEDGE_WARM_TTL`): warm → p99, cold/unknown → p95. Before `FLUX_HEDGE_MIN_SAMPLES` TTFT samples exist for a provider, an operator `FLUX_HEDGE_STATIC_DELAY_MS` is used instead (no default — without it, hedging stays off until samples accrue). The hedge never fires after the first byte (D11), never into an open breaker, and is rate-capped by `FLUX_HEDGE_BUDGET` (fraction of routes, default 0.05). The loser is cancelled on the winner's first content-bearing event. `FLUX_HEDGE_SKIP_WARM=1` suppresses hedging on warm prefixes entirely. Hedging is mock-only in v1 (it consumes backup quota); real-provider hedging waits for a later ADR.

### `POST /v1/chat/completions`: OpenAI-compatible subset
Supported: `model` (mapped through config aliases; `flux-auto` = router decides), `messages` (system/user/assistant/tool; text content and tool calls), `tools` (function type), `tool_choice` (`auto` | `none` | named), `max_tokens`, `temperature`, `stream`. Unsupported fields → 400 naming the field (never silently dropped). The client's `tools` are the **candidate universe**, intersected with what the caller's role may see. VERIFY field shapes: https://platform.openai.com/docs/api-reference/chat

**Usage.** The response `usage` object carries `prompt_tokens`, `completion_tokens`, `total_tokens`, and the gateway's own `cached_input_tokens` (the provider's prompt-cache hit, decoded from `usage.prompt_tokens_details.cached_tokens`; `0` when the provider reports none — 61523f7, incident [C8]). **Provider signatures.** A tool call's opaque provider signature (e.g. Gemini 3's `extra_content.google.thought_signature`) is carried through to the client unchanged and, on a follow-up turn, back upstream — required for Gemini multi-turn tool use (incident [F1]).

### `POST /v1/messages`: Anthropic-compatible subset
Supported: `model`, `system` (string or text blocks), `messages` (text, `tool_use`, `tool_result` blocks), `tools`, `tool_choice`, `max_tokens`, `temperature`, `stream`. Unsupported block types (image, document, thinking) → 400. VERIFY: https://docs.claude.com/en/api/messages

### `POST /v1/tasks`
```json
// request
{ "session_id": "optional", "intent": "triage the payment-service 5xx spike", "strategy": "per_task", "k": 8 }
// response
{ "session_id": "s_…", "task_id": "t_…", "strategy": "per_task",
  "tools": [{"name": "…", "score": 0.0, "lex_rank": 1, "vec_rank": 3}],
  "timings_ms": {"embed": 0, "sql": 0, "retrieval_total": 0, "gateway_total": 0} }
```

### Ops endpoints
`GET /healthz` (liveness) · `GET /readyz` (Redis + retrieval reachable) · `GET /debug/breakers` (state per provider; only when `FLUX_DEBUG=1`).

### Errors
The error body follows the **client's** format (OpenAI-style `{"error":{...}}` or Anthropic-style `{"type":"error","error":{...}}`; VERIFY shapes). The gateway adds `flux_code`:
| flux_code | HTTP | When |
|---|---|---|
| `unauthorized` | 401 | unknown API key |
| `unsupported_field` | 400 | field or block type outside the subset |
| `rate_limited` | 429 + `Retry-After` | **every** attempt was a 429 before the first byte; the client sees a 429 (not a 503) so it can pace and retry (incident [C6]) |
| (upstream 4xx) | that 4xx | a real upstream 4xx (e.g. Gemini `400`) is returned with its own status and reason, never collapsed to 503 (incident [C5]) |
| `all_providers_failed` | 503 | every candidate failed before the first byte (and not every failure was a 429) |
| `retrieval_unavailable` | 503 | retrieval-py unreachable at task start, so no tool set could be selected (STEP-09; a Redis outage instead degrades to `per_turn`) |
| `upstream_midstream` | n/a (in stream) | upstream died after the first byte |
| `deref_limit` | n/a (final note) | max hops reached |
| `body_too_large` | 413 | over `FLUX_MAX_BODY_BYTES` |

## 5.2 Retrieval service (retrieval-py, :8090)

### `POST /v1/retrieve`
```json
// request
{ "query": "list open PRs for repo", "role_mask": 1, "k": 8,
  "mode": "hybrid", "candidate_depth": 50 }
// mode: hybrid | bm25 | fts_and | fts_or | vector
// response
{ "tools": [ {"name": "github__list_pull_requests", "description": "…",
              "input_schema": {}, "rrf": 0.0, "lex_rank": 1, "vec_rank": 2} ],
  "mode": "hybrid",
  "timings_ms": {"embed": 0.0, "sql": 0.0, "total": 0.0} }
```
`role_mask` must be non-zero, else 400. The service trusts the gateway on the internal network only (bound to localhost in v1).

### `POST /v1/embed`
`{"texts": ["…"]}` → `{"model": "BAAI/bge-small-en-v1.5", "dim": 384, "vectors": [[…]]}`. Max batch is config.

### `GET /healthz`
`{"status": "ok", "model_loaded": true}`

## 5.3 Mock upstream (gateway-go/cmd/mockupstream)
- `:8081` speaks the OpenAI chat format; `:8082` speaks the Anthropic messages format (same subset as above).
- Deterministic by `seed`. Knobs per request via header `X-Mock-Profile` or global env: `ttft_ms`, `tokens`, `p429`, `retry_after_s`, `p_midstream_cut`, `tool_call` (emit a scripted tool call), `usage_input_tokens` (computed from the request byte length with a fixed ratio, labeled "mock tokens").
- Scripted mode: reads `evals/data/tasks/*` scripts so the reference agent can run fully offline.

## 5.4 Flux tools injected by the gateway
| Tool | Input schema (summary) | Handled by |
|---|---|---|
| `flux_deref` | `{ref: string, path?: string (JSONPath subset: .key, [i]), max_chars?: int}` | gateway deref loop |
| `search_tools` | `{query: string, k?: int}` | gateway (core_plus_search only): runs retrieval and appends the found tools to the task set |
