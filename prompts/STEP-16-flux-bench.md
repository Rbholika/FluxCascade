# STEP 16: flux-bench harness, scenarios, budget guard
**Day 5 · 90 min · depends on: STEP-15 · VERIFY: V14**

## a) Goal and why it matters
One command that produces every claim, reproducibly (D8). Interview angle: "How do you make benchmark numbers trustworthy?" → seeds, config hashes, git SHAs, raw rows, labeled conditions, and a guard against blowing free-tier limits.

## b) Files
`evals/fluxbench/{cli.py,scenarios.py,runner.py,results.py,budget.py,pricing.py,stats.py}`, `evals/config/scenarios.yaml`, tests, Makefile `bench`.

## c) CODING-AGENT PROMPT
```
Implement STEP 16 of FluxCascade. Read CLAUDE.md, evals/CLAUDE.md, docs/07-BENCHMARK-SPEC.md (all), docs/06-DECISIONS.md D8, D15, D19, D20.

Requirements:
1. scenarios.yaml defines every scenario in docs/07 §7.3 (strategy list, chaos profile, upstream, dataset subset, N, seed, repeats).
2. runner: for each scenario × condition × item, run the reference agent (or retrieval_eval for retrieval-ablation) with concurrency from config (default low, e.g., 4, laptop budget); collect rows per §7.4; capture X-Flux-* headers and trace IDs.
3. budget: before any real-upstream scenario, compute planned requests (items × max_turns × conditions × repeats) and compare against FLUX_BENCH_MAX_REAL_REQUESTS and limits.yaml per provider/day; abort with a clear message if over. Real runs also require the dataset flag synthetic: true.
4. pricing: list-price-equivalent cost from usage × limits.yaml prices (cite the source URL + date stored there); always written as list_price_usd with a "list-price equivalent" note in summaries.
5. failover tax (M7): paired runs: same task and seed, with and without the failover chaos profile; tax = difference on the first post-failover turn (tokens, ms, usd, dropped_blocks).
6. results: write evals/results/<date>_<scenario>_<sha>.jsonl; config_hash = sha256 of the resolved scenario config.
7. stats: mean, P50/P95, Wilson 95% interval for rates, with N.
8. CLI: `python -m fluxbench.cli run <scenario|all-mock>` and `python -m fluxbench.cli list`. Makefile: make bench SCENARIO=...
9. Tests: budget guard aborts; config hash stability; Wilson interval against known values; a tiny all-mock run writes valid rows.

Acceptance criteria: make bench SCENARIO=all-mock completes on mocks and writes result files for each mock scenario.
```

## d) Verification
```bash
make test
make bench SCENARIO=all-mock
ls -la evals/results/
.venv/bin/python -m fluxbench.cli run select-full-vs-rag --dry-run     # shows planned real requests vs budget
```

## e) Defend-it
- *Why paired runs for the failover tax?* Same task, same seed, one variable, so the difference is the tax and not noise.
- *Why Wilson intervals?* With small N, a raw percentage overstates certainty; Wilson behaves well near 0 and 1.
- *Why list-price equivalent?* We paid $0; this makes cost comparable without pretending we paid.

## f) Commit and report
`feat(evals): flux-bench harness with scenarios, budget guard and stats` · Paste back: the list of result files + one sample row.
