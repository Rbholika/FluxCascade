-- Deterministic fixture DB for the mock `sqlite` MCP server (read + write).
-- A small support-ticket table; tasks read it and may insert/update/close rows,
-- and a `sql_row_exists` assertion checks the mutated state. Seeded once per World.
CREATE TABLE tickets (
  id       INTEGER PRIMARY KEY,
  title    TEXT NOT NULL,
  status   TEXT NOT NULL,
  assignee TEXT,
  priority TEXT
);
INSERT INTO tickets (id, title, status, assignee, priority) VALUES
  (1, 'API returns 500 on /orders', 'open',        'sam',  'high'),
  (2, 'Slow dashboard load',        'open',        'lee',  'medium'),
  (3, 'Typo in onboarding email',   'closed',      'ravi', 'low'),
  (4, 'Add rate limiting to auth',  'in_progress', 'sam',  'high'),
  (5, 'Rotate expired TLS cert',    'open',        NULL,   'high');
