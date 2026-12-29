# STEP 09: Tool selection in the gateway
**Day 3 · 90 min · depends on: STEP-04, STEP-08**

## a) Goal and why it matters
Implements D1: four strategies, explicit task boundaries, task tool sets in Redis. Interview angle: "Per turn or per task?" → explain the cache/accuracy tradeoff and that you measure all four.

## b) Files
`gateway-go/internal/toolsel/{retriever.go,strategies.go,select.go}` (+ tests), `gateway-go/internal/session/redis.go` (+ test), `gateway-go/internal/httpapi/tasks.go`, wiring in chat handler.

## c) CODING-AGENT PROMPT
```
Implement STEP 09 of FluxCascade. Read CLAUDE.md, gateway-go/CLAUDE.md, docs/03-LLD.md §3.3, §3.7, docs/04-DATABASE-SCHEMA.md §4.5, docs/05-API-SPEC.md (headers, /v1/tasks, §5.4), docs/06-DECISIONS.md D1, D22, D24, D25.

Requirements:
1. toolsel.Retriever: HTTP client to retrieval-py (/v1/retrieve) with a timeout and traceparent propagation; returns canonical.Tools + timings.
2. session.Store (Redis, go-redis client): GetTaskTools/PutTaskTools with TTL from config; keys per docs/04 §4.5. Wire /readyz to ping Redis and retrieval-py.
3. Strategies (interface per §3.3):
   - full_catalog: the client's tools intersected with the caller's role (needs a role lookup: fetch names + masks once from retrieval-py or Postgres at startup and refresh on a timer; document the choice).
   - per_turn: retrieve on the latest user message every turn.
   - per_task: retrieve at task start (new X-Flux-Task-Id or POST /v1/tasks); reuse the stored set for the task.
   - core_plus_search: is_core tools + search_tools meta-tool; when the model calls search_tools, the gateway retrieves and APPENDS results to the task set (search_tools handling can land here or in STEP-11's loop: implement the store/append now and leave a clearly named hook).
   Always sort the final set by name. Re-check every tool against the caller's role mask before it is sent upstream (defense in depth, T1).
4. POST /v1/tasks per docs/05 (returns task_id, tools, timings including gateway_total).
5. Strategy selection: config default (per_task) + X-Flux-Strategy override only when FLUX_ALLOW_OVERRIDES=1.
6. Headers: X-Flux-Strategy, X-Flux-Tools-Sent. Spans: toolsel.select with attrs.
7. Tests: each strategy with a fake retriever; task set reuse; override guard; role re-check drops an injected unauthorized tool; Redis store against a real Redis in -tags=integration tests (make test-int).

Acceptance criteria: unit + integration tests green; a curl with per_task shows the same X-Flux-Tools-Sent on turns 1 and 2 of the same task and a retrieval call only on turn 1 (visible in logs/trace).
```

## d) Verification
```bash
make up && make test && make test-int
make run-ret & make run-mock & FLUX_API_KEYS="devkey:1" FLUX_ALLOW_OVERRIDES=1 make run-gw & sleep 5
curl -s localhost:8080/v1/tasks -H "Authorization: Bearer devkey" -H 'content-type: application/json' \
  -d '{"intent":"find why payment-service returns 5xx","strategy":"per_task","k":8}' | head -c 400; echo
# then two chat turns with the returned task_id in X-Flux-Task-Id and compare headers
kill %1 %2 %3
```

## e) Defend-it
- *Why an explicit task boundary instead of detecting intent shifts?* Deterministic and testable; embedding-based detection is future work with its own false-positive cost.
- *Why re-check roles in the gateway when SQL already filters?* Defense in depth: the client's own tool list (full_catalog) never went through SQL.
- *Why sort tools by name?* The same set must produce the same prefix bytes (sets the stage for STEP-10).

## f) Commit and report
`feat(gateway): per-task tool selection with four strategies` · Paste back: the /v1/tasks response + headers from two turns.
