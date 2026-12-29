-- The four v1 roles (docs/04 §4.4). Idempotent so re-seeding is a no-op.
INSERT INTO roles (bit, name, description) VALUES
  (0, 'developer', 'read tools for code, issues, logs'),
  (1, 'sre',       'developer tools + infra read + restarts'),
  (2, 'admin',     'everything, including destructive tools'),
  (3, 'analyst',   'data/query tools only')
ON CONFLICT (bit) DO NOTHING;
