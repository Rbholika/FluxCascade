-- Extensions FluxCascade needs (D9). Idempotent; also created by the compose
-- init script, but migrations are self-contained so a bare Postgres works too.
-- pgvector: vector columns + distance operators (D13). https://github.com/pgvector/pgvector
-- pg_search: ParadeDB BM25 search (D9). https://www.paradedb.com/docs
CREATE EXTENSION IF NOT EXISTS vector;
CREATE EXTENSION IF NOT EXISTS pg_search;
