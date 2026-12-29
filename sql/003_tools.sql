-- MCP servers (provenance for D7: source URL + license + synthetic flag) and
-- the tool catalog. Per docs/04 §4.2.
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
  search_text  text NOT NULL,                 -- name + description + param names (D18)
  -- RBAC is structural: a tool nobody can see is a data bug, so the DB rejects
  -- role_mask = 0 (T1/D13). Usable bits 0..62.
  role_mask    bigint NOT NULL CHECK (role_mask <> 0),
  synthetic    boolean NOT NULL,
  is_core      boolean NOT NULL DEFAULT false,
  embedding    vector(384) NOT NULL,          -- bge-small-en-v1.5 (D18)
  -- Generated so tsv can never drift from search_text.
  tsv          tsvector GENERATED ALWAYS AS (to_tsvector('english', search_text)) STORED,
  created_at   timestamptz NOT NULL DEFAULT now()
);
