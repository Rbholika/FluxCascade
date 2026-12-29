# STEP 06: Datasets: real MCP schemas, distractors, query set
**Day 2 · 90 min · depends on: STEP-05 · VERIFY: V10, V2 · needs GEMINI_API_KEY (or Groq as fallback)**

## a) Goal and why it matters
Realistic, honest benchmark data (D7, D16). Interview angle: "Where did your ground truth come from, and how do you know it's right?" → real schemas, labeled synthetic distractors, LLM-generated queries with a human-checked sample and a reported agreement rate.

## b) Files
`evals/data/mcp_real/<server>.json`, `evals/data/mcp_real/SOURCES.md`, `evals/fluxbench/datasets/{extract_notes.md,distractors.py,gen_queries.py,human_check.py}`, `evals/data/distractors/distractors.json`, `evals/data/queries.jsonl`, `evals/data/human_check_sample.csv`, tests.

## c) CODING-AGENT PROMPT
```
Implement STEP 06 of FluxCascade. Read CLAUDE.md, evals/CLAUDE.md, docs/07-BENCHMARK-SPEC.md §7.2, docs/06-DECISIONS.md D7, D16, D17, docs/08-PROVIDERS.md V2, V10.

Part A: real MCP tool definitions.
1. Choose 8-12 public MCP servers with permissive licenses covering different domains (code hosting, filesystem, git, web fetch, memory/knowledge, time, databases, chat/issue trackers, cloud/observability). Prefer the official reference servers repo (modelcontextprotocol/servers, including archived servers) and official vendor servers. Propose the list to me with license + repo URL BEFORE extracting, and wait for my OK.
2. Extract each tool's name, description and input schema exactly as published (from source or published tool listings; don't run the servers). Save one JSON file per server: {"server": id, "source_url": "<commit-pinned URL>", "license": "...", "synthetic": false, "tools": [{"name","description","inputSchema"}]}. Confirm the MCP tool shape against V10.
3. SOURCES.md lists every server, URL, license and tool count.

Part B: distractors (synthetic: true).
4. distractors.py: deterministic (seed in config) generator of near-duplicate tools: same verbs on different objects, similar names across servers, overlapping parameters, plausible but wrong descriptions. Target total catalog size (real + distractors) from config (default 300). Each distractor records which real tool it imitates (for analysis), and synthetic: true.
5. Assign role masks: a rule table (by verb/sensitivity: read/list/get → developer|sre|analyst as appropriate; write/update → sre|admin; delete/destroy/admin → admin only). Put the rule table in a YAML config, not in code.

Part C: query set (synthetic: true).
6. gen_queries.py: call the eval model (Gemini free tier; fall back to Groq if no Gemini key) in small batches to write natural-language user requests, each with gold_tools (1-2 real tool names). Mix: paraphrases, keyword-heavy, multi-step, and hard negatives where a distractor looks right. Target ~150 (config). Before calling, print the planned request count and stop if it exceeds FLUX_BENCH_MAX_REAL_REQUESTS. Send ONLY the synthetic catalog text. Validate every gold tool exists; drop invalid rows and report how many.
7. human_check.py: sample 30 rows with a fixed seed into human_check_sample.csv (query, gold_tools, agrees(empty), note); a `--score` mode computes the agreement rate after I fill it in, and writes human_checked/human_agrees back to queries.jsonl.
8. Tests: generator determinism; role rule coverage (every tool gets a non-zero mask); queries schema validation.

Acceptance criteria: counts printed (real tools, distractors, queries); every row has synthetic and source fields; no real data sent anywhere.
```

## d) Verification
```bash
.venv/bin/python -m fluxbench.datasets.distractors --stats
.venv/bin/python -m fluxbench.datasets.gen_queries --dry-run      # shows planned requests
.venv/bin/python -m fluxbench.datasets.gen_queries
wc -l evals/data/queries.jsonl
.venv/bin/python -m fluxbench.datasets.human_check --sample      # then fill the CSV yourself (about 20 min)
.venv/bin/python -m fluxbench.datasets.human_check --score
make test
```

## e) Defend-it
- *Why near-duplicate distractors?* Random distractors are too easy; real catalogs have look-alike tools, which is where selection breaks.
- *How did you validate LLM-written labels?* A seeded random sample of 30, hand-checked, with the agreement rate reported next to the metric.
- *Why role rules in config?* Policy is data; it should be reviewable without reading code.

## f) Commit and report
`feat(evals): real MCP schemas, synthetic distractors and labeled query set` · Paste back: the counts, the server list, and your agreement rate (log it in docs/18).
