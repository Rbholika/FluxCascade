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

Run:  python -m scripts.gen_tasks --dry-run             # plan, no call (default)
      python -m scripts.gen_tasks --go                  # calls the LLM (budget + dirty-tree guarded)
      python -m scripts.gen_tasks --resume <file>       # continue an interrupted run
      python -m scripts.gen_tasks --go --replace <id,…> # regenerate replacements for task ids
"""
from __future__ import annotations

import argparse
import functools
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
from fluxbench.tools import REGISTRY, World, call_tool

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
FIXTURES_DIR = Path(__file__).resolve().parents[1] / "fluxbench" / "tools" / "fixtures"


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
- brave-search: fixed results for queries sharing >=3 content tokens with web:'opentelemetry
  collector config','postgres connection pool sizing','kubernetes rollout restart'; local:'coffee
  near downtown','hardware store near warehouse'.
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
second tool where natural.
IMPORTANT: expected_tool_calls[0] (the FIRST tool) MUST be a tool on the slot's `server` (the
primary server), and mock_script's first step calls that same tool; secondary tools may be on
other servers. (The validator enforces this: a task whose first tool is on a different server
than `server` is rejected.)"""


GENERATION_RULES = """RULES (a task that breaks any of these is rejected by the validator/grounding gate):
- Every asserted value (answer_contains text, message_posted text_contains, sql_row_exists value)
  MUST appear in the FIXTURE DATA above, or be stated verbatim in the user prompt. NEVER invent data
  (no made-up ticket titles, versions, times, log phrases, file contents).
- Only reference files that EXIST (listed above). A read of any other path errors and fails the task.
- The primary-server tool must be the NATURAL first step. If the first natural step is on another
  server, design a DIFFERENT task — never reorder tools artificially to satisfy the first-tool rule.
- Never name a server id (e.g. github-official, github-archived, brave-search) or any tool id /
  function name in the user text (it leaks the answer)."""


@functools.cache
def _fixture_digest() -> str:
    """The ACTUAL fixture data, verbatim, so the generator asserts only real values
    (E45: fabricated gold was the core defect). Read straight from the mock fixtures
    — no retrieval, no selection output."""
    def j(name: str) -> object:
        return json.loads((FIXTURES_DIR / name).read_text(encoding="utf-8"))

    tickets = call_tool(World(), "sqlite__read_query",
                        {"query": "SELECT id,title,status,assignee,priority FROM tickets ORDER BY id"})["rows"]
    deploys = call_tool(World(), "postgres__query",
                        {"sql": "SELECT id,service,version,status,deployed_at FROM deployments ORDER BY id"})["rows"]
    pulls, commits, metrics = j("pulls.json"), j("commits.json"), j("metrics.json")
    incidents, pages, search, files = j("incidents.json"), j("pages.json"), j("search.json"), j("files.json")

    def jrows(rs: list) -> str:
        return "\n".join("    " + json.dumps(r, ensure_ascii=False) for r in rs)

    return "\n".join([
        "FIXTURE DATA (verbatim — every asserted value MUST come from here; never invent data):",
        "  sqlite tickets(id,title,status,assignee,priority):",
        jrows(tickets),
        "  postgres deployments(id,service,version,status,deployed_at) — READ-ONLY:",
        jrows(deploys),
        "  github pull_requests: "
        + json.dumps([{"number": p["number"], "title": p["title"], "state": p["state"]} for p in pulls]),
        "  git commits: " + json.dumps([{"sha": c["sha"], "msg": c["msg"]} for c in commits]),
        "  grafana prometheus metrics (only these names exist): " + ", ".join(metrics.keys()),
        ("  grafana loki logs: SYNTHETIC generic lines (services api/web/worker/auth/billing, levels "
         "INFO/WARN/ERROR) — they contain NO specific phrases; do NOT assert exact log text."),
        "  grafana incidents (seeded): " + json.dumps(incidents, ensure_ascii=False),
        "  fetch pages (ONLY these URLs resolve; any other errors): "
        + "; ".join(f"{u} -> {d['title']!r}" for u, d in pages.items()),
        "  brave-search keys — web: " + ", ".join(f"'{k}'" for k in search.get("web", {}))
        + "; local: " + ", ".join(f"'{k}'" for k in search.get("local", {}))
        + "  (a query matches a key when they share >=3 content tokens).",
        "  time: FIXED clock now=2026-12-31T12:00:00Z; Asia/Tokyo -> 21:00.",
        ("  memory knowledge graph: EMPTY at start — seed it with create_entities before any read "
         "(search_nodes/read_graph/open_nodes on an unseeded graph return nothing)."),
        "  filesystem files that EXIST (only these — any other path errors): " + ", ".join(files.keys()),
    ])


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


def batches(slots: list[tuple[str, str]] | None = None) -> list[list[tuple[str, str]]]:
    slots = taskgen.QUOTA_SLOTS if slots is None else slots
    n = taskgen.TASKS_PER_BATCH
    return [slots[i:i + n] for i in range(0, len(slots), n)]


def _slots_from_ids(orig_tasks: list[dict], replace_ids: list[str]) -> list[tuple[str, str]]:
    """Derive the (server, difficulty) slots to regenerate from the REPLACED task
    ids (each slot = the replaced task's own server+difficulty). Refuses an id that
    is not in the original file."""
    by_id = {t.get("id"): t for t in orig_tasks}
    unknown = [i for i in replace_ids if i not in by_id]
    if unknown:
        raise BatchFailed(f"--replace: id(s) not in the original file: {unknown}")
    return [(by_id[i]["server"], by_id[i]["difficulty"]) for i in replace_ids]


def _parse_reasons(reason_args: list[str] | None, replace_ids: list[str]) -> dict[str, str]:
    """`--reason` entries: 'id=why' sets one id's reason; a bare value sets the
    default for the rest. Returns a reason for every replaced id."""
    default = "replaced after review"
    per: dict[str, str] = {}
    for r in reason_args or []:
        if "=" in r:
            i, _, why = r.partition("=")
            per[i.strip()] = why.strip()
        else:
            default = r.strip()
    return {i: per.get(i, default) for i in replace_ids}


def _load_candidate_tasks(path: Path) -> list[dict]:
    tasks = []
    for line in path.read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if not line:
            continue
        obj = json.loads(line)
        if obj.get("kind") != "meta":
            tasks.append(obj)
    return tasks


def _superseded_ids(paths: list[Path]) -> dict[str, str]:
    """Map id -> filename for every id a --from file already REPLACED in an earlier
    regeneration (its meta `replaced_ids`). Such a slot is already filled by that
    regen's new task, so re-replacing the old id would double-regenerate one slot and
    break the quota. --replace refuses these and points at the regen task instead."""
    out: dict[str, str] = {}
    for p in paths:
        try:
            meta = json.loads(p.read_text(encoding="utf-8").splitlines()[0])
        except (OSError, ValueError, IndexError):
            continue
        if meta.get("kind") == "meta" or "regeneration_of" in meta:
            for rid in meta.get("replaced_ids", []) or []:
                out.setdefault(rid, p.name)
    return out


def _detect_original() -> Path:
    """The single non-regeneration candidates file, used when --replace is given
    without --from. With more than one source (e.g. original + a regen file), pass
    --from for each explicitly."""
    originals = []
    for p in sorted(taskgen.CANDIDATES_DIR.glob("*.jsonl")):
        try:
            meta = json.loads(p.read_text(encoding="utf-8").splitlines()[0])
        except (OSError, ValueError, IndexError):
            meta = {}
        if "regeneration_of" not in meta:
            originals.append(p)
    if len(originals) != 1:
        raise BatchFailed(f"--replace needs --from: found {len(originals)} original candidate file(s); "
                          f"pass --from <file>.jsonl for each source (repeatable)")
    return originals[0]


def build_prompt(batch_slots: list[tuple[str, str]], dev_tasks: list[dict],
                 catalog_ids: set[str]) -> str:
    want = "\n".join(f"  {i+1}. server={s} difficulty={d}" for i, (s, d) in enumerate(batch_slots))
    dev = "\n".join(f"  - {t['id']}: {t.get('user','')}" for t in dev_tasks)
    return (
        "You write deterministic, synthetic evaluation tasks for a tool-selection benchmark.\n"
        f"Write EXACTLY {len(batch_slots)} tasks as a JSON array, one per slot:\n{want}\n\n"
        f"{TASK_SCHEMA_DOC}\n\n{FIXTURE_WORLD}\n\n{_fixture_digest()}\n\n{GENERATION_RULES}\n\n"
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


def _quota_fingerprint(slots: list[tuple[str, str]] | None = None) -> str:
    if slots is None:  # full-run fingerprint — unchanged, so an old progress file still matches
        raw = json.dumps({"slots": taskgen.QUOTA_SLOTS, "per_server": taskgen.PRIMARY_QUOTA,
                          "per_difficulty": taskgen.DIFFICULTY_QUOTA}, sort_keys=True)
    else:  # regeneration: pin to exactly the slots being regenerated
        raw = json.dumps({"regen_slots": [list(s) for s in slots]}, sort_keys=True)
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
             bs: list[list[tuple[str, str]]] | None = None, fingerprint: str | None = None,
             meta_extra: dict | None = None, client: httpx.Client | None = None,
             sleep=time.sleep, api_key: str | None = None, resume: bool = False) -> dict:
    """Generate tasks batch-by-batch, persisting each finished batch to `out`
    immediately and recording progress in a sidecar, so a crash loses nothing and
    --resume can continue. Transient errors are retried (bounded); the runtime
    budget counts every attempt and is never exceeded. `bs`/`fingerprint`/
    `meta_extra` override the default full-run plan (used by regeneration)."""
    catalog_ids = _catalog_ids()
    bs = batches() if bs is None else bs
    prog_path = _progress_path(out)
    sha = results.git_sha()
    fp = _quota_fingerprint() if fingerprint is None else fingerprint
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
                "note": "D29 candidate tasks. Not validated/frozen. Bias guard: generator != scored model.",
                **(meta_extra or {})}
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
    ap.add_argument("--replace", metavar="ID,ID,...",
                    help="regenerate replacements for these task ids (slots derived from them); "
                         "writes a SEPARATE candidates file")
    ap.add_argument("--from", dest="from_files", action="append", metavar="CANDIDATES",
                    help="candidates file(s) to regenerate from — repeatable, accepts the original "
                         "AND regen files; auto-detected if omitted")
    ap.add_argument("--reason", action="append", metavar="ID=WHY",
                    help="per-id reason (repeatable); a bare value sets the default")
    ap.add_argument("--allow-dirty", action="store_true", help="permit a dirty tree (stamps the sha)")
    ap.add_argument("--model", default=DEFAULT_MODEL)
    args = ap.parse_args(argv)

    budget = _budget()
    replace_ids = [x.strip() for x in args.replace.split(",") if x.strip()] if args.replace else None

    # For a replacement run, resolve the original, derive the slots from the
    # REPLACED ids, and keep every other original task in the do-not-duplicate
    # list (so a same-slot task we're keeping can't be recreated — E44).
    regen: dict | None = None
    if replace_ids:
        try:
            originals = [Path(f) for f in args.from_files] if args.from_files else [_detect_original()]
            orig_tasks: list[dict] = []
            for p in originals:
                orig_tasks += _load_candidate_tasks(p)
            superseded = _superseded_ids(originals)
            clash = [i for i in replace_ids if i in superseded]
            if clash:
                detail = "; ".join(f"{i} (already replaced by {superseded[i]})" for i in clash)
                raise BatchFailed(
                    f"--replace: id(s) already superseded by a later regeneration: {detail}. "
                    f"That slot is filled by the regeneration's new task — replace THAT task's "
                    f"id instead, not the original.")
            slots = _slots_from_ids(orig_tasks, replace_ids)
        except BatchFailed as e:
            print(f"ABORT: {e}")
            return 1
        replaced_set = set(replace_ids)
        kept = [t for t in orig_tasks if t.get("id") not in replaced_set]
        # Final frozen set = tasks that SURVIVE: not replaced now AND not already
        # superseded by an earlier regeneration (those 3 are dropped; their slots are
        # the regen tasks, which are themselves being replaced here). This is the set
        # that must re-form the exact 24-task quota together with the new slots.
        final_kept = [t for t in kept if t.get("id") not in superseded]
        regen = {"originals": originals, "slots": slots, "kept": kept, "final_kept": final_kept,
                 "reasons": _parse_reasons(args.reason, replace_ids), "ids": replace_ids}

    bs = batches(regen["slots"] if regen else None)
    planned, worst = len(bs), len(bs) * MAX_ATTEMPTS

    if not args.go and not args.resume:
        if regen:
            distinct = sorted(set(regen["slots"]))
            print(f"DRY RUN (replacement): {len(replace_ids)} task(s) from {len(regen['originals'])} "
                  f"file(s) -> planned LLM requests = {planned}")
            print(f"slots (distinct server/difficulty): {len(distinct)}   "
                  f"replaced-task slots (with repeats): {len(regen['slots'])}")
            for i, (s, d) in zip(replace_ids, regen["slots"], strict=True):
                print(f"  replace {i}  ({s}/{d})  reason: {regen['reasons'][i]}")
            print(f"worst-case with retries (x{MAX_ATTEMPTS}) = {worst}   budget = {budget}")
            print("originals: " + ", ".join(str(p) for p in regen["originals"]))
            print(f"kept in do-not-duplicate: {len(regen['kept'])} task(s)")
            # Exact-quota check: the surviving tasks + the regenerated slots must
            # re-form the pinned 24-task quota, per server AND per difficulty.
            fk = regen["final_kept"]
            srv: dict[str, int] = {}
            dif: dict[str, int] = {}
            for t in fk:
                srv[t["server"]] = srv.get(t["server"], 0) + 1
                dif[t["difficulty"]] = dif.get(t["difficulty"], 0) + 1
            for s, d in regen["slots"]:
                srv[s] = srv.get(s, 0) + 1
                dif[d] = dif.get(d, 0) + 1
            srv_ok = all(srv.get(k, 0) == v for k, v in taskgen.PRIMARY_QUOTA.items()) \
                and set(srv) <= set(taskgen.PRIMARY_QUOTA)
            dif_ok = all(dif.get(k, 0) == v for k, v in taskgen.DIFFICULTY_QUOTA.items()) \
                and set(dif) <= set(taskgen.DIFFICULTY_QUOTA)
            total = len(fk) + len(regen["slots"])
            superseded_n = len(regen["kept"]) - len(fk)
            print(f"final frozen set = {len(fk)} kept + {len(regen['slots'])} regenerated = {total} "
                  f"({superseded_n} superseded-by-regen task(s) excluded from the count)")
            print("  per-server:     " + ", ".join(
                f"{k}={srv.get(k, 0)}/{v}" for k, v in taskgen.PRIMARY_QUOTA.items()))
            print("  per-difficulty: " + ", ".join(
                f"{k}={dif.get(k, 0)}/{v}" for k, v in taskgen.DIFFICULTY_QUOTA.items()))
            quota_ok = srv_ok and dif_ok and total == sum(taskgen.PRIMARY_QUOTA.values())
            print("  quota check: " + ("OK - exact 24-task quota restored"
                                       if quota_ok else "MISMATCH - does not re-form the quota"))
            print("Writes a SEPARATE <date>_<sha>_regen.jsonl (meta: regeneration_of, replaced_ids, reasons).")
            froms = "".join(f" --from {p}" for p in regen["originals"])
            print(f"Run:  make gen-tasks ARGS='--go --replace {args.replace}{froms}'")
            return 0 if planned <= budget else 1
        print(plan_text())
        print(f"\nplanned requests = {planned}   worst-case with retries (x{MAX_ATTEMPTS}) = {worst}")
        print(f"runtime budget it will use (FLUX_BENCH_MAX_REAL_REQUESTS or default {DEFAULT_BUDGET}) = {budget}")
        print("Recommend: export FLUX_BENCH_MAX_REAL_REQUESTS=12  "
              "(headroom for retries, under the generator's RPD 20)")
        print("\nRun via make (from the repo root):")
        print("  make gen-tasks                                              # this dry-run")
        print("  make gen-tasks ARGS=--go                                    # generate (budget + dirty-tree guarded)")
        print("  make gen-tasks ARGS='--go --replace <id,id,...>'            # regenerate replacements for task ids")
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

    # Build the do-not-duplicate list, the fingerprint, and the meta. For a
    # replacement the list is dev tasks + EVERY original task except the replaced
    # ids, so a kept same-slot task is never recreated (E44).
    dev_tasks = taskgen.load_dev_tasks()
    if regen:
        slots = regen["slots"]
        fingerprint = _quota_fingerprint(slots)
        dev_tasks = dev_tasks + regen["kept"]
        meta_extra = {"regeneration_of": [str(p) for p in regen["originals"]],
                      "replaced_ids": replace_ids, "reasons": regen["reasons"],
                      "regenerated_slots": [f"{s}/{d}" for s, d in slots],
                      "kept_from_original": len(regen["kept"])}
    else:
        fingerprint, meta_extra = _quota_fingerprint(), None

    sha = results.git_sha() + ("-dirty" if (_dirty_outside_candidates() and args.allow_dirty) else "")
    suffix = "_regen" if regen else ""
    if args.resume:
        out, resume = Path(args.resume), True
    else:
        out = taskgen.CANDIDATES_DIR / f"{datetime.now(UTC).strftime('%Y-%m-%d')}_{sha}{suffix}.jsonl"
        resume = False

    try:
        res = generate(out, args.model, dev_tasks, budget, bs=bs, fingerprint=fingerprint,
                       meta_extra=meta_extra, resume=resume)
    except (BudgetExhausted, BatchFailed) as e:
        prog = _progress_path(out)
        done = len(json.loads(prog.read_text(encoding="utf-8"))["completed_batches"]) if prog.exists() else 0
        print(f"\nSTOPPED: {e}")
        print(f"{done}/{planned} batches saved -> {out}")
        print(f"resume with:  make gen-tasks ARGS='--resume {out}'   (finished batches are kept)")
        return 2

    print(f"\nwrote {res['written']} tasks across {len(res['completed'])}/{res['batches']} batches "
          f"in {res['calls']} LLM calls -> {res['out']}")
    if regen:
        print(f"(replacement for {replace_ids}; "
              f"{meta_extra['kept_from_original']} kept tasks added to do-not-duplicate)")
    print(f"NEXT:  make validate-tasks FILE={res['out']}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
