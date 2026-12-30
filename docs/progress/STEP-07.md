# STEP 07: embedding service and seed loader

## Built
- `retrieval-py/retrieval/settings.py` — env config (`FLUX_` prefix): `pg_dsn` (default `postgres://flux:flux@127.0.0.1:5432/flux`), `embed_model`/`embed_dim`/`embed_batch`/`embed_max_texts`, `cache_dir` (`.fastembed_cache`), bind `127.0.0.1:8090`.
- `retrieval-py/retrieval/embed.py` — `Embedder` loads `TextEmbedding("BAAI/bge-small-en-v1.5")` once into the git-ignored cache, **asserts output dim 384 at startup**, `embed(texts) -> list[list[float]]` batched; `get_embedder()` process singleton.
- `retrieval-py/retrieval/db.py` — psycopg3 `connect()` + `to_pgvector()` (text literal cast to `vector`).
- `retrieval-py/retrieval/app.py` — FastAPI (single worker): lifespan loads the model and prints RSS; `GET /healthz` → `{status, model_loaded}`; `POST /v1/embed` per docs/05 §5.2 (`{model, dim, vectors}`), 400 over `embed_max_texts`.
- `retrieval-py/retrieval/seed.py` — reads `evals/data/mcp_real/*.json` + `distractors.json`; `build_catalog()` (pure) builds server + tool rows: `name = <server>__<tool>`, `search_text` = bare name + description + param names (D18), `role_mask` from `roles.py` for real tools (distractors already carry one), `is_core` from `config.core_tools`; embeds all `search_text` once; **idempotent upsert** by `name` / server `id`; prints counts + embed time.
- `evals/config/datasets.yaml` — `core_tools` list (5 generic tools).
- `retrieval-py/pyproject.toml` — added `psutil`, `pyyaml`. Makefile `seed`, `run-ret` wired. `.fastembed_cache/` git-ignored.
- `retrieval-py/tests/test_embed.py` — dim/batching, `build_catalog` shape + D18 search_text + is_core, idempotent seed (DB test, skips if DB down).

## VERIFY checked
- **V11 fastembed model + dim** — `TextEmbedding.list_supported_models()` lists `BAAI/bge-small-en-v1.5` at **dim 384** (fastembed 0.10.0, confirmed 2026-12-30). Cited in `embed.py`. https://qdrant.github.io/fastembed/examples/Supported_Models/

## Verification (acceptance criteria)
- `make up && make migrate && make seed && make seed` → 1st seeds, 2nd is a no-op: **258 tools (129 real + 129 synthetic), 36 servers, 5 core, all role_mask<>0**.
- `GET /healthz` → `{"status":"ok","model_loaded":true}`.
- `POST /v1/embed {"texts":["list open pull requests"]}` → `model BAAI/bge-small-en-v1.5`, `dim 384`, 384-float vectors.
- Startup RSS logged: **222.4 MiB** (psutil). Catalog embed: **258 texts in ~3.7 s** (batch 64, CPU).
- `make lint` clean; `make test` → Go `-race` ok + **24 pytest passed** (incl. live DB idempotency).

## Deviations / notes
- **RSS via `psutil`, not `/proc`.** The service runs natively on Windows (no `/proc/self/status`); `psutil` is cross-platform and added as a dep. RSS failure never blocks startup (diagnostics only).
- **`seed.py` imports `fluxbench.datasets`.** The seed is the bridge from the evals-owned datasets into the DB and reuses `roles.role_mask` so RBAC masks have a single source of truth (no duplicated policy). Both packages share the venv (`make venv` installs both `-e`). This is data loading, not benchmark scoring (which stays out of retrieval-py).
- **`/v1/retrieve` not in this step** — docs/05 lists it, but STEP-07 scope is embed + healthz + seed; retrieval queries land next.
- **`search_text` uses the bare tool name (D18)**, never the `__`-qualified id, so the id's server prefix can't leak into lexical/vector matching. Asserted in a test.

## Teach-back
1. **Why embed at seed time, query at request time.** Catalog vectors are static, so paying for them once keeps per-request latency to a single query embedding — which we *report* in `timings_ms.embed` later.
2. **Why assert the dim at load.** A wrong model id (or a future fastembed change) would silently produce vectors the DB's `vector(384)` column rejects on the 259th row; asserting at startup turns that into one clear error before any work.
3. **Why upsert by `name`.** `name` is the unique `<server>__<tool>` id, so re-seeding overwrites a tool in place rather than duplicating it — `make seed` is safe to run any time, and the second run proved it (counts unchanged).

## Defend-it
- *Why bge-small + ONNX and not an embedding API?* $0, no data egress, predictable CPU latency, and ~222 MiB RSS with no PyTorch — fits the laptop budget (D5, D21).
- *Why index parameter names?* Params carry intent words (`repo`, `bucket`, `query`) that descriptions often omit (D18).
- *Why send the vector as a text literal?* pgvector accepts `'[...]'::vector`; sending a Python list would make psycopg adapt it as a Postgres array and fail the cast.

## Numbers produced
- Environment facts logged in docs/18: retrieval RSS 222.4 MiB; catalog embed ~3.7 s for 258 tools. (No benchmark metrics yet — those are STEP-08.)
