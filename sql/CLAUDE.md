# sql
**Owns:** numbered migrations (`001_extensions.sql`, `002_roles.sql`, `003_tools.sql`, `004_indexes.sql`) and the seed loader inputs.
**Decisions:** D9, D13, D18. Schema: `docs/04-DATABASE-SCHEMA.md`.
**Rules:** no HNSW/IVF index in v1 (exact scan, D13). Index syntax for `pg_search` BM25 must be taken from current ParadeDB docs (VERIFY), with the URL in a comment.
**Must not live here:** benchmark results (they're JSONL files in `evals/results/`).
