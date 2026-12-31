"""Run one task against the gateway and print a summary (STEP-15).

Example (services up — make up, make seed, make run-ret, make run-mock, and a
gateway started with the mock upstream + FLUX_ALLOW_OVERRIDES=1 + FLUX_API_KEYS):

  python -m fluxbench.agent.run_task --task evals/data/tasks/triage_5xx.json \
      --strategy per_task --upstream mock
"""
from __future__ import annotations

import argparse

from .client import GatewayClient
from .loop import ROLE_KEYS, TaskRun, load_task, run_task


def _summary(run: TaskRun) -> str:
    lat = run.latency_ms_per_turn
    p50 = sorted(lat)[len(lat) // 2] if lat else 0.0
    lines = [
        f"task={run.task_id} strategy={run.strategy} upstream={run.upstream}",
        f"  success={run.success}  turns={run.turns}",
        f"  tool calls made: {run.tool_calls_made}",
        (f"  F1 (strict)={run.f1:.3f}  F1 (equiv)={run.f1_equiv:.3f}  "
         f"P={run.precision:.3f} R={run.recall:.3f}"),
        (f"  tools_sent={run.tools_sent}  offloaded_bytes={run.offloaded_bytes}  "
         f"deref_hops={run.deref_hops}  prefix_changes={run.prefix_changes}"),
        (f"  tokens: in={run.input_tokens} out={run.output_tokens} "
         f"cached={run.cached_input_tokens}  (mock tokens if upstream=mock)"),
        f"  latency ms/turn p50={p50:.1f}  per_turn={[round(x, 1) for x in lat]}",
        f"  failover={run.failover_happened} to={run.failover_to}",
    ]
    if run.assertion_failures:
        lines.append(f"  ASSERTION FAILURES: {run.assertion_failures}")
    if run.errors:
        lines.append(f"  ERRORS: {run.errors}")
    return "\n".join(lines)


def main() -> int:
    ap = argparse.ArgumentParser(description="Run one reference-agent task")
    ap.add_argument("--task", required=True)
    ap.add_argument("--strategy", default="per_task",
                    choices=["full_catalog", "per_turn", "per_task", "core_plus_search"])
    ap.add_argument("--upstream", default="mock")
    ap.add_argument("--base-url", default="http://127.0.0.1:8080")
    ap.add_argument("--seed", type=int, default=42)
    args = ap.parse_args()

    task = load_task(args.task)
    key = ROLE_KEYS.get(task.role, ROLE_KEYS["sre"])
    with GatewayClient(args.base_url, key) as client:
        run = run_task(client, task, strategy=args.strategy, upstream=args.upstream, seed=args.seed)
    print(_summary(run))
    return 0 if run.success else 1


if __name__ == "__main__":
    raise SystemExit(main())
