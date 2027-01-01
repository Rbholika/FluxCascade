# Progress

Source of truth for where we are. One row per step. Commit column: a hash for
completed steps, "see git log" for the step in progress (avoids amend loops).

| Step | Status | Commit | Report | Notes |
|---|---|---|---|---|
| STEP-00 | done | 6ff29ab | progress/STEP-00.md | scaffold, Makefile, CI, preflight |
| STEP-01 | done | 8b63dca | progress/STEP-01.md | compose core/obs, ParadeDB+Redis+Jaeger |
| STEP-02 | done | 15187f7 | progress/STEP-02.md | config, slog, health, API-key auth → role mask |
| STEP-03 | done | 8b256d2 | progress/STEP-03.md | canonical model, Provider iface, mock upstreams |
| STEP-04 | done | e10de98 | progress/STEP-04.md | traced passthrough + X-Flux headers; DAY-1 checkpoint |
| STEP-05 | done | see git log | progress/STEP-05.md | SQL migrations + idempotent migrate runner |
| STEP-06 | done | see git log | progress/STEP-06.md | real catalog (129) + distractors (258) + 150 queries; CP1/2/3 cleared; human-check 30/30 |
| STEP-07 | done | see git log | progress/STEP-07.md | ONNX embeddings (bge-small, 384-d) + idempotent seed (258 tools); RSS 222 MiB |
| STEP-08 | done | 9627365 | progress/STEP-08.md | hybrid RRF + in-query RBAC; M1 hybrid recall@5 0.687, M10=0; DAY-2 checkpoint |
| STEP-09 | done | see git log | progress/STEP-09.md | 4 strategies + Redis task sets + /v1/tasks + /v1/catalog; role re-check; per_task reuse verified |
| STEP-10 | done | see git log | progress/STEP-10.md | canonical-JSON schemas + stable prefix hash; volatile values moved to tail; per_task same hash, per_turn differs |
| STEP-11 | done | see git log | progress/STEP-11.md | content-addressed offloading + bounded flux_deref loop (max 2 hops); cross-session denial (T2); deref never adds tools (T3); search_tools adds; X-Flux-Offloaded-Bytes + deref.loop span verified |
| STEP-12 | done | see git log | progress/STEP-12.md | OpenAI↔canonical↔Anthropic transpiler (tool calls, streamed-arg assembly, id remap, same-role merge, thinking-tax); /v1/messages; anthropiccompat; 8 golden round-trips; cross-format acceptance green |
| STEP-13 | done | see git log | progress/STEP-13.md | own circuit breaker (D23) + TTFT-guarded failover router (D11); failover only before first byte; 4xx not a breaker failure; cross-format failover; /debug/breakers; goroutine-leak checked |
| STEP-14 | done | see git log | progress/STEP-14.md | Groq/Ollama/Gemini cited configs + chaos decorator (D17); key-env resolution + fail-fast; rate-limit header spans (V1); real console limits in limits.yaml (2026-12-30; list prices TBD V14); live smoke PASS — groq/ollama/failover(1). Primary openai/gpt-oss-20b, backup llama3.2:3b |
| STEP-15 | done | see git log | progress/STEP-15.md | reference agent (D19) + mock MCP registry (11 tools, fixtures, large logs) + 6 scripted tasks; mock multi-turn script mode (marker + script dir); X-Flux-Deref-Hops (non-stream); 6/6 tasks pass e2e on mocks per_task, F1=1.0; full_catalog 248 tools / per_task 9 (sre) |
| STEP-16 | done | see git log | progress/STEP-16.md | flux-bench: scenarios.yaml + runner/stack (gateway per condition) + budget guard (feasibility: full_catalog infeasible on Groq TPM/Ollama ctx; request plan + dry-run; M2 bias guard) + Wilson stats + pricing (TBD V14) + dirty-tree guard; all-mock writes 8 files; chaos-429 with_router 6/6 vs without 0/6; make bench |
| STEP-17 | done | 786ac4b | progress/STEP-17.md | first measured results (real, N=6 synthetic), 3 runs. M2 per_task RAG > full_catalog, directional (Wilson CIs overlap; no ratio claimed), ~17–21× fewer tokens; M6 0.17 on Groq 20B; M7 cold−warm prompt-eval 1157 ms (Groq→Ollama). Runs 2–3 fixed the Gemini follow-up: 4xx-surfacing + gateway thought-signature passthrough (`d5cf2cf`), then agent echoes `extra_content` (`786ac4b`) — **signature chain end to end, Gemini completes tasks** (full_catalog 1/6, per_task 3/6; first full-run M2 — not a trend with the turn-1-snapshot runs 1–2). Gateway now returns 429+Retry-After (not 503) for an all-429 failure; rows carry `final_answer`+per-assertion results (D20: model claimed a manifest check it never performed — world-state scoring caught it, answer-text grading would not). analyze.py + ollama_log parser; docs/18 + RESULTS-ANALYSIS; DAY-5 closed |
| STEP-18 | todo | | | stretch, only after "do stretch" |
| STEP-19 | todo | | | stretch; Jev checkpoint |
| STEP-20 | todo | | | stretch |
| STEP-21 | in progress | see git log | progress/DAY-6.md, progress/DAY-7.md | Day 6–7 docs/hardening. README with measured results + `check_numbers.py` (in `make lint`/CI); "measured prototype" framing + "not production-ready" list; compose images pinned by digest; Quickstart fixed (bench owns gateway+mock); chaos-429 exclusion bug fixed + re-run clean (without_router back to N=6); per-turn instrumentation (output/deref/upstream-calls/tool-call args) + tracing on real runs; hedged per-turn latency note. Phase 2a–2e: temperature=0 passthrough (both wires), history-aware pacer, stdlib `cmd/loadgen` + a real gateway-overhead run (docs/18), Gemini implicit-cache probe → `cached_input_tokens` mapping (`61523f7`). Reference docs added: `docs/INCIDENTS.md` (63 incidents), `docs/CONCEPTS.md`, `docs/COST-ANALYSIS.md`. STEP-18–20 (stretch) deferred |
| STEP-22 | todo | | | day-7 final: demo, resume bullets (docs/14), AUDIT.md |

## Open questions for Ritwik
- None open.

## Decisions applied this run
- D9 → Accepted: ParadeDB `paradedb/paradedb:0.28.4-pg18`, verified ships pg_search 0.28.4 + pgvector 0.8.7.
- D21, D22 → already Accepted; applied in compose (infra-only profiles, mem limits; Redis LRU working set).
- D24 → Accepted and applied in STEP-09 (history-stateless gateway; Redis holds task tool sets only).
- D25 → applied in STEP-02 (API key → role mask, constant-time).
- D26 → Accepted (new, STEP-04): go.mod directive 1.23 → 1.26 for the OTel OTLP exporter's transitive deps. Ritwik approved.
