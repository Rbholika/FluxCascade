"""Request budget guard, feasibility pre-check and dry-run (STEP-16, docs/07 §7.5).

Three jobs, all reading real numbers from limits.yaml (never guessed — a missing
limit means refuse to run, T6/§7.5):
  * feasibility: does a strategy's estimated prompt fit a provider's TPM / context?
    full_catalog (~42k est tokens) fits neither Groq TPM 8000 nor Ollama ctx 4096,
    so it is marked infeasible, never silently truncated.
  * budget: planned requests (items x turns x conditions x repeats) vs
    FLUX_BENCH_MAX_REAL_REQUESTS and each provider's RPD / account cap.
  * dry-run: the table the human sees before any real call — requests per
    provider, % of RPD, wall-clock at RPM pacing.
Token estimates use the chars/4 method of docs/18 over the real candidate list.
"""
from __future__ import annotations

import json
import os
from functools import cache

from .agent.catalog_tools import full_candidate_tools
from .agent.loop import load_task
from .pricing import _limits
from .scenarios import Scenario, task_paths

DEFAULT_K = 8  # FLUX_RETRIEVE_K default (config.go defaultRetrieveK)


class BudgetError(RuntimeError):
    """Raised to abort a real run that would break a limit or a rule."""


# ---- token estimates (chars/4, docs/18) ------------------------------------

@cache
def _full_catalog_tokens() -> int:
    blob = json.dumps(list(full_candidate_tools()), separators=(",", ":"))
    return (len(blob) + 3) // 4


@cache
def _per_tool_tokens() -> float:
    n = len(full_candidate_tools())
    return _full_catalog_tokens() / n if n else 0.0


def est_prompt_tokens(strategy: str, k: int = DEFAULT_K) -> int:
    """Estimated prompt tokens a strategy sends (tool schemas only; the dominant
    term). full_catalog is the whole catalog; per_task/per_turn ~k tools;
    core_plus_search ~a small core + search_tools."""
    if strategy == "full_catalog":
        return _full_catalog_tokens()
    if strategy == "core_plus_search":
        return int(6 * _per_tool_tokens())
    return int(k * _per_tool_tokens())  # per_task / per_turn


# ---- limits access (refuse on missing) -------------------------------------

def model_limits(provider: str, model: str) -> dict:
    prov = _limits().get("providers", {}).get(provider)
    if not prov:
        raise BudgetError(f"no limits for provider {provider!r} in limits.yaml — refusing to run")
    if prov.get("local"):
        return {"local": True, "context": (prov.get("models", {}).get(model) or {}).get("context")}
    m = (prov.get("models", {}) or {}).get(model)
    if not m or "limits" not in m:
        raise BudgetError(f"no limits for {provider}/{model} in limits.yaml — refusing to run (do not guess)")
    out = dict(m["limits"])
    out["rpd_account_cap"] = prov.get("rpd_account_cap")
    return out


def feasibility(strategy: str, provider: str, model: str, k: int = DEFAULT_K) -> tuple[bool, str]:
    """Can one request of this strategy run on this provider/model? Returns
    (feasible, reason). Never truncates — an oversized prompt is infeasible."""
    est = est_prompt_tokens(strategy, k)
    lim = model_limits(provider, model)
    if lim.get("local"):
        ctx = lim.get("context")
        if ctx and est > ctx:
            return False, f"infeasible: {est} est tokens > {provider} context {ctx}"
        return True, f"feasible: {est} est tokens <= context {ctx}"
    tpm = lim.get("tpm")
    if tpm and est > tpm:
        return False, f"infeasible: {est} est tokens > {provider} TPM {tpm}"
    return True, f"feasible: {est} est tokens <= TPM {tpm}"


# ---- M2 bias guard ---------------------------------------------------------

def query_generator_model() -> str:
    """The model that wrote the query set (limits.yaml role: query_generator).
    M2's scored model MUST differ from it (§7.2)."""
    for prov in _limits().get("providers", {}).values():
        for mid, m in (prov.get("models", {}) or {}).items():
            if (m or {}).get("role") == "query_generator":
                return mid
    return ""


def assert_m2_model_differs(model: str) -> None:
    gen = query_generator_model()
    if gen and model == gen:
        raise BudgetError(
            f"M2 bias guard: scored model {model!r} is the query generator; "
            f"use a different model (§7.2)")


# ---- request planning ------------------------------------------------------

def plan_requests(scn: Scenario) -> dict:
    """Planned real requests for a scenario, per provider, with turns summed from
    each task's max_turns. +1 per task for the per_task /v1/tasks call."""
    tasks = [load_task(p) for p in task_paths(scn)]
    conds = scn.conditions or [None]
    reqs = 0
    for _ in conds:
        for t in tasks:
            reqs += (t.max_turns + 1) * scn.repeats
    provider, model = scn.provider, scn.model
    lim = model_limits(provider, model) if provider else {}
    rpd = lim.get("rpd")
    cap = lim.get("rpd_account_cap")
    rpm = lim.get("rpm")
    wall_min = (reqs / rpm) if rpm else None
    return {"scenario": scn.name, "provider": provider, "model": model,
            "requests": reqs, "rpd": rpd, "rpd_account_cap": cap, "rpm": rpm,
            "pct_rpd": (reqs / rpd * 100) if rpd else None,
            "wall_clock_min": round(wall_min, 1) if wall_min is not None else None,
            "conditions": [c.name if c else "-" for c in conds]}


def max_real_requests() -> int:
    return int(os.getenv("FLUX_BENCH_MAX_REAL_REQUESTS", "60"))


def check_budget(scn: Scenario) -> dict:
    """Raise BudgetError if a real run would break a limit or rule; else return
    the plan. Also enforces synthetic-only data (T6) and the M2 bias guard."""
    if scn.upstream != "real":
        return {"ok": True, "note": "not a real-upstream scenario"}
    tasks = [load_task(p) for p in task_paths(scn)]
    if not all(t.synthetic for t in tasks):
        raise BudgetError("real run refused: a task is not synthetic (T6, only synthetic data to free tiers)")
    if "M2" in scn.metrics and scn.model:
        assert_m2_model_differs(scn.model)
    plan = plan_requests(scn)
    limit = max_real_requests()
    if plan["requests"] > limit:
        raise BudgetError(f"{plan['requests']} planned requests > FLUX_BENCH_MAX_REAL_REQUESTS={limit}")
    if plan["rpd"] and plan["requests"] > plan["rpd"]:
        raise BudgetError(f"{plan['requests']} requests > {scn.provider} RPD {plan['rpd']}")
    if plan["rpd_account_cap"] and plan["requests"] > plan["rpd_account_cap"]:
        raise BudgetError(f"{plan['requests']} requests > {scn.provider} account RPD cap {plan['rpd_account_cap']}")
    plan["ok"] = True
    return plan


def dry_run_table(scn: Scenario) -> str:
    """Human-readable dry run: feasibility per (condition x provider) + the plan."""
    lines = [f"DRY RUN - {scn.name} (upstream={scn.upstream})", ""]
    if scn.upstream == "real" and scn.provider:
        lines.append(f"feasibility ({scn.provider}/{scn.model}):")
        for c in (scn.conditions or []):
            k = int(c.env.get("FLUX_RETRIEVE_K", DEFAULT_K))
            _, reason = feasibility(c.strategy, scn.provider, scn.model, k)
            lines.append(f"  {c.name:16s} {c.strategy:16s} {reason}")
        plan = plan_requests(scn)
        lines += ["", "budget:",
                  f"  provider={plan['provider']} model={plan['model']}",
                  f"  planned requests={plan['requests']}  (cap FLUX_BENCH_MAX_REAL_REQUESTS={max_real_requests()})",
                  f"  RPD={plan['rpd']} account_cap={plan['rpd_account_cap']} "
                  f"-> {plan['pct_rpd']:.1f}% of RPD" if plan["pct_rpd"] is not None else "  RPD=unknown",
                  f"  RPM={plan['rpm']} -> est wall-clock ~{plan['wall_clock_min']} min at RPM pacing"]
    else:
        lines.append("mock/none upstream: no real requests, no budget needed.")
    return "\n".join(lines)
