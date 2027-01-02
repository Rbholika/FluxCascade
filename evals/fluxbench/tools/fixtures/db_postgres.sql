-- Deterministic fixture DB for the mock `postgres` MCP server (READ-ONLY `query`).
-- Backed by in-memory SQLite; the seed uses ANSI SQL only so the dialect gap is
-- irrelevant for the simple SELECTs tasks run. A deployments log to query.
CREATE TABLE deployments (
  id          INTEGER PRIMARY KEY,
  service     TEXT NOT NULL,
  version     TEXT NOT NULL,
  status      TEXT NOT NULL,
  deployed_at TEXT NOT NULL
);
INSERT INTO deployments (id, service, version, status, deployed_at) VALUES
  (1, 'api',     'v2.3.1', 'success',     '2026-12-30T09:12:00Z'),
  (2, 'web',     'v5.0.0', 'success',     '2026-12-30T10:01:00Z'),
  (3, 'api',     'v2.3.2', 'failed',      '2026-12-31T08:45:00Z'),
  (4, 'worker',  'v1.9.4', 'success',     '2026-12-31T09:30:00Z'),
  (5, 'billing', 'v3.1.0', 'rolled_back', '2026-12-31T11:15:00Z');
