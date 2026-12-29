# STEP 05: SQL migrations and migrate runner
**Day 2 · 45 min · depends on: STEP-01 · VERIFY: V5 (ParadeDB path), V6**

## a) Goal and why it matters
A schema that makes RBAC structural (a non-zero `role_mask` on every tool) and supports all four retrieval modes. Interview angle: "Why no vector index?" → exact scan is correct with filters and fast at this N (D13).

## b) Files
`sql/001_extensions.sql`, `sql/002_roles.sql`, `sql/003_tools.sql`, `sql/004_indexes.sql`, `sql/005_seed_roles.sql`, `scripts/migrate.sh`, Makefile `migrate`.

## c) CODING-AGENT PROMPT
```
Implement STEP 05 of FluxCascade. Read CLAUDE.md, sql/CLAUDE.md, docs/04-DATABASE-SCHEMA.md (§4.1-4.4), docs/06-DECISIONS.md D9, D13, D18. Use the D9 path recorded in STEP-01 (check docker-compose.yml for the image).

Requirements:
1. Migrations exactly per docs/04 §4.2 (tables roles, mcp_servers, tools with the generated tsv column, vector(384), role_mask CHECK <> 0, is_core, synthetic).
2. 004_indexes.sql: GIN index on tsv (fts mode). ParadeDB path: create the BM25 index over search_text using the syntax from the CURRENT ParadeDB docs (V5); paste the doc URL in a comment; make sure the index includes what's needed to filter by role_mask and is keyed by id. No HNSW/IVFFlat index (D13): add a comment saying why.
3. 005_seed_roles.sql: the four roles from docs/04 §4.4 (bits 0-3), idempotent (ON CONFLICT DO NOTHING).
4. scripts/migrate.sh: apply files in order inside the postgres container (docker compose exec -T postgres psql -v ON_ERROR_STOP=1 …), tracked in a schema_migrations(version text primary key, applied_at) table so re-running is a no-op.
5. Makefile migrate → scripts/migrate.sh.

Acceptance criteria: make migrate twice → second run applies nothing; \d tools matches docs/04; inserting a tool with role_mask = 0 fails.
```

## d) Verification
```bash
make up && make migrate && make migrate     # second run: "nothing to apply"
docker compose exec -T postgres psql -U flux -d flux -c "\d tools"
docker compose exec -T postgres psql -U flux -d flux -c "select * from roles order by bit;"
docker compose exec -T postgres psql -U flux -d flux -c "insert into mcp_servers values ('t','x','MIT',true); insert into tools(name,server_id,description,input_schema,search_text,role_mask,synthetic,embedding) values ('bad','t','d','{}','d',0,true,array_fill(0,array[384])::vector);"   # → check constraint error
```

## e) Defend-it
- *Why a generated tsv column?* It can never drift from search_text.
- *Why a schema_migrations table instead of a tool like Flyway?* Four files don't justify a dependency; the pattern is the same.
- *Why CHECK role_mask <> 0?* A tool nobody can see is a data bug; the database rejects it.

## f) Commit and report
`feat(sql): schema for tools, roles and retrieval indexes` · Paste back: `\d tools` output + the constraint error.
