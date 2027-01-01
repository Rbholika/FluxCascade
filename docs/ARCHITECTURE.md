# FluxCascade architecture

One-page entry point. Detail lives in `02-HLD.md` (system views), `03-LLD.md` (packages, types, algorithms, sequences), `04-DATABASE-SCHEMA.md` (Postgres + Redis), `05-API-SPEC.md` (contracts) and `06-DECISIONS.md` (why). If this page and a detail doc disagree, the detail doc wins; fix this page.

## 1. What it is
An HTTP gateway between agents and LLM providers. Agents change only their base URL. On the way through, the gateway:
1. **shrinks the tool list** to what the task needs and what the caller may see,
2. **compiles a cache-friendly prompt** and replaces large tool outputs with references,
3. **routes** to a healthy provider, failing over before the first byte if the primary is slow or rate-limited,
4. **records everything** as traces and benchmark rows.

## 2. Containers
```mermaid
flowchart LR
  A[Agent / flux-bench<br/>Python] -->|OpenAI or Anthropic format| G
  subgraph G[gateway-go]
    direction TB
    H[HTTP API + auth] --> TS[Tool selection]
    TS --> C[Context compiler]
    C --> O[Offloader]
    O --> D[Deref loop]
    D --> R[Router: breaker + TTFT timer]
    R --> X[Chaos decorator]
    X --> T[Transpiler]
  end
  TS -->|once per task| RP[retrieval-py<br/>fastembed + hybrid SQL]
  RP --> PG[(Postgres<br/>tools, roles, embeddings)]
  TS <--> RD[(Redis<br/>task sets, refs, snapshots)]
  O <--> RD
  D <--> RD
  T --> M[Mock upstreams]
  T --> P1[(Groq · OpenAI format)]
  T --> P2[(Ollama · Anthropic format)]
  T -.eval only.-> P3[(Gemini)]
  G -.OTLP.-> J[Jaeger]
  RP -.OTLP.-> J
```

## 3. Request pipeline (one chat turn)
```mermaid
flowchart TD
  in([client request]) --> auth[Auth: API key → role mask from config]
  auth --> dec[Decode client format → canonical]
  dec --> sel{Strategy}
  sel -->|full_catalog| fc[client tools ∩ role]
  sel -->|per_turn| pt[retrieve on latest message]
  sel -->|per_task| pk[task set from Redis, or retrieve at task start]
  sel -->|core_plus_search| cs[core set + search_tools + discoveries]
  fc & pt & pk & cs --> rbac[Re-check every tool against role mask]
  rbac --> comp[Compile: sorted tools → static system → history, then prefix hash]
  comp --> off[Offload tool results over threshold → ref:// + projection]
  off --> loop[Deref loop, max 2 hops]
  loop --> route[Router: next healthy provider, transpile, start stream]
  route --> ttft{First event within SLA?}
  ttft -->|no, or 429/5xx| fo[Cancel, breaker failure, next provider]
  fo --> route
  ttft -->|yes| hdr[Write X-Flux headers, forward first event]
  hdr --> stream[Stream rest, mid-stream error → client-format error, no failover]
  stream --> tc{Model called flux_deref / search_tools?}
  tc -->|yes and hops left| loop
  tc -->|no| out([response in client format])
```

## 4. Components
| Component | Package / service | Responsibility | Key decisions |
|---|---|---|---|
| HTTP API + auth | `internal/httpapi` | OpenAI and Anthropic endpoint subsets, `/v1/tasks`, ops; API key → role mask | D25 |
| Canonical model | `internal/canonical` | Provider-neutral request, message, tool and event types | D2, D24 |
| Transpiler | `internal/transpile/{openai,anthropic}` | Wire ↔ canonical for requests, responses and SSE; tool-call ID mapping | D14 |
| Tool selection | `internal/toolsel` | Four strategies, task sets, role re-check | D1, D18 |
| Retrieval | `retrieval-py` | Query embedding + hybrid BM25/vector SQL with RRF and RBAC inside every CTE | D5, D9, D13 |
| Context compiler | `internal/compiler` | Deterministic prefix, canonical JSON schemas, prefix hash | D1, D10, D15 |
| Offloader | `internal/offload` | Content-addressed refs + projections | D12, D22 |
| Deref loop | `internal/deref` | Gateway-side `flux_deref` and `search_tools`, hop cap | D12 |
| Router | `internal/router` + `internal/breaker` | Candidate order, own circuit breaker, TTFT SLA, failover before first byte | D11, D23 |
| Providers | `internal/provider/*` | Groq, Ollama, Gemini, mock clients; error mapping | D17 |
| Chaos | `internal/chaos` | Seeded fault-injecting Provider decorator | D17 |
| Scorer / cascade | _(not built — planned `internal/scorer`, `router/cascade.go`)_ | Stretch (STEP-18+, deferred): concurrent draft + scorer with cancellation | D3, D4 |
| Redaction | _(not built — planned `internal/redact`)_ | Stretch (deferred): cross-chunk secret redaction | T4 |
| Telemetry | `internal/telemetry` | OTel traces, header writer | — |
| flux-bench + agent | `evals/` | Reference agent, mock MCP tools, scenarios, results, analysis | D8, D16, D19, D20 |

## 5. Data
| Store | Holds | Lifetime | Why there |
|---|---|---|---|
| Postgres (ParadeDB or pgvector image) | tool catalog, role definitions, embeddings, lexical indexes | durable | queried, transactional, RBAC and index in one query (D9, D13) |
| Redis | task tool sets, `ref://` blobs, last compiled snapshot | TTL + LRU cap | hot, temporary, key-addressed (D22) |
| Files in `evals/` | datasets and benchmark results (JSONL) | versioned in git | reproducibility (D8) |
| Client | the conversation transcript | owned by the client | gateway is history-stateless (D24) |

## 6. Invariants (each has a test)
1. A tool the caller's role can't see is never returned by retrieval and never sent upstream (M10 = 0).
2. The role mask comes only from server config, never from the request.
3. Failover happens only before the first event of an upstream call has been forwarded.
4. The same task tool set and system prompt always produce the same prefix bytes.
5. The same tool output always produces the same ref and projection; refs resolve only within their session.
6. The deref loop never exceeds its hop cap.
7. Unsupported input is rejected with 400, never silently dropped.
8. No response or action is ever cached (no semantic cache, D6).

## 7. Failure modes
| Failure | Detected by | Behavior |
|---|---|---|
| Primary returns 429 before first byte | provider error mapping | breaker failure (cooldown ≥ Retry-After), next provider |
| Primary slow (TTFT over SLA) | router timer | cancel attempt, next provider |
| Upstream dies mid-stream | stream error after first byte | client-format error event, no failover |
| All providers fail | router | 503 `all_providers_failed` with attempts |
| retrieval-py down | `/readyz`, request timeout | task start fails with 503; existing task sets in Redis keep working |
| Redis down | `/readyz` | per_task degrades to per_turn; refs unavailable so offloading is skipped (logged) |
| Deref limit reached | loop counter | final note to client, span flag |

## 8. Deployment (development)
Infra in Docker Compose (profiles `core`: Postgres + Redis, `obs`: Jaeger, all memory-capped); gateway, mock upstreams, retrieval-py and flux-bench run **natively on the host** (the measured machine is native Windows/amd64 driven from Git Bash, per `docs/18`; WSL2 also works); Ollama runs natively only for real-provider runs. Details and limits: `02-HLD.md` §2.3, `09-RESOURCE-BUDGET.md`.

## 9. Extension points
- New provider: implement `provider.Provider` (+ a transpiler if it's a new wire format).
- New retrieval mode: add a CTE in retrieval-py and a mode name; the ablation picks it up.
- New selection strategy: implement `toolsel.Strategy`; add it to the strategy-sweep scenario.
- New scorer _(planned, not built)_: implement `scorer.Scorer`; select with `FLUX_SCORER`.
- New chaos profile: config only.

## 10. Not in this architecture (v1)
Semantic cache, multi-tenant policy tables, TLS/OAuth, metrics stack, Kubernetes, document RAG. See `01-SCOPE.md` and `17-RISKS.md`.
