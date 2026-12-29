# Extraction notes (STEP-06 Part A)

129 real tools from 12 servers. Each `evals/data/mcp_real/<server>.json` has
`server`, `source_url`, `license`, `synthetic: false`, `extracted_tool_count`,
and `tools[]` of `{name, description, inputSchema}` (V10 shape). Pinned commits
and licenses are in `evals/data/mcp_real/SOURCES.md`.

## Fidelity (honest caveats — defend these in interview)

| server | tools | schema fidelity | description fidelity |
|---|---|---|---|
| github-official | 20 | verbatim from Go source (`mcp.Tool` literals, `InputSchema` jsonschema) | verbatim |
| grafana | 20 | verbatim from Go source (struct `jsonschema` tags) | verbatim |
| github-archived | 26 | reconstructed from the zod schemas in `operations/*.ts` (built at runtime via `zodToJsonSchema`) | verbatim (short source strings) |
| postgres, sqlite, slack, brave-search | 1/6/8/2 | verbatim from source | verbatim |
| filesystem, memory | 18/9 | transcribed from `server.ts`; some outer wrappers summary-derived | **paraphrased** (faithful) |
| git, time, fetch | 15/3/1 | from Pydantic models / signatures | git/time short-verbatim; fetch paraphrased |

- **Paraphrased descriptions** (filesystem, memory, parts of git/fetch): verbatim quoting was constrained during extraction, so descriptions are faithful paraphrases of the published text. Semantic content is preserved (what retrieval keys on). Schemas are transcribed from source.
- **Runtime-only values dropped, not invented:** `time` timezone params default to the server's local timezone via `tzlocal` at runtime — no literal default is stored. `fetch.timeout_ms` min/max live in `timeout.py` (not read) and are omitted. `github-official` `fields` params come from an unread helper and carry no `type` (any-type).
- `github-archived` schemas omit the runtime `$schema`/`additionalProperties:false` that `zodToJsonSchema` adds.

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
