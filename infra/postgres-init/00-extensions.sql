-- Enable the Postgres extensions FluxCascade needs (D9). Runs once, on an empty
-- data dir, via /docker-entrypoint-initdb.d. Idempotent so re-runs are safe.
--
-- vector    pgvector: vector columns + distance operators for embedding search
--           (D13 exact scan). https://github.com/pgvector/pgvector
-- pg_search ParadeDB BM25 index + search for lexical retrieval (D9).
--           https://www.paradedb.com/docs/start/install
CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS pg_search;
