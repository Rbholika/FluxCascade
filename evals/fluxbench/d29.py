"""D29 pre-registered scored-run runner (build only; Ritwik runs the real calls).

Reuses flux-bench (the reference agent loop, the mock MCP tools, the budget guard,
results rows) under a NEW scenario `d29-confirmatory`. It implements, verbatim,
the D29 "Arms & protocol" line (docs/06 D29):

    "full_catalog vs per_task on gemini-3.5-flash-lite, temperature 0, 1 repeat,
     max_turns = 5 per task, identical reference agent + mock MCP tools (D19). Same
     gateway path on both arms; only the tool-selection strategy differs. Run order:
     per task, both arms run back-to-back, alternating which arm goes first across
     tasks (ABBA...) — so any slow time-drift in the provider's latency or load is
     shared evenly between the arms and cannot confound the paired comparison."

Guards (all BEFORE any real call):
  * REFUSE unless evals/tasks/confirmatory/ exists, holds exactly 24 tasks, and the
    tree is clean (the frozen set must be COMMITTED before any scored run — D29
    "the task set is committed before any scored run").
  * Runtime budget guard (D29 "Runtime budget budget guard"): FLUX_BENCH_MAX_REAL_REQUESTS
    is enforced at runtime — the harness counts every real request actually sent and,
    on reaching the cap, stops cleanly and marks the run INCOMPLETE (invalid, not
    published).
  * Per-turn feasibility (§7.5): an over-limit (task x strategy) cell is recorded
    infeasible and skipped, never truncated.

Dry-run (default) prints the tasks, the two arms, the ABBA order, and the planned +
worst-case requests against the D29 budget (306) and Gemini RPD (500). The real run
needs --go and is driven by Ritwik from Git Bash after reviewing the dry-run.

The 6 dev tasks are run as a SECONDARY, labelled set (D29: "the 30 combined are
reported only as a secondary, labelled line"); each row carries `task_set`
(confirmatory|dev) so d29_verdict keeps the confirmatory-only co-primary separate.
"""
from __future__ import annotations

from dataclasses import dataclass

from . import budget, results, scenarios, taskgen
from .agent.client import GatewayClient, Pacer
from .agent.loop import ROLE_KEYS, Task, load_task, run_task
from .runner import BASE_URL, _gw_log, _real_env
from .stack import GatewayStack

SCENARIO = "d29-confirmatory"
CONFIRMATORY_DIR = taskgen.CONFIRMATORY_DIR          # evals/tasks/confirmatory
DEV_TASKS_DIR = scenarios.TASKS_DIR                   # evals/data/tasks (the 6 dev tasks)
N_CONFIRMATORY = 24                                   # D29 pinned confirmatory count
# D29 worst-case plan, quoted for cross-checking the computed plan — NOT a measurement:
# "30 tasks x 2 arms x max_turns 5 + 6 generation = 306 requests" (docs/06 D29).
D29_DOC_CEILING = 306
D29_GEN_REQUESTS = 6
# Arms, in fixed order; ARMS[0] is the "A" arm for the ABBA alternation.
ARMS = ("full_catalog", "per_task")
# The scored model is pinned by D29 and MUST differ from the query generator (B3).
PROVIDER = "gemini"
MODEL = "gemini-3.5-flash-lite"


@dataclass
class Unit:
    """One (task, arm) cell to run. `order_in_task` is 0 for the arm that runs first
    on that task, 1 for the second — the ABBA alternation lives in the arm choice."""
    task: Task
    task_set: str            # "confirmatory" | "dev"
    arm: str                 # "full_catalog" | "per_task"
    task_index: int
    order_in_task: int


@dataclass
class D29Run:
    rows: list[dict]
    requests: int
    incomplete: bool
    note: str = ""
    infeasible: int = 0


def arm_order(task_index: int) -> tuple[str, str]:
    """ABBA: alternate which arm goes first across tasks (D29 'Run order'). Even task
    -> (full_catalog, per_task); odd task -> (per_task, full_catalog)."""
    return ARMS if task_index % 2 == 0 else (ARMS[1], ARMS[0])


def plan_units(conf_tasks: list[Task], dev_tasks: list[Task]) -> list[Unit]:
    """The full ordered list of (task, arm) cells: every confirmatory task first,
    then the dev tasks, each task's two arms back-to-back in ABBA order."""
    units: list[Unit] = []
    idx = 0
    for task_set, tasks in (("confirmatory", conf_tasks), ("dev", dev_tasks)):
        for t in tasks:
            first, second = arm_order(idx)
            units.append(Unit(t, task_set, first, idx, 0))
            units.append(Unit(t, task_set, second, idx, 1))
            idx += 1
    return units


# ---- frozen-set guard ------------------------------------------------------

def confirmatory_tasks() -> list[Task]:
    """The frozen confirmatory tasks (individual <id>.json files freeze_tasks wrote);
    drops.jsonl is not a task file and is ignored."""
    if not CONFIRMATORY_DIR.exists():
        return []
    return [load_task(p) for p in sorted(CONFIRMATORY_DIR.glob("*.json"))]


def dev_tasks() -> list[Task]:
    return [load_task(p) for p in sorted(DEV_TASKS_DIR.glob("*.json"))]


def check_frozen(*, allow_dirty: bool = False) -> tuple[bool, str]:
    """REFUSE the scored run unless the confirmatory set exists, holds exactly 24
    tasks, and the tree is clean (committed). Returns (ok, reason)."""
    if not CONFIRMATORY_DIR.exists():
        return False, (f"no frozen set at {CONFIRMATORY_DIR} — run freeze_tasks and commit "
                       f"before scoring (D29: committed before any scored run)")
    tasks = confirmatory_tasks()
    if len(tasks) != N_CONFIRMATORY:
        return False, (f"confirmatory set holds {len(tasks)} task(s), need exactly "
                       f"{N_CONFIRMATORY} (D29 pinned count)")
    if not allow_dirty and results.tree_dirty():
        return False, ("tree is dirty — the frozen task set must be committed before any "
                       "scored run (D29). Commit first (untracked confirmatory files count).")
    return True, "ok"


# ---- request accounting + budget-guarded execution -------------------------

def _requests_made(run) -> int:
    """Real provider requests a task-arm actually sent, retries included (D29 runtime
    budget guard counts 'every real request actually sent (retries included)'). That
    is the sum of upstream attempts per turn (X-Flux-Attempts); falls back to the
    turn count if the per-turn attempts weren't recorded."""
    per_turn = getattr(run, "upstream_calls_per_turn", None) or []
    return sum(per_turn) or run.turns


def _execute(units: list[Unit], cap: int, run_one) -> D29Run:
    """Run the units in order under the runtime budget guard. Before each unit, if
    its worst case (max_turns) could push the running count over `cap`, STOP cleanly
    and mark the run INCOMPLETE (never exceed the cap); also stop once the cap is
    reached after a unit. `run_one(unit) -> (row, n_requests)` is injected so the
    loop is testable without a real provider. An infeasible cell yields n_requests=0."""
    rows: list[dict] = []
    count = 0
    incomplete = False
    infeasible = 0
    for u in units:
        if count + u.task.max_turns > cap:
            incomplete = True
            break
        row, nreq = run_one(u)
        if row.get("infeasible"):
            infeasible += 1
        rows.append(row)
        count += nreq
        if count >= cap:
            incomplete = True
            break
    note = ("INCOMPLETE: runtime budget reached — run is invalid and not published "
            "(D29 runtime budget guard)" if incomplete else "")
    return D29Run(rows=rows, requests=count, incomplete=incomplete, note=note, infeasible=infeasible)


# ---- dry run ---------------------------------------------------------------

def _planned_requests(units: list[Unit]) -> int:
    """Planned (== worst-case) provider requests: each (task, arm) runs up to the
    task's max_turns (the agent may finish sooner; this is the ceiling)."""
    return sum(u.task.max_turns for u in units)


def dry_run_text(*, include_dev: bool = True, allow_dirty: bool = False) -> str:
    ok, reason = check_frozen(allow_dirty=allow_dirty)
    lines = [f"DRY RUN - {SCENARIO}  (provider={PROVIDER} model={MODEL}, temp=0, repeats=1, max_turns=5)",
             f"arms: {ARMS[0]} vs {ARMS[1]}   order: ABBA (alternating first arm per task)", ""]
    if not ok:
        lines += [f"FROZEN-SET CHECK: REFUSE — {reason}", "",
                  f"(nominal plan once frozen: {N_CONFIRMATORY} confirmatory"
                  + (" + 6 dev" if include_dev else "") + " tasks x 2 arms x 5 turns)"]
        rpd = _rpd()
        lines.append(f"D29 budget ceiling = {D29_DOC_CEILING} req "
                     f"(30 tasks x 2 x 5 + {D29_GEN_REQUESTS} generation); Gemini RPD = {rpd}")
        return "\n".join(lines)

    conf = confirmatory_tasks()
    dev = dev_tasks() if include_dev else []
    units = plan_units(conf, dev)
    lines.append(f"FROZEN-SET CHECK: OK — {len(conf)} confirmatory"
                 + (f" + {len(dev)} dev" if dev else "") + " tasks, tree clean")
    lines.append("")
    lines.append("tasks (ABBA first-arm per task):")
    by_task: dict[int, list[Unit]] = {}
    for u in units:
        by_task.setdefault(u.task_index, []).append(u)
    for idx in sorted(by_task):
        us = by_task[idx]
        t = us[0].task
        first = next(u.arm for u in us if u.order_in_task == 0)
        lines.append(f"  [{us[0].task_set[:4]}] {t.id:36s} first={first}")

    planned = _planned_requests(units)
    scored_30 = (N_CONFIRMATORY + len(dev_tasks())) * 2 * 5
    rpd = _rpd()
    cap = budget.max_real_requests()
    lines += ["",
              f"planned requests (== worst-case, up to max_turns each) = {planned}",
              (f"D29 budget ceiling = {D29_DOC_CEILING} req  "
               f"(= {scored_30} scored [30 tasks x 2 arms x 5 turns] + {D29_GEN_REQUESTS} generation)"),
              f"Gemini RPD = {rpd}   -> {planned / rpd * 100:.1f}% of RPD" if rpd else "RPD unknown",
              f"runtime cap FLUX_BENCH_MAX_REAL_REQUESTS = {cap}"
              + ("  (RAISE it: planned > cap)" if planned > cap else "")]
    if planned > D29_DOC_CEILING:
        lines.append(f"WARNING: planned {planned} > D29 ceiling {D29_DOC_CEILING}")
    lines.append("\nRun the real calls with:  make d29-run ARGS=--go   (Ritwik, from Git Bash)")
    return "\n".join(lines)


def _rpd() -> int | None:
    try:
        return budget.model_limits(PROVIDER, MODEL).get("rpd")
    except budget.BudgetError:
        return None


# ---- real run --------------------------------------------------------------

def _real_run_one(scn, pacer: Pacer, mt: int, cfg_hash: str, sha: str, ts: str, dirty: bool):
    """Build a `run_one(unit)` that runs one (task, arm) against the real provider
    through the already-open gateway, checking per-turn feasibility first."""
    ests = {arm: budget.est_prompt_tokens(arm, budget.DEFAULT_K) for arm in ARMS}

    def run_one(u: Unit) -> tuple[dict, int]:
        ok, reason, _ = budget.feasibility_task(u.task, u.arm, PROVIDER, MODEL,
                                                 budget.DEFAULT_K, reserve=mt)
        if not ok:
            row = {"ts": ts, "git_sha": sha, "scenario": SCENARIO, "config_hash": cfg_hash,
                   "seed": scn.seed, "upstream": PROVIDER, "synthetic": True,
                   "item_id": u.task.id, "strategy": u.arm, "condition": u.arm,
                   "task_set": u.task_set, "abba_order": u.order_in_task,
                   "infeasible": True, "errors": [reason], **({"dirty": True} if dirty else {})}
            return row, 0
        with GatewayClient(BASE_URL, ROLE_KEYS[u.task.role], pacer=pacer) as client:
            # D29: temperature 0 on both arms; only the strategy differs.
            run = run_task(client, u.task, strategy=u.arm, upstream=PROVIDER, seed=scn.seed,
                           max_tokens=mt, est_turn_tokens=ests[u.arm], temperature=0.0)
        row = results.result_row(run, scenario=SCENARIO, cfg_hash=cfg_hash, seed=scn.seed,
                                 sha=sha, ts=ts, condition=u.arm, dirty=dirty)
        row["task_set"] = u.task_set          # secondary 30-task line is kept separable
        row["abba_order"] = u.order_in_task   # which arm ran first on this task (audit)
        return row, _requests_made(run)

    return run_one


def run(*, go: bool = False, allow_dirty: bool = False, include_dev: bool = True) -> D29Run | None:
    """Dry-run (default) or, with go=True, the real scored run. Returns the D29Run on
    a real run, or None on a dry-run (the plan is printed). Refuses a real run that is
    not frozen/committed, over budget, or non-synthetic."""
    if not go:
        print(dry_run_text(include_dev=include_dev, allow_dirty=allow_dirty))
        return None

    ok, reason = check_frozen(allow_dirty=allow_dirty)
    if not ok:
        raise budget.BudgetError(f"d29 run refused: {reason}")

    conf = confirmatory_tasks()
    dev = dev_tasks() if include_dev else []
    if not all(t.synthetic for t in (*conf, *dev)):
        raise budget.BudgetError("d29 run refused: a task is not synthetic (T6)")
    budget.assert_m2_model_differs(MODEL)  # B3 bias guard (§7.2)

    units = plan_units(conf, dev)
    scn = scenarios.load(SCENARIO)
    cfg_hash = results.config_hash(scenarios.resolved_config(scn))
    sha, ts = results.git_sha(), results.now_iso()
    dirty = results.tree_dirty()
    mt = budget.provider_max_tokens(PROVIDER)
    pacer = Pacer(int(budget.model_limits(PROVIDER, MODEL).get("rpm") or 0),
                  int(budget.model_limits(PROVIDER, MODEL).get("tpm") or 0))
    cap = budget.max_real_requests()

    from .runner import _ensure_obs
    _ensure_obs()
    with GatewayStack(_real_env(scn, None), BASE_URL, log_path=_gw_log(SCENARIO, "d29")):
        res = _execute(units, cap, _real_run_one(scn, pacer, mt, cfg_hash, sha, ts, dirty))

    out = results.write_rows(res.rows, scenario=SCENARIO, sha=sha, ts=ts, dirty=dirty)
    res.note = (res.note + "  " if res.note else "") + f"-> {out}"
    return res
