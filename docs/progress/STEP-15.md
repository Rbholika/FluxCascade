# STEP 15: Reference agent, mock MCP tools, task scripts

## Built
- **Mock MCP registry** (`evals/fluxbench/tools/registry.py` + `fixtures/`): 11
  deterministic tools under real catalog ids (`grafana__query_loki_logs`,
  `github-official__list_pull_requests`, `git__git_log`, `filesystem__read_file`,
  `slack__slack_post_message`, `grafana__create_incident`, …). Read tools are pure
  functions of their args; write tools (`create_incident`, `slack_post_message`)
  mutate an in-memory `World` so tasks can assert a final state (D20).
  `grafana__query_loki_logs` emits ~20–50 KB of deterministically-generated JSON
  logs to exercise pointer offloading (M8).
- **6 scripted tasks** (`evals/data/tasks/*.json`, all `synthetic: true`):
  triage_5xx, offload_logs, find_pr_for_file, summarize_incident,
  post_deploy_note, check_commit. Each carries intent, a user turn, the role
  (→ API key), `expected_tool_calls` (F1), `final_state` assertions, `max_turns`,
  and a `mock_script` (the tool calls + final text the mock replays offline).
- **Reference agent** (`evals/fluxbench/agent/`): `client.py` (non-streaming
  OpenAI client to the gateway, reads every X-Flux-* header), `loop.py` (open
  task → model → tool calls → registry → repeat until final text/`max_turns`;
  deterministic scoring: tool-call F1 strict + equivalence-aware, and
  final-state assertions), `catalog_tools.py` (the full 258-tool candidate list a
  naive agent sends), `run_task.py` (CLI + summary).
- **Mock multi-turn scripted mode** (gateway `internal/mock/script.go` +
  OpenAI/Anthropic handlers): the gateway forwards no client headers upstream, so
  the agent puts a benign `[fluxbench:<id>]` marker in a user turn (mock mode
  only); with `FLUX_MOCK_SCRIPT_DIR` set the mock loads `<dir>/<id>.json`, reads
  `mock_script.steps`, and picks the step by how many tool results the request
  already carries (a deterministic turn index that fits the history-stateless
  design, D24). Real upstreams never see the marker.
- **`X-Flux-Deref-Hops` header** (non-streaming path only; streaming already
  reports hops as an SSE comment) so the agent's summary can show deref hops.

## Verification (trimmed raw output)
`make test` → **57 Python passed** (incl. 19 agent tests: 13 unit + 6 live e2e)
and all Go packages `ok`. gofmt/vet clean; ruff clean.

Full stack up (make up/migrate/seed, retrieval :8090, mock w/ script dir,
gateway w/ `FLUX_ALLOW_OVERRIDES=1` + `FLUX_API_KEYS`):

```
# all 6 tasks, per_task, --upstream mock
PER_TASK: pass=6 fail=0   (every task F1=1.000, success=True)

# the step's two commands (triage_5xx):
full_catalog:  tools_sent=248  tokens in=126137  offloaded_bytes=56344  success=True
per_task:      tools_sent=9    tokens in=5605    offloaded_bytes=56344  success=True
```
The 248-vs-9 tool gap (and ~126k-vs-5.6k **mock** tokens) is the shrinking the
gateway does; offloaded_bytes>0 shows the large log output being replaced by refs.

## Deviations / notes
- **Gateway touched inside an evals step** (flagged): STEP-15 req 5 ("extend the
  script format if needed") sanctions the mock change; I also added one
  observability header (`X-Flux-Deref-Hops`, non-stream parity with the existing
  streaming SSE comment). No behavior change to routing/selection/offload.
- **`full_catalog` passes the client's tool list through** (confirmed in
  `toolsel/strategies.go`); it does NOT inject the DB catalog. So the agent sends
  the whole 258-tool catalog as candidates — this is why `full_catalog` is the
  honest baseline and why its request is the ~42k-token one in STEP-16's
  feasibility check (docs/07 §7.5).
- **Task count: 6**, above the "≥3 pass" acceptance bar but below the 20–40
  target. The harness and schema support more; expanding the task set is tracked
  for STEP-16/17 (noted here rather than a code TODO).
- The mock run produced **no committed result file** (it is a smoke, not a
  published measurement). All published numbers come later from flux-bench
  (STEP-16/17); nothing was added to docs/18 this step.
- A pre-existing untracked `internal/mock/script.go` (an earlier uncommitted draft
  of this same work) was replaced by the finished implementation.

## Teach-back (3 choices, ≤ 3 lines each)
1. **Deterministic scoring, no judge (D20).** Ground truth is the task's
   `expected_tool_calls` (F1) and `final_state` assertions against a mutated
   world — so a run is pass/fail by construction, replayable, and free.
2. **Same client for baseline and treatment (D19).** One agent sends the whole
   catalog every time; only the gateway's strategy changes, so a token/latency
   difference is the gateway's doing, not the agent's — "one variable."
3. **Driving the mock through the gateway with a conversation marker.** The
   gateway strips client headers, but forwards conversation text; a
   `[fluxbench:<id>]` marker + tool-result count lets the mock replay any task's
   script deterministically, with no gateway coupling to the bench.

## Defend-it
- *How do you evaluate an agent deterministically?* Scripted mock tool
  environments plus final-state assertions and expected-tool-call F1 — not vibes,
  not an LLM judge (D20). Same tasks, same seed → same result.
- *Why does the agent send the full tool list?* That is what a naive agent does;
  shrinking it is the gateway's job, so baseline (`full_catalog`) and treatment
  (`per_task`) share one client and one task set (D19).
- *Why scripted mocks?* The whole loop is exercised offline and for free before
  any free-tier request is spent; the scripts also make tokens/offload/deref
  numbers reproducible.

## Numbers produced
None published. The mock figures above are a smoke check (mock tokens), not
measurements; flux-bench writes the first committed numbers in STEP-16/17.
