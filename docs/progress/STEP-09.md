# STEP 09: Tool selection in the gateway

## Built
- **`toolsel.Retriever` / `HTTPRetriever`** — HTTP client to retrieval-py `POST /v1/retrieve` with a timeout (`FLUX_RETRIEVE_TIMEOUT_MS`) and the OTel transport, so the call is a child span carrying `traceparent`. Returns `[]canonical.Tool` + timings.
- **`toolsel.Catalog` / `HTTPCatalog`** — loads `GET /v1/catalog` (new retrieval-py endpoint) at startup and on a timer (`FLUX_CATALOG_REFRESH`), swapping an immutable snapshot atomically. Answers `MaskFor(name)` (role re-check + `full_catalog` filtering) and `CoreTools(mask)` (`core_plus_search`). **Choice:** fetch from retrieval-py, not a direct Postgres query, so the gateway carries no DB driver and all SQL stays in retrieval-py (repo layering). `/v1/retrieve` never exposes `role_mask`; `/v1/catalog` is the one place it leaves Postgres, for in-gateway authorization.
- **`session.RedisStore` (go-redis v9)** — `GetTaskTools`/`PutTaskTools` at `flux:task:{session}:{task}` with `FLUX_TASK_TTL`; `Ping` for `/readyz`. Stores the **full** tool schemas (not just names as §4.5 sketched) so the frozen set resends byte-for-byte each turn (cache stability, STEP-10) without a per-turn catalog lookup.
- **Four strategies** (`Strategy` iface, §3.3): `full_catalog` (client tools ∩ role), `per_turn` (retrieve every turn), `per_task` (retrieve once, freeze in Redis, reuse), `core_plus_search` (core set + `search_tools` meta-tool, task-cached). `Selector` resolves the strategy (config default `per_task`; `X-Flux-Strategy` honored only with `FLUX_ALLOW_OVERRIDES=1`), runs it, then applies one **policy**: re-check every tool against the caller's mask (flux tools always kept; unknown/unauthorized dropped), de-dup, sort by name. Span `toolsel.select` with `strategy`/`tools_sent`/`degraded`/`retrieved`.
- **`POST /v1/tasks`** returns `{session_id, task_id, strategy, tools, timings_ms{embed,sql,retrieval_total,gateway_total}}`; freezes the set under a fresh `task_id`. Chat handler runs selection, sets `req.Tools`, and emits `X-Flux-Strategy` + `X-Flux-Tools-Sent`. `/readyz` now probes Redis + retrieval-py. Degradation: Redis down → `per_task`/`core_plus_search` fall back to `per_turn`/uncached (`flux.degraded=true`, logged); retrieval down at task start → 503 `retrieval_unavailable`.
- **`make test-int`** runs `go test -tags=integration` (live-Redis store round-trip). `DecodeRequest` now parses the client's `tools` (needed by `full_catalog`).

## Verification (trimmed raw output)
```
/readyz → {"status":"ok","checks":{"redis":"ok","retrieval":"ok"}}
POST /v1/tasks (per_task) → task_id=t_9a7c…, strategy=per_task, 8 tools,
  timings_ms {embed 6.4, sql 72.3, retrieval_total 100.3, gateway_total 106.8}
chat turn 1 (X-Flux-Session-Id+X-Flux-Task-Id) → X-Flux-Strategy: per_task · X-Flux-Tools-Sent: 8
chat turn 2 (same ids)                        → X-Flux-Strategy: per_task · X-Flux-Tools-Sent: 8
retrieval-py /v1/retrieve calls over the task: delta=1 (task start only; both chat turns reused)
make test → 38 Go pkg ok + pytest 38 passed ; make test-int → session round-trip PASS ; lint clean
```
Acceptance met: identical `X-Flux-Tools-Sent` on turns 1 and 2; a retrieval call only at task start (both chat turns reuse the frozen set). per_task needs **both** `X-Flux-Session-Id` and `X-Flux-Task-Id` stable (the key is per session+task) — the first smoke that sent only the task id missed the cache and re-retrieved, which is correct behavior.

## Deviations / notes
- **New retrieval-py endpoint `GET /v1/catalog`** (not in the step's file list) — required by requirement 3 ("fetch names + masks from retrieval-py or Postgres"). Keeps SQL in Python.
- **Redis value = full tool schemas** (super-set of §4.5's "tool names + strategy + created_at"): needed for byte-stable resend; `created_at` kept, `strategy` not persisted (recomputed per request).
- **`/v1/tasks` tools are name-only** in v1 (per-tool `score/lex_rank/vec_rank` from §5.1's example are available via `/v1/retrieve`; the task endpoint reports the selected set + timings). New error code `retrieval_unavailable` added to docs/05.
- **New dependency:** `github.com/redis/go-redis/v9` — named in the step prompt. **D24 → Accepted.**

## Teach-back (3 choices, ≤ 3 lines each)
1. **Task as the unit of selection (D1).** Prefix caches invalidate when the tool list changes, so freezing the set per task trades a possible selection miss (mitigated by `search_tools`) for a stable, cacheable prefix. We measure all four strategies rather than guess.
2. **One policy, not per-strategy RBAC.** Strategies only pick tools; the Selector does the single role re-check + sort. Two subtly-different authorization checks is how leaks happen — centralizing it makes "unauthorized tool can't be sent" one testable property.
3. **Catalog over a DB driver.** The gateway needs masks to authorize client tools that never hit the retrieval SQL; fetching a cached `/v1/catalog` keeps all SQL in retrieval-py and the gateway stateless w.r.t. Postgres.

## Defend-it
- *Why an explicit task boundary instead of detecting intent shifts?* Deterministic and testable; embedding-based shift detection has its own false-positive cost and is future work (logged).
- *Why re-check roles in the gateway when SQL already filters?* The client's own `tools` (full_catalog) never went through the retrieval SQL's RBAC predicate — the re-check is the only thing authorizing them. The test injects an unauthorized tool and proves it's dropped.
- *Why sort tools by name?* The same set must produce the same prefix bytes so prefix caching can hit (sets the stage for STEP-10's `prefix_hash`).

## Numbers produced
None logged to docs/18 (selection latency is folded into M5/M3 at bench time, STEP-16/17). The timings shown above are a single local smoke, not a measured result.
