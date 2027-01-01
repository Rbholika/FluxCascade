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
from .agent.loop import SYSTEM_PROMPT, Task, load_task
from .pricing import _limits
from .scenarios import Scenario, task_paths
from .tools import World, call_tool

DEFAULT_K = 8  # FLUX_RETRIEVE_K default (config.go defaultRetrieveK)
# Real runs cap completions so (a) Ollama's 4096 context has a known reservation
# and (b) Groq TPM accounting (output, incl. gpt-oss reasoning, counts) is bounded.
# Per PROVIDER that GENERATES: Groq gpt-oss needs room for reasoning tokens (1024);
# the tiny local Ollama is kept short (512) to bound failover latency + fit 4096.
PROVIDER_MAX_TOKENS = {"groq": 1024, "gemini": 1024, "ollama": 512}
DEFAULT_MAX_TOKENS = 512


def provider_max_tokens(provider: str) -> int:
    return PROVIDER_MAX_TOKENS.get(provider, DEFAULT_MAX_TOKENS)
# Offloading replaces a tool result over FLUX_OFFLOAD_THRESHOLD bytes with a ref +
# a short projection; config.go defaults (defaultOffloadThreshold/PreviewChars).
DEFAULT_OFFLOAD_THRESHOLD = 4096
# ttft-trace (Part C): the prompt is a synthetic prefix SIZED to clear the provider's
# implicit-cache minimum (so a repeated "warm" prefix can actually be cache-warm),
# plus a tiny user turn; the completion is short so TTFT, not output length, is the
# signal. TRACE_PROMPT_TOKENS is the DEFAULT prefix size (the scenario's prefix_tokens
# knob overrides it): 2048 = the documented implicit-cache minimum for the 2.5
# Flash-Lite line, the closest verifiable anchor for gemini-3.5-flash-lite (docs/08
# VERIFY V15). TRACE_USER_TOKENS covers the fixed "reply OK" user turn.
TRACE_PROMPT_TOKENS = 2048  # default synthetic prefix size (prefix_tokens knob)
TRACE_USER_TOKENS = 16      # the small fixed user turn
TRACE_MAX_TOKENS = 16       # short completion cap for the trace requests
OFFLOAD_PREVIEW_CHARS = 200
OFFLOAD_REF_OVERHEAD_CHARS = 120  # ref id + projection wrapper the gateway inserts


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


def _tok(s: str) -> int:
    return (len(s) + 3) // 4  # chars/4 (docs/18)


def offload_params(env: dict | None) -> tuple[bool, int]:
    """(offloading_on, threshold_bytes) from a condition's env. Offloading is ON
    by default (config.go default 4096); a threshold <= 0 disables it."""
    raw = (env or {}).get("FLUX_OFFLOAD_THRESHOLD")
    thr = int(raw) if raw not in (None, "") else DEFAULT_OFFLOAD_THRESHOLD
    return (thr > 0, thr)


def est_task_turn_tokens(task: Task, strategy: str, k: int = DEFAULT_K, *,
                         offload_on: bool = True,
                         threshold: int = DEFAULT_OFFLOAD_THRESHOLD) -> tuple[int, int]:
    """Estimate (worst-case single-turn prompt tokens, total prompt tokens over all
    turns) for a task, walking its reference solution path (mock_script) so the
    growing history and tool outputs are counted — not just the first turn (§7.5).

    The figure models the UPSTREAM prompt: a tool result over `threshold` bytes is
    replaced by a ref + projection when offloading is on (what the gateway actually
    sends), so this is the number that must fit TPM / Ollama context. Completion
    tokens are small and omitted (prompt tokens dominate, docs/18)."""
    base = _tok(SYSTEM_PROMPT) + _tok(task.user)
    tools_tok = est_prompt_tokens(strategy, k)
    steps = task.raw.get("mock_script", {}).get("steps", [])
    world = World()
    history = 0
    # turn 1: system + user + tools, no history yet
    max_turn = total = base + tools_tok
    for st in steps:
        tool = st.get("tool")
        if not tool:  # a final text turn: prompt is base+tools+all history so far
            turn = base + tools_tok + history
            max_turn, total = max(max_turn, turn), total + turn
            continue
        raw_args = st.get("arguments", {}) or {}
        # script args are the OpenAI wire form (a JSON string); parse to a dict
        args = json.loads(raw_args) if isinstance(raw_args, str) else raw_args
        call_tok = _tok(tool) + _tok(json.dumps(args)) + 8  # assistant tool_call msg
        res = call_tool(world, tool, args)  # throwaway world; deterministic sizes
        blob = json.dumps(res, separators=(",", ":"))
        nbytes = len(blob.encode("utf-8"))
        if offload_on and nbytes > threshold:
            res_tok = _tok("x" * (OFFLOAD_PREVIEW_CHARS + OFFLOAD_REF_OVERHEAD_CHARS))
        else:
            res_tok = _tok(blob)
        history += call_tok + res_tok
        turn = base + tools_tok + history  # the model's next turn sees this history
        max_turn, total = max(max_turn, turn), total + turn
    return max_turn, total


def est_turn1_tokens(task: Task, strategy: str, k: int = DEFAULT_K) -> int:
    """Prompt tokens for a SINGLE first turn (system + user + tool schemas), no
    history. This is the whole prompt a failover_tax call sends: that scenario
    issues one chat per call, never the multi-turn agent loop, so the grown
    worst-turn figure (est_task_turn_tokens) would over-count it (fix #5)."""
    return _tok(SYSTEM_PROMPT) + _tok(task.user) + est_prompt_tokens(strategy, k)


def feasibility_task(task: Task, strategy: str, provider: str, model: str,
                     k: int = DEFAULT_K, *, offload_on: bool = True,
                     threshold: int = DEFAULT_OFFLOAD_THRESHOLD,
                     reserve: int = 0) -> tuple[bool, str, int]:
    """Per-turn feasibility for one task on one provider: worst-case turn PLUS the
    completion reservation (`reserve` = max_tokens) must fit TPM (hosted; output
    counts) or context (Ollama; ctx must hold prompt + max_tokens). Never
    truncates — over the limit is infeasible (no reliance on context-shift, §7.5)."""
    max_turn, _ = est_task_turn_tokens(task, strategy, k, offload_on=offload_on, threshold=threshold)
    need = max_turn + reserve
    lim = model_limits(provider, model)
    if lim.get("local"):
        ctx = lim.get("context")
        if ctx and need > ctx:
            return False, f"infeasible: worst turn {max_turn}+{reserve} tok > {provider} context {ctx}", max_turn
        return True, f"feasible: worst turn {max_turn}+{reserve} tok <= context {ctx}", max_turn
    tpm = lim.get("tpm")
    if tpm and need > tpm:
        return False, f"infeasible: worst turn {max_turn}+{reserve} tok > {provider} TPM {tpm}", max_turn
    return True, f"feasible: worst turn {max_turn}+{reserve} tok <= TPM {tpm}", max_turn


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
    """Planned real requests + token budget for a scenario, per condition.

    Per request counting: (max_turns + 1) per task (the +1 is the /v1/tasks call),
    times repeats, but only for FEASIBLE (task x strategy x provider) cells —
    infeasible tasks are listed, never run. Token totals come from the per-turn
    model so we can check TPD and compute the effective req/min after TPM (which,
    for a small TPM like Groq's 8000, is the real throttle, not RPM)."""
    tasks = [load_task(p) for p in task_paths(scn)]
    provider, model = scn.provider, scn.model
    lim = model_limits(provider, model) if provider else {}
    rpm = lim.get("rpm")
    tpm = lim.get("tpm")
    if scn.kind == "failover_tax" and provider:
        return _plan_failover_tax(scn, tasks, provider, model, lim, rpm, tpm)
    if scn.kind == "ttft_trace":
        return _plan_ttft_trace(scn, lim, rpm, tpm)
    conds = scn.conditions or [None]
    backup_lim = model_limits(scn.backup, _backup_model_id(scn.backup)) if scn.backup else None
    # The provider that GENERATES decides max_tokens: a forced-failover scenario
    # (failover_tax) is served by the backup (Ollama), everything else by the primary.
    serving = scn.backup if (scn.kind == "failover_tax" and scn.backup) else provider
    serving_mt = provider_max_tokens(serving)

    total_reqs = total_tokens = 0
    wall_min = 0.0
    cond_rows = []
    for c in conds:
        strat = c.strategy if c else scn.strategy
        k = int(c.env.get("FLUX_RETRIEVE_K", DEFAULT_K)) if c else DEFAULT_K
        offload_on, thr = offload_params(c.env if c else {})
        c_reqs = c_tokens = 0
        max_req_tok = 0
        infeasible = []
        for t in tasks:
            okp, reasonp, mt = feasibility_task(t, strat, provider, model, k,
                                                offload_on=offload_on, threshold=thr,
                                                reserve=serving_mt)
            okb = True
            if backup_lim is not None:
                okb, reasonb, _ = feasibility_task(t, strat, scn.backup, _backup_model_id(scn.backup),
                                                   k, offload_on=offload_on, threshold=thr,
                                                   reserve=serving_mt)
            if not okp:
                infeasible.append((t.id, reasonp)); continue
            if not okb:
                infeasible.append((t.id, reasonb)); continue
            _, tot = est_task_turn_tokens(t, strat, k, offload_on=offload_on, threshold=thr)
            nreq = (t.max_turns + 1) * scn.repeats
            c_reqs += nreq
            c_tokens += (tot + serving_mt * (t.max_turns + 1)) * scn.repeats  # + output budget
            max_req_tok = max(max_req_tok, mt + serving_mt)  # output counts toward TPM
        # effective req/min = min(RPM, TPM / worst-request-tokens); the tighter wins
        eff_rpm = rpm
        if tpm and max_req_tok:
            eff_rpm = min(rpm or 1e9, tpm / max_req_tok)
        cond_wall = (c_reqs / eff_rpm) if eff_rpm else None
        if cond_wall:
            wall_min += cond_wall
        total_reqs += c_reqs
        total_tokens += c_tokens
        cond_rows.append({"name": c.name if c else "-", "strategy": strat,
                          "requests": c_reqs, "tokens": c_tokens, "offload_on": offload_on,
                          "max_req_tokens": max_req_tok,
                          "eff_rpm": round(eff_rpm, 2) if eff_rpm else None,
                          "infeasible": infeasible})
    rpd, tpd, cap = lim.get("rpd"), lim.get("tpd"), lim.get("rpd_account_cap")
    return {"scenario": scn.name, "provider": provider, "model": model, "serving": serving,
            "requests": total_reqs, "tokens": total_tokens, "max_tokens": serving_mt,
            "rpd": rpd, "tpd": tpd, "rpd_account_cap": cap, "rpm": rpm, "tpm": tpm,
            "pct_rpd": (total_reqs / rpd * 100) if rpd else None,
            "pct_tpd": (total_tokens / tpd * 100) if tpd else None,
            "wall_clock_min": round(wall_min, 1) if wall_min else None,
            "conditions": cond_rows}


def _plan_ttft_trace(scn: Scenario, lim: dict, rpm, tpm) -> dict:
    """Request plan for a ttft-trace collection run (Part C): a fixed `requests`
    count of tiny synthetic prompts, no tasks. Each request costs a small prompt +
    a short completion, counted against the M2 model's RPD/TPD/RPM so the budget
    guard stops a run that would exceed a free-tier limit (the ~200 requests also
    exceed the default request cap, so the run needs FLUX_BENCH_MAX_REAL_REQUESTS
    raised — which is the point of the guard)."""
    n = scn.requests
    # Real per-request size: the sized synthetic prefix (prefix_tokens) + the fixed
    # user turn + the short completion. The prefix dominates now that it must clear
    # the implicit-cache minimum.
    per_req = scn.prefix_tokens + TRACE_USER_TOKENS + TRACE_MAX_TOKENS
    total_tokens = n * per_req
    eff_rpm = rpm
    if tpm and per_req:
        eff_rpm = min(rpm or 1e9, tpm / per_req)
    wall = round(n / eff_rpm, 1) if eff_rpm else None
    rpd, tpd, cap = lim.get("rpd"), lim.get("tpd"), lim.get("rpd_account_cap")
    cond = [{"name": "trace", "strategy": f"{int(scn.cold_frac * 100)}% cold",
             "requests": n, "tokens": total_tokens, "offload_on": False,
             "max_req_tokens": per_req, "eff_rpm": round(eff_rpm, 2) if eff_rpm else None,
             "infeasible": []}]
    return {"scenario": scn.name, "provider": scn.provider, "model": scn.model,
            "serving": scn.provider, "requests": n, "tokens": total_tokens,
            "max_tokens": TRACE_MAX_TOKENS,  # the trace sends 16, not provider_max_tokens (E39)
            "rpd": rpd, "tpd": tpd, "rpd_account_cap": cap, "rpm": rpm, "tpm": tpm,
            "pct_rpd": (n / rpd * 100) if rpd else None,
            "pct_tpd": (total_tokens / tpd * 100) if tpd else None,
            "wall_clock_min": wall, "conditions": cond}


def _plan_failover_tax(scn: Scenario, tasks: list[Task], provider: str, model: str,
                       lim: dict, rpm, tpm) -> dict:
    """Request plan for a failover_tax scenario, where the primary is CHAOS-forced to
    429 on the measured turns. The chaos decorator rejects at the gateway BEFORE the
    upstream call, so those 429'd turns (2 per task: cold+warm) and the one warm-up
    turn NEVER reach the primary's real API — only the per-task baseline does. So the
    primary's RPD/TPD/RPM budget counts baselines only; the forced-failover turns are
    served by the unlimited local backup and are reported separately (fix #5)."""
    strat = scn.strategy
    primary_mt = provider_max_tokens(provider)          # baseline is served by the primary
    backup_mt = provider_max_tokens(scn.backup) if scn.backup else DEFAULT_MAX_TOKENS
    backup_lim = model_limits(scn.backup, _backup_model_id(scn.backup)) if scn.backup else None
    feasible = 0
    base_tokens = 0
    max_req_tok = 0
    infeasible: list[tuple[str, str]] = []
    for t in tasks:
        turn1 = est_turn1_tokens(t, strat)
        if tpm and turn1 + primary_mt > tpm:
            infeasible.append((t.id, (f"infeasible: baseline turn {turn1}+{primary_mt} tok "
                                      f"> {provider} TPM {tpm}"))); continue
        if backup_lim is not None:
            ctx = backup_lim.get("context")
            if ctx and turn1 + backup_mt > ctx:
                infeasible.append((t.id, (f"infeasible: failover turn {turn1}+{backup_mt} tok "
                                          f"> {scn.backup} context {ctx}"))); continue
        feasible += 1
        base_tokens += (turn1 + primary_mt) * scn.repeats
        max_req_tok = max(max_req_tok, turn1 + primary_mt)
    reqs = feasible * scn.repeats                         # baselines reaching the primary
    backup_reqs = (1 + 2 * feasible) * scn.repeats        # warm-up + cold + warm, on the backup
    eff_rpm = rpm
    if tpm and max_req_tok:
        eff_rpm = min(rpm or 1e9, tpm / max_req_tok)
    wall = round(reqs / eff_rpm, 1) if eff_rpm else None
    rpd, tpd, cap = lim.get("rpd"), lim.get("tpd"), lim.get("rpd_account_cap")
    note = (f"failover_tax: chaos forces the {2 * feasible} measured turns (+1 warm-up) to 429 at "
            f"the gateway, so they never reach {provider}; the {backup_reqs} forced-failover "
            f"turns are served by {scn.backup or 'backup'} (no rate limit). Only the {reqs} "
            f"per-task baseline turns consume {provider} budget.")
    cond_rows = [{"name": "baseline", "strategy": strat, "requests": reqs, "tokens": base_tokens,
                  "offload_on": True, "max_req_tokens": max_req_tok,
                  "eff_rpm": round(eff_rpm, 2) if eff_rpm else None, "infeasible": infeasible}]
    return {"scenario": scn.name, "provider": provider, "model": model, "serving": provider,
            "requests": reqs, "tokens": base_tokens, "max_tokens": primary_mt,
            "rpd": rpd, "tpd": tpd, "rpd_account_cap": cap, "rpm": rpm, "tpm": tpm,
            "pct_rpd": (reqs / rpd * 100) if rpd else None,
            "pct_tpd": (base_tokens / tpd * 100) if tpd else None,
            "wall_clock_min": wall, "conditions": cond_rows,
            "backup_requests": backup_reqs, "note": note}


def _backup_model_id(backup: str) -> str:
    if not backup:
        return ""
    prov = _limits().get("providers", {}).get(backup, {})
    return next(iter(prov.get("models", {})), "")


def int_env(name: str, default: int) -> int:
    """Parse an integer env var. An unset var — OR one set to empty/whitespace, which
    a shell leaves behind after `export X=` or `X= cmd` — is treated as UNSET and
    returns the default (incident [E38]: `int("")` used to crash the budget guard).
    A set-but-non-integer value is a clear, named error, not a bare ValueError."""
    raw = os.getenv(name)
    if raw is None or raw.strip() == "":
        return default
    try:
        return int(raw.strip())
    except ValueError:
        raise BudgetError(f"{name}={raw!r} is not an integer") from None


def max_real_requests() -> int:
    return int_env("FLUX_BENCH_MAX_REAL_REQUESTS", 60)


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
    if plan["tpd"] and plan["tokens"] > plan["tpd"]:
        raise BudgetError(f"{plan['tokens']} est tokens > {scn.provider} TPD {plan['tpd']}")
    plan["ok"] = True
    return plan


def dry_run_table(scn: Scenario) -> str:
    """Human-readable dry run: per-turn feasibility per (task x condition x provider)
    + the request/token budget the human reviews before any real call (§7.5)."""
    lines = [f"DRY RUN - {scn.name} (upstream={scn.upstream})", ""]
    if not (scn.upstream == "real" and scn.provider):
        lines.append("mock/none upstream: no real requests, no budget needed.")
        return "\n".join(lines)

    plan = plan_requests(scn)
    bck = f" + backup {scn.backup}/{_backup_model_id(scn.backup)} (ctx)" if scn.backup else ""
    lines.append(f"per-turn feasibility ({scn.provider}/{scn.model}{bck}):")
    for cr in plan["conditions"]:
        on = "ON" if cr["offload_on"] else "OFF"
        state = "INFEASIBLE" if cr["infeasible"] else "feasible"
        lines.append(f"  {cr['name']:16s} {cr['strategy']:16s} offload={on:3s} "
                     f"worst-turn={cr['max_req_tokens']} tok -> {state}")
        for tid, reason in cr["infeasible"]:
            lines.append(f"      - {tid}: {reason}")
    pct_rpd = f"{plan['pct_rpd']:.1f}% of RPD" if plan["pct_rpd"] is not None else "RPD unknown"
    pct_tpd = f"{plan['pct_tpd']:.1f}% of TPD" if plan["pct_tpd"] is not None else "no TPD limit"
    eff = [cr["eff_rpm"] for cr in plan["conditions"] if cr["eff_rpm"]]
    eff_lo = min(eff) if eff else plan["rpm"]
    lines += ["", "budget:",
              f"  provider={plan['provider']} model={plan['model']}",
              f"  planned requests={plan['requests']}  (cap FLUX_BENCH_MAX_REAL_REQUESTS={max_real_requests()})",
              (f"  max_tokens per request={plan.get('max_tokens', provider_max_tokens(plan['serving']))} "
               f"(generated by {plan['serving']}; reserved in feasibility + TPM)"),
              f"  est total tokens (prompt+output)={plan['tokens']}",
              f"  RPD={plan['rpd']} account_cap={plan['rpd_account_cap']} -> {pct_rpd}",
              f"  TPD={plan['tpd']} -> {pct_tpd}",
              f"  RPM={plan['rpm']} TPM={plan['tpm']} -> effective ~{eff_lo} req/min after TPM pacing",
              f"  est wall-clock ~{plan['wall_clock_min']} min (RPM+TPM paced)"]
    if plan.get("backup_requests") is not None:
        lines.append(f"  backup requests (no rate limit)={plan['backup_requests']}")
    if plan.get("note"):
        lines += ["", f"  note: {plan['note']}"]
    return "\n".join(lines)
