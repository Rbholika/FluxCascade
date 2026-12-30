"""Human-check a seeded sample of the query set (STEP-06 Part C, D16).

LLM labels are not trusted blindly: --sample draws a fixed-seed sample of 30
rows into human_check_sample.csv for Richa to label; --score reads the filled
CSV, writes human_checked/human_agrees back to queries.jsonl, and reports the
agreement rate (with a 95% Wilson interval) to sit next to the metric.

Run:  python -m fluxbench.datasets.human_check --sample
      # fill the 'agrees' column (y/n) in evals/data/human_check_sample.csv
      python -m fluxbench.datasets.human_check --score
"""
from __future__ import annotations

import argparse
import csv
import json
import math
import random
from pathlib import Path

import yaml

from . import catalog, distractors

CONFIG_PATH = distractors.CONFIG_PATH
QUERIES_PATH = catalog.DATA_DIR / "queries.jsonl"
SAMPLE_PATH = catalog.DATA_DIR / "human_check_sample.csv"
FIELDS = ["id", "query", "gold_tools", "agrees", "note"]
TRUE = {"y", "yes", "true", "1", "agree"}
FALSE = {"n", "no", "false", "0", "disagree"}


def _cfg() -> dict:
    return yaml.safe_load(Path(CONFIG_PATH).read_text(encoding="utf-8"))


def _read_queries(path: Path) -> list[dict]:
    """Query rows only; the leading metadata line (kind="meta", no gold_tools) is
    provenance, not a query, and is skipped."""
    out = []
    for line in path.read_text(encoding="utf-8").splitlines():
        if not line.strip():
            continue
        d = json.loads(line)
        if d.get("kind") == "meta" or "gold_tools" not in d:
            continue
        out.append(d)
    return out


def wilson(k: int, n: int, z: float = 1.96) -> tuple[float, float]:
    """95% Wilson score interval for a proportion (docs/07 §7.1)."""
    if n == 0:
        return (0.0, 0.0)
    p = k / n
    denom = 1 + z * z / n
    center = (p + z * z / (2 * n)) / denom
    half = (z * math.sqrt(p * (1 - p) / n + z * z / (4 * n * n))) / denom
    return (max(0.0, center - half), min(1.0, center + half))


def sample(seed: int, size: int) -> int:
    rows = _read_queries(QUERIES_PATH)
    if not rows:
        print(f"no queries at {QUERIES_PATH}; run gen_queries first")
        return 1
    rng = random.Random(seed)
    picked = rng.sample(rows, min(size, len(rows)))
    picked.sort(key=lambda r: r["id"])
    with SAMPLE_PATH.open("w", newline="", encoding="utf-8") as f:
        w = csv.DictWriter(f, fieldnames=FIELDS)
        w.writeheader()
        for r in picked:
            w.writerow({"id": r["id"], "query": r["query"],
                        "gold_tools": "|".join(r["gold_tools"]), "agrees": "", "note": ""})
    print(f"wrote {len(picked)} rows to {SAMPLE_PATH} (fill the 'agrees' column with y/n)")
    return 0


def score() -> int:
    if not SAMPLE_PATH.exists():
        print(f"no {SAMPLE_PATH}; run --sample first")
        return 1
    labels: dict[str, bool] = {}
    with SAMPLE_PATH.open(newline="", encoding="utf-8") as f:
        for row in csv.DictReader(f):
            a = (row.get("agrees") or "").strip().lower()
            if a in TRUE:
                labels[row["id"]] = True
            elif a in FALSE:
                labels[row["id"]] = False
    if not labels:
        print("no labels found in the 'agrees' column; nothing to score")
        return 1
    agree = sum(1 for v in labels.values() if v)
    n = len(labels)
    lo, hi = wilson(agree, n)
    # Write results back into queries.jsonl, preserving the leading meta line.
    out_lines: list[str] = []
    for line in QUERIES_PATH.read_text(encoding="utf-8").splitlines():
        if not line.strip():
            continue
        d = json.loads(line)
        if d.get("id") in labels:
            d["human_checked"] = True
            d["human_agrees"] = labels[d["id"]]
        out_lines.append(json.dumps(d))
    QUERIES_PATH.write_text("\n".join(out_lines) + "\n", encoding="utf-8")
    rate = agree / n
    print(f"agreement: {agree}/{n} = {rate:.3f}  (95% Wilson [{lo:.3f}, {hi:.3f}])")
    print(f"wrote human_checked/human_agrees back to {QUERIES_PATH}")
    return 0


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description="Human-check the query set.")
    g = ap.add_mutually_exclusive_group(required=True)
    g.add_argument("--sample", action="store_true")
    g.add_argument("--score", action="store_true")
    args = ap.parse_args(argv)
    cfg = _cfg()
    if args.sample:
        return sample(int(cfg["seed"]), int(cfg["queries"]["human_check_sample"]))
    return score()


if __name__ == "__main__":
    raise SystemExit(main())
