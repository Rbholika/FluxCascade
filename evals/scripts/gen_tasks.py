"""Generate D29 confirmatory candidate tasks with the eval LLM (build only).

Ritwik runs the generation; this script only plans (dry-run, default) or calls
(`--go`). It NEVER validates/freezes — that is `validate_tasks.py` / `freeze_tasks.py`
after human review. The generator is `gemini-3.8-flash` (the query generator, a
DIFFERENT model from the scored `gemini-3.5-flash-lite` — §7.2 bias guard / B3),
in <= 6 batched requests. The prompt shows ONLY the real, mock-backed catalog tool
schemas (the gold-eligible, oracle-executable set), the task JSON schema, a plain
description of the fixture world, and the 6 dev-task ids/intents as "do not
duplicate" — never any retrieval or tool-selection output (anti-bias, D29).

Synthetic only. Output: evals/tasks/candidates/<date>_<sha>.jsonl (gold set; not
scored, not frozen, until validated + reviewed).

Run:  python -m scripts.gen_tasks --dry-run     # plan, no call (default)
      python -m scripts.gen_tasks --go          # calls the LLM (budget + dirty-tree guarded)
"""
from __future__ import annotations

import argparse
import json
import os
import sys
from datetime import UTC, datetime
from pathlib import Path

# Run from the evals/ dir (python -m scripts.gen_tasks) so fluxbench imports.
sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from fluxbench import results, taskgen
from fluxbench.agent.catalog_tools import full_candidate_tools
from fluxbench.datasets.gen_queries import (
    PolicyError,
    RateLimited,
    call_gemini,
    load_api_key,
)
from fluxbench.tools import REGISTRY

DEFAULT_MODEL = "gemini-3.8-flash"
DEFAULT_BUDGET = 6  # <= 6 generation requests per run

FIXTURE_WORLD = """The mock world tasks run against. Write assertions against THIS state only.
- sqlite: table tickets(id,title,status,assignee,priority), 5 seeded rows; statuses open/in_progress/closed.
  read_query=SELECT; write_query=INSERT/UPDATE/DELETE; also create_table/list_tables/describe_table.
  Assert writes with sql_row_exists (a SELECT that returns >=1 row).
- postgres: READ-ONLY query over deployments(id,service,version,status,deployed_at), 5 seeded rows
  (services api/web/worker/billing; statuses success/failed/rolled_back).
- memory: a knowledge graph, initially EMPTY. create_entities then add_observations. Assert with
  entity_exists{name} and observation_contains{entity,text}. read_graph/search_nodes/open_nodes read it.
- fetch: fetch(url) has fixed pages for EXACTLY: https://status.example.com/incidents/INC-204,
  https://docs.example.com/runbooks/5xx, https://example.com/ . Any other URL errors.
- brave-search: fixed results for queries containing web:'opentelemetry collector config',
  'postgres connection pool sizing','kubernetes rollout restart'; local:'coffee near downtown',
  'hardware store near warehouse'.
- time: FIXED clock, now=2026-12-31T12:00:00Z. Known zones UTC, Europe/London, Europe/Berlin,
  America/New_York, America/Los_Angeles, Asia/Tokyo, Asia/Kolkata.
- grafana/github-official/git/filesystem/slack: existing DevIntel mocks (loki logs, prometheus, incidents,
  pull requests, repo files, commits, slack posts). Assert grafana incidents with incident_created,
  slack posts with message_posted."""

TASK_SCHEMA_DOC = """Each task is a JSON object with EXACTLY these keys:
  id (unique, snake_case, not one of the dev ids), synthetic=true, server (primary server),
  difficulty (easy|medium|hard), intent (short), user (the user's request), role
  (developer|sre|admin|analyst|all), max_turns=5,
  expected_tool_calls (list of mock tool ids; easy=1, medium=2, hard>=3 DISTINCT),
  final_state (list of assertions; kinds: tool_called{name}, answer_contains{text},
    incident_created{title_contains}, message_posted{channel,text_contains},
    entity_exists{name}, observation_contains{entity,text}, sql_row_exists{query}),
  mock_script {steps:[{tool,arguments(JSON string)}..., {text: final answer}]}.
The mock_script's tools MUST equal expected_tool_calls, and replaying it MUST satisfy final_state
(e.g. the final text must contain each answer_contains text). Use a DIFFERENT server for the
second tool where natural."""


def _catalog_ids() -> set[str]:
    return {t["function"]["name"] for t in full_candidate_tools()}


def _tool_catalog_block(catalog_ids: set[str]) -> str:
    """The gold-eligible tool schemas (mock-backed AND catalog ids), real verbatim."""
    eligible = taskgen.gold_eligible_ids(catalog_ids)
    lines = []
    for qid, spec in REGISTRY.items():
        if qid not in eligible:
            continue
        props = ",".join((spec.parameters.get("properties") or {}).keys())
        lines.append(f"- {qid} | {spec.description[:140]} | params: {props or '(none)'}")
    return "\n".join(lines)


def batches() -> list[list[tuple[str, str]]]:
    slots = taskgen.QUOTA_SLOTS
    n = taskgen.TASKS_PER_BATCH
    return [slots[i:i + n] for i in range(0, len(slots), n)]


def build_prompt(batch_slots: list[tuple[str, str]], dev_tasks: list[dict],
                 catalog_ids: set[str]) -> str:
    want = "\n".join(f"  {i+1}. server={s} difficulty={d}" for i, (s, d) in enumerate(batch_slots))
    dev = "\n".join(f"  - {t['id']}: {t.get('user','')}" for t in dev_tasks)
    return (
        "You write deterministic, synthetic evaluation tasks for a tool-selection benchmark.\n"
        f"Write EXACTLY {len(batch_slots)} tasks as a JSON array, one per slot:\n{want}\n\n"
        f"{TASK_SCHEMA_DOC}\n\n{FIXTURE_WORLD}\n\n"
        "ALLOWED TOOLS (use only these ids; they are the real tool schemas):\n"
        f"{_tool_catalog_block(catalog_ids)}\n\n"
        "DO NOT DUPLICATE or closely paraphrase these existing tasks:\n"
        f"{dev}\n\n"
        "Return ONLY the JSON array."
    )


def plan_text() -> str:
    bs = batches()
    out = [(f"DRY RUN: 24 tasks in {len(bs)} batches of {taskgen.TASKS_PER_BATCH} "
            f"-> planned LLM requests = {len(bs)}"), ""]
    out.append("per-server quota: " + ", ".join(f"{k}={v}" for k, v in taskgen.PRIMARY_QUOTA.items()))
    out.append("per-difficulty:   " + ", ".join(f"{k}={v}" for k, v in taskgen.DIFFICULTY_QUOTA.items())
               + f"  (>=2-tool share = {taskgen.DIFFICULTY_QUOTA['medium']+taskgen.DIFFICULTY_QUOTA['hard']}/24)")
    for i, b in enumerate(bs, 1):
        out.append(f"  batch {i}: " + ", ".join(f"{s}/{d}" for s, d in b))
    eligible = taskgen.gold_eligible_ids(_catalog_ids())
    out += ["", (f"mocked servers: {len(taskgen.mock_servers())}  mocked tools: {len(REGISTRY)}  "
                 f"gold-eligible (mock-backed and catalog): {len(eligible)}"),
            f"generator model: {DEFAULT_MODEL} (!= scored gemini-3.5-flash-lite; B3 bias guard)"]
    return "\n".join(out)


def _budget() -> int:
    env = os.environ.get("FLUX_BENCH_MAX_REAL_REQUESTS")
    return int(env) if env and env.strip() else DEFAULT_BUDGET


def generate(out: Path, model: str, dev_tasks: list[dict], budget: int) -> dict:
    import httpx
    tasks: list[dict] = []
    calls = 0
    catalog_ids = _catalog_ids()
    with httpx.Client() as client:
        for b in batches():
            if calls >= budget:  # runtime budget guard (every real request counts)
                raise RuntimeError(f"request budget {budget} reached before all batches")
            api_key = load_api_key("GEMINI_API_KEY")
            if not api_key:
                raise RuntimeError("GEMINI_API_KEY not visible; set it or add to .env")
            calls += 1
            try:
                resp = call_gemini(client, model, api_key, build_prompt(b, dev_tasks, catalog_ids))
                items = json.loads(resp["candidates"][0]["content"]["parts"][0]["text"])
            except RateLimited as e:
                raise RuntimeError(f"rate limited (retry-after {e.retry_after})") from e
            except PolicyError:
                raise
            for it in items if isinstance(items, list) else []:
                if isinstance(it, dict):
                    it.setdefault("synthetic", True)
                    tasks.append(it)
    meta = {"kind": "meta", "generator_model": model,
            "generated_at": datetime.now(UTC).strftime("%Y-%m-%d"),
            "git_sha": results.git_sha(), "synthetic": True, "count": len(tasks),
            "note": "D29 candidate tasks. Not validated/frozen. Bias guard: generator != scored model."}
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text("\n".join([json.dumps(meta)] + [json.dumps(t) for t in tasks]) + "\n", encoding="utf-8")
    return {"written": len(tasks), "calls": calls, "out": str(out)}


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description="Generate D29 candidate tasks (build only).")
    ap.add_argument("--go", action="store_true", help="call the LLM (default is dry-run)")
    ap.add_argument("--dry-run", action="store_true", help="plan only (the default; accepted for clarity)")
    ap.add_argument("--allow-dirty", action="store_true", help="permit a dirty tree (stamps the sha)")
    ap.add_argument("--model", default=DEFAULT_MODEL)
    args = ap.parse_args(argv)

    budget = _budget()
    if not args.go:
        print(plan_text())
        print(f"\nbudget (FLUX_BENCH_MAX_REAL_REQUESTS or default) = {budget} -> "
              f"{'OK' if len(batches()) <= budget else 'EXCEEDS BUDGET'}")
        print("\nRun via make (from the repo root):")
        print("  make gen-tasks                                              # this dry-run")
        print("  make gen-tasks ARGS=--go                                    # generate (budget + dirty-tree guarded)")
        print("  make validate-tasks FILE=evals/tasks/candidates/<f>.jsonl   # validate + oracle + review sheet")
        print("  make freeze-tasks FILE=<candidates>.jsonl REVIEW=<reviewed>.review.csv")
        return 0 if len(batches()) <= budget else 1

    if results.tree_dirty() and not args.allow_dirty:
        print("ABORT: dirty tree. Commit first, or pass --allow-dirty.")
        return 1
    if len(batches()) > budget:
        print(f"ABORT: planned {len(batches())} > budget {budget}")
        return 1
    sha = results.git_sha() + ("-dirty" if (results.tree_dirty() and args.allow_dirty) else "")
    out = taskgen.CANDIDATES_DIR / f"{datetime.now(UTC).strftime('%Y-%m-%d')}_{sha}.jsonl"
    res = generate(out, args.model, taskgen.load_dev_tasks(), budget)
    print(f"wrote {res['written']} candidate tasks in {res['calls']} LLM calls -> {res['out']}")
    print("NEXT: python -m scripts.validate_tasks <file>  (then human review, then freeze)")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
