"""Load the real MCP tool catalog and derive the fields the retrieval index
needs (param names, search_text per D18)."""
from __future__ import annotations

import json
import re
from dataclasses import dataclass, field
from functools import cache
from pathlib import Path

import yaml

# evals/fluxbench/datasets/catalog.py -> parents[2] == evals/
DATA_DIR = Path(__file__).resolve().parents[2] / "data"
MCP_REAL_DIR = DATA_DIR / "mcp_real"
CONFIG_PATH = DATA_DIR.parent / "config" / "datasets.yaml"

# OpenAI function names allow [a-zA-Z0-9_-], max 64 (V7:
# https://developers.openai.com/api/reference/resources/chat — "Must be a-z,
# A-Z, 0-9, or contain underscores and dashes, with a maximum length of 64").
# Anthropic allows the same charset up to 128 (V8:
# https://platform.claude.com/docs/en/api/messages — tool name
# ^[a-zA-Z0-9_-]{1,128}$). 64 is the safe intersection, so every catalog id
# must match this and be a valid function name on both providers.
ID_RE = re.compile(r"^[a-zA-Z0-9_-]{1,64}$")


@cache
def load_server_aliases(path: Path | str = CONFIG_PATH) -> tuple[tuple[str, str], ...]:
    """Short prefixes for long server ids (recorded in SOURCES.md). Returns a
    hashable tuple (cacheable); callers treat it as a dict."""
    d = yaml.safe_load(Path(path).read_text(encoding="utf-8"))
    return tuple((d.get("server_aliases") or {}).items())


def qualified_id(server: str, name: str, aliases: dict[str, str] | None = None) -> str:
    """Canonical catalog id `<server>__<tool>`. MCP tool names are unique only
    within a server, and the catalog deliberately mixes servers with overlapping
    names (confusables), so the globally-unique id (and tools.name, and queries'
    gold_tools) is server-qualified. '/' is not a legal function-name character,
    so the separator is '__'. search_text still uses the bare tool name (D18).
    A server id too long for the 64-char budget is shortened via the alias table."""
    if aliases is None:
        aliases = dict(load_server_aliases())
    prefix = aliases.get(server, server)
    tid = f"{prefix}__{name}"
    if not ID_RE.match(tid):
        raise ValueError(
            f"tool id {tid!r} is not a valid function name (^[a-zA-Z0-9_-]{{1,64}}$); "
            f"add a shorter alias for server {server!r} in config/datasets.yaml"
        )
    return tid


@dataclass
class Tool:
    name: str
    server: str
    description: str
    input_schema: dict
    param_names: list[str]
    synthetic: bool
    source_url: str
    license: str
    is_core: bool = False
    role_mask: int = 0
    imitates: str | None = None          # distractors: the real tool copied
    imitates_server: str | None = None
    extra: dict = field(default_factory=dict)

    @property
    def id(self) -> str:
        return qualified_id(self.server, self.name)

    def search_text(self) -> str:
        # D18: name + description + param names feed BM25/embedding.
        return " ".join([self.name, self.description, " ".join(self.param_names)]).strip()


def param_names(input_schema: dict) -> list[str]:
    props = input_schema.get("properties") or {}
    return list(props.keys())


def load_real_tools(mcp_real_dir: Path | str = MCP_REAL_DIR) -> list[Tool]:
    """Every tool from every evals/data/mcp_real/<server>.json (synthetic=False)."""
    out: list[Tool] = []
    for path in sorted(Path(mcp_real_dir).glob("*.json")):
        doc = json.loads(path.read_text(encoding="utf-8"))
        for t in doc["tools"]:
            schema = t.get("inputSchema", {})
            out.append(
                Tool(
                    name=t["name"],
                    server=doc["server"],
                    description=t.get("description", ""),
                    input_schema=schema,
                    param_names=param_names(schema),
                    synthetic=False,
                    source_url=doc["source_url"],
                    license=doc["license"],
                )
            )
    return out
