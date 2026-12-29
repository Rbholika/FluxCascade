"""Load the real MCP tool catalog and derive the fields the retrieval index
needs (param names, search_text per D18)."""
from __future__ import annotations

import json
from dataclasses import dataclass, field
from pathlib import Path

# evals/fluxbench/datasets/catalog.py -> parents[2] == evals/
DATA_DIR = Path(__file__).resolve().parents[2] / "data"
MCP_REAL_DIR = DATA_DIR / "mcp_real"


def qualified_id(server: str, name: str) -> str:
    """Canonical catalog id. MCP tool names are unique only within a server, and
    the catalog deliberately mixes servers with overlapping names (confusables),
    so the globally-unique id (and tools.name, and queries' gold_tools) is
    server-qualified. search_text still uses the bare tool name (D18)."""
    return f"{server}/{name}"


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
