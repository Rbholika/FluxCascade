"""Freeze reviewed D29 tasks into the confirmatory set (build only).

Reads a candidates file and the reviewed CSV (the review sheet with its
`decision` column filled: `keep`, `fix: <why>`, or `drop: <why>`). Copies every
`keep` task to evals/tasks/confirmatory/ and writes drops.jsonl with a reason per
non-kept task. REFUSES (non-zero exit) if any task lacks a decision or a kept
task fails its validation/oracle gate (taskgen.freeze enforces this). The frozen
set is then committed before any scored run.

Run:  python -m scripts.freeze_tasks <candidates>.jsonl <reviewed>.review.csv
"""
from __future__ import annotations

import argparse
import csv
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from fluxbench import taskgen
from scripts.validate_tasks import _catalog_ids, load_tasks


def read_decisions(csv_path: Path) -> dict[str, str]:
    with csv_path.open(encoding="utf-8", newline="") as fh:
        return {r["id"]: (r.get("decision") or "").strip() for r in csv.DictReader(fh)}


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description="Freeze reviewed tasks into the confirmatory set.")
    ap.add_argument("candidates")
    ap.add_argument("reviewed_csv")
    args = ap.parse_args(argv)

    tasks = load_tasks(Path(args.candidates))
    decisions = read_decisions(Path(args.reviewed_csv))
    try:
        res = taskgen.freeze(tasks, decisions, catalog_ids=_catalog_ids(),
                             dev_tasks=taskgen.load_dev_tasks())
    except ValueError as e:
        print(f"FREEZE REFUSED: {e}")
        return 1
    print(f"froze {res['kept']} tasks -> {res['out_dir']}  ({res['dropped']} dropped, see drops.jsonl)")
    print("kept:", ", ".join(res["kept_ids"]))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
