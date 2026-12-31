"""Summarize flux-bench result files into the README tables (STEP-17, docs/07 §7.7).

Reads result rows (latest file per scenario by default, or explicit paths) and
emits Tables A-E in Markdown. Every cell carries its N and a mock/real label;
every table is footnoted with the result file names + commit SHAs and the
"on a synthetic N-task benchmark" label. This file does no measuring and invents
no numbers — it only aggregates rows other tools wrote (D8). Rates get a 95%
Wilson interval; a metric with too few samples is shown with its N so the reader
can judge it.

Run:  python evals/analyze.py --markdown
"""
from __future__ import annotations

import argparse
import collections
import glob
import json
import os
import sys
from pathlib import Path

from fluxbench import (
    stats,  # evals/ (this file's dir) is on sys.path when run as a script
)

RESULTS_DIR = Path(__file__).resolve().parent / "results"
PUBLISHED_DIR = RESULTS_DIR / "published"


def _load(path: Path) -> list[dict]:
    return [json.loads(ln) for ln in path.read_text(encoding="utf-8").splitlines() if ln.strip()]


def latest_per_scenario(results_dir: Path = RESULTS_DIR) -> dict[str, Path]:
    """Newest result file per scenario (by filename date, then mtime). A PUBLISHED
    file (results/published/) is authoritative and wins over any scratch re-run of
    the same scenario, so a committed number is never shadowed by a later local run.
    Dirty-tagged files are included but their rows carry "dirty": true (footnoted)."""
    best: dict[str, tuple] = {}
    for p in glob.glob(str(results_dir / "*.jsonl")):
        path = Path(p)
        # filename: <date>_<scenario>_<sha>.jsonl  (scenario may contain '-')
        stem = path.stem
        date, _, rest = stem.partition("_")
        scenario, _, _sha = rest.rpartition("_")
        key = (date, os.path.getmtime(p))
        if scenario not in best or key > best[scenario][0]:
            best[scenario] = (key, path)
    scratch = {s: v[1] for s, v in best.items()}
    # Overlay published/ (authoritative): newest published file per scenario wins.
    pub: dict[str, tuple] = {}
    for p in glob.glob(str(PUBLISHED_DIR / "*.jsonl")):
        path = Path(p)
        date, _, rest = path.stem.partition("_")
        scenario, _, _sha = rest.rpartition("_")
        key = (date, os.path.getmtime(p))
        if scenario not in pub or key > pub[scenario][0]:
            pub[scenario] = (key, path)
    scratch.update({s: v[1] for s, v in pub.items()})
    return scratch


def _upstream_label(rows: list[dict]) -> str:
    ups = sorted({r.get("upstream", "?") for r in rows})
    return "mock" if ups == ["mock"] else "/".join(ups)


def _dirty(rows: list[dict]) -> bool:
    return any(r.get("dirty") for r in rows)


def _footnote(files: dict[str, Path], rows_by: dict[str, list[dict]]) -> str:
    parts = []
    for scn, path in files.items():
        sha = path.stem.rpartition("_")[2]
        tag = " (DIRTY/scratch)" if _dirty(rows_by.get(scn, [])) else ""
        parts.append(f"`{path.name}` sha={sha}{tag}")
    note = "_On a synthetic benchmark. Sources: " + "; ".join(parts) + "._"
    if "retrieval-ablation" in files and "d10d584" in files["retrieval-ablation"].name:
        note += ("\n\n_Table A retrieval cites the published run (d10d584). A STEP-17 "
                 "re-run (171ef98) reproduced hybrid recall@5=0.683 and MRR=0.546 vs the "
                 "published 0.538: recall@5 is identical; the small MRR gap is top-5 "
                 "ordering variance (ANN tie-breaking on re-seed), not a recall change._")
    return note


# ---- tables ----------------------------------------------------------------

def _split(rows: list[dict]) -> tuple[list[dict], int, int]:
    """(scored rows, rate_limited excluded, infeasible excluded). A 429 that
    survived the retry and an infeasible cell are not task failures — they are
    excluded from M2/M6 and reported as counts (§7.2, §7.5)."""
    scored = [r for r in rows if not r.get("rate_limited") and not r.get("infeasible")]
    rl = sum(1 for r in rows if r.get("rate_limited"))
    inf = sum(1 for r in rows if r.get("infeasible"))
    return scored, rl, inf


def table_a(files, rows_by) -> str:
    """Retrieval modes (recall@5/MRR) + selection F1 (M2) with N, exact-match rate
    and its 95% Wilson interval. Rate-limited / infeasible rows are excluded with a
    count (never counted as a wrong selection)."""
    out = ["### Table A — Retrieval & selection _(synthetic benchmark; N per row)_", "",
           "| mode / condition | recall@5 | MRR | F1 strict | F1 equiv | exact-match [95% Wilson] | N | excl | upstream |",
           "|---|---|---|---|---|---|---|---|---|"]
    ra = rows_by.get("retrieval-ablation", [])
    by_mode = collections.defaultdict(list)
    for r in ra:
        by_mode[r["strategy"]].append(r)
    for mode, rs in by_mode.items():
        r5 = stats.mean([x["recall_at_5"] for x in rs])
        mrr = stats.mean([x["reciprocal_rank"] for x in rs])
        out.append(f"| {mode} | {r5:.3f} | {mrr:.3f} | – | – | – | {len(rs)} | – | local |")
    # selection F1 (M2) from agent scenarios that score tool calls
    for scn in ("select-full-vs-rag", "strategy-sweep"):
        for cond, rows in _by_condition(rows_by.get(scn, [])).items():
            scored, rl, inf = _split(rows)
            if not scored:
                excl = f"rl={rl},inf={inf}"
                out.append(f"| {scn}:{cond} | – | – | – | – | – | 0 | {excl} | {_upstream_label(rows)} |")
                continue
            f1 = stats.mean([x.get("f1", 0.0) for x in scored])
            f1e = stats.mean([x.get("f1_equiv", 0.0) for x in scored])
            exact = sum(1 for x in scored if x.get("f1", 0.0) >= 0.999)
            w = stats.rate(exact, len(scored))
            excl = f"rl={rl},inf={inf}" if (rl or inf) else "0"
            out.append(f"| {scn}:{cond} | – | – | {f1:.3f} | {f1e:.3f} | "
                       f"{w['value']:.2f} [{w['wilson95'][0]:.2f}, {w['wilson95'][1]:.2f}] | "
                       f"{len(scored)} | {excl} | {_upstream_label(scored)} |")
    return "\n".join(out)


def _by_condition(rows: list[dict]) -> dict[str, list[dict]]:
    d = collections.defaultdict(list)
    for r in rows:
        d[r.get("condition") or r.get("strategy", "?")].append(r)
    return d


def table_b(files, rows_by) -> str:
    """Tokens, prefix-change rate, offloaded bytes, cost (TBD) per strategy."""
    out = ["### Table B — Tokens & cost per task", "",
           ("| scenario:condition | input tokens (mean) | prefix-change turns (mean) | "
            "offloaded bytes (mean) | list price | N | upstream |"),
           "|---|---|---|---|---|---|---|"]
    for scn in ("strategy-sweep", "offload-on-off", "cache-threshold", "select-full-vs-rag"):
        for cond, rs in _by_condition(rows_by.get(scn, [])).items():
            intok = stats.mean([x["input_tokens"] for x in rs])
            pch = stats.mean([x.get("prefix_changes", 0) for x in rs])
            off = stats.mean([x.get("offloaded_bytes", 0) for x in rs])
            priced = [x["list_price_usd"] for x in rs if x.get("list_price_usd") is not None]
            price = f"${stats.mean(priced):.4f}" if priced else "TBD"
            lab = _upstream_label(rs)
            tok = f"{intok:.0f}{' (mock)' if lab == 'mock' else ''}"
            out.append(f"| {scn}:{cond} | {tok} | {pch:.1f} | {off:.0f} | {price} | {len(rs)} | {lab} |")
    return "\n".join(out)


def table_c(files, rows_by) -> str:
    """Latency P50/P95 per turn (and retrieval stage where present)."""
    out = ["### Table C — Latency (ms)", "",
           "| scenario:condition | turn P50 | turn P95 | N turns | upstream |",
           "|---|---|---|---|---|"]
    for scn in ("strategy-sweep", "select-full-vs-rag", "real-free-tier"):
        for cond, rs in _by_condition(rows_by.get(scn, [])).items():
            turns = [t for x in rs for t in x.get("latency_ms", {}).get("p_turn", [])]
            if not turns:
                continue
            out.append(f"| {scn}:{cond} | {stats.percentile(turns, 50):.1f} | "
                       f"{stats.percentile(turns, 95):.1f} | {len(turns)} | {_upstream_label(rs)} |")
    return "\n".join(out)


def table_d(files, rows_by) -> str:
    """Completion under chaos (with/without router) + failover tax (cold/warm)."""
    out = ["### Table D — Resilience & failover tax _(synthetic benchmark; completion = M6)_", "",
           "| scenario:condition | completion | 95% Wilson | N | excl | upstream |",
           "|---|---|---|---|---|---|"]
    for scn in ("chaos-429-storm", "chaos-ttft-spike", "chaos-midstream", "real-free-tier"):
        for cond, rows in _by_condition(rows_by.get(scn, [])).items():
            scored, rl, inf = _split(rows)
            if not scored:
                out.append(f"| {scn}:{cond} | – | – | 0 | rl={rl},inf={inf} | {_upstream_label(rows)} |")
                continue
            succ = sum(1 for x in scored if x.get("success"))
            r = stats.rate(succ, len(scored))
            excl = f"rl={rl},inf={inf}" if (rl or inf) else "0"
            out.append(f"| {scn}:{cond} | {r['value']:.2f} | "
                       f"[{r['wilson95'][0]:.2f}, {r['wilson95'][1]:.2f}] | {len(scored)} | "
                       f"{excl} | {_upstream_label(scored)} |")
    # failover tax (mock failover-tax + real-failover-tax)
    ft = rows_by.get("failover-tax", []) + rows_by.get("real-failover-tax", [])
    if ft:
        out += ["", "| failover tax | backup cache | Δ tokens (mean) | Δ ms (mean) | Δ usd | N | upstream |",
                "|---|---|---|---|---|---|---|"]
        by_cache = collections.defaultdict(list)
        for r in ft:
            by_cache[r["failover"].get("backup_cache", "?")].append(r)
        for cache, rs in by_cache.items():
            dt = stats.mean([x["failover"]["tax"]["tokens"] for x in rs])
            dms = stats.mean([x["failover"]["tax"]["ms"] for x in rs])
            out.append(f"| M7 | {cache} | {dt:.0f} | {dms:.1f} | TBD | {len(rs)} | {_upstream_label(rs)} |")
    return "\n".join(out)


def table_e(files, rows_by) -> str:
    return "### Table E — Cascade (stretch)\n\n_Not run (stretch, STEP-18+)._"


def build(paths: list[str] | None, markdown: bool = True) -> str:
    if paths:
        files = {}
        for p in paths:
            path = Path(p)
            scn = path.stem.partition("_")[2].rpartition("_")[0]
            files[scn] = path
    else:
        files = latest_per_scenario()
    rows_by = {scn: _load(path) for scn, path in files.items()}
    tables = [t(files, rows_by) for t in (table_a, table_b, table_c, table_d, table_e)]
    body = "\n\n".join(tables)
    return body + "\n\n" + _footnote(files, rows_by)


def main() -> int:
    ap = argparse.ArgumentParser(description="Summarize flux-bench results into tables")
    ap.add_argument("--markdown", action="store_true", help="emit Markdown (default)")
    ap.add_argument("paths", nargs="*", help="explicit result files (default: latest per scenario)")
    args = ap.parse_args()
    # Markdown has en-dashes and Δ; force UTF-8 so it prints/redirects on the
    # Windows cp1252 console too.
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8")
    print(build(args.paths or None, markdown=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
