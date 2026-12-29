# STEP 08: Hybrid retrieval with RBAC, four modes, first measured M1
**Day 2 · 90 min · depends on: STEP-07 · VERIFY: V5, V6**

## a) Goal and why it matters
The core of tool virtualization: hybrid retrieval with authorization inside the query (D9, D13), plus the first real number (M1, retrieval-only, no LLM calls). Interview angle: "Prove unauthorized tools can never be returned." → structural (predicate in every CTE) + a property test over every role.

## b) Files
`retrieval-py/retrieval/retrieve.py`, `retrieval-py/retrieval/app.py` (POST /v1/retrieve), `retrieval-py/tests/{test_rrf.py,test_rbac_property.py,test_modes.py}`, `evals/fluxbench/retrieval_eval.py`.

## c) CODING-AGENT PROMPT
```
Implement STEP 08 of FluxCascade. Read CLAUDE.md, retrieval-py/CLAUDE.md, docs/04-DATABASE-SCHEMA.md §4.3, docs/05-API-SPEC.md §5.2, docs/07-BENCHMARK-SPEC.md (M1, M5a, M10, §7.4), spikes/hybrid_rrf_rbac.sql. Check V5 (pg_search query + score function + filtering) and V6.

Requirements:
1. retrieve.py: modes fts | bm25 | vector | hybrid. hybrid = RRF(k=60 from settings) over a lexical CTE (bm25 on the ParadeDB path, fts otherwise) and a vector CTE (exact scan, cosine distance), candidate_depth from the request. The RBAC predicate (role_mask & $mask) <> 0 must appear in EVERY CTE; never filter in Python. Deterministic tie-break by name. Parameterized SQL only.
   If D9 is on the fallback path, the bm25 mode returns 400 "bm25 unavailable on this database" (don't fake it).
2. POST /v1/retrieve per docs/05 §5.2, returning lex_rank, vec_rank, rrf and timings_ms {embed, sql, total} measured with time.perf_counter.
3. Tests: RRF math on a hand-built example; each mode returns ≤ k and deterministic order; RBAC PROPERTY TEST: for every role bit 0..3 and combinations, for a sample of queries in every mode, no returned tool has (role_mask & mask) = 0, and directly assert that a known admin-only tool that best matches a query is absent for the developer role.
4. evals/fluxbench/retrieval_eval.py: for every query in queries.jsonl and every mode, call /v1/retrieve (role_mask = the union of all roles, so every gold tool is visible; plus a separate pass per role for M10), compute recall@5 and MRR, unauthorized_visible, embed/sql/total latency P50/P95; write rows per docs/07 §7.4 to evals/results/<date>_retrieval-ablation_<sha>.jsonl and print a Markdown summary with N.

Acceptance criteria: make test green including the RBAC property test; retrieval_eval prints a table for all available modes with N, and unauthorized_visible = 0.
```

## d) Verification
```bash
make test
make run-ret & sleep 5
curl -s localhost:8090/v1/retrieve -H 'content-type: application/json' \
  -d '{"query":"delete the payments project","role_mask":1,"k":5,"mode":"hybrid","candidate_depth":50}'
.venv/bin/python -m fluxbench.retrieval_eval
kill %1
```

## e) Defend-it
- *Why RRF instead of a weighted sum of scores?* BM25 scores and cosine similarities live on different scales; ranks don't need calibration.
- *Why must the filter be inside each CTE?* If you filter after taking top-k, unauthorized tools can push authorized ones out, and a later bug could leak them.
- *What did the ablation show?* Answer with your numbers from this run, and say which mode won on which query type.

## f) Commit and report
`feat(retrieval): hybrid RRF retrieval with in-query RBAC and ablation eval` · Paste back: the Markdown summary. Add M1/M5a/M10 rows to docs/18-MEASUREMENTS-LOG.md (labeled synthetic, N, mock/real = local).
