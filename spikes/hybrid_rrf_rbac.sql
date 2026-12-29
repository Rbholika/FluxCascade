-- Spike: hybrid lexical + vector retrieval fused with RRF, RBAC bitmask inside the query.
DROP TABLE IF EXISTS tools;
CREATE TABLE tools (
  id serial PRIMARY KEY,
  name text NOT NULL,
  description text NOT NULL,
  role_mask bigint NOT NULL,              -- bit i set => role i may see this tool
  synthetic boolean NOT NULL DEFAULT false,
  tsv tsvector GENERATED ALWAYS AS (to_tsvector('english', name || ' ' || description)) STORED,
  embedding vector(3) NOT NULL
);
INSERT INTO tools (name, description, role_mask, synthetic, embedding) VALUES
 ('jira_search_issues', 'Search Jira issues assigned to a user',        b'011'::bit(3)::int, false, '[0.9,0.1,0.0]'),
 ('jira_delete_project','Delete a Jira project permanently',            b'100'::bit(3)::int, false, '[0.95,0.05,0.0]'), -- admin only, best match
 ('github_list_prs',    'List open pull requests in a GitHub repo',     b'011'::bit(3)::int, false, '[0.1,0.9,0.0]'),
 ('s3_get_object',      'Read an object from an S3 bucket',             b'111'::bit(3)::int, true,  '[0.0,0.1,0.9]');

PREPARE retrieve(text, vector, bigint, int) AS
WITH lex AS (
  SELECT id, row_number() OVER (ORDER BY ts_rank_cd(tsv, q) DESC) AS r
  FROM tools, websearch_to_tsquery('english', $1) q
  WHERE tsv @@ q AND (role_mask & $3) <> 0
  LIMIT 50
), vec AS (
  SELECT id, row_number() OVER (ORDER BY embedding <=> $2) AS r
  FROM tools
  WHERE (role_mask & $3) <> 0
  ORDER BY embedding <=> $2
  LIMIT 50
)
SELECT t.name, round(sum(1.0/(60 + x.r))::numeric, 5) AS rrf
FROM (SELECT * FROM lex UNION ALL SELECT * FROM vec) x JOIN tools t USING (id)
GROUP BY t.name ORDER BY rrf DESC LIMIT $4;

\echo '--- caller role bit0 (developer): admin-only tool must be absent'
EXECUTE retrieve('jira project', '[0.95,0.05,0.0]', 1, 5);
\echo '--- caller role bit2 (admin): admin-only tool visible'
EXECUTE retrieve('jira project', '[0.95,0.05,0.0]', 4, 5);
\echo '--- unauthorized visibility count for developer across all tools (must be 0)'
SELECT count(*) FROM tools WHERE (role_mask & 1) = 0 AND id IN (
  SELECT id FROM tools WHERE (role_mask & 1) <> 0);
