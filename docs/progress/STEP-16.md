# STEP 16: flux-bench harness, scenarios, budget guard

## Built
- **`config/scenarios.yaml`** — every §7.3 scenario as conditions that fully
  resolve to the gateway env + provider set + chaos string the runner needs
  (chaos/offload live in gateway config, not a request header, so each condition
  is its own gateway process). `all-mock` lists the 8 mock scenarios.
- **`fluxbench/stats.py`** — mean, nearest-rank percentiles, 95% **Wilson**
  interval for rates (well-behaved at small N and near 0/1, where completion and
  failover rates sit).
- **`fluxbench/results.py`** — provenance (git_sha, dirty-tree guard, config_hash
  = sha256 of the resolved config), the §7.4 row builder, and the
  `<date>_<scenario>_<sha>.jsonl` writer (dirty-tagged on a dirty tree).
- **`fluxbench/pricing.py`** — list-price-equivalent cost from limits.yaml; TBD
  (None) everywhere until cited per-token prices are pasted (V14), so cost
  columns stay "TBD" and we never pretend to a number.
- **`fluxbench/budget.py`** — (a) **feasibility**: estimated prompt tokens
  (chars/4, docs/18) vs a provider's TPM/context → `full_catalog` (~43k est) is
  **infeasible** on Groq (TPM 8000) and Ollama (ctx 4096), never truncated;
  (b) **request planning + guard**: items×(turns+1)×conditions×repeats vs
  `FLUX_BENCH_MAX_REAL_REQUESTS` and each provider's RPD/account cap, aborting
  before a real run; (c) **dry-run table**; (d) **M2 bias guard**: asserts the
  scored model differs from the query generator (limits.yaml `role` fields).
- **`fluxbench/stack.py`** — builds the gateway+mock binaries once and starts a
  gateway per condition (infra + retrieval are prerequisites, like retrieval_eval).
- **`fluxbench/runner.py` / `cli.py`** — `run <scenario|all-mock> [--dry-run]
  [--allow-dirty]`, `list`; failover-tax does paired one-turn runs (with vs
  without failover) and records cold & warm backup cache separately (D27, M7).
- **`make bench SCENARIO=... [BENCH_ARGS=--allow-dirty]`**.

## Verification (trimmed raw output)
`make test` → **63 passed, 7 skipped** (12 pure bench tests; Wilson vs known
values, config-hash stability, feasibility, M2 bias guard, budget abort,
pricing-TBD, row schema). gofmt/vet/ruff clean.

`make bench SCENARIO=all-mock --allow-dirty` wrote a file per mock scenario
(dirty-tagged scratch; infra+retrieval up):
```
retrieval-ablation 150 | strategy-sweep 24 | offload-on-off 12 | cache-threshold 12
chaos-429-storm 12 | chaos-ttft-spike 12 | chaos-midstream 6 | failover-tax 12
```
Behavioral contrasts the rows show (mock, illustrative — NOT published numbers):
- chaos-429 completion: **with_router 6/6, without_router 0/6** (M6 failover).
- strategy-sweep avg tools_sent: full_catalog **190**, per_turn/per_task **9**,
  core_plus_search **6** (M3 shrinking).
- offload on **~27 KB** removed vs off **0** (M8).
- failover-tax: fails over to mock-anthropic; first-turn tax recorded, cold/warm
  labeled (on mock cold==warm; the real gap is STEP-17).

Dry-run of a real scenario (no calls made):
```
feasibility (gemini/gemini-3.5-flash-lite): full_catalog 43099<=TPM 250000; per_task 1336<=250000
budget: planned 74 (cap 60) ... RPD 500 -> 14.8% ... RPM 15 -> ~4.9 min
```

## Deviations / notes
- **Robustness fix in the STEP-15 client/loop** (carried here because the chaos
  scenario needs it): a mid-stream cut (D11, no failover after first byte) ends a
  non-streaming response with a 200 and an empty body; the client now records
  that as a failed turn instead of crashing on JSON decode.
- **Windows console is cp1252**: dry-run output uses ASCII only (`->`, not `→`),
  so STEP-17's tables print on the user's terminal.
- The `all-mock` numbers above are **scratch (dirty-tagged), not published**.
  Nothing was written to docs/18. Published numbers come from a clean re-run in
  STEP-17.
- Mock token counts are "mock tokens" (len/4), labeled by the `upstream` field.

## Teach-back (3 choices, ≤ 3 lines each)
1. **Feasibility before budget.** We first ask whether a request *can* fit a
   provider (full_catalog's 43k tokens can't fit Groq's 8k TPM), and mark it
   infeasible rather than truncating — truncation would silently change the test.
2. **One file, one config hash, raw rows.** Every row carries git_sha + a sha256
   of the resolved config; analyze.py summarizes, nothing is hand-edited — so a
   number is always traceable to the exact code and config that made it (D8).
3. **Paired failover tax.** Same task, same seed, one variable (the failover
   chaos profile), and cold vs warm backup reported separately — so the Δ is the
   tax, not noise, and a cold-cache cost is never blended into a warm one (D27).

## Defend-it
- *Why paired runs for the failover tax?* Same task, same seed, one variable, so
  the first-turn difference is the tax and not run-to-run noise.
- *Why Wilson intervals?* At small N a raw percentage overstates certainty; Wilson
  stays in [0,1] and behaves near 0 and 1, where completion/failover rates live.
- *Why list-price equivalent?* We paid $0 (D17); list-price-equivalent makes token
  cost comparable without pretending we paid — and it stays TBD until cited.

## Numbers produced
None published (all-mock was a dirty scratch run). docs/18 is untouched; STEP-17
produces the first committed, commit-pinned numbers.
