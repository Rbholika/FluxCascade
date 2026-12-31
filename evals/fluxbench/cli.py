"""flux-bench CLI (STEP-16).

  python -m fluxbench.cli list
  python -m fluxbench.cli run all-mock [--allow-dirty]
  python -m fluxbench.cli run select-full-vs-rag --dry-run   # planned real requests vs budget
"""
from __future__ import annotations

import argparse

from . import budget, scenarios
from .runner import run_scenario


def main() -> int:
    ap = argparse.ArgumentParser(prog="fluxbench", description="FluxCascade benchmark harness")
    sub = ap.add_subparsers(dest="cmd", required=True)
    sub.add_parser("list", help="list scenarios")
    r = sub.add_parser("run", help="run a scenario (or all-mock)")
    r.add_argument("scenario")
    r.add_argument("--dry-run", action="store_true", help="show the plan/budget, run nothing")
    r.add_argument("--allow-dirty", action="store_true", help="run on a dirty tree (tags rows dirty)")
    r.add_argument("--go", action="store_true", help="actually execute a real-provider run (the human gate)")
    args = ap.parse_args()

    if args.cmd == "list":
        for name in scenarios.list_names():
            scn = scenarios.load(name)
            print(f"{name:20s} kind={scn.kind:12s} upstream={scn.upstream:5s} metrics={','.join(scn.metrics)}")
        return 0

    try:
        res = run_scenario(args.scenario, dry_run=args.dry_run,
                           allow_dirty=args.allow_dirty, go=args.go)
    except budget.BudgetError as e:
        print(f"BUDGET GUARD: {e}")
        return 2
    for sr in res:
        note = f"  ({sr.note})" if sr.note else ""
        print(f"wrote {sr.n_rows} rows -> {sr.out_path}{note}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
