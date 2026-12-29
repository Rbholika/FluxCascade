# STEP 05: SQL migrations and migrate runner

## Built
- `sql/001_extensions.sql` — `vector` + `pg_search` (idempotent; also created by compose init, but migrations are self-contained).
- `sql/002_roles.sql` — `roles(bit CHECK 0..62, name, description)`. Bit 63 reserved (signed bigint, D13).
- `sql/003_tools.sql` — `mcp_servers` + `tools` exactly per docs/04 §4.2: generated `tsv`, `vector(384)`, `role_mask bigint CHECK (<> 0)`, `is_core`, `synthetic`, `param_names`.
- `sql/004_indexes.sql` — GIN on `tsv` (fts mode); ParadeDB BM25 index (bm25 mode); explicit comment on why **no** HNSW/IVFFlat (D13).
- `sql/005_seed_roles.sql` — the four roles (developer/sre/admin/analyst, bits 0–3), `ON CONFLICT DO NOTHING`.
- `scripts/migrate.sh` — applies `sql/0*.sql` in order inside the postgres container via `psql -v ON_ERROR_STOP=1`, piping host files over stdin; tracks applied versions in `schema_migrations(version pk, applied_at)` so re-runs are no-ops.
- Makefile `migrate` → `bash scripts/migrate.sh`.

## VERIFY checked
- **V5 ParadeDB BM25 index syntax** (https://www.paradedb.com/docs/reference/indexing/create-index, "requires 0.28.0+"): the current syntax is `CREATE INDEX … USING paradedb (<key_col>, <fields…>)` with the **first column as the key** — NOT the older `USING bm25 (…) WITH (key_field='id')`. URL cited in `004_indexes.sql`. Confirmed empirically on our `pg_search 0.28.4` build: `CREATE INDEX tools_search_bm25 ON tools USING paradedb (id, search_text)` succeeds; `\d tools` shows `"tools_search_bm25" paradedb (id, search_text)`.

## Verification (acceptance criteria)
- `make up && make migrate && make migrate` → 1st applies 001–005, 2nd prints `skip …`/`nothing to apply` (idempotent).
- `\d tools` matches docs/04 §4.2 (columns, types, generated `tsv`, indexes, FK, check constraint).
- `select … from roles` → 4 rows, bits 0–3.
- Inserting a tool with `role_mask = 0` → `ERROR: … violates check constraint "tools_role_mask_check"` (the surrounding txn rolled back, so no test row persisted).

## Deviations / notes
- **Syntax change vs. the schema doc's hint:** docs/04 §4.2 and `spikes/` referenced the legacy `USING bm25 … WITH (key_field=…)`; current ParadeDB uses `USING paradedb (id, …)`. Used the current syntax (VERIFY rule) and documented it in the migration comment.
- **roles.bit CHECK is 0..62, not 0..63.** Aligns the DDL with the reserved-bit-63 rule (D13) already enforced in config; updated docs/04 §4.2 to match.
- **role_mask is not in the BM25 index.** The RBAC predicate is bitwise (`role_mask & $mask <> 0`), which pg_search can't push into the index, so it stays a WHERE post-filter — correct and cheap at this N (D13). Noted in the migration.
- No unit tests this step (SQL only); the acceptance is the idempotent migrate run + the constraint rejection, both verified live.

## Teach-back
1. **Generated `tsv` column.** `tsv` is `GENERATED ALWAYS … STORED` from `search_text`, so the full-text vector can never drift from the source text — no trigger to maintain.
2. **`schema_migrations` instead of Flyway.** Four files don't justify a tool; a version-ledger table + `ON_ERROR_STOP` gives the same "apply once, re-run is a no-op" guarantee, which I can defend line by line.
3. **`CHECK (role_mask <> 0)`.** RBAC is structural: a tool nobody can see is a data bug, so the database rejects it at write time rather than letting it hide silently.

## Defend-it
- *Why no vector index?* An ANN index applies the RBAC filter *after* the index scan, so a selective role mask can return < k rows; at ~10²–10³ tools an exact scan with the filter inline is both correct and fast (D13).
- *Why pipe files over stdin instead of `psql -f path`?* The SQL lives on the host; the container can't see host paths, so the runner streams each file into the container's psql stdin.
- *Why is the BM25 index keyed by `id`?* ParadeDB ≥0.28 takes the first indexed column as the key; `id` is the primary key, so each tool maps to exactly one indexed row.

## Numbers produced
None.
