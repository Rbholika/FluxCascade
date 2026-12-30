"""Retrieval ablation (M1 recall@5 + MRR, M5a latency, M10 unauthorized) — the
first measured numbers, retrieval-only, no LLM calls (STEP-08, D8/D20).

For every query and every available mode we call the running retrieval service
with the union of all roles (so every gold tool is visible) and score recall@5
and MRR, both strict and equivalence-aware (docs/07 §7.1: the two GitHub servers'
twins). A separate pass per single role measures M10 — tools returned that the
caller's role cannot see — which must be 0 because the RBAC predicate is inside
every CTE. Rows are written per docs/07 §7.4; a Markdown summary prints with N.

Provenance guard: a result's git_sha only means something if the tree that
produced it is committed, so by default the eval refuses to run on a dirty tree
(uncommitted changes). Pass --allow-dirty for a scratch run; it stamps every row
with "dirty": true and tags the filename, so a dirty run can never be mistaken
for a published, commit-pinned one.

Run (service must be up — make run-ret):  python -m fluxbench.retrieval_eval
"""
from __future__ import annotations

import argparse
import datetime as dt
import hashlib
import json
import subprocess

import httpx

from .datasets import catalog, equivalences, roles

RET_URL = "http://127.0.0.1:8090"
QUERIES_PATH = catalog.DATA_DIR / "queries.jsonl"
DISTRACTORS_PATH = catalog.DATA_DIR / "distractors" / "distractors.json"
RESULTS_DIR = catalog.DATA_DIR.parent / "results"
CONFIG_PATH = catalog.DATA_DIR.parent / "config" / "datasets.yaml"
MODES = ("fts_and", "fts_or", "bm25", "vector", "hybrid")
ALL_ROLES = (1 << 4) - 1  # bits 0..3
ROLE_BITS = (0, 1, 2, 3)


# ---- ground truth & helpers ------------------------------------------------

def load_queries() -> list[dict]:
    rows = []
    for line in QUERIES_PATH.read_text(encoding="utf-8").splitlines():
        if not line.strip() or json.loads(line).get("kind") == "meta":
            continue
        rows.append(json.loads(line))
    return rows


def tool_masks() -> dict[str, int]:
    """Ground-truth role_mask per tool id (same derivation as the seed), for M10."""
    rules = roles.load_rules()
    m = {t.id: roles.role_mask(t.name, t.server, rules) for t in catalog.load_real_tools()}
    doc = json.loads(DISTRACTORS_PATH.read_text(encoding="utf-8"))
    for d in doc["tools"]:
        m[d["qualified_name"]] = d["role_mask"]
    return m


def _pct(xs: list[float], p: float) -> float:
    if not xs:
        return 0.0
    s = sorted(xs)
    i = min(len(s) - 1, max(0, round((p / 100) * (len(s) - 1))))
    return s[i]


def _git_sha() -> str:
    try:
        r = subprocess.run(["git", "rev-parse", "--short", "HEAD"], capture_output=True,
                           text=True, timeout=10, check=False)
        return r.stdout.strip() or "unknown"
    except (OSError, subprocess.SubprocessError):
        return "unknown"


def _tree_dirty() -> bool:
    """True if the working tree has uncommitted changes (tracked files).

    We only care about tracked changes: scratch result files live in the
    git-ignored evals/results/ and must not make the tree look dirty, so plain
    `git status --porcelain` (which already hides ignored paths) is exactly right.
    """
    r = subprocess.run(["git", "status", "--porcelain"], capture_output=True,
                       text=True, timeout=10, check=False)
    return bool(r.stdout.strip())


def _config_hash() -> str:
    return "sha256-" + hashlib.sha256(CONFIG_PATH.read_bytes()).hexdigest()[:12]


def _rr(ranked: list[str], gold: list[str], equiv: bool) -> float:
    goldset = {equivalences.canonical(g) for g in gold} if equiv else set(gold)
    for i, name in enumerate(ranked, 1):
        key = equivalences.canonical(name) if equiv else name
        if key in goldset:
            return 1.0 / i
    return 0.0


# ---- service calls ---------------------------------------------------------

def call(client: httpx.Client, query: str, role_mask: int, mode: str, k: int = 10,
         depth: int = 50) -> httpx.Response:
    return client.post(f"{RET_URL}/v1/retrieve", json={
        "query": query, "role_mask": role_mask, "k": k, "mode": mode,
        "candidate_depth": depth})


def available_modes(client: httpx.Client) -> list[str]:
    modes = []
    for m in MODES:
        r = call(client, "ping", ALL_ROLES, m, k=1)
        if r.status_code == 400 and "bm25" in r.text:
            continue
        r.raise_for_status()
        modes.append(m)
    return modes


# ---- eval ------------------------------------------------------------------

def run(dirty: bool = False) -> dict:
    queries = load_queries()
    masks = tool_masks()
    sha, cfg_hash = _git_sha(), _config_hash()
    ts = dt.datetime.now(dt.UTC).isoformat()
    RESULTS_DIR.mkdir(exist_ok=True)
    # A clean run keeps the canonical filename and row schema; a dirty run is
    # tagged in both so it is never confused with a commit-pinned result.
    suffix = f"{sha}-dirty" if dirty else sha
    out_path = RESULTS_DIR / f"{ts[:10]}_retrieval-ablation_{suffix}.jsonl"

    summary: dict[str, dict] = {}
    rows: list[dict] = []
    with httpx.Client(timeout=60.0) as client:
        modes = available_modes(client)
        for mode in modes:
            r5s, r5e, mrrs, mrre = [], [], [], []
            lat = {"embed": [], "sql": [], "total": []}
            unauth_mode = 0
            errors = 0
            for q in queries:
                r = call(client, q["query"], ALL_ROLES, mode)
                if r.status_code != 200:
                    errors += 1
                    continue
                resp = r.json()
                names = [t["name"] for t in resp["tools"]]
                gold = q["gold_tools"]
                r5s.append(equivalences.recall_at_k(names, gold, 5, equivalence_aware=False))
                r5e.append(equivalences.recall_at_k(names, gold, 5, equivalence_aware=True))
                mrrs.append(_rr(names, gold, equiv=False))
                mrre.append(_rr(names, gold, equiv=True))
                for key, bucket in lat.items():
                    bucket.append(resp["timings_ms"][key])
                rows.append(_result_row(ts, sha, cfg_hash, q["id"], mode, resp, names, gold, 0, dirty))

            # M10: a pass per single role; count tools the role can't see.
            for bit in ROLE_BITS:
                rm = 1 << bit
                for q in queries:
                    r = call(client, q["query"], rm, mode)
                    if r.status_code != 200:
                        continue
                    for t in r.json()["tools"]:
                        if (masks[t["name"]] & rm) == 0:
                            unauth_mode += 1

            n = len(r5s)  # queries that returned 200 for this mode
            summary[mode] = {
                "N": n, "errors": errors,
                "recall@5": sum(r5s) / n if n else 0.0, "recall@5_equiv": sum(r5e) / n if n else 0.0,
                "MRR": sum(mrrs) / n if n else 0.0, "MRR_equiv": sum(mrre) / n if n else 0.0,
                "p50_total_ms": _pct(lat["total"], 50), "p95_total_ms": _pct(lat["total"], 95),
                "p50_sql_ms": _pct(lat["sql"], 50), "p95_sql_ms": _pct(lat["sql"], 95),
                "p50_embed_ms": _pct(lat["embed"], 50), "p95_embed_ms": _pct(lat["embed"], 95),
                "unauthorized_visible": unauth_mode,
            }

    out_path.write_text("\n".join(json.dumps(r) for r in rows) + "\n", encoding="utf-8")
    return {"summary": summary, "out_path": str(out_path), "n": len(queries)}


def _result_row(ts, sha, cfg_hash, item_id, mode, resp, names, gold, unauth, dirty=False) -> dict:
    row: dict = {
        "ts": ts, "git_sha": sha, "scenario": "retrieval-ablation", "config_hash": cfg_hash,
        "seed": 42, "upstream": "local", "synthetic": True, "item_id": item_id,
        "strategy": mode, "turns": 0, "input_tokens": 0, "output_tokens": 0,
        "cached_input_tokens": 0, "list_price_usd": 0.0,
        "latency_ms": {"p_turn": [], "retrieval": resp["timings_ms"]},
        "tools_sent": len(names), "unauthorized_visible": unauth,
        "recall_at_5": equivalences.recall_at_k(names, gold, 5, equivalence_aware=False),
        "recall_at_5_equiv": equivalences.recall_at_k(names, gold, 5, equivalence_aware=True),
        "reciprocal_rank": _rr(names, gold, equiv=False),
        "reciprocal_rank_equiv": _rr(names, gold, equiv=True),
        "success": True, "assertion_failures": [], "errors": [],
    }
    # Only stamp dirty runs; a clean run's rows stay byte-for-byte canonical.
    if dirty:
        row["dirty"] = True
    return row


def to_markdown(res: dict) -> str:
    n = res["n"]
    lines = [
        f"### Retrieval ablation (synthetic, N={n} queries)",
        "",
        "| mode | N | recall@5 | recall@5 (equiv) | MRR | MRR (equiv) | p50 total ms | p95 total ms | unauth | errors |",
        "|---|---|---|---|---|---|---|---|---|---|",
    ]
    for mode, s in res["summary"].items():
        lines.append(
            f"| {mode} | {s['N']} | {s['recall@5']:.3f} | {s['recall@5_equiv']:.3f} | {s['MRR']:.3f} | "
            f"{s['MRR_equiv']:.3f} | {s['p50_total_ms']:.2f} | {s['p95_total_ms']:.2f} | "
            f"{s['unauthorized_visible']} | {s['errors']} |")
    lines += ["", f"Results written to `{res['out_path']}`."]
    return "\n".join(lines)


def main() -> int:
    ap = argparse.ArgumentParser(description="Retrieval ablation eval")
    ap.add_argument("--allow-dirty", action="store_true",
                    help="run even with uncommitted changes; stamps rows + filename 'dirty'")
    args = ap.parse_args()

    dirty = _tree_dirty()
    if dirty and not args.allow_dirty:
        print("refusing to run: git working tree is dirty - a result's git_sha must "
              "name the exact committed code that produced it.\n"
              "Commit your changes, or pass --allow-dirty for a scratch run.")
        return 1
    res = run(dirty=dirty)
    print(to_markdown(res))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
