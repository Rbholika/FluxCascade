# STEP 11: Pointer offloading and the bounded flux_deref loop
**Day 3 · 90 min · depends on: STEP-10**

## a) Goal and why it matters
Stop resending large tool outputs while letting the model read exactly what it needs (D12). Interview angle: "Why content-addressed refs?" → idempotent across turns, so the prefix stays stable and storage dedupes.

## b) Files
`gateway-go/internal/offload/{offload.go,projection.go}` (+ tests), `gateway-go/internal/deref/{loop.go,path.go}` (+ tests), `session` additions (PutRef/GetRef), flux tool definitions, chat-path wiring, search_tools handling (from STEP-09's hook).

## c) CODING-AGENT PROMPT
```
Implement STEP 11 of FluxCascade. Read CLAUDE.md, docs/03-LLD.md §3.9, §3.10, docs/05-API-SPEC.md §5.4, docs/12-SECURITY.md T2, T3, T5, docs/06-DECISIONS.md D12.

Requirements:
1. offload: any tool_result over FLUX_OFFLOAD_THRESHOLD_BYTES → PutRef(session, content) with key flux:ref:{session}:{sha256[:16]} and TTL; replace the content with a projection: "ref://<id>", size, detected type (json|text), preview (JSON: top-level keys with value types and array lengths, up to N keys; text: first N chars), and a one-line instruction to call flux_deref. Same content → same ref and identical projection bytes. Span offload.apply with refs_created and bytes_offloaded; header X-Flux-Offloaded-Bytes.
2. flux_deref tool definition (name, description, input schema per docs/05 §5.4) is added to the tool set whenever offloading is on. path supports a small JSONPath subset (.key, [i], chained); max_chars caps output.
3. deref.Loop per §3.10: max hops from config (default 2); text deltas stream through; tool calls are buffered per hop; deref calls are resolved from the SAME session only (cross-session → "ref not found"); mixed deref + client calls: resolve deref, continue; at the limit, finish with a short note and span attr deref.limit_hit=true; final SSE comment line ": flux deref_hops=N".
4. search_tools (core_plus_search): handled in the same loop as a gateway-side tool: retrieve, append to the task set, return the found tool names as the tool result; the next hop includes the new tools.
5. The mock upstream script format must support emitting a flux_deref call so tests and the agent can exercise it (extend internal/mock if needed).
6. Tests: below/above threshold; idempotent refs; projection for JSON and text; path extraction; cross-session denial; 0/1/2 hops and the limit; mixed calls; deref result cannot add tools (T3); search_tools appends and sorts.

Acceptance criteria: tests green; a scripted mock conversation with a 50 KB tool result shows X-Flux-Offloaded-Bytes > 0 and a trace with a deref.loop span and 1 hop.
```

## d) Verification
```bash
make test && make test-int
# scripted run: make run-mock with a script that returns flux_deref, then curl through the gateway and inspect headers + Jaeger
```

## e) Defend-it
- *Why does the gateway run this loop instead of the client?* The client doesn't know refs exist; the abstraction must be invisible to it.
- *Why a hop cap?* Bounded cost and latency; an infra layer must never loop on someone else's budget.
- *What stops session A reading session B's refs?* The session is part of the key and the loop resolves only within the caller's session (T2).

## f) Commit and report
`feat(gateway): content-addressed offloading and bounded deref loop` · Paste back: headers + trace description.
