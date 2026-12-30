"""Seed the catalog into Postgres: real MCP tools + synthetic distractors, with
their embeddings (STEP-07, D5/D13/D18).

Reads the datasets the evals package owns (evals/data/mcp_real/*.json and
evals/data/distractors/distractors.json) and writes the `mcp_servers` and `tools`
rows the retrieval queries need. Catalog vectors are static, so they are embedded
once here; only queries are embedded per request.

Idempotent: tools upsert by their unique `name` (the <server>__<tool> id) and
servers by `id`, so re-running changes nothing. search_text is the bare tool name
+ description + parameter names (D18) — the qualified id never enters the lexical
or vector text.

Run:  python -m retrieval.seed
"""
from __future__ import annotations

import json
import time

import yaml
from fluxbench.datasets import catalog, roles
from psycopg.types.json import Json

from .db import connect, to_pgvector
from .embed import get_embedder
from .settings import Settings, get_settings

CONFIG_PATH = catalog.DATA_DIR.parent / "config" / "datasets.yaml"
DISTRACTORS_PATH = catalog.DATA_DIR / "distractors" / "distractors.json"


def _search_text(name: str, description: str, param_names: list[str]) -> str:
    # D18: bare tool name + description + parameter names (never the qualified id).
    return " ".join([name, description, " ".join(param_names)]).strip()


def build_catalog(core_tools: set[str] | None = None) -> tuple[list[dict], list[dict]]:
    """Return (servers, tools) as plain dicts, WITHOUT embeddings. Pure and
    deterministic, so it can be unit-tested without a DB or the model.
    `tools` carry a `search_text` field; the caller embeds those in order."""
    cfg = yaml.safe_load(CONFIG_PATH.read_text(encoding="utf-8"))
    core = core_tools if core_tools is not None else set(cfg.get("core_tools", []))
    rules = roles.load_rules()

    servers: dict[str, dict] = {}
    tools: list[dict] = []

    # Real tools: role_mask derived from name+server (roles.py); is_core from config.
    for t in catalog.load_real_tools():
        servers[t.server] = {"id": t.server, "source_url": t.source_url,
                             "license": t.license, "synthetic": False}
        tools.append({
            "name": t.id, "server_id": t.server, "description": t.description,
            "input_schema": t.input_schema, "param_names": t.param_names,
            "search_text": _search_text(t.name, t.description, t.param_names),
            "role_mask": roles.role_mask(t.name, t.server, rules),
            "synthetic": False, "is_core": t.id in core,
        })

    # Synthetic distractors: role_mask already assigned at generation time.
    doc = json.loads(DISTRACTORS_PATH.read_text(encoding="utf-8"))
    for s in doc.get("synthetic_servers", []):
        servers[s["id"]] = {"id": s["id"], "source_url": s["source_url"],
                            "license": s["license"], "synthetic": True}
    for d in doc["tools"]:
        tools.append({
            "name": d["qualified_name"], "server_id": d["server"],
            "description": d["description"], "input_schema": d["inputSchema"],
            "param_names": d["param_names"],
            "search_text": _search_text(d["name"], d["description"], d["param_names"]),
            "role_mask": d["role_mask"], "synthetic": True,
            "is_core": d["qualified_name"] in core,
        })

    return list(servers.values()), tools


_SERVER_SQL = """
INSERT INTO mcp_servers (id, source_url, license, synthetic)
VALUES (%(id)s, %(source_url)s, %(license)s, %(synthetic)s)
ON CONFLICT (id) DO UPDATE SET
  source_url = EXCLUDED.source_url, license = EXCLUDED.license, synthetic = EXCLUDED.synthetic
"""

_TOOL_SQL = """
INSERT INTO tools
  (name, server_id, description, input_schema, param_names, search_text,
   role_mask, synthetic, is_core, embedding)
VALUES
  (%(name)s, %(server_id)s, %(description)s, %(input_schema)s, %(param_names)s,
   %(search_text)s, %(role_mask)s, %(synthetic)s, %(is_core)s, %(embedding)s)
ON CONFLICT (name) DO UPDATE SET
  server_id = EXCLUDED.server_id, description = EXCLUDED.description,
  input_schema = EXCLUDED.input_schema, param_names = EXCLUDED.param_names,
  search_text = EXCLUDED.search_text, role_mask = EXCLUDED.role_mask,
  synthetic = EXCLUDED.synthetic, is_core = EXCLUDED.is_core, embedding = EXCLUDED.embedding
"""


def seed(settings: Settings | None = None) -> dict:
    settings = settings or get_settings()
    servers, tools = build_catalog()

    embedder = get_embedder()
    t0 = time.perf_counter()
    vectors = embedder.embed([t["search_text"] for t in tools])
    embed_s = time.perf_counter() - t0

    tool_params = [
        {**t, "input_schema": Json(t["input_schema"]), "embedding": to_pgvector(vec)}
        for t, vec in zip(tools, vectors, strict=True)
    ]

    with connect(settings) as conn, conn.cursor() as cur:
        cur.executemany(_SERVER_SQL, servers)
        cur.executemany(_TOOL_SQL, tool_params)
        conn.commit()

    n_real = sum(1 for t in tools if not t["synthetic"])
    n_syn = len(tools) - n_real
    n_core = sum(1 for t in tools if t["is_core"])
    return {"servers": len(servers), "tools": len(tools), "real": n_real,
            "synthetic": n_syn, "core": n_core, "embed_seconds": embed_s}


def main() -> int:
    res = seed()
    print(f"seeded {res['servers']} servers, {res['tools']} tools "
          f"(real={res['real']} synthetic={res['synthetic']} core={res['core']})")
    print(f"embedded {res['tools']} search_texts in {res['embed_seconds']:.2f}s")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
