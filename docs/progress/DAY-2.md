# Day 2 summary
- Steps done: STEP-05 (SQL migrations: roles/servers/tools/indexes + idempotent `make migrate`), STEP-06 (datasets: 129 real MCP tools from 12 servers + 129 seeded distractors = 258 catalog, 150 LLM-generated queries; all three HUMAN CHECKPOINTS cleared), STEP-07 (retrieval-py: fastembed bge-small-en-v1.5 ONNX embeddings + idempotent seed), STEP-08 (hybrid RRF retrieval with in-query RBAC, four modes, first measured numbers).
- Tests: `make lint test` → pass. Go `-race` ok; pytest **24 dataset + 12 retrieval** green, including the RBAC property test (role bits 0..3 × modes, unauthorized = 0) and a live-DB idempotent-seed and mode-determinism check. Tests needing Postgres skip cleanly when it's down.
- Datasets: tool ids are `<server>__<tool>` (valid OpenAI/Anthropic function names, V7/V8); all tool descriptions re-extracted byte-for-byte from pinned source (test-guarded); generator model `gemini-3.8-flash` (gemini-2.0-flash retired); human-check agreement **30/30 = 1.000 (95% Wilson [0.886, 1.000])**; GitHub-twin equivalence groups for fair scoring (strict + equivalence-aware).
- Checkpoints cleared (Ritwik): CP1 MCP server list (+github-official, +grafana), CP2 pre-Gemini (ids/verbatim/model), CP3 labels (all 30 agreed). Labels LLM-generated (generator model recorded); 30-row seeded sample drafted by an LLM (Claude) and fully reviewed by Ritwik with gold-tool descriptions and look-alikes side by side.
- First measured numbers (synthetic, N=150, local, no LLM) — retrieval-ablation, logged in docs/18 (published result file):
  - **M1 recall@5:** fts_and 0.013 · fts_or 0.527 · bm25 0.587 · vector 0.600 · **hybrid 0.683** (equiv-aware 0.703); MRR hybrid 0.538.
  - **M5a retrieval latency (total p50/p95 ms):** hybrid 41.8/52.6, vector 35.0/46.2, bm25 26.7/30.6, fts_or 25.1/29.1, fts_and 22.7/29.8.
  - **M10 unauthorized-tool visibility = 0** across 150 × 4 roles × 5 modes.
- New/changed ADRs: none new today. Applied: D9 (ParadeDB BM25 via `paradedb.match` + `pdb.score`, V5), D13 (exact vector scan, no ANN index; RBAC bitmask in every CTE), D18 (search_text = name + description + param names, bare name), D26 (Go 1.26).
- Blockers / risks:
  - **Not pushed from here** — the auto-mode permission check blocked `git push`; Ritwik must push. CI has not run on GitHub for Day-2 commits.
  - Env fact: retrieval service RSS 222.4 MiB (ONNX, no PyTorch); catalog embed ~3.7 s for 258 tools.
  - fts_and is a weak lexical baseline (websearch AND-semantics); fts_or is the fair lexical baseline (0.527); bm25 is the lexical mode hybrid fuses — expected, documented.
- Plan for tomorrow (Day 3): STEP-09 → STEP-11 (gateway ↔ retrieval wiring, context compiler / tool-set strategies, prefix stability), Day-3 checkpoint after STEP-11.

## Action for Ritwik (checkpoint)
Please `git push` and confirm CI goes green on GitHub, then say **continue**. Commits this day: `4f340fa`, `ca37c93`, `695c105`, `fa6de1b`, `c7238b0`, `876096f` (STEP-07), `9627365` (STEP-08), plus the Day-2 docs commit. Infra has been stopped (`make down`).
