"""Tests for the option-2 mock servers (D29 prerequisite).

Each new mock gets a happy path + an error path, and is asserted deterministic
(same input -> same output). One test enforces B2: every mock built with `_rt`
carries the REAL, verbatim catalog schema, not a paraphrase. Plus the three new
final-state assertion kinds (entity_exists / observation_contains / sql_row_exists)
that make world-state checkable for the memory and sqlite/postgres servers.

No real calls — everything is local and fixture-backed.
"""
from __future__ import annotations

import json

from fluxbench.agent.loop import _check
from fluxbench.tools import REGISTRY, World, call_tool
from fluxbench.tools.registry import CATALOG_DIR

# The tools loaded verbatim from the catalog (must match data/mcp_real byte-for-byte).
_VERBATIM = [
    "time__get_current_time", "time__convert_time", "time__get_time_ago",
    "memory__create_entities", "memory__add_observations", "memory__read_graph",
    "memory__search_nodes", "memory__open_nodes",
    "sqlite__read_query", "sqlite__write_query", "sqlite__create_table",
    "sqlite__list_tables", "sqlite__describe_table",
    "postgres__query", "fetch__fetch",
    "brave-search__brave_web_search", "brave-search__brave_local_search",
    # re-qualified from github-official to their real catalog server (audit fix)
    "github-archived__get_pull_request", "github-archived__get_pull_request_files",
]


def test_registry_covers_at_least_ten_servers():
    servers = {k.split("__")[0] for k in REGISTRY}
    assert len(servers) >= 10, f"only {len(servers)} mocked servers: {sorted(servers)}"


def test_mock_schemas_are_verbatim_from_catalog():
    # B2: the model sees the real schema; only behaviour is mocked. Assert each
    # _rt tool's description + parameters equal the catalog's, byte-for-byte.
    for qid in _VERBATIM:
        server, name = qid.split("__", 1)
        doc = json.loads((CATALOG_DIR / f"{server}.json").read_text(encoding="utf-8"))
        tool = next(t for t in doc["tools"] if t["name"] == name)
        spec = REGISTRY[qid]
        assert spec.description == tool.get("description", ""), qid
        assert spec.parameters == (tool.get("inputSchema") or {"type": "object", "properties": {}}), qid


def test_mock_behaviour_is_deterministic():
    for qid, args in [
        ("time__get_current_time", {"timezone": "Asia/Tokyo"}),
        ("sqlite__read_query", {"query": "SELECT id FROM tickets ORDER BY id"}),
        ("fetch__fetch", {"url": "https://example.com/"}),
        ("brave-search__brave_web_search", {"query": "opentelemetry collector config"}),
    ]:
        a = call_tool(World(), qid, args)
        b = call_tool(World(), qid, args)
        assert a == b, f"{qid} not deterministic"


# ---- time ------------------------------------------------------------------

def test_time_fixed_clock_and_unknown_zone_flagged():
    w = World()
    known = call_tool(w, "time__get_current_time", {"timezone": "UTC"})
    assert known["datetime"].startswith("2026-12-31T12:00:00") and known["known_timezone"]
    unknown = call_tool(w, "time__get_current_time", {"timezone": "Mars/Olympus"})
    assert unknown["known_timezone"] is False  # treated as UTC, never guessed

    ago = call_tool(w, "time__get_time_ago", {"hours_ago": 2, "timezone": "UTC"})
    assert ago["datetime"].startswith("2026-12-31T10:00:00")
    bad = call_tool(w, "time__convert_time", {"time": "not-a-time"})
    assert "error" in bad


# ---- memory ----------------------------------------------------------------

def test_memory_create_add_and_missing_entity_errors():
    w = World()
    created = call_tool(w, "memory__create_entities",
                        {"entities": [{"name": "INC-204", "entityType": "incident",
                                       "observations": ["p95 spiked"]}]})
    assert created["created"] == ["INC-204"]
    # duplicate is skipped, not duplicated
    again = call_tool(w, "memory__create_entities",
                      {"entities": [{"name": "INC-204", "entityType": "incident", "observations": []}]})
    assert again["skipped"] == ["INC-204"] and len(w.entities) == 1

    ok = call_tool(w, "memory__add_observations",
                   {"observations": [{"entityName": "INC-204", "contents": ["root cause: missing index"]}]})
    assert "added" in ok
    # error path: adding to a non-existent entity fails the whole call, saves nothing
    before = json.dumps(w.entities)
    err = call_tool(w, "memory__add_observations",
                    {"observations": [{"entityName": "ghost", "contents": ["x"]}]})
    assert "error" in err and json.dumps(w.entities) == before


# ---- sqlite ----------------------------------------------------------------

def test_sqlite_read_write_roundtrip_and_guards():
    w = World()
    assert "tickets" in call_tool(w, "sqlite__list_tables", {})["tables"]
    cols = {c["name"] for c in call_tool(w, "sqlite__describe_table", {"table_name": "tickets"})["columns"]}
    assert {"id", "status", "assignee"} <= cols

    open_before = call_tool(w, "sqlite__read_query",
                            {"query": "SELECT id FROM tickets WHERE status='open'"})["rows"]
    wrote = call_tool(w, "sqlite__write_query",
                      {"query": "UPDATE tickets SET status='closed' WHERE id=1"})
    assert wrote["affected_rows"] == 1
    open_after = call_tool(w, "sqlite__read_query",
                           {"query": "SELECT id FROM tickets WHERE status='open'"})["rows"]
    assert len(open_after) == len(open_before) - 1

    # error/guard paths: read rejects writes, write rejects selects
    assert "error" in call_tool(w, "sqlite__read_query", {"query": "DELETE FROM tickets"})
    assert "error" in call_tool(w, "sqlite__write_query", {"query": "SELECT 1"})
    assert "error" in call_tool(w, "sqlite__read_query", {"query": "SELECT * FROM no_such_table"})


# ---- postgres (read-only) --------------------------------------------------

def test_postgres_read_only():
    w = World()
    rows = call_tool(w, "postgres__query",
                     {"sql": "SELECT service FROM deployments WHERE status='failed'"})["rows"]
    assert rows == [{"service": "api"}]
    assert "error" in call_tool(w, "postgres__query", {"sql": "DELETE FROM deployments"})


# ---- fetch / brave ---------------------------------------------------------

def test_fetch_known_and_unknown():
    w = World()
    page = call_tool(w, "fetch__fetch", {"url": "https://docs.example.com/runbooks/5xx"})
    assert "5xx" in page["content"] and page["title"].startswith("Runbook")
    assert "error" in call_tool(w, "fetch__fetch", {"url": "https://nope.example/x"})


def test_brave_web_and_local_fallback():
    w = World()
    web = call_tool(w, "brave-search__brave_web_search", {"query": "postgres connection pool sizing"})
    assert web["results"] and "postgresql" in web["results"][0]["url"].lower()
    local = call_tool(w, "brave-search__brave_local_search", {"query": "coffee near downtown today"})
    assert local["results"] and not local["fell_back_to_web"]
    # a non-local query falls back to web results
    fb = call_tool(w, "brave-search__brave_local_search", {"query": "opentelemetry collector config"})
    assert fb["fell_back_to_web"]


def test_brave_matches_reworded_query_by_token_overlap():
    # D29 amendment 4b: match is now >=3 shared content tokens, not a substring, so
    # a reworded query for the same topic still returns results.
    w = World()
    hit = call_tool(w, "brave-search__brave_web_search", {"query": "sizing the postgres connection pool"})
    assert hit["results"]                                           # postgres/connection/pool/sizing overlap
    miss = call_tool(World(), "brave-search__brave_web_search", {"query": "redis eviction policy tuning"})
    assert miss["results"] == []                                   # shares < 3 content tokens with any key


# ---- new final-state assertion kinds --------------------------------------

def test_new_assertion_kinds_against_world():
    w = World()
    call_tool(w, "memory__create_entities",
              {"entities": [{"name": "INC-9", "entityType": "incident", "observations": ["sev1 outage"]}]})
    assert _check({"kind": "entity_exists", "name": "INC-9"}, w, "")
    assert not _check({"kind": "entity_exists", "name": "INC-0"}, w, "")
    assert _check({"kind": "observation_contains", "entity": "INC-9", "text": "sev1"}, w, "")
    assert not _check({"kind": "observation_contains", "entity": "INC-9", "text": "sev3"}, w, "")

    call_tool(w, "sqlite__write_query",
              {"query": "INSERT INTO tickets (id,title,status) VALUES (99,'new','closed')"})
    assert _check({"kind": "sql_row_exists",
                   "query": "SELECT 1 FROM tickets WHERE id=99 AND status='closed'"}, w, "")
    assert not _check({"kind": "sql_row_exists",
                       "query": "SELECT 1 FROM tickets WHERE id=99 AND status='open'"}, w, "")
    # a non-SELECT assertion query never mutates and returns False
    assert not _check({"kind": "sql_row_exists", "query": "DELETE FROM tickets"}, w, "")
