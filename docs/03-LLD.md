# 03 · Low-level design (LLD)

Type sketches here are **design intent**, not final code. Field names that mirror provider wire formats must be confirmed against the provider docs (VERIFY list, `08-PROVIDERS.md`) when each adapter is written.

## 3.1 Go package layout
```
gateway-go/
  cmd/gateway/main.go          wiring only
  cmd/mockupstream/main.go     OpenAI + Anthropic format mocks with chaos knobs
  internal/
    config/       env → Config struct, validated once at startup
    httpapi/      handlers, middleware (auth → role mask, request ID, size limits)
    canonical/    provider-neutral Request, Message, Part, Tool, Event, Usage
    transpile/    openai/ and anthropic/: wire ↔ canonical (requests, responses, SSE)
    provider/     Provider interface; groq, ollama, gemini, mock adapters
    chaos/        Provider decorator: inject 429 / TTFT delay / mid-stream cut
    breaker/      circuit breaker (own implementation, D23)
    router/       candidate order, TTFT timer, failover-before-first-byte
    toolsel/      retrieval client, strategies, task tool-set cache
    compiler/     stable-prefix ordering
    offload/      content-addressed ref:// blobs + projections
    deref/        bounded flux_deref loop
    session/      Redis store: task tool sets, refs, last compiled snapshot
    telemetry/    OTel setup, span helpers, header writer
    # PLANNED, not in the tree (stretch STEP-18+):
    #   scorer/     Scorer interface, heuristic, ollama, (jev)
    #   redact/     SSE secret redaction with cross-chunk window
```
Dependency rule: `httpapi → {toolsel, compiler, deref, router} → {provider, transpile, session} → canonical`. Nothing imports `httpapi`. `canonical` imports nothing internal.

### Gateway component diagram (one chat turn)
Each node is a real package under `gateway-go/internal/`; dashed nodes are out-of-process.
```mermaid
flowchart TB
  subgraph gw["gateway-go/internal"]
    direction TB
    httpapi["httpapi<br/>handlers + auth→role mask"]
    transpile["transpile/{openai,anthropic}<br/>wire ↔ canonical + SSE"]
    toolsel["toolsel<br/>4 strategies + task-set cache"]
    compiler["compiler<br/>stable-prefix + prefix hash"]
    offload["offload<br/>ref:// blobs + projections"]
    deref["deref<br/>flux_deref loop (≤2 hops)"]
    router["router<br/>candidate order + TTFT timer"]
    breaker["breaker<br/>circuit breaker (per provider)"]
    chaos["chaos<br/>Provider decorator (bench)"]
    provider["provider/*<br/>groq · ollama · gemini · mock"]
    session["session<br/>Redis store"]
    canonical["canonical<br/>neutral types"]
    telemetry["telemetry<br/>OTel + X-Flux header writer"]
  end
  RET["retrieval-py :8090"]:::ext
  RDB[("Redis")]:::ext
  UP["upstream provider / mock"]:::ext
  JG["Jaeger :4318"]:::ext

  httpapi --> transpile --> canonical
  httpapi --> toolsel --> RET
  toolsel <--> session
  httpapi --> compiler --> offload
  offload <--> session
  offload --> router
  router --> breaker
  router --> chaos --> provider --> UP
  router -->|model returned flux_deref| deref
  deref -->|re-call, max 2 hops| router
  deref <--> session
  session <--> RDB
  httpapi -.-> telemetry -.-> JG
  classDef ext stroke-dasharray:4 3;
```

## 3.2 Core types (sketch)
```go
package canonical

type Role string // "system" | "user" | "assistant" | "tool"

type PartType string // "text" | "tool_call" | "tool_result"

type Part struct {
    Type       PartType
    Text       string
    ToolCall   *ToolCall
    ToolResult *ToolResult
}

type ToolCall struct {
    ID        string          // normalized; original kept in OrigID
    OrigID    string
    Name      string
    Arguments json.RawMessage // JSON object
}

type ToolResult struct {
    CallID  string
    Content string // after offloading may be a projection + ref
    IsError bool
    RefID   string // set when offloaded
}

type Message struct {
    Role  Role
    Parts []Part
}

type Tool struct {
    Name        string
    Description string
    InputSchema json.RawMessage // JSON Schema object
    Source      string          // "mcp:<server>" | "synthetic" | "flux"
}

type Request struct {
    SessionID, TaskID string
    System            string
    Tools             []Tool
    Messages          []Message
    MaxTokens         int
    Temperature       *float64
    Stream            bool
    ClientFormat      WireFormat // where the request came from
}

type EventType string // "text_delta" | "tool_call" | "usage" | "done" | "error"

type Event struct {
    Type     EventType
    Text     string
    ToolCall *ToolCall
    Usage    *Usage
    Err      error
}

type Usage struct {
    InputTokens, OutputTokens, CachedInputTokens int // cached = 0 if the provider doesn't report it
    Provider, Model                              string
}
```

## 3.3 Interfaces
```go
package provider
type Provider interface {
    Name() string
    Wire() canonical.WireFormat           // OpenAI | Anthropic | Gemini
    Stream(ctx context.Context, req *canonical.Request) (EventStream, error)
}
type EventStream interface {
    Next(ctx context.Context) (canonical.Event, error) // io.EOF at end
    Close() error
}

// errors the router understands
var ErrRateLimited = errors.New("rate limited")   // 429, carries RetryAfter
var ErrUpstream    = errors.New("upstream error") // 5xx / connection

package toolsel
type Retriever interface {
    Retrieve(ctx context.Context, q Query) (Result, error) // HTTP to retrieval-py
}
type Strategy interface {
    Name() string // "per_turn" | "per_task" | "core_plus_search"
    Tools(ctx context.Context, req *canonical.Request, caller Caller) ([]canonical.Tool, error)
}

package session
type Store interface {
    GetTaskTools(ctx context.Context, sessionID, taskID string) ([]canonical.Tool, bool, error)
    PutTaskTools(ctx context.Context, sessionID, taskID string, tools []canonical.Tool) error
    PutRef(ctx context.Context, sessionID string, content []byte) (refID string, err error)
    GetRef(ctx context.Context, sessionID, refID string) ([]byte, error)
    PutSnapshot(ctx context.Context, sessionID string, req *canonical.Request) error
}

package scorer // stretch
type Decision struct { Tier string; Confidence float64; Reason string } // Tier: "cheap" | "frontier"
type Scorer interface {
    Name() string
    Score(ctx context.Context, req *canonical.Request) (Decision, error)
}
```

## 3.4 Class diagram
```mermaid
classDiagram
  direction LR
  class Provider {
    <<interface>>
    +Name() string
    +Wire() WireFormat
    +Stream(ctx, Request) EventStream
  }
  class GroqProvider
  class OllamaProvider
  class GeminiProvider
  class MockProvider
  class ChaosProvider {
    -inner Provider
    -p429 float64
    -ttftDelay Duration
    -seed int64
  }
  Provider <|.. GroqProvider
  Provider <|.. OllamaProvider
  Provider <|.. GeminiProvider
  Provider <|.. MockProvider
  Provider <|.. ChaosProvider
  ChaosProvider o-- Provider : decorates

  class Breaker {
    -state State
    -failures int
    -openedAt Time
    +Allow() bool
    +Success()
    +Failure()
  }
  class Router {
    -candidates []Candidate
    -ttftSLA Duration
    +Route(ctx, Request, Sink) RouteResult
  }
  class Candidate {
    +Provider Provider
    +Breaker Breaker
  }
  Router o-- Candidate
  Candidate o-- Provider
  Candidate o-- Breaker

  %% provider/provider.go: typed upstream errors the router classifies
  class RejectedError {
    +Status int
    +Message string
  }
  class RateLimitError {
    +RetryAfter Duration
  }
  note for RejectedError "provider.go:49 — a real upstream 4xx is returned with its status (C5), never collapsed to 503"
  note for RateLimitError "provider.go:73 + ErrRateLimited — if EVERY attempt is a 429 the Router returns 429 + max(Retry-After) (C6), else all_providers_failed 503"
  Router ..> RejectedError : classifies
  Router ..> RateLimitError : aggregates

  class Transpiler {
    <<interface>>
    +DecodeRequest(body) Request
    +EncodeRequest(Request) body
    +DecodeStream(reader) EventStream
    +EncodeEvent(Event) bytes
  }
  class OpenAITranspiler
  class AnthropicTranspiler
  Transpiler <|.. OpenAITranspiler
  Transpiler <|.. AnthropicTranspiler

  class Compiler { +Compile(Request) Request }
  class Offloader { -store Store; -threshold int; +Offload(ctx, Request) Request }
  class DerefLoop { -maxHops int; +Run(ctx, Request, Router, Sink) }
  class Strategy {
    <<interface>>
    +Tools(ctx, Request, Caller) []Tool
  }
  class Store { <<interface>> }
  class RedisStore
  Store <|.. RedisStore
  Offloader --> Store
  DerefLoop --> Router
  DerefLoop --> Store

  class Scorer { <<interface>> +Score(ctx, Request) Decision }
  class HeuristicScorer
  class OllamaScorer
  class JevScorer
  Scorer <|.. HeuristicScorer
  Scorer <|.. OllamaScorer
  Scorer <|.. JevScorer
  note for Scorer "PLANNED, NOT BUILT (stretch STEP-18+): no internal/scorer package exists yet"
```
> The `Scorer` hierarchy above is a **planned** design (D3/D4 stretch); there is no `internal/scorer` package in the tree. Everything else in this diagram maps to a real package under `gateway-go/internal/`.

## 3.5 Circuit breaker (D23)
```mermaid
stateDiagram-v2
  [*] --> Closed
  Closed --> Open: consecutive failures ≥ threshold
  Open --> HalfOpen: cooldown elapsed
  HalfOpen --> Closed: probe succeeds
  HalfOpen --> Open: probe fails
  Closed --> Closed: success resets failure count
```
- What counts as a failure: 429, 5xx, connection error, TTFT SLA exceeded. A 4xx caused by the request (400/401/422) is **not** a provider failure.
- Half-open allows exactly one in-flight probe (atomic flag).
- A 429 with `Retry-After` sets the cooldown to `max(cooldown, retryAfter)`.
- Thread-safe with `sync.Mutex`. The clock is injected so tests are deterministic.
- Config: `FLUX_BREAKER_FAILURES`, `FLUX_BREAKER_COOLDOWN_MS`.

## 3.6 Router: failover before the first byte (D11)
```text
Route(ctx, req, sink):
  attempts = []
  for cand in candidates:
      if !cand.Breaker.Allow(): attempts += skip(cand); continue
      wireReq = transpile(req, cand.Provider.Wire())
      actx, cancel = context.WithCancel(ctx)
      stream, err = cand.Provider.Stream(actx, req)
      if err: cand.Breaker.Failure(); attempts += fail; cancel(); continue
      first, err = waitFirstEvent(actx, stream, ttftSLA)   // timer starts at request send
      if err (timeout | 429 | 5xx):
          cancel(); cand.Breaker.Failure(); attempts += fail; continue   // nothing forwarded yet
      sink.WriteHeaders(provider=cand, attempts, failover=len(attempts)>0)
      sink.Write(first)                      // ← point of no return for THIS upstream call
      for ev in stream: sink.Write(ev)       // mid-stream error → sink.WriteError, no failover
      cand.Breaker.Success(); return
  sink.WriteError(503, attempts)
```
Notes:
- The point of no return is per upstream call. In a deref loop, hop 2 is a new upstream call, so it may fail over again even though the client already has bytes. Text was never duplicated.
- Headers are written only after a provider produced its first event, so `X-Flux-Provider` and `X-Flux-Failover` are always true.
- Every attempt is a child span `router.attempt` with `provider`, `outcome`, `ttft_ms`.

## 3.6a Cache-aware hedged requests (D28, opt-in, off by default)
When `FLUX_HEDGE_ENABLED=1`, `Route` dispatches to a concurrent path `routeHedged`; otherwise it runs the unchanged sequential loop above byte-for-byte. The hedged path consumes each candidate's `Breaker.Allow()` exactly once (like the sequential loop), starts the primary, and after a delay may start **one** hedge on the next eligible provider. The delay is a percentile of the primary's observed TTFT, picked by prefix warmth (warm→p99, cold→p95); before `min_samples` it uses the operator static delay, and if none is set hedging stays off. A rolling budget caps the hedge rate. The first attempt to emit a **content-bearing** first event wins; the loser's context is cancelled and reaped (no goroutine/stream leak). Pre-first-byte failures fail over exactly as the sequential path does, preserving all-429 → 429.

```mermaid
sequenceDiagram
  participant C as client
  participant G as gateway (routeHedged)
  participant P1 as primary
  participant P2 as backup (hedge)
  C->>G: POST /v1/chat/completions
  G->>P1: Stream (primary, Allow() consumed)
  Note over G: warm? p99 : p95 delay timer starts
  alt primary first byte before delay
    P1-->>G: first content event
    Note over G: no hedge fired (X-Flux-Hedged absent)
    G-->>C: stream primary
  else delay elapses (budget ok, breaker closed)
    G->>P2: Stream (hedge, Allow() consumed)
    P2-->>G: first content event (wins)
    G--xP1: cancel loser ctx, reap
    Note over G: X-Flux-Hedged: 1, winner=backup
    G-->>C: stream backup
  end
```
Headers: `X-Flux-Hedged: 1` and `X-Flux-Hedge-Winner` are set only when a hedge fired. Spans: `router.hedge` (`fired`, `warm`, `delay_ms`, `suppressed`) and `router.hedge.reap` (`cancel_latency_ms`). Warmth is recorded asynchronously to Redis (`flux:serve:{prefix}` = winning provider, TTL = warm window) by the HTTP layer after each route; the router's `WarmOracle` reads it. Mock-only in v1 (quota); see the hedge-sweep results in `evals/results/hedge-sweep.jsonl`.

## 3.7 Tool selection strategies (D1)
| Strategy | When retrieval runs | Tools sent to model | Cache behavior |
|---|---|---|---|
| `full_catalog` (baseline) | never | all tools the caller may see | stable but huge |
| `per_turn` | every turn on the latest user message | top-k | prefix changes almost every turn |
| `per_task` | at task start (`X-Flux-Task-Id` new) | top-k, frozen for the task | stable within a task |
| `core_plus_search` | at task start + when the model calls `search_tools` | core set + `search_tools` + `flux_deref` + appended discoveries | stable until a discovery is appended |
- The task boundary is explicit (`X-Flux-Task-Id` or `POST /v1/tasks`). There is no embedding-based intent-shift detection in v1, so behavior stays deterministic (logged as future work).
- `flux_deref` is always in the tool set whenever offloading is on.
- Degradation: if Redis is unreachable, `per_task` and `core_plus_search` fall back to `per_turn` and offloading is skipped for that request (logged and span attribute `flux.degraded=true`); if retrieval-py is unreachable at task start, the request fails with 503.
- Tools are sorted deterministically (by name) inside the set, so the same set always gives the same prefix bytes.

## 3.8 Context compiler: stable-prefix ordering
Order of the compiled request: **tools (sorted) → system (static part) → conversation history → current turn**.
- Volatile values (timestamps, request IDs, retrieval scores) are never placed in tools or system.
- The system prompt is split into a static part and a dynamic suffix; the suffix goes at the end of the system or into the latest user turn.
- JSON schemas are re-serialized canonically (sorted keys, no whitespace), so equal schemas give equal bytes.
- Output: the compiled canonical request + a `prefix_hash` (SHA-256 of tools + system bytes) recorded in a span attribute and in bench results. The bench uses it to count cache-eligible turns.

## 3.9 Pointer offloading (content-addressed)
- A tool result over `FLUX_OFFLOAD_THRESHOLD_BYTES` is stored in Redis at `flux:ref:{session}:{sha256(content)[:16]}` with a TTL.
- Its content is replaced with a projection: `ref://<id>` + byte size + content type + a preview (first N chars, or for JSON the top-level keys with value types/lengths) + the instruction "call flux_deref(ref, path?, max_chars?) to read more".
- **Content addressing means the client resending the same big output every turn produces the same ref and the same bytes**, which keeps the prefix stable across turns.
- Refs are namespaced by session; `flux_deref` from another session returns "not found" (see `12-SECURITY.md`).

## 3.10 Deref loop (D12)
```text
for hop in 0..maxHops:            // maxHops = 2
    result = Route(ctx, req, bufferedSink)  // tool calls are buffered; text deltas stream through
    derefCalls, clientCalls = split(result.toolCalls)
    if len(derefCalls) == 0: forward clientCalls; return
    if hop == maxHops:
        return the assistant turn to the client with a final text note
        "deref limit reached" and span attribute deref.limit_hit=true; return
    for c in derefCalls: append tool_result(GetRef(c.ref, c.path, c.max_chars))
    append assistant turn + deref results to req.Messages
// mixed calls: deref ones are resolved first, then the loop continues; client calls
// returned by the final hop go to the client
```

## 3.11 Transpiler rules (D14)
| Concept | OpenAI chat format | Anthropic messages format | Canonical |
|---|---|---|---|
| System prompt | message with role `system` | top-level `system` | `Request.System` |
| Assistant tool call | `tool_calls[]` on the assistant message | `tool_use` content block | `Part{tool_call}` |
| Tool result | message with role `tool` + `tool_call_id` | `tool_result` block inside a `user` message | `Part{tool_result}` in a `tool` message |
| Tool schema | `tools[].function.{name,description,parameters}` | `tools[].{name,description,input_schema}` | `Tool` |
| Streaming | SSE `data:` chunks, `[DONE]` sentinel | SSE named events | `Event` stream |
All rows: VERIFY exact field names and stream event names against the docs when implementing.
- Consecutive same-role messages are merged when the target requires alternation.
- Tool-call IDs: keep the original ID if it satisfies the target's ID format; otherwise map it to `fc_<n>` and keep a per-request map (VERIFY each provider's ID format rules).
- Not supported: images, audio, thinking/reasoning blocks (dropped and counted in the failover tax), provider-specific caching fields.
- Golden tests: OpenAI → canonical → Anthropic → canonical → OpenAI must round-trip to the same canonical value.

## 3.12 Speculative cascade (stretch, D4)
```mermaid
sequenceDiagram
  participant G as Gateway
  participant S as Scorer
  participant T1 as Tier-1 (cheap)
  participant F as Frontier
  par concurrently
    G->>S: Score(req) within scorer budget
  and
    G->>T1: Stream(req) draft, buffered
  end
  alt scorer says cheap (or scorer timeout + heuristic says cheap)
    G-->>G: flush buffered draft, continue streaming
  else scorer says frontier
    G->>T1: cancel(ctx)
    G->>F: Stream(req)
  end
```

## 3.13 SSE redaction guard (stretch)
- Keep a tail buffer of `maxPatternLen - 1` chars; on each chunk, scan `tail + chunk`, redact matches, emit everything except the new tail; flush the tail at stream end.
- Patterns: provider key prefixes, JWTs, PEM headers, AWS-style keys (pattern list in config, not hard-coded claims about formats).
- Test: a secret split at every possible offset across two chunks is always redacted.

## 3.14 Sequence diagrams

### Task start and tool selection
```mermaid
sequenceDiagram
  participant A as Agent
  participant G as Gateway
  participant R as retrieval-py
  participant P as Postgres
  participant D as Redis
  A->>G: POST /v1/tasks {intent} + API key
  G->>G: API key → role mask
  G->>R: POST /v1/retrieve {query, role_mask, k, mode}
  R->>R: embed query (fastembed)
  R->>P: hybrid SQL (BM25 CTE + vector CTE, RBAC in both, RRF)
  P-->>R: ranked tools
  R-->>G: tools + timings_ms {embed, sql, total}
  G->>D: SET flux:task:{session}:{task} tools (TTL)
  G-->>A: {task_id, tools[]}
```

### Normal turn with offloading
```mermaid
sequenceDiagram
  participant A as Agent
  participant G as Gateway
  participant D as Redis
  participant U as Upstream
  A->>G: POST /v1/chat/completions (full history, X-Flux-Task-Id)
  G->>G: decode → canonical
  G->>D: GET task tools
  G->>G: replace tools with task set, compile stable prefix
  G->>D: PutRef for large tool results (content-addressed)
  G->>U: Stream(compiled request in upstream wire format)
  U-->>G: first token (within SLA)
  G-->>A: headers X-Flux-* + streamed tokens (client format)
```

### TTFT timeout → failover before first byte
```mermaid
sequenceDiagram
  participant A as Agent
  participant G as Gateway
  participant P1 as Primary (Groq)
  participant P2 as Backup (Ollama)
  A->>G: chat request
  G->>P1: Stream (OpenAI format)
  Note over G: TTFT timer starts
  G--xP1: SLA exceeded → cancel ctx, breaker.Failure()
  G->>P2: Stream (Anthropic format, transpiled)
  P2-->>G: first token
  G-->>A: X-Flux-Provider: ollama, X-Flux-Failover: 1, tokens
```

### Error after first byte (no failover)
```mermaid
sequenceDiagram
  participant A as Agent
  participant G as Gateway
  participant P1 as Primary
  A->>G: chat request
  G->>P1: Stream
  P1-->>G: tokens...
  G-->>A: tokens...
  P1--xG: connection reset mid-stream
  G-->>A: error event in client format (no provider switch)
```

### flux_deref loop
```mermaid
sequenceDiagram
  participant A as Agent
  participant G as Gateway
  participant D as Redis
  participant U as Upstream
  A->>G: chat request
  G->>U: Stream (hop 0)
  U-->>G: tool_call flux_deref(ref://abc, path=".items[0]")
  G->>D: GET ref (session-scoped)
  G->>U: Stream (hop 1, + deref result)
  U-->>G: final answer / client tool calls
  G-->>A: streamed response
```

### All attempts rate-limited → 429 + Retry-After (incident C6)
```mermaid
sequenceDiagram
  participant A as Agent
  participant G as Gateway router
  participant P1 as Primary
  participant P2 as Backup
  A->>G: chat request
  G->>P1: Stream
  P1-->>G: 429 Retry-After 5
  Note over G: breaker.Failure(5s) sets cooldown to max(cooldown, 5s)
  G->>P2: Stream (failover, before first byte)
  P2-->>G: 429 Retry-After 7
  Note over G: every attempt was ErrRateLimited, so the<br/>aggregate is rate_limited, not all_providers_failed
  G-->>A: 429 rate_limited + Retry-After 7
```

### Gemini thought_signature round-trip (incident F1)
```mermaid
sequenceDiagram
  participant A as Agent
  participant G as Gateway
  participant Ge as Gemini
  A->>G: turn 1 (tool request)
  G->>Ge: EncodeRequest (canonical → OpenAI wire)
  Ge-->>G: tool_call + extra_content.google.thought_signature
  G-->>A: tool_call with extra_content preserved (chat_openai.go:171)
  Note over A: agent executes the tool, echoes extra_content back
  A->>G: turn 2 (assistant tool_call + tool result)
  G->>Ge: EncodeRequest — thought_signature carried upstream
  Ge-->>G: 200 (no "missing thought_signature" 400)
  G-->>A: final answer
```
