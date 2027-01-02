"""Drive the D29 scored run (build only; dry-run by default).

    python -m scripts.d29_run                 # dry-run: plan + budget, no calls
    python -m scripts.d29_run --go            # real run (Ritwik, from Git Bash)
    python -m scripts.d29_run --go --no-dev   # confirmatory 24 only (dev line skipped)

Real calls are made only with --go, only when the confirmatory set is frozen and the
tree is committed, and only within FLUX_BENCH_MAX_REAL_REQUESTS. See fluxbench.d29.
"""
from __future__ import annotations

import argparse
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from fluxbench import budget, d29


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description="D29 scored-run runner (build only).")
    ap.add_argument("--go", action="store_true", help="execute the real run (the human gate)")
    ap.add_argument("--allow-dirty", action="store_true",
                    help="permit a dirty tree (NEVER for a published run; debugging only)")
    ap.add_argument("--no-dev", action="store_true",
                    help="skip the 6 dev tasks (run the 24 confirmatory only)")
    args = ap.parse_args(argv)

    try:
        res = d29.run(go=args.go, allow_dirty=args.allow_dirty, include_dev=not args.no_dev)
    except budget.BudgetError as e:
        print(f"REFUSED: {e}")
        return 2
    if res is None:
        return 0  # dry-run: plan already printed
    tag = "INCOMPLETE (invalid, not published)" if res.incomplete else "complete"
    print(f"\nd29 run {tag}: {len(res.rows)} rows, {res.requests} requests, "
          f"{res.infeasible} infeasible. {res.note}")
    print("NEXT: review, then  make d29-verdict FILE=<results.jsonl>")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
