# Day 7 summary

> Calendar note: on **2027-01-01** (see [DAY-6](DAY-6.md)). This covers the STEP-21 Phase-2
> deepening and the three reference docs. STEP-22 (demo, resume bullets, AUDIT.md) is the
> remaining Day-7 work.

- **Focus:** deepen the measurement instrumentation, measure gateway overhead directly, and write the interview-facing reference docs.
- **Tests:** `make test` green (Go + Python); `ruff` clean; `check_numbers.py` passes (`make lint`).

## Work (commits)
- **Phase 2a — tool-call arguments per turn (`78924ed`).** Each call's `{name, arguments}` is recorded in `row.per_turn.tool_calls`, so a claim like [INCIDENTS](../INCIDENTS.md) [E14] is auditable next run.
- **Phase 2b — temperature passthrough (`c897ed2`).** Canonical + both transpilers carry `temperature` (cited V7/V8); real runs send `temperature=0`; the row records it; a both-wire capture test.
- **Phase 2c — history-aware pacer (`70b5635`).** The per-turn token estimate grows with the live history instead of reusing the flat turn-1 figure ([E24] follow-up).
- **Phase 2d — stdlib load generator (`375604a`) + a real run.** `cmd/loadgen` measures gateway overhead vs a zero-TTFT mock with a saturation guard; a 25/50 req/s × 60 s run (passthrough + per_task) filled the gateway-overhead rows in [docs/18](../18-MEASUREMENTS-LOG.md): added p50 **0.77 ms** (passthrough) / **2.62 ms** (per_task) at 50 req/s, 0 errors, not saturated.
- **Phase 2e — Gemini implicit-cache probe + mapping (`f7dea79`, `61523f7`, `9f81d76`).** The probe showed a repeated prompt reports `cached_tokens` **29,132 / 31,178** on the second call; the gateway now maps `usage.prompt_tokens_details.cached_tokens` → `cached_input_tokens` (test `TestDecodeStreamCachedTokens`). Recorded the chars/4 ~28% token over-count ([E16]). Streaming-path confirmation still pending.

## Reference docs written (STEP-21, Day 7)
- **`docs/INCIDENTS.md`** (`9db473b`) — 63 incidents across env/data/gateway/resources/methodology/protocol/process, each citing a SHA/test/docs-row, plus Findings and Guardrails sections.
- **`docs/CONCEPTS.md`** — concept mastery (retrieval, virtualization, caching, offloading, protocols, resilience, pacing, eval methodology, observability, Go, local inference, Windows, planned) + an interview cheat sheet.
- **`docs/COST-ANALYSIS.md`** — $0 provider spend, API usage from published files, local compute/resources, at-scale formulas (prices TBD V14).

## Decisions
- No new ADRs. Applied D8, D14, D17, D20, D24. McNemar / 30-task scale-up remains **PLANNED** (no D28/D29 exists).

## Blockers / risks
- **Not pushed from here** — the user pushes.
- Gemini cache benefit is observed non-streaming only; no cached bench number is claimed until the streaming path is confirmed.

## Remaining (STEP-22)
Demo script, traced resume bullets (`docs/14-RESUME-TRACEABILITY.md`), and `AUDIT.md`.
