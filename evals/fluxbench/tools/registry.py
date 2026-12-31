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
from collections.abc import Callable
from dataclasses import dataclass, field
from pathlib import Path
from typing import Any

FIXTURES = Path(__file__).resolve().parent / "fixtures"


@dataclass
class World:
    """A task's mutable world. Fixtures are read-only; writes land in these lists
    so final-state assertions have deterministic ground truth to check."""
    incidents: list[dict] = field(default_factory=list)
    messages: list[dict] = field(default_factory=list)
    calls: list[dict] = field(default_factory=list)  # every (name, args) executed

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
        ToolSpec("github-official__get_pull_request", "Get one pull request by number.",
                 _p(pull_number="PR number"), _t_get_pull_request),
        ToolSpec("github-official__get_pull_request_files", "List files changed in a PR.",
                 _p(pull_number="PR number"), _t_get_pull_request_files),
        ToolSpec("github-official__get_file_contents", "Read a file from the repo.",
                 _p(path="repo-relative path"), _t_get_file_contents),
        ToolSpec("git__git_log", "Show recent commits.",
                 _p(max_count="how many"), _t_git_log),
        ToolSpec("filesystem__read_file", "Read a local file.",
                 _p(path="absolute or repo path"), _t_read_file),
        ToolSpec("slack__slack_post_message", "Post a message to a Slack channel.",
                 _p(channel="#channel", text="message body"), _t_slack_post_message, mutates=True),
    ]
}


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
