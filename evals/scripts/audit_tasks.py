"""D29 pre-freeze AUDIT (report-only): print findings and write review_audit.md.

Runs fluxbench.taskaudit over one or more candidate files (original + regen),
prints the report, and writes evals/tasks/candidates/review_audit.md. Report-only:
it changes no mocks, equivalences, tasks or the validator. Blind to selection — the
catalog is read directly from data/mcp_real/*.json, never from the gateway or any
per_task/full_catalog output.

Run:  python -m scripts.audit_tasks evals/tasks/candidates/<a>.jsonl [<b>.jsonl ...]
"""
from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from fluxbench import taskaudit

AUDIT_OUT = taskaudit.CATALOG_DIR.parent.parent / "tasks" / "candidates" / "review_audit.md"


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


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description="Pre-freeze task audit (report-only).")
    ap.add_argument("paths", nargs="+", metavar="CANDIDATES.jsonl",
                    help="one or more candidate files (e.g. original + regen), audited together")
    ap.add_argument("--out", default=str(AUDIT_OUT), help="where to write the audit markdown")
    args = ap.parse_args(argv)

    tasks: list[dict] = []
    for p in args.paths:
        path = Path(p)
        if not path.exists():
            print(f"ERROR: no such file: {path}")
            return 2
        tasks += load_tasks(path)
    if not tasks:
        print("ERROR: no tasks found in the given file(s); nothing to audit.")
        return 2

    _, report = taskaudit.run_audit(tasks)
    print(report)
    out = Path(args.out)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(report, encoding="utf-8")
    print(f"audit written: {out}  ({len(tasks)} task(s) from {len(args.paths)} file(s))")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
