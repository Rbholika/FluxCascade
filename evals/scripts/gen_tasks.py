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

Transient failures (5xx, 429, transport) are retried up to 3 attempts per batch
(backoff 15s/45s, Retry-After wins); every attempt counts against the runtime
budget and the budget is never exceeded. Each finished batch is appended to the
candidates file immediately with a sidecar .progress.json, so a crash loses
nothing and --resume continues where it stopped.

Run:  python -m scripts.gen_tasks --dry-run          # plan, no call (default)
      python -m scripts.gen_tasks --go               # calls the LLM (budget + dirty-tree guarded)
      python -m scripts.gen_tasks --resume <file>    # continue an interrupted run
"""
from __future__ import annotations

import argparse
import hashlib
import json
import os
import subprocess
import sys
import time
from datetime import UTC, datetime
from pathlib import Path

import httpx

# Run from the evals/ dir (python -m scripts.gen_tasks) so fluxbench imports.
sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

from fluxbench import results, taskgen
from fluxbench.agent.catalog_tools import full_candidate_tools
from fluxbench.datasets.gen_queries import (
    PolicyError,
    RateLimited,
    call_gemini,
    load_api_key,
    provider_error_summary,
)
from fluxbench.tools import REGISTRY

DEFAULT_MODEL = "gemini-3.8-flash"
DEFAULT_BUDGET = 6          # planned requests with no retries (6 batches)
MAX_ATTEMPTS = 3            # per batch: 1 try + up to 2 retries on a transient error
BACKOFFS = (15.0, 45.0)     # seconds to wait after attempt 1, then attempt 2 (Retry-After wins)
GEN_TIMEOUT = 180.0         # read timeout: long prompts time out at 60s under provider load
# A partial candidates file (and its .progress.json) is written INTO this path and
# is untracked, so it would trip the dirty-tree guard and make --resume impossible.
# We ignore only this path for the gen_tasks dirty check; the progress file's
# git_sha still pins a resume to the same code. Nothing else is exempt.
CANDIDATES_REL = "evals/tasks/candidates/"


def _dirty_outside_candidates() -> bool:
    """True if the tree has uncommitted changes in any tracked path OTHER than
    evals/tasks/candidates/ (git status --porcelain already hides ignored paths).

    --untracked-files=all is REQUIRED: plain --porcelain COLLAPSES a fully-untracked
    directory to one entry (`?? evals/tasks/`), which does NOT start with the
    candidates prefix, so the partial-run output would wrongly flag the tree and
    block --resume (E42). -uall lists each untracked file individually instead."""
    r = subprocess.run(["git", "status", "--porcelain", "--untracked-files=all"],
                       capture_output=True, text=True, timeout=10, check=False)
    for line in r.stdout.splitlines():
        if not line.strip():
            continue
        path = line[3:]                                   # strip the XY status + space
        if " -> " in path:                                # rename: judge the destination
            path = path.split(" -> ", 1)[1]
        path = path.strip().strip('"')
        if not path.startswith(CANDIDATES_REL):
            return True
    return False


class BudgetExhausted(RuntimeError):
    """The runtime request budget was hit (possibly mid-retry). Stop cleanly."""


class BatchFailed(RuntimeError):
    """A batch could not be completed (transient retries used up, or fail-fast)."""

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


def _quota_fingerprint() -> str:
    raw = json.dumps({"slots": taskgen.QUOTA_SLOTS, "per_server": taskgen.PRIMARY_QUOTA,
                      "per_difficulty": taskgen.DIFFICULTY_QUOTA}, sort_keys=True)
    return hashlib.sha256(raw.encode("utf-8")).hexdigest()[:12]


def _retry_after(resp: httpx.Response) -> float | None:
    val = resp.headers.get("retry-after")
    try:
        return float(val) if val is not None else None
    except ValueError:
        return None


def _progress_path(out: Path) -> Path:
    return out.with_name(out.stem + ".progress.json")


def _write_progress(path: Path, *, sha: str, model: str, fp: str,
                    completed: set[int], attempts: dict[str, int], calls: int) -> None:
    path.write_text(json.dumps({
        "git_sha": sha, "model": model, "quota_fingerprint": fp,
        "completed_batches": sorted(completed), "attempts": attempts, "calls": calls,
    }, indent=2) + "\n", encoding="utf-8")


def _call_with_retries(client: httpx.Client, model: str, api_key: str, prompt: str,
                       *, spend, sleep) -> dict:
    """Call Gemini for one batch, retrying ONLY transient failures (5xx, 429,
    ReadTimeout/transport) up to MAX_ATTEMPTS. Every attempt calls spend() first,
    so it counts against the runtime budget and can raise BudgetExhausted mid-retry.
    A non-429 4xx / auth error fails fast (BatchFailed, no retry). The read timeout
    is raised to GEN_TIMEOUT (180s) because long prompts time out at 60s under
    provider load; a timed-out attempt may still count against the provider's daily
    quota, and always counts against our runtime budget."""
    last = ""
    for attempt in range(1, MAX_ATTEMPTS + 1):
        spend()  # counts this attempt; raises BudgetExhausted if the cap is hit
        wait: float | None = None
        try:
            return call_gemini(client, model, api_key, prompt, timeout=GEN_TIMEOUT)
        except PolicyError as e:
            raise BatchFailed(f"auth/policy error (4xx, no retry): {e}") from e
        except RateLimited as e:
            last, wait = e.message, e.retry_after
        except httpx.HTTPStatusError as e:
            code = e.response.status_code
            if not (500 <= code < 600):
                raise BatchFailed(f"non-429 4xx, no retry: {provider_error_summary(e.response)}") from e
            last, wait = provider_error_summary(e.response), _retry_after(e.response)
        except httpx.TransportError as e:
            last = f"transport error {type(e).__name__}"
        # Surface the provider's own status + message (never headers or the key) so
        # overload (retry) is distinguishable from a real request problem.
        print(f"    transient [{attempt}/{MAX_ATTEMPTS}]: {last}", file=sys.stderr)
        if attempt >= MAX_ATTEMPTS:
            raise BatchFailed(f"failed after {MAX_ATTEMPTS} attempts (last: {last})")
        sleep(wait if wait is not None else BACKOFFS[min(attempt - 1, len(BACKOFFS) - 1)])
    raise BatchFailed("unreachable")  # pragma: no cover


def generate(out: Path, model: str, dev_tasks: list[dict], budget: int, *,
             client: httpx.Client | None = None, sleep=time.sleep,
             api_key: str | None = None, resume: bool = False) -> dict:
    """Generate tasks batch-by-batch, persisting each finished batch to `out`
    immediately and recording progress in a sidecar, so a crash loses nothing and
    --resume can continue. Transient errors are retried (bounded); the runtime
    budget counts every attempt and is never exceeded."""
    catalog_ids = _catalog_ids()
    bs = batches()
    prog_path = _progress_path(out)
    sha, fp = results.git_sha(), _quota_fingerprint()
    completed: set[int] = set()
    attempts: dict[str, int] = {}
    calls0 = 0

    out.parent.mkdir(parents=True, exist_ok=True)
    if resume:
        if not prog_path.exists():
            raise BatchFailed(f"--resume: no progress file at {prog_path}")
        prog = json.loads(prog_path.read_text(encoding="utf-8"))
        if (prog.get("git_sha"), prog.get("model"), prog.get("quota_fingerprint")) != (sha, model, fp):
            raise BatchFailed("--resume refused: git_sha/model/quota differ from the progress file; "
                              "the plan changed — start a fresh run instead of resuming")
        completed = set(prog.get("completed_batches", []))
        attempts = dict(prog.get("attempts", {}))
        calls0 = int(prog.get("calls", 0))
    else:
        meta = {"kind": "meta", "generator_model": model,
                "generated_at": datetime.now(UTC).strftime("%Y-%m-%d"),
                "git_sha": sha, "quota_fingerprint": fp, "synthetic": True,
                "note": "D29 candidate tasks. Not validated/frozen. Bias guard: generator != scored model."}
        out.write_text(json.dumps(meta) + "\n", encoding="utf-8")
        _write_progress(prog_path, sha=sha, model=model, fp=fp,
                        completed=completed, attempts=attempts, calls=calls0)

    api_key = api_key or load_api_key("GEMINI_API_KEY")
    if not api_key:
        raise BatchFailed("GEMINI_API_KEY not visible; set it or add it to .env, then retry")

    state = {"calls": calls0}

    def spend() -> None:
        if state["calls"] >= budget:
            raise BudgetExhausted(
                f"runtime budget {budget} (FLUX_BENCH_MAX_REAL_REQUESTS) reached — stopping cleanly")
        state["calls"] += 1

    own = client is None
    client = client or httpx.Client()
    written = 0
    try:
        try:
            for idx, b in enumerate(bs):
                if idx in completed:
                    continue
                before = state["calls"]
                resp = _call_with_retries(client, model, api_key,
                                          build_prompt(b, dev_tasks, catalog_ids), spend=spend, sleep=sleep)
                items = json.loads(resp["candidates"][0]["content"]["parts"][0]["text"])
                batch_tasks = [{**it, "synthetic": it.get("synthetic", True)}
                               for it in (items if isinstance(items, list) else []) if isinstance(it, dict)]
                with out.open("a", encoding="utf-8") as fh:  # append as soon as the batch finishes
                    for t in batch_tasks:
                        fh.write(json.dumps(t) + "\n")
                written += len(batch_tasks)
                completed.add(idx)
                attempts[str(idx)] = attempts.get(str(idx), 0) + (state["calls"] - before)
                _write_progress(prog_path, sha=sha, model=model, fp=fp,
                                completed=completed, attempts=attempts, calls=state["calls"])
        except (BudgetExhausted, BatchFailed):
            # Persist the spent-request count (completed set unchanged) so the
            # budget is accounted for even across a later --resume; then re-raise.
            _write_progress(prog_path, sha=sha, model=model, fp=fp,
                            completed=completed, attempts=attempts, calls=state["calls"])
            raise
    finally:
        if own:
            client.close()
    return {"written": written, "calls": state["calls"], "out": str(out),
            "progress": str(prog_path), "completed": sorted(completed), "batches": len(bs)}


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description="Generate D29 candidate tasks (build only).")
    ap.add_argument("--go", action="store_true", help="call the LLM (default is dry-run)")
    ap.add_argument("--dry-run", action="store_true", help="plan only (the default; accepted for clarity)")
    ap.add_argument("--resume", metavar="CANDIDATES", help="resume an interrupted run's candidates .jsonl")
    ap.add_argument("--allow-dirty", action="store_true", help="permit a dirty tree (stamps the sha)")
    ap.add_argument("--model", default=DEFAULT_MODEL)
    args = ap.parse_args(argv)

    budget = _budget()
    planned, worst = len(batches()), len(batches()) * MAX_ATTEMPTS
    if not args.go and not args.resume:
        print(plan_text())
        print(f"\nplanned requests = {planned}   worst-case with retries (x{MAX_ATTEMPTS}) = {worst}")
        print(f"runtime budget it will use (FLUX_BENCH_MAX_REAL_REQUESTS or default {DEFAULT_BUDGET}) = {budget}")
        print("Recommend: export FLUX_BENCH_MAX_REAL_REQUESTS=12  "
              "(headroom for retries, under the generator's RPD 20)")
        print("\nRun via make (from the repo root):")
        print("  make gen-tasks                                              # this dry-run")
        print("  make gen-tasks ARGS=--go                                    # generate (budget + dirty-tree guarded)")
        print("  make validate-tasks FILE=evals/tasks/candidates/<f>.jsonl   # validate + oracle + review sheet")
        print("  make freeze-tasks FILE=<candidates>.jsonl REVIEW=<reviewed>.review.csv")
        return 0 if planned <= budget else 1

    # The candidates dir is exempt: a partial run leaves an untracked file there,
    # and a resume must not be blocked by its own output (git_sha still pins code).
    if _dirty_outside_candidates() and not args.allow_dirty:
        print("ABORT: dirty tree (outside evals/tasks/candidates/). Commit first, or pass --allow-dirty.")
        return 1
    if planned > budget:
        print(f"ABORT: planned {planned} batches > budget {budget}; set FLUX_BENCH_MAX_REAL_REQUESTS higher.")
        return 1

    if args.resume:
        out, resume = Path(args.resume), True
    else:
        sha = results.git_sha() + ("-dirty" if (_dirty_outside_candidates() and args.allow_dirty) else "")
        out = taskgen.CANDIDATES_DIR / f"{datetime.now(UTC).strftime('%Y-%m-%d')}_{sha}.jsonl"
        resume = False

    try:
        res = generate(out, args.model, taskgen.load_dev_tasks(), budget, resume=resume)
    except (BudgetExhausted, BatchFailed) as e:
        prog = _progress_path(out)
        done = len(json.loads(prog.read_text(encoding="utf-8"))["completed_batches"]) if prog.exists() else 0
        print(f"\nSTOPPED: {e}")
        print(f"{done}/{planned} batches saved -> {out}")
        print(f"resume with:  make gen-tasks ARGS='--resume {out}'   (finished batches are kept)")
        return 2

    print(f"\nwrote {res['written']} tasks across {len(res['completed'])}/{res['batches']} batches "
          f"in {res['calls']} LLM calls -> {res['out']}")
    print(f"NEXT:  make validate-tasks FILE={res['out']}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
