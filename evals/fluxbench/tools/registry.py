"""Deterministic mock MCP tools over fixtures (STEP-15, D19).

Each tool is a pure function of (world, args) except the write tools, which
mutate `world` so a task can assert its final state (D20). Tool ids are the real
catalog's server-qualified names (e.g. `grafana__query_loki_logs`), so the same
tasks can later run against the real gateway selection without renaming anything.
Some read tools return tens of KB (logs) to exercise pointer offloading (M8);
the output is generated deterministically from the args so a replay is identical.
"""
from __future__ import annotations

import hashlib
import json
import re
import sqlite3
from collections.abc import Callable
from dataclasses import dataclass, field
from datetime import UTC, datetime, timedelta, timezone
from pathlib import Path
from typing import Any

FIXTURES = Path(__file__).resolve().parent / "fixtures"
# The real catalog (verbatim schemas) lives two levels up under data/mcp_real.
CATALOG_DIR = Path(__file__).resolve().parents[2] / "data" / "mcp_real"


@dataclass
class World:
    """A task's mutable world. Seed fixtures are read-only; writes land in these
    containers so final-state assertions have deterministic ground truth to check."""
    incidents: list[dict] = field(default_factory=list)
    messages: list[dict] = field(default_factory=list)
    calls: list[dict] = field(default_factory=list)  # every (name, args) executed
    entities: list[dict] = field(default_factory=list)  # memory KG: {name, entityType, observations}
    relations: list[dict] = field(default_factory=list)  # memory KG relations
    # Lazily-created in-memory SQLite connections, keyed by fixture name
    # ("sqlite", "postgres"). Not a plain field() default so each World gets its
    # own dict; seeded on first touch from db_<key>.sql (see _world_db).
    dbs: dict[str, sqlite3.Connection] = field(default_factory=dict)

    def tool_names_called(self) -> list[str]:
        return [c["name"] for c in self.calls]


def _load(name: str) -> Any:
    return json.loads((FIXTURES / name).read_text(encoding="utf-8"))


def _seed(*parts: str) -> int:
    """A stable int seed from strings, so generated output is reproducible."""
    h = hashlib.sha256("|".join(parts).encode("utf-8")).hexdigest()
    return int(h[:8], 16)


# ---- generated large output -------------------------------------------------

def _loki_logs(query: str, limit: int = 200) -> dict:
    """Deterministically synthesize ~`limit` Loki log lines (~20 KB of JSON) for
    a query. Large on purpose: this is the output the gateway offloads behind a
    ref (M8), and the ref/projection is what later turns resend instead."""
    rng = _seed("loki", query, str(limit))
    services = ["api", "web", "worker", "auth", "billing"]
    levels = ["INFO", "WARN", "ERROR"]
    lines = []
    for i in range(limit):
        rng = (rng * 1103515245 + 12345) & 0x7FFFFFFF  # LCG: tiny, deterministic
        svc = services[rng % len(services)]
        lvl = levels[(rng >> 4) % len(levels)]
        status = 500 if lvl == "ERROR" else 200
        lines.append({
            "ts": f"2026-12-31T10:{i // 60:02d}:{i % 60:02d}Z",
            "service": svc, "level": lvl, "status": status,
            "msg": f"{svc} handled request {rng:08x} -> {status} in {rng % 900 + 20}ms",
        })
    err = sum(1 for ln in lines if ln["level"] == "ERROR")
    return {"query": query, "count": len(lines), "error_count": err, "logs": lines}


# ---- tool implementations ---------------------------------------------------

def _t_query_loki_logs(world: World, args: dict) -> dict:
    return _loki_logs(str(args.get("query", "")), int(args.get("limit", 200)))


def _t_query_prometheus(world: World, args: dict) -> dict:
    metrics = _load("metrics.json")
    name = str(args.get("expr") or args.get("query") or "http_5xx_rate")
    return metrics.get(name, {"metric": name, "series": [], "note": "no such metric"})


def _t_list_incidents(world: World, args: dict) -> dict:
    seeded = _load("incidents.json")
    return {"incidents": seeded + world.incidents}


def _t_create_incident(world: World, args: dict) -> dict:
    inc = {
        "id": f"INC-{len(world.incidents) + 100}",
        "title": str(args.get("title", "")),
        "severity": str(args.get("severity", "sev2")),
        "body": str(args.get("body", "")),
    }
    world.incidents.append(inc)
    return {"created": True, **inc}


def _t_list_pull_requests(world: World, args: dict) -> dict:
    return {"pull_requests": _load("pulls.json")}


def _t_get_pull_request(world: World, args: dict) -> dict:
    num = int(args.get("pull_number") or args.get("number") or 0)
    for pr in _load("pulls.json"):
        if pr["number"] == num:
            return pr
    return {"error": f"no PR #{num}"}


def _t_get_pull_request_files(world: World, args: dict) -> dict:
    num = int(args.get("pull_number") or args.get("number") or 0)
    for pr in _load("pulls.json"):
        if pr["number"] == num:
            return {"number": num, "files": pr.get("files", [])}
    return {"error": f"no PR #{num}"}


def _t_get_file_contents(world: World, args: dict) -> dict:
    path = str(args.get("path", ""))
    files = _load("files.json")
    if path in files:
        return {"path": path, "content": files[path]}
    return {"error": f"no file {path}"}


def _t_git_log(world: World, args: dict) -> dict:
    return {"commits": _load("commits.json")}


def _t_read_file(world: World, args: dict) -> dict:
    path = str(args.get("path", ""))
    files = _load("files.json")
    if path in files:
        return {"path": path, "content": files[path]}
    return {"error": f"no file {path}"}


def _t_slack_post_message(world: World, args: dict) -> dict:
    msg = {"channel": str(args.get("channel", "")), "text": str(args.get("text", ""))}
    world.messages.append(msg)
    return {"ok": True, "ts": f"171{len(world.messages):07d}.000", **msg}


# ---- extra servers (option 2): real verbatim schemas, mocked behaviour --------
# These make the SCORED run executable across ≥10 servers (D29 amendment): the
# reference agent runs every tool through this layer, so a task on an unmocked
# tool could not be scored at all. Schemas are loaded verbatim from the catalog
# (_cat, below) — the model sees the real tools; only behaviour is mocked here.

# time: a FIXED mock clock so outputs are deterministic (not a real tz service).
# A small hand-set offset table (minutes east of UTC) covers the zones tasks use;
# an unknown zone is treated as UTC and flagged, never guessed from a tz database.
_NOW = datetime(2026, 12, 31, 12, 0, 0, tzinfo=UTC)
_TZ_OFFSETS = {
    "UTC": 0, "Etc/UTC": 0, "Europe/London": 0, "Europe/Berlin": 60,
    "America/New_York": -300, "America/Los_Angeles": -480,
    "Asia/Tokyo": 540, "Asia/Kolkata": 330,
}


def _tz(name: str) -> tuple[int, bool]:
    """(offset-minutes, known?) for a zone name; unknown -> UTC, known=False."""
    if name in _TZ_OFFSETS:
        return _TZ_OFFSETS[name], True
    return 0, False


def _iso(dt: datetime) -> str:
    return dt.strftime("%Y-%m-%dT%H:%M:%S%z")


def _t_get_current_time(world: World, args: dict) -> dict:
    tz = str(args.get("timezone") or "UTC")
    off, known = _tz(tz)
    local = _NOW + timedelta(minutes=off)
    return {"timezone": tz, "datetime": _iso(local.replace(tzinfo=timezone(timedelta(minutes=off)))),
            "is_dst": False, "known_timezone": known, "note": "fixed mock clock"}


def _t_convert_time(world: World, args: dict) -> dict:
    t = str(args.get("time", "")).strip()
    src, _ = _tz(str(args.get("source_timezone") or "UTC"))
    tgt, tgt_known = _tz(str(args.get("target_timezone") or "UTC"))
    try:
        parts = [int(p) for p in t.split(":")[:3]] + [0, 0, 0]
        hh, mm, ss = parts[0], parts[1], parts[2]
    except ValueError:
        return {"error": f"bad time {t!r}; expected HH:MM[:SS]"}
    base = _NOW.replace(hour=0, minute=0, second=0) + timedelta(hours=hh, minutes=mm, seconds=ss)
    converted = base + timedelta(minutes=(tgt - src))
    return {"source": t, "source_timezone": args.get("source_timezone"),
            "target_timezone": args.get("target_timezone"),
            "converted_time": converted.strftime("%H:%M:%S"), "known_target": tgt_known}


def _t_get_time_ago(world: World, args: dict) -> dict:
    tz = str(args.get("timezone") or "UTC")
    off, known = _tz(tz)
    delta = timedelta(days=int(args.get("days_ago", 0) or 0),
                      hours=int(args.get("hours_ago", 0) or 0),
                      minutes=int(args.get("minutes_ago", 0) or 0),
                      seconds=int(args.get("seconds_ago", 0) or 0))
    local = (_NOW - delta) + timedelta(minutes=off)
    return {"timezone": tz, "datetime": _iso(local.replace(tzinfo=timezone(timedelta(minutes=off)))),
            "known_timezone": known, "note": "fixed mock clock"}


# memory: a knowledge graph over world.entities / world.relations.

def _entity(world: World, name: str) -> dict | None:
    return next((e for e in world.entities if e["name"] == name), None)


def _t_create_entities(world: World, args: dict) -> dict:
    created, skipped = [], []
    for ent in args.get("entities", []) or []:
        name = str(ent.get("name", ""))
        if not name or _entity(world, name):
            skipped.append(name)
            continue
        world.entities.append({"name": name, "entityType": str(ent.get("entityType", "")),
                               "observations": [str(o) for o in ent.get("observations", []) or []]})
        created.append(name)
    return {"created": created, "skipped": skipped}


def _t_add_observations(world: World, args: dict) -> dict:
    obs = args.get("observations", []) or []
    missing = [str(o.get("entityName", "")) for o in obs if not _entity(world, str(o.get("entityName", "")))]
    if missing:  # verbatim contract: the whole call fails, nothing saved
        return {"error": f"entities not found: {missing}; nothing was saved"}
    added = []
    for o in obs:
        e = _entity(world, str(o["entityName"]))
        for c in o.get("contents", []) or []:
            e["observations"].append(str(c))
            added.append({"entityName": e["name"], "content": str(c)})
    return {"added": added}


def _t_read_graph(world: World, args: dict) -> dict:
    types = set(args.get("entityTypes") or [])
    lim = args.get("observationLimit")
    ents = [e for e in world.entities if not types or e["entityType"] in types]
    def shape(e: dict) -> dict:
        if lim == 0:
            return {"name": e["name"], "entityType": e["entityType"], "observationCount": len(e["observations"])}
        obs = e["observations"][:lim] if isinstance(lim, int) else e["observations"]
        return {"name": e["name"], "entityType": e["entityType"], "observations": obs}
    return {"entities": [shape(e) for e in ents], "relations": list(world.relations)}


def _t_search_nodes(world: World, args: dict) -> dict:
    q = str(args.get("query", "")).lower()
    lim = args.get("limit")
    hits = [e for e in world.entities
            if q in e["name"].lower() or q in e["entityType"].lower()
            or any(q in o.lower() for o in e["observations"])]
    if isinstance(lim, int):
        hits = hits[:lim]
    return {"entities": hits, "relations": [r for r in world.relations
            if any(h["name"] in (r.get("from"), r.get("to")) for h in hits)]}


def _t_open_nodes(world: World, args: dict) -> dict:
    names = [str(n) for n in args.get("names", []) or []]
    ents = [e for e in world.entities if e["name"] in names]
    return {"entities": ents, "relations": [r for r in world.relations
            if r.get("from") in names or r.get("to") in names]}


# sqlite / postgres: real in-memory SQLite, seeded from a fixture once per World.

def _world_db(world: World, which: str) -> sqlite3.Connection:
    conn = world.dbs.get(which)
    if conn is None:
        conn = sqlite3.connect(":memory:")
        conn.row_factory = sqlite3.Row
        conn.executescript((FIXTURES / f"db_{which}.sql").read_text(encoding="utf-8"))
        conn.commit()
        world.dbs[which] = conn
    return conn


def _rows(cur: sqlite3.Cursor) -> list[dict]:
    cols = [c[0] for c in cur.description] if cur.description else []
    return [dict(zip(cols, r, strict=False)) for r in cur.fetchall()]


def _first_kw(q: str) -> str:
    return q.lstrip().split(None, 1)[0].lower() if q.strip() else ""


def _sqlite_read(world: World, args: dict) -> dict:
    q = str(args.get("query", ""))
    if _first_kw(q) not in ("select", "with", "pragma"):
        return {"error": "read_query only runs SELECT/WITH/PRAGMA"}
    try:
        return {"rows": _rows(_world_db(world, "sqlite").execute(q))}
    except sqlite3.Error as e:
        return {"error": str(e)}


def _sqlite_write(world: World, args: dict) -> dict:
    q = str(args.get("query", ""))
    if _first_kw(q) not in ("insert", "update", "delete"):
        return {"error": "write_query only runs INSERT/UPDATE/DELETE"}
    try:
        conn = _world_db(world, "sqlite")
        cur = conn.execute(q)
        conn.commit()
        return {"affected_rows": cur.rowcount}
    except sqlite3.Error as e:
        return {"error": str(e)}


def _sqlite_create_table(world: World, args: dict) -> dict:
    q = str(args.get("query", ""))
    if _first_kw(q) != "create":
        return {"error": "create_table only runs CREATE"}
    try:
        conn = _world_db(world, "sqlite")
        conn.execute(q)
        conn.commit()
        return {"ok": True}
    except sqlite3.Error as e:
        return {"error": str(e)}


def _sqlite_list_tables(world: World, args: dict) -> dict:
    rows = _rows(_world_db(world, "sqlite").execute(
        "SELECT name FROM sqlite_master WHERE type='table' ORDER BY name"))
    return {"tables": [r["name"] for r in rows]}


def _sqlite_describe_table(world: World, args: dict) -> dict:
    name = str(args.get("table_name", ""))
    if not name.replace("_", "").isalnum():  # guard against injection in PRAGMA
        return {"error": f"bad table name {name!r}"}
    rows = _rows(_world_db(world, "sqlite").execute(f"PRAGMA table_info({name})"))
    return {"table": name, "columns": rows}


def _postgres_query(world: World, args: dict) -> dict:
    q = str(args.get("sql", ""))
    if _first_kw(q) not in ("select", "with"):
        return {"error": "query is read-only (SELECT/WITH only)"}
    try:
        return {"rows": _rows(_world_db(world, "postgres").execute(q))}
    except sqlite3.Error as e:
        return {"error": str(e)}


# fetch / brave-search: fixed deterministic pages and results.

def _t_fetch(world: World, args: dict) -> dict:
    url = str(args.get("url", ""))
    pages = _load("pages.json")
    if url not in pages:
        return {"error": f"no such page {url}", "url": url}
    content = pages[url]["content"]
    start = int(args.get("start_index", 0) or 0)
    maxlen = int(args.get("max_length", 5000) or 5000)
    chunk = content[start:start + maxlen]
    return {"url": url, "title": pages[url]["title"], "content": chunk,
            "truncated": start + maxlen < len(content)}


# brave-search match — D29 pre-freeze amendment 4b. Was a brittle substring test
# (`key in query or query in key`), so only a query containing the fixture phrase
# verbatim matched. Now: a query matches a fixture key when they share >= 3
# case-insensitive CONTENT tokens (short stop-words dropped), so natural rewordings
# of the same search still return results. Formatting-only and applied to BOTH arms
# (per_task and full_catalog see the identical mock), so it shifts no comparison.
_BRAVE_STOP = {"the", "a", "an", "of", "to", "for", "and", "or", "in", "on", "with",
               "about", "how", "what", "is", "are", "vs", "my", "do", "best",
               "practices", "recommended", "guidelines", "guide", "tips"}
BRAVE_MIN_SHARED_TOKENS = 3


def _content_tokens(text: str) -> set[str]:
    return {w for w in re.findall(r"[a-z0-9]+", text.lower())
            if len(w) >= 3 and w not in _BRAVE_STOP}


def _brave_results(kind: str, query: str) -> list[dict]:
    q = _content_tokens(query)
    for key, results in _load("search.json").get(kind, {}).items():
        if len(q & _content_tokens(key)) >= BRAVE_MIN_SHARED_TOKENS:
            return results
    return []


def _t_brave_web_search(world: World, args: dict) -> dict:
    q = str(args.get("query", ""))
    n = int(args.get("count", 10) or 10)
    return {"query": q, "results": _brave_results("web", q)[:n]}


def _t_brave_local_search(world: World, args: dict) -> dict:
    q = str(args.get("query", ""))
    n = int(args.get("count", 5) or 5)
    local = _brave_results("local", q)
    # Verbatim contract: local search falls back to web when no local results.
    return {"query": q, "results": (local or _brave_results("web", q))[:n],
            "fell_back_to_web": not local}


@dataclass
class ToolSpec:
    name: str
    description: str
    parameters: dict
    func: Callable[[World, dict], Any]
    mutates: bool = False
    large: bool = False


def _p(**props: str) -> dict:
    """Shorthand for a flat object schema of string params."""
    return {"type": "object",
            "properties": {k: {"type": "string", "description": v} for k, v in props.items()}}


def _cat(server: str, name: str) -> tuple[str, dict]:
    """Return the REAL, verbatim (description, inputSchema) for a catalog tool
    (B2: the mock offers the real schema; only behaviour is mocked). Read from
    evals/data/mcp_real so a mock schema can never drift from the catalog the
    model is actually shown; a test asserts the match."""
    doc = json.loads((CATALOG_DIR / f"{server}.json").read_text(encoding="utf-8"))
    for t in doc["tools"]:
        if t["name"] == name:
            return t.get("description", ""), (t.get("inputSchema") or {"type": "object", "properties": {}})
    raise KeyError(f"{server}__{name} not found in catalog")


def _rt(qid: str, func: Callable[[World, dict], Any], *, mutates: bool = False) -> ToolSpec:
    """Build a ToolSpec whose schema is the real catalog schema for `qid`."""
    server, name = qid.split("__", 1)
    desc, params = _cat(server, name)
    return ToolSpec(qid, desc, params, func, mutates=mutates)


REGISTRY: dict[str, ToolSpec] = {
    t.name: t for t in [
        ToolSpec("grafana__query_loki_logs", "Query Loki logs for a service/time range.",
                 _p(query="LogQL selector", limit="max lines"), _t_query_loki_logs, large=True),
        ToolSpec("grafana__query_prometheus", "Query Prometheus for a metric expression.",
                 _p(expr="PromQL expression"), _t_query_prometheus),
        ToolSpec("grafana__list_incidents", "List open incidents.",
                 _p(), _t_list_incidents),
        ToolSpec("grafana__create_incident", "Open a new incident.",
                 _p(title="short title", severity="sev1..sev4", body="description"),
                 _t_create_incident, mutates=True),
        ToolSpec("github-official__list_pull_requests", "List pull requests.",
                 _p(state="open|closed|all"), _t_list_pull_requests),
        # These two live on github-ARCHIVED in the catalog, not github-official
        # (audit, D29 follow-up); keyed verbatim so the mock id is a real, offered,
        # selectable catalog id. No dev task used the old mis-qualified ids, so no
        # published M2/M6 row was affected (no incident).
        _rt("github-archived__get_pull_request", _t_get_pull_request),
        _rt("github-archived__get_pull_request_files", _t_get_pull_request_files),
        ToolSpec("github-official__get_file_contents", "Read a file from the repo.",
                 _p(path="repo-relative path"), _t_get_file_contents),
        ToolSpec("git__git_log", "Show recent commits.",
                 _p(max_count="how many"), _t_git_log),
        ToolSpec("filesystem__read_file", "Read a local file.",
                 _p(path="absolute or repo path"), _t_read_file),
        ToolSpec("slack__slack_post_message", "Post a message to a Slack channel.",
                 _p(channel="#channel", text="message body"), _t_slack_post_message, mutates=True),
        # --- option-2 servers: real verbatim schemas (_rt), mocked behaviour ---
        _rt("time__get_current_time", _t_get_current_time),
        _rt("time__convert_time", _t_convert_time),
        _rt("time__get_time_ago", _t_get_time_ago),
        _rt("memory__create_entities", _t_create_entities, mutates=True),
        _rt("memory__add_observations", _t_add_observations, mutates=True),
        _rt("memory__read_graph", _t_read_graph),
        _rt("memory__search_nodes", _t_search_nodes),
        _rt("memory__open_nodes", _t_open_nodes),
        _rt("sqlite__read_query", _sqlite_read),
        _rt("sqlite__write_query", _sqlite_write, mutates=True),
        _rt("sqlite__create_table", _sqlite_create_table, mutates=True),
        _rt("sqlite__list_tables", _sqlite_list_tables),
        _rt("sqlite__describe_table", _sqlite_describe_table),
        _rt("postgres__query", _postgres_query),
        _rt("fetch__fetch", _t_fetch),
        _rt("brave-search__brave_web_search", _t_brave_web_search),
        _rt("brave-search__brave_local_search", _t_brave_local_search),
    ]
}


def world_sql_has_rows(world: World, query: str, which: str = "sqlite") -> bool:
    """True iff `query` (a SELECT) returns ≥1 row against the task's World DB.
    Used by the `sql_row_exists` final-state assertion. Seeds the DB on first
    touch, so it works for read-only facts and for rows a write tool created."""
    if _first_kw(query) not in ("select", "with"):
        return False
    try:
        return len(_world_db(world, which).execute(query).fetchall()) > 0
    except sqlite3.Error:
        return False


def tool_schemas() -> list[dict]:
    """OpenAI function-tool schemas for every registry tool — the candidate list a
    naive agent sends (the gateway then selects what actually goes upstream)."""
    return [{"type": "function",
             "function": {"name": t.name, "description": t.description, "parameters": t.parameters}}
            for t in REGISTRY.values()]


def call_tool(world: World, name: str, args: dict) -> Any:
    """Execute a tool, recording the call for F1 scoring. An unknown name is not a
    crash: it is recorded and an error payload is returned (the model, not the
    harness, chose the name)."""
    world.calls.append({"name": name, "args": args})
    spec = REGISTRY.get(name)
    if spec is None:
        return {"error": f"unknown tool {name!r}"}
    return spec.func(world, args)
