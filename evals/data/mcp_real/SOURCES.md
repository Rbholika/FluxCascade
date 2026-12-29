# Real MCP tool sources

All tool definitions below are extracted **verbatim** (name, description, inputSchema)
from the public source of each server at a pinned commit. `synthetic: false`.
No server is run; we read published source / tool listings only (D7, D16).

MCP tool shape confirmed against V10 (https://modelcontextprotocol.io/specification):
each tool is `{ name, description, inputSchema }` where `inputSchema` is a JSON Schema object.

**Tool id scheme:** the globally-unique catalog id (and `tools.name`, and queries'
`gold_tools`) is `"<server>__<tool>"`. It must match `^[a-zA-Z0-9_-]{1,64}$`, which
is a valid function name on both OpenAI (max 64 — V7, https://developers.openai.com/api/reference/resources/chat)
and Anthropic (max 128 — V8, https://platform.claude.com/docs/en/api/messages); 64
is the safe intersection. `/` is not legal in a function name, so the separator is `__`.
`search_text` still uses the bare tool name (D18). The longest id is 43 chars, so the
alias table (`server_aliases` in `config/datasets.yaml`) is empty — no shortening needed.

**Descriptions:** all tool-level descriptions are verbatim from source (the current
reference servers were re-extracted byte-for-byte from the `_source/` cache by
`fluxbench/datasets/_extract.py` and are re-checked by a test). inputSchema param
descriptions are transcribed, not all byte-exact, because some are assembled at
runtime in source — see `fluxbench/datasets/extract_notes.md`.

## Servers

| server id | repo | commit | license | published tools | extracted | domain |
|---|---|---|---|---|---|---|
| filesystem | modelcontextprotocol/servers | aeb33c4 | Apache-2.0¹ | 18 | 18 (all) | filesystem |
| git | modelcontextprotocol/servers | aeb33c4 | Apache-2.0¹ | 15 | 15 (all) | version control |
| fetch | modelcontextprotocol/servers | aeb33c4 | Apache-2.0¹ | 1 | 1 (all) | web fetch |
| memory | modelcontextprotocol/servers | aeb33c4 | Apache-2.0¹ | 9 | 9 (all) | knowledge graph |
| time | modelcontextprotocol/servers | aeb33c4 | Apache-2.0¹ | 3 | 3 (all) | time/timezone |
| github-archived | modelcontextprotocol/servers-archived | 9be4674 | MIT² | 26 | 26 (all) | code hosting |
| postgres | modelcontextprotocol/servers-archived | 9be4674 | MIT² | 1 | 1 (all) | database (SQL) |
| sqlite | modelcontextprotocol/servers-archived | 9be4674 | MIT² | 6 | 6 (all) | database (embedded) |
| slack | modelcontextprotocol/servers-archived | 9be4674 | MIT² | 8 | 8 (all) | chat/messaging |
| brave-search | modelcontextprotocol/servers-archived | 9be4674 | MIT² | 2 | 2 (all) | web search |
| github-official | github/github-mcp-server | abadc77 | MIT³ | 102 | ~20 (subset, see rule) | code hosting (official) |
| grafana | grafana/mcp-grafana | bcf087c | Apache-2.0⁴ | 156 | ~20 (subset, see rule) | observability |

Commit-pinned URL bases:
- `servers` @ `aeb33c4a7f9761f1428760579209344cbb7cb997`: https://github.com/modelcontextprotocol/servers/tree/aeb33c4a7f9761f1428760579209344cbb7cb997/src/<dir>
- `servers-archived` @ `9be4674d1ddf8c469e6461a27a337eeb65f76c2e`: https://github.com/modelcontextprotocol/servers-archived/tree/9be4674d1ddf8c469e6461a27a337eeb65f76c2e/src/<dir>
- `github-mcp-server` @ `abadc771cdadacb4de16dc59dd8faf748ee82ab6`: https://github.com/github/github-mcp-server/tree/abadc771cdadacb4de16dc59dd8faf748ee82ab6
- `mcp-grafana` @ `bcf087c4fed4e91889d76d81a54f5e70d4884b42`: https://github.com/grafana/mcp-grafana/tree/bcf087c4fed4e91889d76d81a54f5e70d4884b42

Licenses:
- ¹ `servers` is mid MIT→Apache-2.0 transition: LICENSE carries full Apache-2.0 plus residual MIT for files whose authors have not relicensed; docs are CC-BY-4.0. Permissive. © 2024-2025 Model Context Protocol (LF Projects, LLC).
- ² `servers-archived`: MIT. © 2024 Anthropic, PBC.
- ³ `github-mcp-server`: MIT. © 2025 GitHub.
- ⁴ `mcp-grafana`: Apache-2.0. © 2025 Grafana Labs.

## Why two GitHub servers

`github-archived` and `github-official` are kept as **separate server ids on purpose**:
their overlapping tools (same verbs, similar names/params, different wording and schema)
are realistic hard confusables for retrieval and selection — exactly where tool choice
breaks in production. Both are `synthetic: false`.

## Subset selection rules (pre-declared BEFORE extraction)

Two servers are far larger than a realistic default tool set, so each is capped to
~20 tools by a fixed rule (so the catalog stays a few hundred and synthetic ≤ ~50%).
Each file records `"subset_of": <published count>` and the exact extracted list.

**github-official (github/github-mcp-server, 102 published):**
1. Every tool whose function overlaps a tool in `github-archived` (the real confusables) — by name match or direct functional equivalent.
2. Then fill to ~20 from the **default toolsets** (repos, issues, pull_requests) in **source order**.

**grafana (grafana/mcp-grafana, 156 published):**
1. Read-oriented tools for **logs, metrics, dashboards and alerting** first, in **source order**.
2. Plus **2–3 write tools** (so RBAC has destructive/mutating cases).
3. To ~20 total.

The exact extracted tool list for each subset server is recorded in its JSON file and
mirrored in `extract_notes.md`.
