"""The full candidate tool list a naive agent sends (STEP-15).

The gateway's `full_catalog` strategy passes the CLIENT's tool list straight
through (it is the baseline: no shrinking), while `per_task`/`per_turn` replace it
with retrieved tools. So for the baseline to be honest — and for the budget
feasibility check in STEP-16 (all 258 schemas ≈ 42k tokens, docs/07 §7.5) — the
agent must offer the whole catalog: 129 real tools + 129 distractors, by their
server-qualified ids. Only a subset of these is executable (tools/registry.py);
the rest are decoys the gateway must see through.
"""
from __future__ import annotations

import json
from functools import cache

from ..datasets import catalog as cat

_DISTRACTORS = cat.DATA_DIR / "distractors" / "distractors.json"


def _fn(name: str, description: str, schema: dict | None) -> dict:
    return {"type": "function", "function": {
        "name": name, "description": description or "",
        "parameters": schema or {"type": "object", "properties": {}}}}


@cache
def full_candidate_tools() -> tuple[dict, ...]:
    """Every catalog tool as an OpenAI function schema (real + distractors),
    cached so the big list is built once. Names are the server-qualified catalog
    ids, matching what the gateway's selection and the seeded DB use."""
    aliases = dict(cat.load_server_aliases())
    out = [_fn(cat.qualified_id(t.server, t.name, aliases), t.description, t.input_schema)
           for t in cat.load_real_tools()]
    doc = json.loads(_DISTRACTORS.read_text(encoding="utf-8"))
    out += [_fn(d["qualified_name"], d.get("description", ""), d.get("inputSchema"))
            for d in doc["tools"]]
    return tuple(out)
