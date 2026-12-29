# STEP 17: Run scenarios, analyze, first measured tables
**Day 5 · 90 min · depends on: STEP-16**

## a) Goal and why it matters
Real numbers, honestly labeled, with an analysis of why. Interview angle: "What surprised you in your results?" → have a concrete answer from this step.

## b) Files
`evals/analyze.py`, `docs/18-MEASUREMENTS-LOG.md` (rows), `docs/RESULTS-ANALYSIS.md` (new, short).

## c) CODING-AGENT PROMPT
```
Implement STEP 17 of FluxCascade. Read CLAUDE.md, docs/07-BENCHMARK-SPEC.md §7.1, §7.7, docs/06-DECISIONS.md D8, docs/14-RESUME-TRACEABILITY.md.

Requirements:
1. evals/analyze.py: read result files (latest per scenario by default, or explicit paths); produce Tables A-E per docs/07 §7.7 in Markdown, each cell with value, N and mock/real label; footnote every table with "on a synthetic N-task benchmark" and the result file names + commit SHAs.
2. Run, in this order: all-mock; retrieval-ablation; strategy-sweep (mock); chaos scenarios (mock); then real scenarios ONLY after showing me the dry-run budget and getting my "go": select-full-vs-rag (small N), real-free-tier (small N), offload-on-off real subset.
3. Append one row per published number to docs/18-MEASUREMENTS-LOG.md (date, metric, value, N, mock/real + provider/model, scenario, result file, commit).
4. Write docs/RESULTS-ANALYSIS.md (≤ 1 page): what each table shows, which hypotheses held or failed (the draft-doc percentages were hypotheses, D8), surprises, threats to validity (synthetic data, mock tokens, small N, free-tier models), and what you'd run with a budget.
5. Do NOT edit any number by hand; everything comes from analyze.py output.

Acceptance criteria: analyze.py prints all tables; measurements log updated; analysis written; no number in docs that isn't in the log.
```

## d) Verification
```bash
make bench SCENARIO=all-mock && make bench SCENARIO=retrieval-ablation
.venv/bin/python -m fluxbench.cli run select-full-vs-rag --dry-run
.venv/bin/python evals/analyze.py --markdown > /tmp/tables.md && cat /tmp/tables.md
```

## e) Defend-it
- *Which strategy won, and was it what you expected?* Answer from Table B and the prefix-change rate.
- *What are the threats to validity?* Synthetic tasks, mock token counts, small N, free-tier models; you list them before anyone asks.
- *What is your failover tax and why?* From Table D: cold prefix, transpiled history, dropped blocks.

## f) Commit and report
`feat(evals): first measured results and analysis` · Paste back: the tables + RESULTS-ANALYSIS.md. This is the Day 5 checkpoint for your mentor review.
