"""Deterministic near-duplicate distractor generator (STEP-06 Part B, D16/D17).

Random distractors are too easy; real catalogs fail on look-alike tools. So each
distractor imitates a real tool: same verb on a different object, a similar name
on a different (synthetic) server, overlapping params, and a plausible-but-wrong
description. Everything is seeded, so the catalog is reproducible (config_hash).

Run:  python -m fluxbench.datasets.distractors            # generate + write + summary
      python -m fluxbench.datasets.distractors --stats    # + per-domain breakdown
"""
from __future__ import annotations

import argparse
import copy
import json
import math
import random
from dataclasses import dataclass
from pathlib import Path

import yaml

from . import catalog, roles

CONFIG_PATH = catalog.DATA_DIR.parent / "config" / "datasets.yaml"
OUT_PATH = catalog.DATA_DIR / "distractors" / "distractors.json"

# Real server id -> coarse domain, and a pool of synthetic vendor servers per
# domain. Distractors live on these synthetic servers (synthetic: true).
SERVER_DOMAIN = {
    "github-official": "code", "github-archived": "code", "git": "code",
    "filesystem": "fs", "slack": "chat", "postgres": "db", "sqlite": "db",
    "grafana": "obs", "brave-search": "search", "fetch": "web",
    "memory": "memory", "time": "time",
}
VENDORS = {
    "code": ["codevault", "gitforge", "repohub", "sourcebin"],
    "fs": ["filesys-pro", "diskmate", "fsbridge"],
    "chat": ["chatwire", "teamtalk", "msghub"],
    "db": ["sqlbox", "datastore", "querydesk"],
    "obs": ["metricly", "observa", "dashworks"],
    "search": ["findit", "searchly", "webquery"],
    "web": ["webget", "pagefetch", "urlgrab"],
    "memory": ["recall", "brainstore", "kgraph"],
    "time": ["chronos", "clockwork"],
}
VERB_SYN = {
    "get": ["fetch", "retrieve", "lookup", "load"], "list": ["enumerate", "show", "index"],
    "create": ["new", "make", "register", "provision"], "update": ["modify", "patch", "revise"],
    "delete": ["remove", "purge"], "search": ["find", "query", "scan"],
    "read": ["load", "open"], "write": ["save", "store"], "merge": ["combine", "integrate"],
    "push": ["upload", "send"], "fork": ["clone", "copy"], "add": ["attach", "append"],
    "post": ["send", "publish"], "convert": ["translate", "shift"], "describe": ["inspect", "detail"],
}
NOUN_SYN = {
    "file": ["document", "blob", "object", "artifact"], "files": ["documents", "blobs"],
    "repository": ["project", "codebase"], "repositories": ["projects"], "repo": ["project"],
    "issue": ["ticket", "task", "bug"], "issues": ["tickets", "tasks"],
    "branch": ["ref", "line"], "commit": ["revision", "change"], "commits": ["revisions"],
    "channel": ["room", "space"], "channels": ["rooms"], "user": ["member", "account"],
    "users": ["members", "accounts"], "profile": ["account"], "dashboard": ["board", "view"],
    "dashboards": ["boards"], "datasource": ["source", "connector"], "datasources": ["sources"],
    "incident": ["alert", "event", "case"], "incidents": ["alerts", "events"],
    "table": ["relation", "dataset"], "tables": ["relations"], "message": ["post", "note"],
    "query": ["statement", "request"], "contents": ["content", "data"], "directory": ["folder"],
    "label": ["tag", "key"], "labels": ["tags"], "silence": ["mute"], "silences": ["mutes"],
    "tree": ["hierarchy"], "metric": ["measure"], "reaction": ["emoji"], "comment": ["note"],
}
EXTRA_PARAMS = [
    ("verbose", {"type": "boolean", "description": "Return a more detailed response."}),
    ("limit", {"type": "integer", "description": "Maximum number of results to return."}),
    ("dry_run", {"type": "boolean", "description": "Validate the request without applying it."}),
    ("timeout_ms", {"type": "integer", "description": "Request timeout in milliseconds."}),
]


@dataclass
class Config:
    seed: int
    target_total: int
    synthetic_fraction_max: float


def load_config(path: Path | str = CONFIG_PATH) -> Config:
    d = yaml.safe_load(Path(path).read_text(encoding="utf-8"))
    return Config(
        seed=int(d["seed"]),
        target_total=int(d["catalog"]["target_total"]),
        synthetic_fraction_max=float(d["catalog"]["synthetic_fraction_max"]),
    )


def distractor_count(n_real: int, cfg: Config) -> int:
    f = cfg.synthetic_fraction_max
    by_fraction = math.floor(n_real * f / (1 - f)) if f < 1 else 10**9
    return max(0, min(cfg.target_total - n_real, by_fraction))


def _swap_token(tok: str, table: dict[str, list[str]], rng: random.Random) -> str:
    opts = table.get(tok.lower())
    return rng.choice(opts) if opts else tok


def _mutate_name(name: str, rng: random.Random) -> str:
    toks = name.split("_")
    out = list(toks)
    changed = False
    for i, tok in enumerate(toks):
        if i == 0 and tok.lower() in VERB_SYN and rng.random() < 0.6:
            out[i] = _swap_token(tok, VERB_SYN, rng)
            changed = changed or out[i] != tok
        elif tok.lower() in NOUN_SYN and rng.random() < 0.6:
            out[i] = _swap_token(tok, NOUN_SYN, rng)
            changed = changed or out[i] != tok
    # ~40% of the time keep the bare name identical: a pure cross-server
    # confusable (same name, different synthetic server). Otherwise ensure at
    # least one token actually changed so the name really is a near-duplicate.
    if not changed and rng.random() < 0.6:
        for i, tok in enumerate(toks):
            syn = VERB_SYN if (i == 0 and tok.lower() in VERB_SYN) else NOUN_SYN
            if tok.lower() in syn:
                out[i] = _swap_token(tok, syn, rng)
                if out[i] != tok:
                    break
    return "_".join(out)


def _mutate_description(desc: str, rng: random.Random, vendor: str) -> str:
    # Keep the first sentence, swap nouns, and attribute it to the fake vendor,
    # so the text is plausible but not the real tool's.
    first = desc.split(". ")[0].strip()
    words = [_swap_token(w, NOUN_SYN, rng) if w.lower() in NOUN_SYN else w for w in first.split(" ")]
    base = " ".join(words).rstrip(".")
    return f"{base}. Provided by the {vendor} service."


def _mutate_schema(schema: dict, rng: random.Random) -> dict:
    s = copy.deepcopy(schema) if schema else {"type": "object", "properties": {}}
    s.setdefault("type", "object")
    props: dict = dict(s.get("properties") or {})
    req = list(s.get("required") or [])
    keys = list(props.keys())
    # Rename one property to a noun synonym (overlapping-but-shifted params).
    if keys and rng.random() < 0.5:
        k = rng.choice(keys)
        nk = _swap_token(k, NOUN_SYN, rng)
        if nk != k and nk not in props:
            props[nk] = props.pop(k)
            req = [nk if r == k else r for r in req]
    # Add a plausible extra param.
    if rng.random() < 0.5:
        name, spec = rng.choice(EXTRA_PARAMS)
        props.setdefault(name, spec)
    s["properties"] = props
    if req:
        s["required"] = [r for r in req if r in props]
    return s


def generate(cfg: Config, rules: roles.RoleRules, reals: list[catalog.Tool]) -> dict:
    rng = random.Random(cfg.seed)
    n = distractor_count(len(reals), cfg)
    seen_ids: set[str] = set()
    vendor_rotation: dict[str, int] = {}
    tools: list[dict] = []
    servers: dict[str, str] = {}  # vendor id -> domain

    for i in range(n):
        base = reals[i % len(reals)]
        domain = SERVER_DOMAIN.get(base.server, "web")
        pool = VENDORS[domain]
        # rotate vendors deterministically for spread, then rng for the rest
        vi = vendor_rotation.get(domain, 0)
        vendor = pool[vi % len(pool)]
        vendor_rotation[domain] = vi + 1
        servers[vendor] = domain

        name = _mutate_name(base.name, rng)
        qid = catalog.qualified_id(vendor, name)
        bump = 0
        while qid in seen_ids:
            bump += 1
            name = f"{_mutate_name(base.name, rng)}_{bump}"
            qid = catalog.qualified_id(vendor, name)
        seen_ids.add(qid)

        schema = _mutate_schema(base.input_schema, rng)
        pnames = catalog.param_names(schema)
        mask = roles.role_mask(name, vendor, rules)
        tools.append({
            "name": name,
            "server": vendor,
            "qualified_name": qid,
            "description": _mutate_description(base.description, rng, vendor),
            "inputSchema": schema,
            "param_names": pnames,
            "role_mask": mask,
            "synthetic": True,
            "imitates": base.id,
            "imitates_server": base.server,
        })

    return {
        "synthetic": True,
        "seed": cfg.seed,
        "generated_from": "evals/config/datasets.yaml",
        "real_tool_count": len(reals),
        "distractor_count": len(tools),
        "catalog_total": len(reals) + len(tools),
        "synthetic_fraction": round(len(tools) / (len(reals) + len(tools)), 4),
        "synthetic_servers": [
            {"id": vid, "domain": dom, "source_url": "synthetic", "license": "synthetic", "synthetic": True}
            for vid, dom in sorted(servers.items())
        ],
        "tools": tools,
    }


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description="Generate synthetic distractor tools.")
    ap.add_argument("--config", default=str(CONFIG_PATH))
    ap.add_argument("--out", default=str(OUT_PATH))
    ap.add_argument("--stats", action="store_true", help="print a per-domain breakdown")
    ap.add_argument("--no-write", action="store_true")
    args = ap.parse_args(argv)

    cfg = load_config(args.config)
    rules = roles.load_rules()
    reals = catalog.load_real_tools()
    doc = generate(cfg, rules, reals)

    if not args.no_write:
        out = Path(args.out)
        out.parent.mkdir(parents=True, exist_ok=True)
        out.write_text(json.dumps(doc, indent=2) + "\n", encoding="utf-8")

    print(f"real={doc['real_tool_count']} distractors={doc['distractor_count']} "
          f"catalog={doc['catalog_total']} synthetic_fraction={doc['synthetic_fraction']}")
    print(f"synthetic_servers={len(doc['synthetic_servers'])} seed={doc['seed']}")
    if args.stats:
        by_domain: dict[str, int] = {}
        for t in doc["tools"]:
            dom = SERVER_DOMAIN.get(t["imitates_server"], "web")
            by_domain[dom] = by_domain.get(dom, 0) + 1
        for dom in sorted(by_domain):
            print(f"  {dom:8s} {by_domain[dom]}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
