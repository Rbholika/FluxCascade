# STEP 06: dataset build — real MCP catalog, distractors, query set

## Built
- `evals/data/mcp_real/*.json` — **129 real tools from 12 servers** (filesystem, git, fetch, memory, time, github-archived, postgres, sqlite, slack, brave-search, github-official, grafana), V10 shape `{name, description, inputSchema}`, each file tagged `synthetic:false` + `source_url` + `license`.
- `evals/data/mcp_real/SOURCES.md` — per-server pinned commit, license, and the pre-declared subset rules for the two large servers (github-official, grafana), plus the tool-id scheme.
- `evals/fluxbench/datasets/` — `catalog.py` (load + `search_text` D18 + `qualified_id`), `distractors.py` (seeded near-duplicate generator), `roles.py` (role→mask from `role_rules.yaml`), `gen_queries.py` (Gemini batch generation), `human_check.py` (sample/review/score), `equivalences.py` (scoring groups), `_extract.py` (verbatim description re-extraction).
- `evals/config/` — `datasets.yaml` (seed 42, catalog target, budget, generator model, empty `server_aliases`), `role_rules.yaml`, `equivalences.yaml` (17 GitHub-twin groups).
- `evals/data/distractors/distractors.json` — 129 synthetic distractors → **catalog 258, synthetic_fraction 0.5**.
- `evals/data/queries.jsonl` — **150 queries** (leading metadata line + rows), gold tools are real `__`-qualified ids.
- `evals/data/human_check_sample.csv` + `human_check_review.csv` — 30-row seeded audit sample and the review sheet (gold descriptions + look-alikes).
- `evals/tests/test_datasets.py` — 20 tests (determinism, role coverage, catalog V10 shape, id validity, verbatim-description re-check, equivalence scoring, review helpers, query-file validity).

## Checkpoints cleared
- **CP1 (server list):** approved; added github-official + grafana as permissive-licensed servers, ~20 tools each by a pre-declared rule in SOURCES.md.
- **CP2 (before Gemini):** three fixes landed first — `__` tool ids (`^[a-zA-Z0-9_-]{1,64}$`, V7/V8), verbatim descriptions re-extracted from a `_source/` cache, and a live `models.list` (gemini-2.0-flash retired → generator set to `gemini-3.8-flash`).
- **CP3 (labels):** 30-row sample reviewed; **agreement 30/30 = 1.000 (95% Wilson [0.886, 1.000])**.

## VERIFY checked
- **V2 Gemini REST** (generateContent + models.list), confirmed live 2026-12-30; key read from env/.env, never printed.
- **V7/V8 function-name constraints** — OpenAI max 64, Anthropic max 128; `__` id scheme uses the 64 intersection. Cited in `catalog.py` and SOURCES.md.
- **V10 MCP tool shape** — `{name, description, inputSchema}`, enforced by a test.

## Verification (acceptance criteria)
- `make lint` clean; `make test` 20 passed (+ gateway Go tests ok).
- Generation: 150 queries, **0 dropped** as invalid gold, 16 LLM calls (budget 30); type mix paraphrase 46 / multi_step 39 / keyword 34 / hard_negative 31.
- All catalog + query + distractor ids match `^[a-zA-Z0-9_-]{1,64}$` and contain `__` (longest 43 → no aliases needed).
- Stored tool descriptions re-match the `_source/` cache byte-for-byte (test).

## Deviations / notes
- **Tool-id separator `/` → `__`** (D-note): `/` is not a legal OpenAI/Anthropic function-name char; ids are `<server>__<tool>`. `search_text` still uses the bare name (D18).
- **Generator model:** config's `gemini-2.0-flash` was retired per models.list; switched to the newest stable non-lite Flash, `gemini-3.8-flash`.
- **Equivalence groups (added after generation, no regeneration):** the two GitHub servers share 17 functionally identical tools and queries are server-agnostic, so M1/M2 report both a strict and an equivalence-aware score (docs/07 §7.1).
- **Param-description fidelity:** tool-level descriptions are verbatim; inputSchema *param* descriptions stay transcribed because some are runtime-assembled in source (e.g. filesystem `pathField` appends `PATH_RULE`) and don't feed retrieval (D18). Documented in `extract_notes.md`.

## Label provenance
Labels LLM-generated (generator model recorded); 30-row seeded sample drafted by an LLM (Claude) and fully reviewed by Ritwik with gold-tool descriptions and look-alikes side by side. Recorded in `queries.jsonl` metadata, `extract_notes.md`, and docs/07 §7.2.

## Teach-back
1. **Why distractors at 50%.** Hard negatives (near-duplicate names/verbs/params) are what make recall@k meaningful; a catalog of only real tools over-states retrieval because there's nothing to confuse it with.
2. **Why a metadata line in the JSONL.** Provenance (generator model, date, git_sha, seed, human-check agreement) travels *with* the data, so any result derived from it is reproducible and auditable; readers skip the non-query line.
3. **Why equivalence-aware scoring is reported *alongside* strict, not instead.** Strict is the honest headline; equivalence-aware just prevents the GitHub-twin overlap from being counted as error. Showing both lets a reader see the gap.

## Defend-it
- *Why re-extract descriptions from a cache instead of trusting the first pass?* The first pass paraphrased; a benchmark that claims real tools must use the real wording, so descriptions are parsed byte-for-byte from pinned source and a test guards against drift.
- *Why is the generator barred from M2?* A model scored on queries it wrote would be graded on its own phrasing; the bias guard forces a different model (or Groq) for M2.
- *Why `__` and not a hash?* It stays human-readable and reversible to `<server>, <tool>` while being a valid function name on both providers.

## Numbers produced
- Human-check agreement: **30/30 = 1.000 (95% Wilson [0.886, 1.000])**, N=30 seeded sample. (Retrieval M1/M5a and M10 come in STEP-08.)
