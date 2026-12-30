# STEP 08: hybrid retrieval with RBAC, five modes, first measured M1

## Built
- `retrieval-py/retrieval/retrieve.py` — modes `fts_and | fts_or | bm25 | vector | hybrid`. The RBAC predicate `(role_mask & $mask) <> 0` is inside **every** ranking CTE. `rrf_fuse()` (pure, unit-tested) does the RRF sum `Σ 1/(k+r)` (k=60) and deterministic name tie-break; ranking + authorization stay in SQL. `bm25_available()` gates bm25 (400 if pg_search absent).
- `retrieval-py/retrieval/app.py` — `POST /v1/retrieve` per docs/05 §5.2 (`tools[].{name,description,input_schema,rrf,lex_rank,vec_rank}`, `timings_ms{embed,sql,total}`); 400 on zero mask or bm25-unavailable.
- `retrieval-py/tests/{test_rrf,test_modes,test_rbac_property}.py` + `conftest.py` — RRF math on a hand-built example (pure); each mode ≤ k and deterministic (DB); the RBAC **property test** over role bits 0..3 and combinations × modes × sample queries (unauthorized = 0), plus admin-only `filesystem__delete_file` absent for the developer role. DB tests skip when Postgres is down.
- `evals/fluxbench/retrieval_eval.py` — calls the service for every query × mode (union-of-roles pass for recall@5/MRR, a per-role pass for M10), writes §7.4 rows to `evals/results/<date>_retrieval-ablation_<sha>.jsonl`, prints a Markdown summary with N. Reports strict **and** equivalence-aware scores (docs/07 §7.1).
- Settings: `rrf_k` (60), `candidate_depth` (50).

## VERIFY checked (live, pg_search 0.28.4 / pgvector, 2026-12-30)
- **V5 ParadeDB:** bm25 = `id @@@ paradedb.match('search_text', $q)` (plain-term builder — the bare `@@@ $text` form **500s** on `:`/`(` in NL queries; reproduced and fixed), BM25 score `pdb.score(id)` (`paradedb.score` is deprecated V1). Cited in `retrieve.py`.
- **V6 pgvector:** cosine `embedding <=> $qv`; `EXPLAIN` shows a Seq Scan (no vector index) — the exact scan v1 wants (D13).

## Verification (acceptance criteria)
- `make test`: Go `-race` ok + pytest green **including the RBAC property test**.
- `retrieval_eval` prints a table for all modes with N=150; **unauthorized_visible = 0** everywhere.
- curl `/v1/retrieve` returns ranked tools with `lex_rank/vec_rank/rrf` and `timings_ms`.

## First measured numbers (synthetic, N=150, local, no LLM)
Five modes (fts_or added as a fair lexical baseline after the first run; see the fix commit):
| mode | recall@5 | recall@5 (equiv) | MRR | p50/p95 total ms | unauth |
|---|---|---|---|---|---|
| fts_and | 0.013 | 0.013 | 0.013 | 22.7 / 29.8 | 0 |
| fts_or | 0.527 | 0.540 | 0.417 | 25.1 / 29.1 | 0 |
| bm25 | 0.587 | 0.603 | 0.483 | 26.7 / 30.6 | 0 |
| vector | 0.600 | 0.617 | 0.441 | 35.0 / 46.2 | 0 |
| **hybrid** | **0.683** | **0.703** | **0.538** | 41.8 / 52.6 | 0 |

Result file: `evals/results/published/2026-12-30_retrieval-ablation_d10d584.jsonl` (commit d10d584, clean tree). Logged in docs/18.

## What the ablation showed
- **Hybrid wins** (recall@5 0.683 vs vector 0.600, bm25 0.587): BM25 and vector catch different queries, and RRF fuses them without score calibration.
- **fts_and is a weak baseline** (0.013): `websearch_to_tsquery` is AND-semantics, so a NL query rarely shares *all* tokens with a tool's text. **fts_or** (same lexemes, OR) is the fair lexical baseline at 0.527; bm25 (0.587) edges it out and is what hybrid fuses on the ParadeDB path.
- **Equivalence-aware is ~+0.02** over strict — the GitHub twins account for a small, real share of "misses" that are actually correct.

## Deviations / notes
- **Hybrid's lexical arm is BM25 on the ParadeDB path** (FTS only as the portable fallback), as the step requires; wiring it to FTS first made hybrid == vector (caught in the ablation, fixed).
- **RRF fusion sum is in Python (`rrf_fuse`), ranking + RBAC in SQL.** §4.3 sketches a single-query GROUP BY; splitting the trivial `Σ 1/(k+r)` into a tested pure function keeps the fusion math defensible while authorization stays structural in every CTE. Behaviour is identical (k=60, ties by name).
- **Per-request DB connection** (localhost, low QPS). A pool is a later optimization if latency needs it.
- bm25/hybrid set `paradedb.planner_warnings='off'` per transaction — the warnings are perf-only (RBAC post-filter + name tie-break at N≈10²; D13), correctness holds.
- **Determinism (investigated after the first runs showed bm25 drifting 0.580→0.587).** Cause: a fresh `make seed` **rebuilds the ParadeDB BM25 index**, and ParadeDB recomputes BM25 scores from the new segment layout, so a few near-tied tools can swap adjacent ranks. Tie-breaks were already deterministic — `score DESC, name ASC` in every CTE, `-rrf, name` in `rrf_fuse` (the GitHub twins aren't exact-tied: archived 10.52 > official 9.36 for "list issues", so `name ASC` never even engages there). The drift is purely upstream re-scoring on index rebuild, not our ordering. Confirmed with a guard: **two consecutive runs on the same seeded DB are byte-identical** (750 rows, every mode). Standalone `recall@5` (fts_and, fts_or, bm25, vector) is stable across fresh re-seeds; BM25-derived MRR and hybrid (strict and equivalence-aware) vary slightly because ParadeDB re-scores on index rebuild. Observed hybrid across re-seeds: recall@5 0.683–0.690 (equiv 0.703–0.710), MRR 0.538–0.557 — three back-to-back fresh TRUNCATE+re-seed rebuilds this change ran were identical at 0.683 / 0.703 / 0.538, and the higher end came from earlier re-seeds via a full container rebuild (a different index-build path). So we publish from one fixed seeded DB and the eval now **refuses a dirty tree** (or marks `--allow-dirty` runs), tying every published `git_sha` to clean, committed code.

## Teach-back
1. **Why the filter must be inside every CTE.** If you took top-k first and filtered after, an unauthorized tool could push an authorized one out of the k, and a later refactor could leak it. In-CTE filtering makes a leak structurally impossible — the property test proves it over all roles.
2. **Why RRF, not a weighted score sum.** BM25 scores and cosine similarities live on different, uncalibrated scales; rank reciprocals are comparable without tuning a weight.
3. **Why hybrid beat both single modes.** Lexical nails exact term matches (tool names/params), vector nails paraphrases; the queries are a mix, so fusing ranks recovers wins each mode misses alone.

## Defend-it
- *Prove unauthorized tools can never be returned.* Structural (predicate in every CTE) + the property test over role bits 0..3 and combos, + the direct admin-only-absent check. M10 = 0 across 150×4×5.
- *What did the ablation show?* Hybrid best (0.683), vector ≥ bm25 on recall but bm25 better on MRR (ranks exact matches higher); fts_or (0.527) a fair lexical baseline, fts_and (0.013) weak due to AND-semantics.

## Numbers produced
M1 (recall@5 + MRR, 5 modes), M5a (retrieval latency p50/p95), M10 (= 0) — all in docs/18, labeled synthetic, N=150, local.
