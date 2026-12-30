# STEP 11: Pointer offloading and the bounded flux_deref loop

## Built
- **`offload/projection.go`** — `RefID(content) = sha256(content)[:16]` (content-addressed); `Project(content, previewChars, previewKeys)` builds a deterministic projection: `ref://<id>`, size, detected type (`json`/`text`), a **shape-only** preview (JSON: sorted top-level keys with value types + array lengths; text: first N chars), and the one-line `flux_deref` instruction. Same bytes → same id → byte-identical projection, so an agent resending a big output keeps an identical prefix (caching) and storage dedupes.
- **`offload/offload.go`** — `Offloader.Apply(ctx, req)` rewrites every `tool_result` over `FLUX_OFFLOAD_THRESHOLD_BYTES` into a projection, storing the raw bytes via `PutRef`. Idempotent (an already-projected result carries a `RefID` and is skipped). Span `offload.apply` records `flux.refs_created` / `flux.bytes_offloaded`; header `X-Flux-Offloaded-Bytes`. `DerefTool()` is the `flux_deref` schema (Source `flux`), injected into the tool set whenever offloading is on.
- **`session` refs** — `PutRef`/`GetRef` at key `flux:ref:{session}:{sha256[:16]}` with `FLUX_REF_TTL`. The session is in the key, so a ref from another session is simply absent (**cross-session deref → not found, T2**).
- **`deref/path.go`** — `Extract(content, ctype, path, maxChars)`: JSONPath subset `.key` / `[i]`, chained (leading dot optional); empty path returns the whole content; `max_chars` caps; a path on non-JSON errors.
- **`deref/loop.go`** — `Loop.Run` drives the router hop by hop: text/usage stream through immediately; tool calls are buffered per hop. `flux_deref` calls are resolved within the caller's session and appended as tool results — **a deref result never adds tools (T3)**. `search_tools` runs retrieval, updates the task set, and *does* add tools for the next hop (intended, core_plus_search only). Mixed deref+client calls: resolve deref, continue; client calls surface only from the final hop. Hop cap `FLUX_DEREF_MAX_HOPS` (default 2, D12); at the limit it emits a short note and sets span attr `flux.deref_limit_hit=true`. `onFirst` fires after the first upstream call so headers are written before the body (D11).
- **transpiler (minimal, STEP-11 subset)** — OpenAI `Delta.ToolCalls` + `Tool`/`ToolCall` wire types; `DecodeStream` emits `EventToolCall`; `EncodeRequest` now sends tools, assistant `tool_calls`, and `role:"tool"` results; `DecodeRequest` parses incoming tool results (for inbound offload) and assistant tool calls; `EncodeEvent` emits a tool-call chunk. Full fidelity / goldens / Anthropic side stay **STEP-12**.
- **mock** — a `ScriptedToolCall` profile field (and `FLUX_MOCK_TOOL_CALL_*` env) makes the mock emit a tool call until the request carries the result for *that* call id (so the loop terminates after one hop).
- **chat path** — decode → select → **offload (inbound)** + inject `flux_deref` → compile → **deref loop** (replacing the direct Route when wired). `httpapi.New` now takes a `Deps` struct instead of a growing positional signature.

## Scope note (STEP-11 vs STEP-12)
The deref loop needs upstream tool calls, but the transpiler was text-only (full tool-call round-tripping is STEP-12). STEP-11 adds the *minimal* tool-call plumbing its own loop rides on — mock emit, stream decode, request encode of tool turns — and verifies the real `EncodeRequest → mock → DecodeStream` path (`openaicompat.TestToolCallRoundTrip`). STEP-12 still owns bidirectional golden fidelity and the Anthropic side.

## Verification (trimmed)
```
go test ./... → all packages ok (incl. -tags=integration session: ref round-trip + cross-session miss)
pytest 38 passed · ruff clean
Key tests:
  offload: below/above threshold; idempotent content-addressing (2 refs, 1 stored key); JSON/text preview; deterministic projection
  deref:   path extraction (10 cases); 0/1/2 hops + limit; mixed deref+client; cross-session → "ref not found"; deref never adds tools (T3); search adds tools
  httpapi: 50 KB tool_result → X-Flux-Offloaded-Bytes=50000, 1 ref stored; deref loop resolves in 1 hop (real handler); deref.loop span with flux.deref_hops=1
```
Acceptance met: a scripted conversation offloads a 50 KB tool result (`X-Flux-Offloaded-Bytes > 0`) and the trace carries a `deref.loop` span with 1 hop — both asserted in automated tests rather than a one-off manual run.

## Defend-it
- *Why does the gateway run the loop, not the client?* The client doesn't know refs exist; the abstraction stays invisible to it.
- *Why a hop cap?* Bounded cost/latency — an infra layer must never loop on someone else's budget.
- *What stops session A reading session B's refs?* The session is in the key and the loop resolves only within the caller's session (T2).
- *Why content-addressed?* Idempotent across turns → stable prefix (caching) + storage dedupe.

## Numbers produced
None logged to docs/18. `X-Flux-Offloaded-Bytes` is a deterministic function of the input, not a measured result; offload's effect on tokens/TTFT is an M-series bench output (STEP-16/17).
