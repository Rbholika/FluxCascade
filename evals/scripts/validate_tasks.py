"""Validate D29 candidate tasks and emit the human review sheet (build only).

Runs schema + semantic validation (taskgen.validate_task) and ORACLE REPLAY
(taskgen.oracle_replay) on every task in a candidates file, prints PASS/FAIL per
task with reasons, and writes a review sheet (Markdown + CSV) beside it. No LLM,
no gateway — offline and deterministic.

Run:  python -m scripts.validate_tasks evals/tasks/candidates/<date>_<sha>.jsonl
"""
from __future__ import annotations

import argparse
import csv
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from fluxbench import taskgen
from fluxbench.agent.catalog_tools import full_candidate_tools


def _catalog_ids() -> set[str]:
    return {t["function"]["name"] for t in full_candidate_tools()}


def load_tasks(path: Path) -> list[dict]:
    tasks = []
    for line in path.read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if not line:
            continue
        obj = json.loads(line)
        if obj.get("kind") == "meta":
            continue
        tasks.append(obj)
    return tasks


def prior_decisions(csv_path: Path) -> dict[str, str]:
    """Decisions already filled in an existing .review.csv, keyed by task id, so
    regenerating the sheet never wipes a reviewer's work. Missing file -> {}."""
    if not csv_path.exists():
        return {}
    with csv_path.open(encoding="utf-8", newline="") as fh:
        return {r["id"]: (r.get("decision") or "").strip()
                for r in csv.DictReader(fh) if r.get("id")}


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description="Validate candidate tasks + write the review sheet.")
    ap.add_argument("path")
    args = ap.parse_args(argv)
    path = Path(args.path)
    if not path.exists():
        print(f"ERROR: no such file: {path}")
        return 2
    tasks = load_tasks(path)
    if not tasks:
        # An empty or meta-only file means generation wrote nothing (e.g. a run
        # that stopped before any batch finished). "0/0 pass" would be a false OK,
        # so fail loudly and write no review sheet.
        print(f"ERROR: {path} has 0 tasks (empty or meta-only). "
              f"Nothing to validate — generate or --resume first; no review sheet written.")
        return 2
    catalog_ids = _catalog_ids()
    dev = taskgen.load_dev_tasks()

    csv_path = path.with_suffix(".review.csv")
    kept_decisions = prior_decisions(csv_path)
    rows = taskgen.review_rows(tasks, catalog_ids=catalog_ids, dev_tasks=dev,
                               prior_decisions=kept_decisions)
    def _passes(r: dict) -> bool:
        return r["validation"] == "PASS" and r["oracle"] == "PASS" and r["grounding"] == "PASS"

    n_ok = sum(1 for r in rows if _passes(r))
    for r in rows:
        tag = "OK  " if _passes(r) else "FAIL"
        print(f"[{tag}] {r['id']:<28} {r['server']}/{r['difficulty']}")
        if tag == "FAIL":
            if r["validation"] != "PASS":
                print(f"        {r['validation']}")
            if r["oracle"] != "PASS":
                print(f"        oracle {r['oracle']}")
            if r["grounding"] not in ("PASS", "SKIP (invalid schema)"):
                print(f"        grounding {r['grounding']}")

    # Warn-only flags (near-dup within the set, leaked tool names). These do NOT
    # fail validation — the reviewer decides whether to drop/edit (D29 amendment).
    warned = [r for r in rows if r["warnings"]]
    if warned:
        print(f"\nWARN-ONLY flags ({len(warned)}) — reviewer decides; these do NOT fail validation:")
        for r in warned:
            print(f"  {r['id']}: {r['warnings']}")

    n_kept = sum(1 for v in kept_decisions.values() if v)
    if n_kept:
        print(f"\ncarried over {n_kept} decision(s) already filled in {csv_path.name}")

    md = path.with_suffix(".review.md")
    md.write_text(taskgen.review_markdown(rows), encoding="utf-8")
    with csv_path.open("w", encoding="utf-8", newline="") as fh:
        w = csv.DictWriter(fh, fieldnames=list(rows[0].keys()) if rows else ["id", "decision"])
        w.writeheader()
        w.writerows(rows)
    print(f"\n{n_ok}/{len(rows)} tasks pass validation + oracle + grounding (E45).")
    print(f"review sheet: {md}  and  {csv_path}  (fill the decision column, then freeze)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
