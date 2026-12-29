-- fts mode: a GIN index on the generated tsvector.
CREATE INDEX IF NOT EXISTS tools_tsv_gin ON tools USING gin (tsv);

-- bm25 mode: ParadeDB pg_search index. Current syntax (ParadeDB >= 0.28.0,
-- our build is pg_search 0.28.4) is `USING paradedb (<key_col>, <fields...>)`
-- with the FIRST column as the key — NOT the older
-- `USING bm25 (...) WITH (key_field=...)`.
-- https://www.paradedb.com/docs/reference/indexing/create-index  (requires 0.28.0+)
-- Verified against our pg_search 0.28.4 build in STEP-05.
-- role_mask is deliberately NOT in this index: the RBAC predicate is a bitwise
-- test (role_mask & $mask <> 0), which pg_search cannot push into the index, so
-- it stays a WHERE post-filter (correct, and cheap at this N — D13).
CREATE INDEX IF NOT EXISTS tools_search_bm25 ON tools USING paradedb (id, search_text);

-- NO HNSW/IVFFlat index in v1 (D13): an ANN scan applies the RBAC filter AFTER
-- the index scan, so a selective role mask can return fewer than k rows. At
-- ~10^2-10^3 tools an exact scan is both correct and fast.
