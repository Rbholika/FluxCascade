# STEP 15: Reference agent, mock MCP tools, task scripts
**Day 5 · 90 min · depends on: STEP-11, STEP-14**

## a) Goal and why it matters
A real agent loop that uses FluxCascade, so benchmarks compare the same agent with and without it (D19). Interview angle: "How do you evaluate an agent deterministically?" → scripted tool environments and final-state assertions, not vibes.

## b) Files
`evals/fluxbench/agent/{loop.py,client.py}`, `evals/fluxbench/tools/{registry.py,fixtures/}`, `evals/data/tasks/*.json`, `evals/fluxbench/agent/run_task.py`, tests.

## c) CODING-AGENT PROMPT
```
Implement STEP 15 of FluxCascade. Read CLAUDE.md, evals/CLAUDE.md, docs/07-BENCHMARK-SPEC.md §7.2, docs/06-DECISIONS.md D19, D20, docs/12-SECURITY.md T3, T6.

Requirements:
1. Mock MCP tools (Python): a registry that implements a subset of the real catalog tools as deterministic functions over fixtures (logs, PRs, incidents, metrics, files). Some return LARGE outputs (tens of KB of JSON logs) to exercise offloading. Write tools mutate an in-memory world state (e.g., create_incident_note) so tasks can assert final state.
2. Task files (20-40, synthetic: true): DevIntel-style scenarios (triage a 5xx spike, find the PR that touched a file, summarize an incident, check a deploy, etc.), each with: intent, the user turns, the role (API key), expected tool calls (names + key args, for F1), final-state assertions, max_turns.
3. Agent loop (OpenAI-format client via httpx to the gateway): send history + the full candidate tool list (the gateway decides what goes upstream per strategy); execute returned tool calls with the registry; append results; stop at a final answer or max_turns. Records per turn: latency, X-Flux-* headers, usage, tool calls. A task gets a task ID via POST /v1/tasks (or a header) depending on strategy.
4. run_task.py: run one task against the gateway with a chosen strategy and upstream (mock by default) and print a summary.
5. Mock mode: the mock upstream script files for each task make the full loop run offline and deterministically (extend the script format if needed: scripted tool calls per turn).
6. Tests: registry determinism; assertions; one full task on mocks end to end (integration tag).

Acceptance criteria: at least 3 tasks pass end-to-end on mocks with per_task; the run summary shows tools sent, tokens (mock), offloaded bytes, deref hops.
```

## d) Verification
```bash
make test && make test-int
.venv/bin/python -m fluxbench.agent.run_task --task evals/data/tasks/triage_5xx.json --strategy per_task --upstream mock
.venv/bin/python -m fluxbench.agent.run_task --task evals/data/tasks/triage_5xx.json --strategy full_catalog --upstream mock
```

## e) Defend-it
- *Why does the agent send the full tool list?* That's what a naïve agent does; the gateway's job is to shrink it, so the baseline and the treatment use the same client.
- *How do you score without an LLM judge?* Expected tool calls (F1) and final-state assertions (completion) (D20).
- *Why scripted mocks?* The loop is tested offline and deterministically before spending any free-tier requests.

## f) Commit and report
`feat(evals): reference agent with mock MCP tools and scripted tasks` · Paste back: the two run summaries.
