# Real MCP tool sources

All tool definitions below are extracted **verbatim** (name, description, inputSchema)
from the public source of each server at a pinned commit. `synthetic: false`.
No server is run; we read published source / tool listings only (D7, D16).

MCP tool shape confirmed against V10 (https://modelcontextprotocol.io/specification):
each tool is `{ name, description, inputSchema }` where `inputSchema` is a JSON Schema object.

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
