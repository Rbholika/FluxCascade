# evals (flux-bench + reference agent)
**Owns:** datasets (`data/mcp_real/`, `data/distractors/`, `data/queries.jsonl`, `data/tasks/`), mock MCP tools, the reference agent loop, flux-bench scenarios, result writing and analysis.
**Decisions:** D7, D8, D16, D17, D19, D20, D25.
**Spec:** `docs/07-BENCHMARK-SPEC.md`.
**Rules:** every result row includes `git_sha`, `scenario`, `config_hash`, `seed`, `upstream` (mock|groq|gemini|ollama) and the label `synthetic`. Real-provider runs must check a request budget first and abort if it would exceed it. No LLM-as-judge for primary metrics (D20).
**Must not live here:** gateway logic. The agent talks to the gateway over HTTP only.
