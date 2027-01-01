# Day 6 summary

> Calendar note: Days 6 and 7 both fall on **2027-01-01** (the 7-day project ran as
> compressed sessions). STEP-18–20 (stretch: scorer/cascade/speculation) were **not** run
> — the project went straight from STEP-17 to the Day-7 polish (STEP-21). This file covers
> the first STEP-21 pass — README + hardening; [DAY-7](DAY-7.md) covers the Phase-2
> deepening and the reference docs.

- **Focus:** make the project presentable and every number defensible — no new features.
- **Tests:** `make test` green (Go + Python); `ruff` clean; `check_numbers.py` passes and is now a lint gate.

## Work (commits)
- **README with measured results (`96d3e3e`, `72a7b97`, `d05c459`).** Problem → architecture → quickstart → results tables (from `analyze.py`) → limitations. A curated `CHECK_NUMBERS` block (every figure cites [docs/18](../18-MEASUREMENTS-LOG.md)) plus the auto-generated Tables A–E. Mock scenarios re-run clean at `96d3e3e` and published (fixes [INCIDENTS](../INCIDENTS.md) [B9]). Token reduction led with the honest **per-turn 14.3×** ([E23]); Groq M6 `answer_variants` caveat added.
- **"Measured prototype" framing (`4daf589`).** A banner calling it a reference implementation + a "Not production-ready: what's missing" section.
- **Byte-reproducible infra (`5dace09`).** ParadeDB, Redis and Jaeger images pinned by digest in `docker-compose.yml`.
- **`check_numbers.py` wired into `make lint`/CI (`01cc585`).** Shebang dropped ([A8]); the README results block can't drift from [docs/18](../18-MEASUREMENTS-LOG.md) unnoticed.
- **Quickstart fixed (`8bc919b`).** Separated "run the gateway manually" from "run the benchmark" — the bench starts its own gateway+mock per condition, so only infra (`make up`) + retrieval (`make run-ret`, :8090) are manual ([G2]).
- **Chaos-429 exclusion bug (`bfebe9c`, `2e210d9`).** The `rate_limited` exclusion was dropping injected-chaos 429 **treatment** rows; fixed to exclude only genuine real-upstream limits, re-ran chaos-429-storm clean, `without_router` back to **N=6** ([E13]). Test added.
- **Per-turn instrumentation + tracing (`b7cda0b`, `a9e0a6c`).** Rows now record per-turn output/deref/upstream-calls; real runs start the `obs` profile so Jaeger spans exist. A hedged per-turn latency note — the gap is **not** explained by gateway overhead or prompt size, remainder unexplained at row granularity ([E15]).

## Decisions
- No new ADRs. Applied D8 (numbers from files), D21 (infra-only compose), D27 (cold/warm).

## Blockers / risks
- **Not pushed from here** — auto-mode blocks `git push`; the user pushes ([INCIDENTS](../INCIDENTS.md) Guardrails: push-deny).
- Numbers remain N=6 synthetic with wide Wilson intervals (directional, not significant).

## Plan for Day 7
Phase-2 deepening (tool-call args, temperature passthrough, history-aware pacer, load
generator, Gemini cache probe) and the reference docs (INCIDENTS, CONCEPTS, COST-ANALYSIS).
Then STEP-22 (demo, resume bullets, AUDIT.md).
