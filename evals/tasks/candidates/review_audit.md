# D29 pre-freeze task audit (report-only)

Report-only: nothing here is changed — not mocks, equivalences, tasks or the validator. Catalog read directly from `data/mcp_real/*.json` (blind to selection); world facts from oracle replay against the deterministic mocks. The reviewer decides what, if anything, becomes a logged pre-freeze amendment.

## grafana_billing_error_alert  (grafana / medium) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - grafana__query_loki_logs overlaps -> filesystem__search_files [cross-server] (shared: against, entrie, matching); git__git_log [cross-server] (shared: count, log, newest); filesystem__directory_tree [cross-server] (shared: limit, line); filesystem__edit_file [cross-server] (shared: line, take); filesystem__get_file_info [cross-server] (shared: count, time); filesystem__list_directory [cross-server] (shared: entrie, line); git__git_diff_summary [cross-server] (shared: count, line); memory__search_nodes [cross-server] (shared: matching, query)
     - slack__slack_post_message overlaps -> slack__slack_get_channel_history (shared: channel, message, slack); slack__slack_add_reaction (shared: message, slack); slack__slack_get_thread_replies (shared: message, slack); slack__slack_list_channels (shared: channel, slack); slack__slack_reply_to_thread (shared: message, slack)
  e. minimality (unverified expected tools):
     - grafana__query_loki_logs: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## grafana_worker_cpu_investigation  (grafana / medium) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - grafana__query_prometheus overlaps -> brave-search__brave_local_search [cross-server] (shared: etc, querie, query); brave-search__brave_web_search [cross-server] (shared: querie, support); filesystem__copy_file [cross-server] (shared: time, without); filesystem__get_file_info [cross-server] (shared: time, without); git__git_diff_summary [cross-server] (shared: range, without); git__git_remote [cross-server] (shared: like, query); grafana__list_prometheus_metric_names (shared: compatible, datasource, prometheu, promql, range, support, time); grafana__list_prometheus_label_names (shared: compatible, datasource, prometheu, promql, range, time)
     - postgres__query: no catalog tool shares a discriminating purpose token.
  e. minimality (unverified expected tools):
     - grafana__query_prometheus: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.
     - postgres__query: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## grafana_active_incident_triage  (grafana / hard) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - grafana__list_incidents overlaps -> grafana__create_incident (shared: allow, custom, field, grafana, incident, page, statu); grafana__get_incident (shared: custom, detail, field, incident, including, statu); grafana__get_datasource (shared: field, including, statu); grafana__alerting_rules_read (shared: filtering, grafana); grafana__get_dashboard_by_uid (shared: including, pas); grafana__list_datasources (shared: filtering, grafana); grafana__list_prometheus_label_names (shared: allow, filtering); grafana__list_prometheus_metric_names (shared: active, page)
     - fetch__fetch overlaps -> filesystem__delete_file [cross-server] (shared: refuse, user); git__git_remote [cross-server] (shared: fetch, url); grafana__get_datasource [cross-server] (shared: acces, url)
     - sqlite__write_query overlaps -> grafana__query_loki_logs [cross-server] (shared: execute, query); sqlite__read_query (shared: database, execute, query, sqlite); sqlite__create_table (shared: database, sqlite); sqlite__list_tables (shared: database, sqlite)
  e. minimality (unverified expected tools):
     - grafana__list_incidents: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.
     - fetch__fetch: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## github_open_prs_to_slack  (github-official / medium) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - github-official__list_pull_requests overlaps -> github-archived__list_pull_requests [SAME equiv-group] (shared: pull, repository, request); github-archived__create_pull_request [cross-server] (shared: github, pull, repository, request); github-archived__search_issues [cross-server] (shared: github, pull, request, search); github-archived__search_users [cross-server] (shared: github, search, user); brave-search__brave_web_search [cross-server] (shared: request, search); github-archived__create_branch [cross-server] (shared: github, repository); github-archived__create_issue [cross-server] (shared: github, repository); github-archived__create_or_update_file [cross-server] (shared: github, repository)
     - slack__slack_post_message overlaps -> slack__slack_get_channel_history (shared: channel, message, slack); slack__slack_add_reaction (shared: message, slack); slack__slack_get_thread_replies (shared: message, slack); slack__slack_list_channels (shared: channel, slack); slack__slack_reply_to_thread (shared: message, slack)
  e. minimality (unverified expected tools):
     - github-official__list_pull_requests: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## gh_list_prs_notify_slack  (github-official / medium) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - github-official__list_pull_requests overlaps -> github-archived__list_pull_requests [SAME equiv-group] (shared: pull, repository, request); github-archived__create_pull_request [cross-server] (shared: github, pull, repository, request); github-archived__search_issues [cross-server] (shared: github, pull, request, search); github-archived__search_users [cross-server] (shared: github, search, user); brave-search__brave_web_search [cross-server] (shared: request, search); github-archived__create_branch [cross-server] (shared: github, repository); github-archived__create_issue [cross-server] (shared: github, repository); github-archived__create_or_update_file [cross-server] (shared: github, repository)
     - slack__slack_post_message overlaps -> slack__slack_get_channel_history (shared: channel, message, slack); slack__slack_add_reaction (shared: message, slack); slack__slack_get_thread_replies (shared: message, slack); slack__slack_list_channels (shared: channel, slack); slack__slack_reply_to_thread (shared: message, slack)
  e. minimality (unverified expected tools):
     - github-official__list_pull_requests: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## gh_failed_deploys_pr_status_alert  (github-official / hard) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - github-official__list_pull_requests overlaps -> github-archived__list_pull_requests [SAME equiv-group] (shared: pull, repository, request); github-archived__create_pull_request [cross-server] (shared: github, pull, repository, request); github-archived__search_issues [cross-server] (shared: github, pull, request, search); github-archived__search_users [cross-server] (shared: github, search, user); brave-search__brave_web_search [cross-server] (shared: request, search); github-archived__create_branch [cross-server] (shared: github, repository); github-archived__create_issue [cross-server] (shared: github, repository); github-archived__create_or_update_file [cross-server] (shared: github, repository)
     - postgres__query: no catalog tool shares a discriminating purpose token.
     - slack__slack_post_message overlaps -> slack__slack_get_channel_history (shared: channel, message, slack); slack__slack_add_reaction (shared: message, slack); slack__slack_get_thread_replies (shared: message, slack); slack__slack_list_channels (shared: channel, slack); slack__slack_reply_to_thread (shared: message, slack)
  e. minimality (unverified expected tools):
     - github-official__list_pull_requests: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.
     - postgres__query: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## sqlite_create_ticket_and_notify  (sqlite / medium) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - sqlite__write_query overlaps -> grafana__query_loki_logs [cross-server] (shared: execute, query); sqlite__read_query (shared: database, execute, query, sqlite); sqlite__create_table (shared: database, sqlite); sqlite__list_tables (shared: database, sqlite)
     - slack__slack_post_message overlaps -> slack__slack_get_channel_history (shared: channel, message, slack); slack__slack_add_reaction (shared: message, slack); slack__slack_get_thread_replies (shared: message, slack); slack__slack_list_channels (shared: channel, slack); slack__slack_reply_to_thread (shared: message, slack)

## sqlite_audit_open_tickets_to_memory_and_slack  (sqlite / hard) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - sqlite__read_query overlaps -> grafana__query_loki_logs [cross-server] (shared: execute, query); sqlite__write_query (shared: database, execute, query, sqlite); sqlite__create_table (shared: database, sqlite); sqlite__list_tables (shared: database, sqlite)
     - memory__create_entities overlaps -> git__git_diff_summary [cross-server] (shared: added, list); memory__create_relations (shared: entitie, graph, knowledge, list, repeat, skipped); memory__add_observations (shared: entitie, entity, graph, knowledge, observation); memory__delete_entities (shared: entitie, entity, graph, knowledge, observation); memory__read_graph (shared: entitie, entity, graph, knowledge, observation); memory__search_nodes (shared: entitie, entity, graph, knowledge, observation); memory__delete_observations (shared: entitie, graph, knowledge, observation); memory__delete_relations (shared: entitie, entity, graph, knowledge)
     - slack__slack_post_message overlaps -> slack__slack_get_channel_history (shared: channel, message, slack); slack__slack_add_reaction (shared: message, slack); slack__slack_get_thread_replies (shared: message, slack); slack__slack_list_channels (shared: channel, slack); slack__slack_reply_to_thread (shared: message, slack)
  e. minimality (unverified expected tools):
     - sqlite__read_query: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## list_closed_sqlite_tickets  (sqlite / easy) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - sqlite__read_query overlaps -> grafana__query_loki_logs [cross-server] (shared: execute, query); sqlite__write_query (shared: database, execute, query, sqlite); sqlite__create_table (shared: database, sqlite); sqlite__list_tables (shared: database, sqlite)
  d. exact-value / grounding concerns:
     - answer_contains 'Fix database connection leak': absent from the prompt AND from every tool result the oracle saw — the gold answer asserts a value the agent has no grounded way to produce (possible fabricated/ungrounded gold).
  e. minimality (unverified expected tools):
     - sqlite__read_query: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## record_service_dependency_knowledge  (memory / medium) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - memory__create_entities overlaps -> git__git_diff_summary [cross-server] (shared: added, list); memory__create_relations (shared: entitie, graph, knowledge, list, repeat, skipped); memory__add_observations (shared: entitie, entity, graph, knowledge, observation); memory__delete_entities (shared: entitie, entity, graph, knowledge, observation); memory__read_graph (shared: entitie, entity, graph, knowledge, observation); memory__search_nodes (shared: entitie, entity, graph, knowledge, observation); memory__delete_observations (shared: entitie, graph, knowledge, observation); memory__delete_relations (shared: entitie, entity, graph, knowledge)
     - memory__add_observations overlaps -> memory__create_entities (shared: entitie, entity, graph, knowledge, observation); memory__delete_entities (shared: entitie, entity, graph, knowledge, observation); memory__read_graph (shared: entitie, entity, graph, knowledge, observation); memory__search_nodes (shared: entitie, entity, graph, knowledge, observation); memory__delete_observations (shared: entitie, graph, knowledge, observation); memory__delete_relations (shared: entitie, entity, graph, knowledge); memory__create_relations (shared: entitie, graph, knowledge); memory__open_nodes (shared: entitie, graph)

## audit_failed_deployments_to_memory_and_slack  (memory / hard) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - postgres__query: no catalog tool shares a discriminating purpose token.
     - memory__create_entities overlaps -> git__git_diff_summary [cross-server] (shared: added, list); memory__create_relations (shared: entitie, graph, knowledge, list, repeat, skipped); memory__add_observations (shared: entitie, entity, graph, knowledge, observation); memory__delete_entities (shared: entitie, entity, graph, knowledge, observation); memory__read_graph (shared: entitie, entity, graph, knowledge, observation); memory__search_nodes (shared: entitie, entity, graph, knowledge, observation); memory__delete_observations (shared: entitie, graph, knowledge, observation); memory__delete_relations (shared: entitie, entity, graph, knowledge)
     - slack__slack_post_message overlaps -> slack__slack_get_channel_history (shared: channel, message, slack); slack__slack_add_reaction (shared: message, slack); slack__slack_get_thread_replies (shared: message, slack); slack__slack_list_channels (shared: channel, slack); slack__slack_reply_to_thread (shared: message, slack)
  e. minimality (unverified expected tools):
     - postgres__query: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## search_knowledge_graph_nodes  (memory / easy) — oracle PASS
  a. memory / knowledge-graph seeding:
     - memory__search_nodes returned 0 entities: the memory KG is never seeded, so this read runs on an empty graph.
  c. overlapping-purpose catalog tools + equivalence group:
     - memory__search_nodes overlaps -> filesystem__search_files [cross-server] (shared: case, exact, matching, search); grafana__list_datasources [cross-server] (shared: case, insensitive, type); grafana__search_dashboards [cross-server] (shared: matching, query, search); brave-search__brave_local_search [cross-server] (shared: query, search); github-official__search_code [cross-server] (shared: exact, search); github-official__search_issues [cross-server] (shared: matching, search); github-official__search_repositories [cross-server] (shared: search, topic); grafana__get_dashboard_panel_queries [cross-server] (shared: query, type)
  e. minimality (unverified expected tools):
     - memory__search_nodes: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## notify_billing_deployment_status  (slack / medium) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - postgres__query: no catalog tool shares a discriminating purpose token.
     - slack__slack_post_message overlaps -> slack__slack_get_channel_history (shared: channel, message, slack); slack__slack_add_reaction (shared: message, slack); slack__slack_get_thread_replies (shared: message, slack); slack__slack_list_channels (shared: channel, slack); slack__slack_reply_to_thread (shared: message, slack)
  e. minimality (unverified expected tools):
     - postgres__query: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## broadcast_retrospective_reminder  (slack / easy) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - slack__slack_post_message overlaps -> slack__slack_get_channel_history (shared: channel, message, slack); slack__slack_add_reaction (shared: message, slack); slack__slack_get_thread_replies (shared: message, slack); slack__slack_list_channels (shared: channel, slack); slack__slack_reply_to_thread (shared: message, slack)
  d. exact-value / grounding concerns:
     - answer_contains 'posted': absent from the prompt AND from every tool result the oracle saw — the gold answer asserts a value the agent has no grounded way to produce (possible fabricated/ungrounded gold).

## inspect_recent_commit_readme  (git / medium) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - git__git_log overlaps -> grafana__query_loki_stats [cross-server] (shared: count, filter, log, range); grafana__get_dashboard_by_uid [cross-server] (shared: optional, pas, specific); grafana__list_loki_label_values [cross-server] (shared: filter, range, specific); grafana__list_prometheus_metric_names [cross-server] (shared: filter, optional, range); grafana__query_loki_logs [cross-server] (shared: count, log, newest); memory__read_graph [cross-server] (shared: count, filter, pas); filesystem__append_file [cross-server] (shared: end, start); filesystem__edit_file [cross-server] (shared: git, show)
     - filesystem__read_file overlaps -> github-official__create_or_update_file [cross-server] (shared: content, file, text); git__git_add [cross-server] (shared: content, file); git__git_diff_summary [cross-server] (shared: content, file); git__git_show [cross-server] (shared: content, file); github-archived__get_file_contents [cross-server] (shared: content, file); github-official__get_file_contents [cross-server] (shared: content, file); grafana__get_dashboard_by_uid [cross-server] (shared: complete, instead); filesystem__read_text_file (shared: complete, content, file, text, utf)
  d. exact-value / grounding concerns:
     - step filesystem__read_file({"path": "README.md"}) returned a MOCK ERROR: 'no file README.md'. The oracle still passes only because the scripted answer hard-codes the expected text — a real agent would get this error and could not produce the gold answer.
  e. minimality (unverified expected tools):
     - git__git_log: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.
     - filesystem__read_file: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## view_recent_git_history  (git / easy) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - git__git_log overlaps -> grafana__query_loki_stats [cross-server] (shared: count, filter, log, range); grafana__get_dashboard_by_uid [cross-server] (shared: optional, pas, specific); grafana__list_loki_label_values [cross-server] (shared: filter, range, specific); grafana__list_prometheus_metric_names [cross-server] (shared: filter, optional, range); grafana__query_loki_logs [cross-server] (shared: count, log, newest); memory__read_graph [cross-server] (shared: count, filter, pas); filesystem__append_file [cross-server] (shared: end, start); filesystem__edit_file [cross-server] (shared: git, show)
  e. minimality (unverified expected tools):
     - git__git_log: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## read_checklist_notify_slack  (filesystem / medium) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - filesystem__read_file overlaps -> github-official__create_or_update_file [cross-server] (shared: content, file, text); git__git_add [cross-server] (shared: content, file); git__git_diff_summary [cross-server] (shared: content, file); git__git_show [cross-server] (shared: content, file); github-archived__get_file_contents [cross-server] (shared: content, file); github-official__get_file_contents [cross-server] (shared: content, file); grafana__get_dashboard_by_uid [cross-server] (shared: complete, instead); filesystem__read_text_file (shared: complete, content, file, text, utf)
     - slack__slack_post_message overlaps -> slack__slack_get_channel_history (shared: channel, message, slack); slack__slack_add_reaction (shared: message, slack); slack__slack_get_thread_replies (shared: message, slack); slack__slack_list_channels (shared: channel, slack); slack__slack_reply_to_thread (shared: message, slack)
  d. exact-value / grounding concerns:
     - step filesystem__read_file({"path": "docs/release_checklist.md"}) returned a MOCK ERROR: 'no file docs/release_checklist.md'. The oracle still passes only because the scripted answer hard-codes the expected text — a real agent would get this error and could not produce the gold answer.
  e. minimality (unverified expected tools):
     - filesystem__read_file: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## check_app_version_file  (filesystem / easy) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - filesystem__read_file overlaps -> github-official__create_or_update_file [cross-server] (shared: content, file, text); git__git_add [cross-server] (shared: content, file); git__git_diff_summary [cross-server] (shared: content, file); git__git_show [cross-server] (shared: content, file); github-archived__get_file_contents [cross-server] (shared: content, file); github-official__get_file_contents [cross-server] (shared: content, file); grafana__get_dashboard_by_uid [cross-server] (shared: complete, instead); filesystem__read_text_file (shared: complete, content, file, text, utf)
  d. exact-value / grounding concerns:
     - step filesystem__read_file({"path": "VERSION"}) returned a MOCK ERROR: 'no file VERSION'. The oracle still passes only because the scripted answer hard-codes the expected text — a real agent would get this error and could not produce the gold answer.
     - answer_contains 'v2.14.0': absent from the prompt AND from every tool result the oracle saw — the gold answer asserts a value the agent has no grounded way to produce (possible fabricated/ungrounded gold).
  e. minimality (unverified expected tools):
     - filesystem__read_file: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## record_failed_deployment_ticket  (postgres / medium) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - postgres__query: no catalog tool shares a discriminating purpose token.
     - sqlite__write_query overlaps -> grafana__query_loki_logs [cross-server] (shared: execute, query); sqlite__read_query (shared: database, execute, query, sqlite); sqlite__create_table (shared: database, sqlite); sqlite__list_tables (shared: database, sqlite)
  d. exact-value / grounding concerns:
     - sql_row_exists checks a WRITTEN row for value(s) ['billing'] the prompt does not state verbatim — a correct agent may write a different title/value (e.g. omit the discovered service name) and fail.
     - answer_contains 'billing': absent from the prompt AND from every tool result the oracle saw — the gold answer asserts a value the agent has no grounded way to produce (possible fabricated/ungrounded gold).
  e. minimality (unverified expected tools):
     - postgres__query: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## get_web_service_version  (postgres / easy) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - postgres__query: no catalog tool shares a discriminating purpose token.
  d. exact-value / grounding concerns:
     - answer_contains 'v3.2.0': absent from the prompt AND from every tool result the oracle saw — the gold answer asserts a value the agent has no grounded way to produce (possible fabricated/ungrounded gold).
  e. minimality (unverified expected tools):
     - postgres__query: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## fetch_status_page_and_notify_slack  (fetch / medium) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - fetch__fetch overlaps -> filesystem__delete_file [cross-server] (shared: refuse, user); git__git_remote [cross-server] (shared: fetch, url); grafana__get_datasource [cross-server] (shared: acces, url)
     - slack__slack_post_message overlaps -> slack__slack_get_channel_history (shared: channel, message, slack); slack__slack_add_reaction (shared: message, slack); slack__slack_get_thread_replies (shared: message, slack); slack__slack_list_channels (shared: channel, slack); slack__slack_reply_to_thread (shared: message, slack)
  e. minimality (unverified expected tools):
     - fetch__fetch: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## fetch_runbook_and_record_memory  (fetch / medium) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - fetch__fetch overlaps -> filesystem__delete_file [cross-server] (shared: refuse, user); git__git_remote [cross-server] (shared: fetch, url); grafana__get_datasource [cross-server] (shared: acces, url)
     - memory__create_entities overlaps -> git__git_diff_summary [cross-server] (shared: added, list); memory__create_relations (shared: entitie, graph, knowledge, list, repeat, skipped); memory__add_observations (shared: entitie, entity, graph, knowledge, observation); memory__delete_entities (shared: entitie, entity, graph, knowledge, observation); memory__read_graph (shared: entitie, entity, graph, knowledge, observation); memory__search_nodes (shared: entitie, entity, graph, knowledge, observation); memory__delete_observations (shared: entitie, graph, knowledge, observation); memory__delete_relations (shared: entitie, entity, graph, knowledge)
  e. minimality (unverified expected tools):
     - fetch__fetch: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## get_current_time_tokyo  (time / easy) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - time__get_current_time overlaps -> grafana__list_loki_label_values [cross-server] (shared: specific, time); time__get_time_ago (shared: specific, time, timezone); time__convert_time (shared: time, timezone)
  d. exact-value / grounding concerns:
     - answer_contains '21:00': comes from tool data, not the prompt, and is a number/version/time — a correct agent may use a different surface form (e.g. '9:00 PM' vs '21:00', '3.2.0' vs 'v3.2.0') and fail the literal substring check.

## search_postgres_connection_pool_sizing  (brave-search / easy) — oracle PASS
  b. brave-search `brave-search__brave_web_search` query='postgres connection pool sizing'
     matched fixture rule: ['postgres connection pool sizing']
     [VERBATIM  ] 'postgres connection pool sizing' -> 1 result(s)
     [paraphrase] 'how to choose postgres connection pool sizing' -> 1 result(s)
     [paraphrase] 'best practices for postgres connection pool sizing' -> 1 result(s)
     [paraphrase] 'sizing pool connection postgres' -> 0 results (MISS)
     [paraphrase] 'postgresql db connection pooling size' -> 0 results (MISS)
     [paraphrase] 'recommended postgres connection pool sizing settings' -> 1 result(s)
  c. overlapping-purpose catalog tools + equivalence group:
     - brave-search__brave_web_search overlaps -> grafana__list_datasources [cross-server] (shared: filtering, pagination, support); filesystem__copy_file [cross-server] (shared: content, source); filesystem__search_files [cross-server] (shared: content, search); github-archived__search_issues [cross-server] (shared: request, search); github-official__list_pull_requests [cross-server] (shared: request, search); github-official__search_issues [cross-server] (shared: querie, search); grafana__get_dashboard_panel_queries [cross-server] (shared: querie, support); grafana__list_prometheus_metric_names [cross-server] (shared: pagination, support)
  e. minimality (unverified expected tools):
     - brave-search__brave_web_search: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## memory_postmortem_failed_deploys_slack  (memory / hard) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - memory__create_entities overlaps -> git__git_diff_summary [cross-server] (shared: added, list); memory__create_relations (shared: entitie, graph, knowledge, list, repeat, skipped); memory__add_observations (shared: entitie, entity, graph, knowledge, observation); memory__delete_entities (shared: entitie, entity, graph, knowledge, observation); memory__read_graph (shared: entitie, entity, graph, knowledge, observation); memory__search_nodes (shared: entitie, entity, graph, knowledge, observation); memory__delete_observations (shared: entitie, graph, knowledge, observation); memory__delete_relations (shared: entitie, entity, graph, knowledge)
     - postgres__query: no catalog tool shares a discriminating purpose token.
     - slack__slack_post_message overlaps -> slack__slack_get_channel_history (shared: channel, message, slack); slack__slack_add_reaction (shared: message, slack); slack__slack_get_thread_replies (shared: message, slack); slack__slack_list_channels (shared: channel, slack); slack__slack_reply_to_thread (shared: message, slack)
  e. minimality (unverified expected tools):
     - postgres__query: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## slack_audit_notification_check_inprogress_tickets  (slack / medium) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - slack__slack_post_message overlaps -> slack__slack_get_channel_history (shared: channel, message, slack); slack__slack_add_reaction (shared: message, slack); slack__slack_get_thread_replies (shared: message, slack); slack__slack_list_channels (shared: channel, slack); slack__slack_reply_to_thread (shared: message, slack)
     - sqlite__read_query overlaps -> grafana__query_loki_logs [cross-server] (shared: execute, query); sqlite__write_query (shared: database, execute, query, sqlite); sqlite__create_table (shared: database, sqlite); sqlite__list_tables (shared: database, sqlite)
  e. minimality (unverified expected tools):
     - sqlite__read_query: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

## github_list_prs_check_assigned_tickets  (github-official / medium) — oracle PASS
  c. overlapping-purpose catalog tools + equivalence group:
     - github-official__list_pull_requests overlaps -> github-archived__list_pull_requests [SAME equiv-group] (shared: pull, repository, request); github-archived__create_pull_request [cross-server] (shared: github, pull, repository, request); github-archived__search_issues [cross-server] (shared: github, pull, request, search); github-archived__search_users [cross-server] (shared: github, search, user); brave-search__brave_web_search [cross-server] (shared: request, search); github-archived__create_branch [cross-server] (shared: github, repository); github-archived__create_issue [cross-server] (shared: github, repository); github-archived__create_or_update_file [cross-server] (shared: github, repository)
     - sqlite__read_query overlaps -> grafana__query_loki_logs [cross-server] (shared: execute, query); sqlite__write_query (shared: database, execute, query, sqlite); sqlite__create_table (shared: database, sqlite); sqlite__list_tables (shared: database, sqlite)
  e. minimality (unverified expected tools):
     - github-official__list_pull_requests: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.
     - sqlite__read_query: pinned by no substantive assertion (only a `tool_called`/ungrounded `answer_contains`). Its output changes no checked outcome, so completion does not require genuinely using it.

---

Summary of flags: a(memory empty-graph)=1, b(brave paraphrase misses)=2, d(value/grounding)=10, e(unverified tools)=28. (c is informational for every task.)
