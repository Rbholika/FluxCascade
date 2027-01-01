# 02 · High-level design (HLD)

## 2.1 System context (C4 level 1)
```mermaid
flowchart LR
  dev([Developer / agent author])
  agent[Agent<br/>reference agent or any<br/>OpenAI / Anthropic client]
  flux[[FluxCascade gateway]]
  groq[(Groq free tier<br/>OpenAI format)]
  ollama[(Ollama local<br/>Anthropic format)]
  gemini[(Gemini free tier<br/>eval runs)]
  mcp[MCP tool servers<br/>mocked in v1]
  dev -->|configures base URL + API key| agent
  agent -->|chat + tool calls| flux
  flux -->|primary| groq
  flux -->|backup / failover| ollama
  flux -.->|evaluation scenarios| gemini
  agent -->|executes client tools| mcp
```

## 2.2 Containers (C4 level 2)
```mermaid
flowchart TB
  subgraph Client
    RA[Reference agent<br/>Python, evals/]
    FB[flux-bench<br/>Python, evals/]
  end
  subgraph Gateway["gateway-go (Go)"]
    API[HTTP API<br/>/v1/chat/completions<br/>/v1/messages /v1/tasks]
    TS[Tool selection client]
    CC[Context compiler<br/>stable prefix + offload]
    DR[Deref loop<br/>max 2 hops]
    RT[Router<br/>breaker + TTFT timer]
    TP[Transpiler<br/>canonical ↔ wire]
    CH[Chaos decorator]
    SC[Scorer / cascade<br/>stretch — NOT built]
  end
  subgraph Retrieval["retrieval-py (FastAPI)"]
    EMB[fastembed ONNX<br/>bge-small 384-d]
    HYB[Hybrid query<br/>BM25 + vector + RRF + RBAC]
  end
  PG[(Postgres<br/>ParadeDB: pg_search + pgvector)]
  RD[(Redis<br/>sessions, refs, task tool sets)]
  JG[Jaeger<br/>OTel traces]
  MU[Mock upstreams<br/>OpenAI + Anthropic formats]
  UP[(Groq / Ollama / Gemini)]

  FB --> RA --> API
  API --> TS --> HYB
  HYB --> EMB
  HYB --> PG
  API --> CC --> DR --> RT --> CH --> TP
  TP --> MU
  TP --> UP
  CC <--> RD
  TS <--> RD
  RT -.-> SC
  API -.-> JG
  HYB -.-> JG
```

## 2.3 Deployment (developer laptop)
```mermaid
flowchart LR
  subgraph Windows
    OL[Ollama app<br/>:11434<br/>started only for real runs]
  end
  subgraph Host["Host OS — native (measured machine: windows/amd64, go1.26.4; WSL2 also works)"]
    GW[gateway :8080<br/>native Go]
    RP[retrieval-py :8090<br/>native uvicorn]
    MK[mockupstream :8081/:8082<br/>native Go]
    BN[flux-bench / agent<br/>native Python]
    subgraph Docker["Docker Desktop (compose)"]
      P[(postgres :5432<br/>profile core, 512 MB)]
      R[(redis :6379<br/>profile core, 128 MB)]
      J[jaeger :16686 / :4318<br/>profile obs, 256 MB]
    end
  end
  GW --> RP --> P
  GW --> R
  GW --> MK
  GW -->|localhost :11434| OL
  GW -->|HTTPS| Cloud[(Groq / Gemini)]
  GW -.OTLP 127.0.0.1:4318.-> J
  BN --> GW
```

## 2.4 Request lifecycle (summary)
1. **Task start:** the client calls `POST /v1/tasks` (or sends a new `X-Flux-Task-Id`). The gateway asks retrieval-py for top-k tools for the task intent, filtered by the caller's role mask, and stores the tool set in Redis.
2. **Turn:** the client sends a chat request in OpenAI or Anthropic format. The gateway parses it to the canonical model, replaces the client's tool list with the task tool set (per strategy), compiles a stable prefix, and offloads large tool results to content-addressed `ref://` blobs.
3. **Route:** the router picks the first provider whose breaker allows traffic, transpiles canonical → wire format and starts the stream. If no first token arrives within the TTFT SLA, or it gets a 429/5xx **before the first byte is forwarded**, it fails over to the next provider.
4. **Deref:** if the model calls `flux_deref`, the gateway resolves it from Redis and calls the model again (max 2 hops).
5. **Respond:** the gateway streams to the client in the client's format and adds `X-Flux-*` headers. Each step is an OTel span.

## 2.5 Quality attributes
| Attribute | Mechanism | Evidence |
|---|---|---|
| Correctness under failover | Canonical model, transpiler golden tests | M7 failover tax, transpiler tests |
| Security (no tool leakage) | RBAC bitmask inside SQL, API key → role mask | M10 = 0, property test |
| Latency | Local embeddings, exact scan at small N, per-task selection | M5 P50/P95 |
| Cost | Fewer tools in context, offloading, stable prefix | M3 tokens, M4 list-price cost |
| Resilience | Breaker, TTFT SLA, failover | M6 completion under chaos |
| Observability | OTel spans for every hop | Jaeger screenshots in README |
| Low footprint | Infra-only compose, ONNX, mocks by default | `09-RESOURCE-BUDGET.md` |

## 2.6 Data-flow diagrams

### Level 0 (context)
```mermaid
flowchart LR
  agent([Agent / flux-bench]):::ext
  prov([Upstream providers<br/>Groq / Ollama / Gemini / mock]):::ext
  P0((FluxCascade<br/>gateway + retrieval))
  cat[(Tool catalog + embeddings<br/>Postgres)]
  work[(Working set<br/>Redis: task sets, refs)]
  res[/Result rows + docs 18/]
  agent -->|chat / tool calls| P0
  P0 -->|transpiled request| prov
  prov -->|stream| P0
  P0 -->|response + X-Flux headers| agent
  P0 <--> cat
  P0 <--> work
  P0 -->|bench rows| res
  classDef ext stroke-dasharray:4 3;
```

### Level 1 (processes & stores)
```mermaid
flowchart TB
  agent([Agent / flux-bench]):::ext
  prov([Upstream / mock]):::ext
  jg([Jaeger]):::ext
  subgraph FC[FluxCascade]
    P1[1. Auth to role mask]
    P2[2. Tool selection<br/>toolsel + retrieval-py]
    P3[3. Compile + offload<br/>compiler + offload]
    P4[4. Route + transpile<br/>router + breaker + transpile]
    P5[5. Deref loop]
    P6[6. Telemetry / header writer]
  end
  pg[(Postgres:<br/>tools, roles, embeddings)]
  rd[(Redis:<br/>task sets, ref blobs)]
  agent --> P1 --> P2
  P2 -->|query + role_mask| pg
  P2 <--> rd
  P1 --> P3 --> P4 --> prov
  prov --> P4 --> P5
  P3 <--> rd
  P5 <--> rd
  P4 --> P6 -.OTLP.-> jg
  P4 --> agent
  classDef ext stroke-dasharray:4 3;
```

### Eval data lineage (how a number reaches the README)
```mermaid
flowchart LR
  ds[/datasets evals data/] --> run[flux-bench write_rows]
  run -->|git_sha-stamped| raw[/results date_scenario_sha.jsonl/]
  raw -->|manual copy of a clean run| pub[/results published/]
  pub -->|analyze.py reads published as authoritative| tbl[[README tables + counts]]
  pub -->|numbers hand-recorded| m18[[docs/18-MEASUREMENTS-LOG.md]]
  m18 --> rm[[README results block]]
  rm -. check_numbers.py CI gate .-> m18
```
> `flux-bench` (`runner.write_rows`) writes raw rows to `evals/results/<date>_<scenario>_<sha>.jsonl`. **Publishing is a manual copy** of a clean run into `evals/results/published/` — no code does it; `analyze.py` then treats `published/` as the authoritative overlay (newest per scenario wins) and emits the tables. Numbers are hand-recorded in `docs/18`, and every README results number must appear there or `check_numbers.py` fails CI (the lineage guard — Guardrails in [INCIDENTS](INCIDENTS.md)).
