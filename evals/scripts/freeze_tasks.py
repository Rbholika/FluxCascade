"""Freeze reviewed D29 tasks into the confirmatory set (build only).

Reads one OR MORE (candidates.jsonl, reviewed.csv) pairs — e.g. the original set
plus a regeneration set — and merges their tasks and decisions. The reviewed CSV
has its `decision` column filled: `keep`, `fix: <why>`, or `drop: <why>`. Copies
every `keep` task to evals/tasks/confirmatory/ and writes drops.jsonl with a
reason per non-kept task. REFUSES (non-zero exit) if any task lacks a decision, a
kept task fails its validation/oracle gate, or the kept set doesn't hit the
pinned D29 quota (24 tasks; 8/12/4 by difficulty; per-server). The frozen set is
then committed before any scored run.

Run:  python -m scripts.freeze_tasks <candidates>.jsonl <reviewed>.review.csv
      python -m scripts.freeze_tasks c1.jsonl r1.csv c2.jsonl r2.csv   # original + regen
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
    ap.add_argument("pairs", nargs="+", metavar="CANDIDATES REVIEWED_CSV",
                    help="one or more (candidates.jsonl reviewed.csv) pairs, merged before freezing")
    args = ap.parse_args(argv)

    if len(args.pairs) % 2 != 0:
        print(f"FREEZE REFUSED: expected (candidates reviewed_csv) pairs, got {len(args.pairs)} path(s)")
        return 1
    pairs = [(args.pairs[i], args.pairs[i + 1]) for i in range(0, len(args.pairs), 2)]

    tasks: list[dict] = []
    decisions: dict[str, str] = {}
    for cand, rev in pairs:
        tasks += load_tasks(Path(cand))
        decisions.update(read_decisions(Path(rev)))
    try:
        res = taskgen.freeze(tasks, decisions, catalog_ids=_catalog_ids(),
                             dev_tasks=taskgen.load_dev_tasks(), enforce_quota=True)
    except ValueError as e:
        print(f"FREEZE REFUSED: {e}")
        return 1
    print(f"froze {res['kept']} tasks from {len(pairs)} file(s) -> {res['out_dir']}  "
          f"({res['dropped']} dropped, see drops.jsonl)")
    print("kept:", ", ".join(res["kept_ids"]))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
