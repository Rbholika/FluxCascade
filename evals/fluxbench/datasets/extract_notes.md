# Extraction notes (STEP-06 Part A)

129 real tools from 12 servers. Each `evals/data/mcp_real/<server>.json` has
`server`, `source_url`, `license`, `synthetic: false`, `extracted_tool_count`,
and `tools[]` of `{name, description, inputSchema}` (V10 shape). Pinned commits
and licenses are in `evals/data/mcp_real/SOURCES.md`.

## Fidelity (honest caveats — defend these in interview)

**Tool-level descriptions are verbatim for every server.** The current reference
servers' descriptions (filesystem, git, fetch, memory, time) were re-extracted
byte-for-byte from source cached under `_source/` (git-ignored) by
`fluxbench/datasets/_extract.py`, and `test_tool_descriptions_match_source_if_cached`
re-checks the stored values against that cache.

| server | tools | schema fidelity | tool description |
|---|---|---|---|
| github-official | 20 | verbatim from Go source (`mcp.Tool` literals, `InputSchema` jsonschema) | verbatim |
| grafana | 20 | verbatim from Go source (struct `jsonschema` tags) | verbatim |
| github-archived | 26 | reconstructed from the zod schemas in `operations/*.ts` (built at runtime via `zodToJsonSchema`) | verbatim |
| postgres, sqlite, slack, brave-search | 1/6/8/2 | verbatim from source | verbatim |
| filesystem, memory | 18/9 | transcribed from `server.ts` / `index.ts` | **verbatim** (re-extracted, test-checked) |
| git, time, fetch | 15/3/1 | from Pydantic models / signatures | **verbatim** (re-extracted, test-checked) |

- **inputSchema PARAM descriptions are NOT all byte-exact, by nature of the source.** Some are assembled at runtime: e.g. the filesystem `pathField` helper returns ``z.string().describe(`${what}. ${PATH_RULE}`)``, so a path param's description is a template with no single static string in source. Param descriptions are therefore transcribed, not claimed verbatim. They do **not** feed retrieval (D18 uses param *names*); they affect only the full-schema token counts. A couple of tool descriptions also contain a literal template expression (e.g. filesystem `read_text_file` keeps `${formatSize(MAX_TEXT_READ_BYTES)}`), preserved exactly as written in source.
- **Runtime-only values dropped, not invented:** `time` timezone params default to the server's local timezone via `tzlocal` at runtime — no literal default is stored. `fetch.timeout_ms` min/max live in `timeout.py` (not read) and are omitted. `github-official` `fields` params come from an unread helper and carry no `type` (any-type).
- `github-archived` schemas omit the runtime `$schema`/`additionalProperties:false` that `zodToJsonSchema` adds.

## Tool id scheme

Catalog ids (= `tools.name`, = queries' `gold_tools`) are `"<server>__<tool>"`,
which is a valid OpenAI and Anthropic function name: `^[a-zA-Z0-9_-]{1,64}$`
(V7 OpenAI max 64; V8 Anthropic max 128; 64 is the safe intersection). `/` is
not a legal function-name character, hence `__`. `search_text` still uses the
bare tool name (D18). Longest id is 43 chars, so no server aliases are needed
(`server_aliases: {}` in `config/datasets.yaml`).

## Two GitHub servers (intentional confusables)

`github-archived` (26) and `github-official` (20) are separate server ids. Their
overlapping tools — same/near names, different wording and schema — are realistic
hard negatives for retrieval and selection.

## Subset selection (recorded per the pre-declared rule in SOURCES.md)

**github-official** — subset of 102. Overlap-with-archived first, then default
toolsets (repos/issues/pull_requests) in source order. Extracted (20):
create_or_update_file, search_repositories, create_repository, get_file_contents,
push_files, create_branch, list_commits, add_issue_comment, search_code,
search_users, fork_repository, merge_pull_request, create_pull_request,
list_pull_requests, update_pull_request_branch, list_issues, search_issues,
issue_read, issue_write, pull_request_read.
(issue_read/issue_write/pull_request_read are the consolidated equivalents of the
archived server's get_issue / create_issue+update_issue / get_pull_request* tools.)

**grafana** — subset of 156. Read-oriented logs/metrics/dashboards/alerting first
(source order), plus 3 write tools. Extracted (20):
search_dashboards, get_dashboard_by_uid, get_dashboard_summary,
get_dashboard_panel_queries, list_datasources, get_datasource, query_prometheus,
list_prometheus_metric_names, list_prometheus_label_names, query_loki_logs,
list_loki_label_names, list_loki_label_values, query_loki_stats,
alerting_rules_read, alerting_silences_read, list_incidents, get_incident,
update_dashboard (write), create_incident (write), alerting_silences_write (write).
