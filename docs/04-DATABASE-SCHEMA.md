# 04 · Database and storage schema

Postgres is the **system of record** (catalog, RBAC, embeddings). Redis is the **request-path working set** (task tool sets, refs, snapshots), and everything in it has a TTL (D22). Benchmark results are **JSONL files**, not tables, so they're versioned with the commit that produced them.

## 4.1 ER diagram
```mermaid
erDiagram
  ROLES }o--o{ TOOLS : "bit i of role_mask (no join table, D13)"
  MCP_SERVERS ||--o{ TOOLS : provides
  ROLES {
    smallint bit PK "0..62 (CHECK; bit 63 reserved, signed bigint)"
    text name UK
    text description
  }
  MCP_SERVERS {
    text id PK "e.g. github, filesystem"
    text source_url "repo path or commit URL"
    text license
    boolean synthetic
  }
  TOOLS {
    bigint id PK
    text name UK "server__tool"
    text server_id FK
    text description
    jsonb input_schema
    text_array param_names
    text search_text "name + description + param names"
    bigint role_mask "bit i = role i may see it"
    boolean synthetic
    boolean is_core "member of core set"
    vector embedding "384-d, bge-small"
    tsvector tsv "GENERATED ALWAYS from search_text"
    timestamptz created_at
  }
```
**Indexes (`004_indexes.sql`, verified against the code):** `tools_tsv_gin` — GIN on the generated `tsv` (fts modes); `tools_search_bm25` — ParadeDB `USING paradedb (id, search_text)` (bm25 mode, pg_search 0.28.4, key column first); **no HNSW/IVFFlat index** — vector search is an exact scan (D13), so the `role_mask & $mask` RBAC predicate stays a correct WHERE post-filter and a selective mask can never return fewer than *k* rows.

## 4.2 DDL (design draft; final DDL is written in STEP-05)
```sql
-- 001_extensions.sql
CREATE EXTENSION IF NOT EXISTS vector;
-- ParadeDB path only (D9): CREATE EXTENSION IF NOT EXISTS pg_search;  -- VERIFY in ParadeDB docs

-- 002_roles.sql
CREATE TABLE IF NOT EXISTS roles (
  bit         smallint PRIMARY KEY CHECK (bit BETWEEN 0 AND 62),  -- bit 63 reserved (signed bigint, D13)
  name        text UNIQUE NOT NULL,
  description text NOT NULL DEFAULT ''
);

-- 003_tools.sql
CREATE TABLE IF NOT EXISTS mcp_servers (
  id         text PRIMARY KEY,
  source_url text NOT NULL,
  license    text NOT NULL,
  synthetic  boolean NOT NULL
);
CREATE TABLE IF NOT EXISTS tools (
  id           bigserial PRIMARY KEY,
  name         text UNIQUE NOT NULL,
  server_id    text NOT NULL REFERENCES mcp_servers(id),
  description  text NOT NULL,
  input_schema jsonb NOT NULL,
  param_names  text[] NOT NULL DEFAULT '{}',
  search_text  text NOT NULL,
  role_mask    bigint NOT NULL CHECK (role_mask <> 0),
  synthetic    boolean NOT NULL,
  is_core      boolean NOT NULL DEFAULT false,
  embedding    vector(384) NOT NULL,
  tsv          tsvector GENERATED ALWAYS AS (to_tsvector('english', search_text)) STORED,
  created_at   timestamptz NOT NULL DEFAULT now()
);

-- 004_indexes.sql
CREATE INDEX IF NOT EXISTS tools_tsv_gin ON tools USING gin (tsv);   -- fts mode
-- BM25 index (ParadeDB path): syntax from current pg_search docs, URL in a comment. VERIFY.
-- NO vector index in v1: exact scan (D13).
```

## 4.3 Hybrid retrieval query (pattern proven in `spikes/hybrid_rrf_rbac.sql`)
```sql
-- $1 query text, $2 query embedding, $3 caller role mask, $4 k, $5 candidate depth (e.g. 50)
WITH lex AS (            -- in bm25 mode this CTE uses pg_search scoring instead (VERIFY syntax)
  SELECT id, row_number() OVER (ORDER BY ts_rank_cd(tsv, q) DESC) AS r
  FROM tools, websearch_to_tsquery('english', $1) q
  WHERE tsv @@ q AND (role_mask & $3) <> 0
  ORDER BY ts_rank_cd(tsv, q) DESC LIMIT $5
), vec AS (
  SELECT id, row_number() OVER (ORDER BY embedding <=> $2) AS r
  FROM tools
  WHERE (role_mask & $3) <> 0
  ORDER BY embedding <=> $2 LIMIT $5
)
SELECT t.name, t.description, t.input_schema,
       sum(1.0 / (60 + x.r)) AS rrf,
       min(x.r) FILTER (WHERE x.src = 'lex') AS lex_rank,
       min(x.r) FILTER (WHERE x.src = 'vec') AS vec_rank
FROM (SELECT id, r, 'lex' AS src FROM lex UNION ALL SELECT id, r, 'vec' FROM vec) x
JOIN tools t USING (id)
GROUP BY t.id
ORDER BY rrf DESC, t.name
LIMIT $4;
```
Rules: the RBAC predicate appears in **every** CTE. Ties break by name, so results are deterministic. RRF k = 60 is a config constant.

## 4.4 Role model (v1 seed)
| bit | name | sees |
|---|---|---|
| 0 | developer | read tools for code, issues, logs |
| 1 | sre | developer tools + infra read + restarts |
| 2 | admin | everything, including destructive tools |
| 3 | analyst | data/query tools only |
The 64-role ceiling comes from `bigint` (D13). Usable bits are 0..62: `bigint` is signed, so bit 63 is reserved (the gateway rejects a role mask with bit 63 set). At scale this would become a roles join table or Postgres RLS (future work).

## 4.5 Redis key schema
| Key | Value | TTL (config) | Written by |
|---|---|---|---|
| `flux:task:{session}:{task}` | JSON: tool names + strategy + created_at | `FLUX_TASK_TTL` | toolsel |
| `flux:ref:{session}:{hash16}` | raw tool output bytes + content type | `FLUX_REF_TTL` | offload |
| `flux:snap:{session}` | last compiled canonical request (debug + failover-tax analysis) | `FLUX_SNAPSHOT_TTL` | router |
| `flux:apikey:{sha256}` | not used: API keys → role masks come from config in v1 | n/a | n/a |
Memory policy: `maxmemory 100mb`, `maxmemory-policy allkeys-lru` (fits inside the 128 MB container limit).

## 4.6 Files instead of tables
| Path | Content |
|---|---|
| `evals/data/mcp_real/*.json` | tool definitions extracted from public MCP servers + `source_url` + license |
| `evals/data/distractors/*.json` | generated distractors, `synthetic: true`, generator seed recorded |
| `evals/data/queries.jsonl` | {id, text, gold_tools[], synthetic: true, human_checked: bool, human_agrees: bool?} |
| `evals/data/tasks/*.json` | reference-agent tasks with expected tool calls and final-state assertions |
| `evals/results/<date>_<scenario>_<sha>.jsonl` | one row per task or query (schema in `07-BENCHMARK-SPEC.md`) |
