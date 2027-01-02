"""D29 task-set tooling: quota plan, schema + oracle validation, review sheet,
freeze guard. Pure and offline — no LLM, no gateway, no retrieval (anti-bias:
nothing here sees or uses how per_task/full_catalog would score a task). The
generator CLI (`scripts/gen_tasks.py`) produces candidate tasks; this module is
what decides whether a candidate is well-formed and self-consistent.

A task is a superset of the reference-agent Task (agent/loop.py): it adds
`server` (primary) and `difficulty`, and a `mock_script` whose scripted tool
calls ARE the oracle — replaying them through the real mock tools must satisfy
the task's own `final_state` (D29 freeze gate).
"""
from __future__ import annotations

import json
import re
from collections import Counter
from pathlib import Path

from pydantic import BaseModel, ConfigDict, Field, ValidationError

from .agent.loop import _check
from .tools import REGISTRY, World, call_tool

EVALS_DIR = Path(__file__).resolve().parents[1]
DEV_TASK_DIR = EVALS_DIR / "data" / "tasks"
CANDIDATES_DIR = EVALS_DIR / "tasks" / "candidates"
CONFIRMATORY_DIR = EVALS_DIR / "tasks" / "confirmatory"

# ---- pinned quota (D29 mock-coverage amendment) ----------------------------
# Primary server = the server of a task's first/main tool. Counts weighted by
# each server's mocked-tool richness; single-tool servers also appear often as a
# SECONDARY tool in multi-tool tasks, so tool coverage exceeds these counts.
PRIMARY_QUOTA = {
    "grafana": 3, "github-official": 3, "sqlite": 3, "memory": 3,
    "slack": 2, "git": 2, "filesystem": 2, "postgres": 2, "fetch": 2,
    "time": 1, "brave-search": 1,
}
DIFFICULTY_QUOTA = {"easy": 8, "medium": 12, "hard": 4}
TOOLS_FOR_DIFFICULTY = {"easy": 1, "medium": 2}  # hard = >= 3 (checked as a floor)

# The explicit 24-slot plan (server, difficulty). Hand-pinned and asserted in a
# test so the per-server and per-difficulty totals and the >=67% multi-tool share
# are auditable at a glance rather than emerging from a shuffling rule.
QUOTA_SLOTS: list[tuple[str, str]] = [
    ("grafana", "medium"), ("grafana", "medium"), ("grafana", "hard"),
    ("github-official", "medium"), ("github-official", "medium"), ("github-official", "hard"),
    ("sqlite", "medium"), ("sqlite", "hard"), ("sqlite", "easy"),
    ("memory", "medium"), ("memory", "hard"), ("memory", "easy"),
    ("slack", "medium"), ("slack", "easy"),
    ("git", "medium"), ("git", "easy"),
    ("filesystem", "medium"), ("filesystem", "easy"),
    ("postgres", "medium"), ("postgres", "easy"),
    ("fetch", "medium"), ("fetch", "medium"),
    ("time", "easy"),
    ("brave-search", "easy"),
]

GEN_BATCHES = 6          # <= 6 generation requests per run (one server-mix each)
TASKS_PER_BATCH = 4      # 6 x 4 = 24

VALID_ROLES = {"developer", "sre", "admin", "analyst", "all"}
# Assertion kinds the reference agent's _check understands, and their required keys.
ASSERTION_KEYS = {
    "tool_called": ["name"],
    "answer_contains": ["text"],
    "incident_created": ["title_contains"],
    "message_posted": ["channel", "text_contains"],
    "entity_exists": ["name"],
    "observation_contains": ["entity", "text"],
    "sql_row_exists": ["query"],
}
NEAR_DUP_JACCARD = 0.6   # word-set Jaccard over (user + intent); >= this => near-dup


def mock_tool_ids() -> set[str]:
    return set(REGISTRY)


def mock_servers() -> set[str]:
    return {k.split("__")[0] for k in REGISTRY}


def gold_eligible_ids(catalog_ids: set[str]) -> set[str]:
    """Tool ids usable as a task's gold: mock-backed (executable/scorable) AND in
    the catalog (so the model can actually be offered and select them). A couple
    of legacy mock ids are not catalog ids and are excluded here."""
    return set(REGISTRY) & catalog_ids


# ---- schema ---------------------------------------------------------------

class CandidateTask(BaseModel):
    """Structural schema of a candidate task. Semantic checks (difficulty↔tools,
    oracle) are done in validate_task, not here."""
    model_config = ConfigDict(extra="forbid")
    id: str = Field(min_length=1)
    synthetic: bool = True
    server: str
    difficulty: str
    intent: str = Field(min_length=3)
    user: str = Field(min_length=3)
    role: str = "developer"
    max_turns: int = 5
    expected_tool_calls: list[str] = Field(min_length=1)
    final_state: list[dict] = Field(min_length=1)
    mock_script: dict


def _words(*texts: str) -> set[str]:
    return set(re.findall(r"[a-z0-9]+", " ".join(texts).lower()))


def _jaccard(a: set[str], b: set[str]) -> float:
    return len(a & b) / len(a | b) if (a or b) else 0.0


def _script_tools(task: dict) -> list[str]:
    return [s["tool"] for s in task.get("mock_script", {}).get("steps", []) if s.get("tool")]


def _sql_literals(query: str) -> list[str]:
    """Single-quoted literals in a SQL string, LIKE wildcards stripped
    ('%billing%' -> 'billing'). These are the exact values a matched row carries."""
    return [m.strip("%").strip() for m in re.findall(r"'([^']*)'", query) if m.strip("%").strip()]


# ---- warn-only flags (reviewer decides; NOT enforced by validate/freeze) ----
# D29 "Amendment (pre-freeze): within-set near-dup check" — logged after
# generation, before any review decision or scored run, blind to selection output.

def within_set_flags(tasks: list[dict]) -> list[dict]:
    """Every candidate pair that looks like a within-set duplicate: word-set
    Jaccard on `user` >= NEAR_DUP_JACCARD (the same tokenizer as the dev-task
    check), OR an identical expected tool SEQUENCE on the same primary server.
    Warn-only: a human decides whether to drop one of the pair."""
    flags: list[dict] = []
    for i in range(len(tasks)):
        for j in range(i + 1, len(tasks)):
            a, b = tasks[i], tasks[j]
            jac = _jaccard(_words(a.get("user", "")), _words(b.get("user", "")))
            identical_seq = (a.get("expected_tool_calls") == b.get("expected_tool_calls")
                             and a.get("server") == b.get("server"))
            if jac < NEAR_DUP_JACCARD and not identical_seq:
                continue
            reasons = []
            if jac >= NEAR_DUP_JACCARD:
                reasons.append(f"user Jaccard {jac:.2f} >= {NEAR_DUP_JACCARD}")
            if identical_seq:
                reasons.append("identical tool sequence + same server")
            flags.append({"a": a.get("id", ""), "b": b.get("id", ""),
                          "jaccard": round(jac, 2), "identical": identical_seq,
                          "reasons": "; ".join(reasons)})
    return flags


def leak_flags(task: dict) -> list[str]:
    """Tokens in `user` that name a mock tool and so make selection trivial: a
    full qualified id (slack__slack_post_message), a server prefix (sqlite__), or
    a multi-word function name (read_query). Single-word function names (query,
    fetch, time) are skipped — they collide with ordinary English. Warn-only."""
    text = (task.get("user", "") or "").lower()
    hits: list[str] = []
    for qid in REGISTRY:
        if qid.lower() in text:
            hits.append(qid)
    for server in {q.split("__")[0] for q in REGISTRY}:
        if f"{server}__" in text and not any(h.startswith(f"{server}__") for h in hits):
            hits.append(f"{server}__")
    for qid in REGISTRY:
        func = qid.split("__", 1)[1]
        if "_" in func and re.search(rf"(?<![a-z0-9]){re.escape(func.lower())}(?![a-z0-9])", text):
            hits.append(func)
    # Server ids that are not plain English words (they carry a hyphen, e.g.
    # github-official, github-archived, brave-search): naming one in the user text
    # leaks the answer's server just as a tool id would (E45 scope extension).
    for server in {q.split("__")[0] for q in REGISTRY}:
        if "-" in server and server in text:
            hits.append(server)
    return sorted(set(hits))


def load_dev_tasks() -> list[dict]:
    return [json.loads(p.read_text(encoding="utf-8")) for p in sorted(DEV_TASK_DIR.glob("*.json"))]


def validate_task(task: dict, *, catalog_ids: set[str], dev_tasks: list[dict]) -> list[str]:
    """Return a list of error strings (empty => structurally + semantically valid).
    Does NOT run the oracle — call oracle_replay for that."""
    errs: list[str] = []
    try:
        CandidateTask(**task)
    except ValidationError as e:
        return [f"schema: {err['loc']}: {err['msg']}" for err in e.errors()]

    diff = task["difficulty"]
    if diff not in DIFFICULTY_QUOTA:
        errs.append(f"difficulty {diff!r} not one of {sorted(DIFFICULTY_QUOTA)}")
    if task["role"] not in VALID_ROLES:
        errs.append(f"role {task['role']!r} not one of {sorted(VALID_ROLES)}")

    expected = task["expected_tool_calls"]
    ndistinct = len(set(expected))
    if diff in TOOLS_FOR_DIFFICULTY and ndistinct != TOOLS_FOR_DIFFICULTY[diff]:
        errs.append(f"{diff} task must call {TOOLS_FOR_DIFFICULTY[diff]} distinct tool(s), got {ndistinct}")
    if diff == "hard" and ndistinct < 3:
        errs.append(f"hard task must call >= 3 distinct tools, got {ndistinct}")

    # every expected tool must exist in the catalog AND be mockable (scorable)
    for t in expected:
        if t not in catalog_ids:
            errs.append(f"tool {t!r} is not a catalog id")
        if t not in REGISTRY:
            errs.append(f"tool {t!r} is not mock-backed (would be unscorable)")

    # primary server must match the first expected tool's server
    if expected and expected[0].split("__")[0] != task["server"]:
        errs.append(f"server {task['server']!r} != first tool's server {expected[0].split('__')[0]!r}")

    # the scripted tools must be exactly the expected set (the oracle runs the script)
    if set(_script_tools(task)) != set(expected):
        errs.append(f"mock_script tools {sorted(set(_script_tools(task)))} != expected {sorted(set(expected))}")

    # assertion shape
    for a in task["final_state"]:
        kind = a.get("kind")
        if kind not in ASSERTION_KEYS:
            errs.append(f"unknown assertion kind {kind!r}")
            continue
        for key in ASSERTION_KEYS[kind]:
            if key not in a:
                errs.append(f"assertion {kind} missing key {key!r}")

    # duplicate / near-duplicate vs the 6 dev tasks (E11: don't reuse the tuned set)
    dev_ids = {d["id"] for d in dev_tasks}
    if task["id"] in dev_ids:
        errs.append(f"id {task['id']!r} duplicates a dev task")
    mine = _words(task["user"], task["intent"])
    for d in dev_tasks:
        j = _jaccard(mine, _words(d.get("user", ""), d.get("intent", "")))
        if j >= NEAR_DUP_JACCARD:
            errs.append(f"near-duplicate of dev task {d['id']!r} (word-set Jaccard {j:.2f} >= {NEAR_DUP_JACCARD})")
    return errs


# ---- oracle replay ---------------------------------------------------------

def _summarize_result(result: object, *, maxlen: int = 500) -> str:
    """A compact, human-readable view of a mock tool's return value for the review
    sheet: the ~20 KB Loki `logs` array is replaced by a count, long strings and
    lists are truncated. Deterministic (no wall-clock) so regenerated sheets diff
    cleanly. The FULL value is kept separately (oracle_trace's `raw`) for the audit."""
    if not isinstance(result, dict):
        s = json.dumps(result, ensure_ascii=False, default=str)
        return s if len(s) <= maxlen else s[:maxlen] + "…"
    view: dict = {}
    for k, v in result.items():
        if k == "logs" and isinstance(v, list):
            view[k] = f"<{len(v)} log lines omitted>"
        elif isinstance(v, str) and len(v) > 200:
            view[k] = v[:200] + "…"
        elif isinstance(v, list):
            head = list(v[:8])
            if len(v) > 8:
                head.append(f"...(+{len(v) - 8} more)")
            view[k] = head
        else:
            view[k] = v
    s = json.dumps(view, ensure_ascii=False, default=str)
    return s if len(s) <= maxlen else s[:maxlen] + "…"


def _assertion_detail(a: dict) -> str:
    """An assertion rendered WITH its arguments, e.g.
    `message_posted(channel='#oncall', text_contains='stripe timeout')` — so the
    reviewer sees the exact value each assertion demands, not just its kind."""
    kind = a.get("kind", "?")
    shown = {k: a[k] for k in ASSERTION_KEYS.get(kind, []) if k in a}
    if kind == "sql_row_exists":
        shown["db"] = a.get("db", "sqlite")  # effective DB (defaults to sqlite)
    if not shown:
        return str(kind)
    return f"{kind}(" + ", ".join(f"{k}={v!r}" for k, v in shown.items()) + ")"


def _script_answer(task: dict) -> str:
    """The final answer text baked into the mock_script (the `text` step)."""
    for step in task.get("mock_script", {}).get("steps", []):
        if "text" in step and not step.get("tool"):
            return str(step["text"])
    return ""


def oracle_trace(task: dict) -> dict:
    """Replay the mock_script through the real mock tools and capture, for human
    review, everything the oracle actually did: each step's parsed arguments, a
    bounded summary of what the mock returned (the fixture rows/pages/results it
    touched) AND the full raw return value, the final answer text, and a
    per-assertion pass/fail. `oracle_replay` is a thin pass/fail wrapper over this.
    Pure/offline: the mocks are deterministic and see nothing about selection."""
    world = World()
    answer = ""
    steps: list[dict] = []
    error: str | None = None
    for step in task.get("mock_script", {}).get("steps", []):
        if step.get("tool"):
            raw_args = step.get("arguments", {})
            try:
                args = json.loads(raw_args) if isinstance(raw_args, str) else dict(raw_args)
            except (json.JSONDecodeError, TypeError, ValueError) as e:
                error = f"bad arguments for {step['tool']}: {e}"
                steps.append({"tool": step["tool"], "arguments": raw_args,
                              "result": f"<{error}>", "raw": {"error": error}})
                break
            result = call_tool(world, step["tool"], args)
            steps.append({"tool": step["tool"], "arguments": args,
                          "result": _summarize_result(result), "raw": result})
        elif "text" in step:
            answer = str(step["text"])
    if error is not None:
        checks: list[dict] = []
        passed, reason = False, error
    else:
        checks = [{"assertion": a, "passed": _check(a, world, answer)}
                  for a in task.get("final_state", [])]
        failed = next((c for c in checks if not c["passed"]), None)
        passed = failed is None
        reason = "ok" if passed else f"assertion failed: {json.dumps(failed['assertion'])}"
    return {"steps": steps, "answer": answer, "assertion_results": checks,
            "passed": passed, "reason": reason, "world": world}


def oracle_replay(task: dict) -> tuple[bool, str]:
    """Execute the task's mock_script through the real mock tools, then check
    every final_state assertion. Returns (passed, reason). A perfect selector
    playing this script must satisfy the task's own ground truth, else the task
    is broken (fix or drop before freeze)."""
    tr = oracle_trace(task)
    return tr["passed"], tr["reason"]


# ---- E45 grounding gate (HARD) ---------------------------------------------
# The oracle alone was circular: answer_contains was checked against the
# generator's OWN scripted answer, and a mock ERROR in a step was ignored, so a
# task whose gold text was fabricated (never in the fixture) still "passed". The
# grounding gate closes this: every answer_contains / message_posted.text_contains
# / sql_row_exists value must appear in the PROMPT or in a READ tool's result.
# Write-tool results (slack post, memory/sqlite writes) are EXCLUDED on purpose —
# echoing back the text the script itself wrote is exactly the circularity E45
# removes. Any oracle step that returned a mock error also fails the gate.

def _read_result_blob(trace: dict) -> str:
    """Lower-cased concatenation of every READ (non-mutating) tool's result in the
    replay. Write tools are left out so a value only grounds if it came from the
    prompt or from data the agent actually read — never from its own write echo."""
    parts = []
    for st in trace["steps"]:
        spec = REGISTRY.get(st["tool"])
        if spec is not None and not spec.mutates:
            parts.append(json.dumps(st.get("raw"), ensure_ascii=False, default=str))
    return " ".join(parts).lower()


def grounding_errors(task: dict, trace: dict) -> list[str]:
    """E45 hard gate. Returns reasons the task's gold is ungrounded (empty => OK):
    a mock-error step, or an asserted value present in neither the prompt nor any
    read-tool result."""
    errs: list[str] = []
    for st in trace["steps"]:
        raw = st.get("raw")
        if isinstance(raw, dict) and "error" in raw:
            errs.append(f"oracle step {st['tool']} returned a mock error "
                        f"({raw['error']!r}) — the step did not really run")
    user = (task.get("user", "") or "").lower()
    blob = _read_result_blob(trace)

    def ungrounded(v: object) -> bool:
        s = str(v).lower().strip()
        return bool(s) and s not in user and s not in blob

    for a in task.get("final_state", []):
        kind = a.get("kind")
        if kind == "answer_contains" and ungrounded(a.get("text", "")):
            errs.append(f"answer_contains {a.get('text', '')!r} is grounded in neither "
                        f"the prompt nor a read-tool result")
        elif kind == "message_posted" and ungrounded(a.get("text_contains", "")):
            errs.append(f"message_posted text_contains {a.get('text_contains', '')!r} is "
                        f"grounded in neither the prompt nor a read-tool result")
        elif kind == "sql_row_exists":
            for lit in _sql_literals(str(a.get("query", ""))):
                if ungrounded(lit):
                    errs.append(f"sql_row_exists value {lit!r} is grounded in neither "
                                f"the prompt nor a read-tool result")
    return errs


# ---- review sheet ----------------------------------------------------------

def review_rows(tasks: list[dict], *, catalog_ids: set[str], dev_tasks: list[dict],
                prior_decisions: dict[str, str] | None = None) -> list[dict]:
    """One row per task for the human review sheet. Besides prompt / expected tools
    / validation / oracle / warnings / decision, each row now carries the full
    reviewable detail (pre-freeze tooling): every assertion WITH its arguments, each
    mock_script step's tool + arguments, the final answer text, and — from the oracle
    replay — a bounded summary of the fixture rows/pages/results each step touched.
    `prior_decisions` (id -> decision) is carried over so regenerating the sheet never
    wipes decisions already filled in an earlier .review.csv."""
    prior = prior_decisions or {}
    # Warn-only flags computed once across the whole set (near-dup pairs + leaks).
    pairs = within_set_flags(tasks)
    partners: dict[str, list[str]] = {}
    for f in pairs:
        partners.setdefault(f["a"], []).append(f"{f['b']} ({f['reasons']})")
        partners.setdefault(f["b"], []).append(f"{f['a']} ({f['reasons']})")

    rows = []
    for t in tasks:
        errs = validate_task(t, catalog_ids=catalog_ids, dev_tasks=dev_tasks)
        trace = None if errs else oracle_trace(t)
        if errs:
            oracle_ok, oracle_why = False, "skipped (invalid schema)"
            gerrs: list[str] = []
            grounding = "SKIP (invalid schema)"
        else:
            oracle_ok, oracle_why = trace["passed"], trace["reason"]
            gerrs = grounding_errors(t, trace)
            grounding = "PASS" if not gerrs else "FAIL: " + " | ".join(gerrs)
        warns = []
        if t.get("id", "") in partners:
            warns.append("near-dup of " + ", ".join(partners[t["id"]]))
        leaks = leak_flags(t)
        if leaks:
            warns.append("names tool id(s): " + ", ".join(leaks))
        script_steps = [s for s in t.get("mock_script", {}).get("steps", []) if s.get("tool")]
        # One "tool arguments" line per scripted step (the oracle's tool calls).
        mock_script_detail = "\n".join(
            f"{s['tool']} {s.get('arguments', '')}" for s in script_steps)
        if trace is not None:
            fixtures_touched = "\n".join(f"{st['tool']} -> {st['result']}" for st in trace["steps"])
            answer = trace["answer"]
        else:
            fixtures_touched = "(skipped: invalid schema — oracle not replayed)"
            answer = _script_answer(t)
        rows.append({
            "id": t.get("id", ""),
            "server": t.get("server", ""),
            "difficulty": t.get("difficulty", ""),
            "role": t.get("role", ""),
            "user": t.get("user", ""),
            "expected_tool_calls": " + ".join(t.get("expected_tool_calls", [])),
            "assertions": " ; ".join(a.get("kind", "?") for a in t.get("final_state", [])),
            # Expanded, reviewable detail:
            "assertions_detail": " ; ".join(_assertion_detail(a) for a in t.get("final_state", [])),
            "mock_script_detail": mock_script_detail,
            "answer": answer,
            "fixtures_touched": fixtures_touched,
            "validation": "PASS" if not errs else "FAIL: " + " | ".join(errs),
            "oracle": "PASS" if oracle_ok else f"FAIL: {oracle_why}",
            "grounding": grounding,           # E45 HARD gate: ungrounded/fabricated gold fails
            "warnings": " | ".join(warns),   # warn-only: does NOT fail validation/freeze
            # keep / fix / drop + reason — filled by the reviewer; carried over on regen.
            "decision": prior.get(t.get("id", ""), ""),
        })
    return rows


def _md_sublist(field: str) -> list[str]:
    """Render a newline-joined review-row field as indented Markdown sub-bullets."""
    return [f"    - {ln}" for ln in field.split("\n")] if field else ["    - (none)"]


def review_markdown(rows: list[dict]) -> str:
    out = ["# D29 candidate-task review sheet", "",
           ("Fill the **decision** field for every task: `keep`, `fix: <why>`, or "
            "`drop: <why>`. Freeze refuses until every task has a decision and no "
            "kept task fails its oracle. Generation/review never saw retrieval or "
            "selection output (anti-bias). Each task below shows its assertions with "
            "arguments, the oracle's scripted tool calls, the final answer, and the "
            "fixture rows/pages/results the oracle actually touched."), ""]
    for r in rows:
        out += [
            f"## {r['id']}  ({r['server']} / {r['difficulty']}, role {r['role'] or '?'})",
            f"- user: {r['user']}",
            f"- expected tools: {r['expected_tool_calls']}",
            f"- assertions (with args): {r['assertions_detail']}",
            "- mock_script (the oracle's tool calls):",
            *_md_sublist(r["mock_script_detail"]),
            "- final answer:",
            *_md_sublist(r["answer"]),
            "- fixtures touched (oracle replay):",
            *_md_sublist(r["fixtures_touched"]),
            f"- validation: {r['validation']}",
            f"- oracle: {r['oracle']}",
            f"- grounding (E45 hard gate): {r['grounding']}",
            f"- warnings (warn-only): {r['warnings'] or 'none'}",
            f"- decision: {r['decision']}",
            "",
        ]
    return "\n".join(out)


# ---- freeze ----------------------------------------------------------------

def check_final_quota(kept: list[dict]) -> list[str]:
    """Return quota mismatches for the kept set against the pinned D29 plan
    (24 tasks; 8/12/4 by difficulty; PRIMARY_QUOTA by server). Empty => exact."""
    errs: list[str] = []
    total, want_total = len(kept), sum(DIFFICULTY_QUOTA.values())
    if total != want_total:
        errs.append(f"total kept {total} != {want_total}")
    diff = dict(Counter(t.get("difficulty") for t in kept))
    if diff != DIFFICULTY_QUOTA:
        errs.append(f"difficulty mix {diff} != {DIFFICULTY_QUOTA}")
    srv = dict(Counter(t.get("server") for t in kept))
    if srv != PRIMARY_QUOTA:
        errs.append(f"per-server mix {srv} != {PRIMARY_QUOTA}")
    return errs


def freeze(tasks: list[dict], decisions: dict[str, str], *, catalog_ids: set[str],
           dev_tasks: list[dict], out_dir: Path = CONFIRMATORY_DIR,
           enforce_quota: bool = False) -> dict:
    """Copy `keep` tasks to the confirmatory dir; write drops.jsonl with a reason
    per dropped task. REFUSES (raises) if any task lacks a decision, a kept task
    fails its oracle or validation, or (enforce_quota) the kept set doesn't hit the
    pinned 24 / 8-12-4 / per-server quota. Returns a summary. `tasks`/`decisions`
    may be merged from several candidate+review files (e.g. original + regen)."""
    by_id = {t["id"]: t for t in tasks}
    missing = [t["id"] for t in tasks if t["id"] not in decisions or not decisions[t["id"]].strip()]
    if missing:
        raise ValueError(f"freeze refused: {len(missing)} task(s) have no reviewer decision: {missing}")

    kept, drops = [], []
    for t in tasks:
        d = decisions[t["id"]].strip()
        verb = d.split(":", 1)[0].strip().lower()
        if verb == "keep":
            errs = validate_task(t, catalog_ids=catalog_ids, dev_tasks=dev_tasks)
            if errs:
                raise ValueError(f"freeze refused: kept task {t['id']!r} fails its gate: "
                                 f"invalid: {'; '.join(errs)}")
            tr = oracle_trace(t)
            if not tr["passed"]:
                raise ValueError(f"freeze refused: kept task {t['id']!r} fails its gate: {tr['reason']}")
            gerrs = grounding_errors(t, tr)   # E45 HARD gate
            if gerrs:
                raise ValueError(f"freeze refused: kept task {t['id']!r} fails the grounding "
                                 f"gate (E45): {'; '.join(gerrs)}")
            kept.append(t)
        else:  # fix / drop both leave the set; record the reason
            drops.append({"id": t["id"], "decision": d})

    if enforce_quota:
        qerrs = check_final_quota(kept)
        if qerrs:
            raise ValueError("freeze refused: final quota check failed across all files: "
                             + "; ".join(qerrs))

    out_dir.mkdir(parents=True, exist_ok=True)
    for t in kept:
        (out_dir / f"{t['id']}.json").write_text(json.dumps(t, indent=2) + "\n", encoding="utf-8")
    (out_dir / "drops.jsonl").write_text(
        "".join(json.dumps(d) + "\n" for d in drops), encoding="utf-8")
    return {"kept": len(kept), "dropped": len(drops), "out_dir": str(out_dir),
            "kept_ids": [t["id"] for t in kept], "by_id_count": len(by_id)}
