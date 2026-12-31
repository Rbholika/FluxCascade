"""Human-check a seeded sample of the query set (STEP-06 Part C, D16).

LLM labels are not trusted blindly: --sample draws a fixed-seed sample of 30
rows into human_check_sample.csv for Ritwik to label; --score reads the filled
CSV, writes human_checked/human_agrees back to queries.jsonl, and reports the
agreement rate (with a 95% Wilson interval) to sit next to the metric.

Run:  python -m fluxbench.datasets.human_check --sample
      # optional richer sheet (gold_descriptions + look_alikes), labels preserved:
      python -m fluxbench.datasets.human_check --review
      # fill the 'agrees' column (y/n) in human_check_sample.csv (or the review file)
      python -m fluxbench.datasets.human_check --score
      python -m fluxbench.datasets.human_check --score --from data/human_check_review.csv
"""
from __future__ import annotations

import argparse
import csv
import difflib
import json
import math
import random
from pathlib import Path

import yaml

from . import catalog, distractors

CONFIG_PATH = distractors.CONFIG_PATH
QUERIES_PATH = catalog.DATA_DIR / "queries.jsonl"
SAMPLE_PATH = catalog.DATA_DIR / "human_check_sample.csv"
REVIEW_PATH = catalog.DATA_DIR / "human_check_review.csv"
FIELDS = ["id", "query", "gold_tools", "agrees", "note"]
# Review sheet: context columns first, Ritwik's agrees/note kept last.
REVIEW_FIELDS = ["id", "query", "gold_tools", "gold_descriptions", "look_alikes", "agrees", "note"]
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


def _oneline(text: str, n: int = 110) -> str:
    """Collapse to a single line and cap length (CSV-friendly)."""
    s = " ".join((text or "").split())
    return s if len(s) <= n else s[: n - 1] + "…"


def _similar(a: str, b: str) -> float:
    return difflib.SequenceMatcher(None, a, b).ratio()


def _look_alikes(gold_ids: list[str], by_id: dict, k: int = 3) -> list:
    """The k real tools most similar (by name+description text) to any gold tool,
    excluding the gold tools themselves. These are the confusables a labeller
    should rule out — the GitHub twin shows up here on purpose."""
    gold_texts = [f"{by_id[g].name} {by_id[g].description}" for g in gold_ids if g in by_id]
    if not gold_texts:
        return []
    scored = []
    for t in by_id.values():
        if t.id in gold_ids:
            continue
        text = f"{t.name} {t.description}"
        scored.append((max(_similar(text, gt) for gt in gold_texts), t))
    scored.sort(key=lambda x: (-x[0], x[1].id))
    return [t for _, t in scored[:k]]


def review() -> int:
    """Build a read-only review sheet from the CURRENT sample (keeps its rows and
    any agrees/note), adding gold_descriptions and look_alikes. Does not touch
    human_check_sample.csv — --score still reads that (or pass --from this file)."""
    if not SAMPLE_PATH.exists():
        print(f"no {SAMPLE_PATH}; run --sample first")
        return 1
    by_id = {t.id: t for t in catalog.load_real_tools()}
    with SAMPLE_PATH.open(newline="", encoding="utf-8") as f:
        rows = list(csv.DictReader(f))
    with REVIEW_PATH.open("w", newline="", encoding="utf-8") as f:
        w = csv.DictWriter(f, fieldnames=REVIEW_FIELDS)
        w.writeheader()
        for r in rows:
            gold_ids = [g for g in (r.get("gold_tools") or "").split("|") if g]
            gold_desc = " || ".join(
                f"{g}: {_oneline(by_id[g].description, 300)}" if g in by_id else f"{g}: <not found>"
                for g in gold_ids
            )
            alikes = " || ".join(f"{t.id}: {_oneline(t.description)}" for t in _look_alikes(gold_ids, by_id))
            w.writerow({"id": r.get("id", ""), "query": r.get("query", ""),
                        "gold_tools": r.get("gold_tools", ""), "gold_descriptions": gold_desc,
                        "look_alikes": alikes, "agrees": r.get("agrees", ""), "note": r.get("note", "")})
    print(f"wrote {len(rows)} rows to {REVIEW_PATH} (review context added; sample + labels untouched)")
    return 0


def score(src: Path = SAMPLE_PATH) -> int:
    if not src.exists():
        print(f"no {src}; run --sample first")
        return 1
    labels: dict[str, bool] = {}
    with src.open(newline="", encoding="utf-8") as f:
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
    g.add_argument("--sample", action="store_true", help="draw the seeded sample CSV")
    g.add_argument("--review", action="store_true",
                   help="build human_check_review.csv (context cols) from the sample; labels untouched")
    g.add_argument("--score", action="store_true", help="read labels back and report agreement")
    ap.add_argument("--from", dest="src", default=None,
                    help="with --score: CSV to read labels from (default human_check_sample.csv; "
                         "pass human_check_review.csv to score the review file directly)")
    args = ap.parse_args(argv)
    cfg = _cfg()
    if args.sample:
        return sample(int(cfg["seed"]), int(cfg["queries"]["human_check_sample"]))
    if args.review:
        return review()
    return score(Path(args.src) if args.src else SAMPLE_PATH)


if __name__ == "__main__":
    raise SystemExit(main())
