"""Run scenarios and write result files (STEP-16, docs/07 §7.3-§7.6).

For a mock run the runner owns the stack: one shared MockServer, then a fresh
GatewayStack per condition (chaos/offload are gateway config). Rows are built by
results.result_row and written one file per scenario. Real scenarios go through
the budget guard and are driven in STEP-17; here `run` on a real scenario only
prints the dry run unless --go is given (and even then, STEP-17 wiring provides
the real provider env).
"""
from __future__ import annotations

import os
from dataclasses import dataclass

from . import budget, results, scenarios
from .agent.catalog_tools import full_candidate_tools
from .agent.client import GatewayClient, Pacer
from .agent.loop import ROLE_KEYS, load_task, run_task
from .retrieval_eval import run as retrieval_run
from .scenarios import (
    TASKS_DIR,
    Scenario,
)
from .stack import GatewayStack, MockServer

BASE_URL = "http://127.0.0.1:8080"


@dataclass
class ScenarioResult:
    scenario: str
    out_path: str
    n_rows: int
    note: str = ""


def _condition_env(scn: Scenario, cond) -> dict:
    """Gateway env for a condition: base + provider set + per-condition env + chaos."""
    psets = scenarios.provider_sets()
    env = dict(scenarios.base_env())
    env["FLUX_PROVIDERS"] = psets[cond.providers]
    env.update(cond.env)
    if cond.chaos:
        env["FLUX_CHAOS"] = cond.chaos
        env.setdefault("FLUX_CHAOS_SEED", str(scn.seed))
    return env


def run_agent_scenario(scn: Scenario, sha: str, ts: str, dirty: bool) -> ScenarioResult:
    cfg_hash = results.config_hash(scenarios.resolved_config(scn))
    tasks = [load_task(p) for p in scenarios.task_paths(scn)]
    rows: list[dict] = []
    with MockServer(TASKS_DIR):
        for cond in scn.conditions:
            with GatewayStack(_condition_env(scn, cond), BASE_URL):
                for task in tasks:
                    key = ROLE_KEYS[task.role]
                    for _ in range(scn.repeats):
                        with GatewayClient(BASE_URL, key) as client:
                            run = run_task(client, task, strategy=cond.strategy,
                                           upstream="mock", seed=scn.seed)
                        rows.append(results.result_row(
                            run, scenario=scn.name, cfg_hash=cfg_hash, seed=scn.seed,
                            sha=sha, ts=ts, condition=cond.name, dirty=dirty))
    out = results.write_rows(rows, scenario=scn.name, sha=sha, ts=ts, dirty=dirty)
    return ScenarioResult(scn.name, str(out), len(rows))


def run_failover_tax(scn: Scenario, sha: str, ts: str, dirty: bool) -> ScenarioResult:
    """M7: one turn with vs without failover, differenced; cold & warm backup (D27).

    On a mock upstream there is no server-side prefix cache, so cold and warm are
    structurally identical and labeled as such — the real cold/warm gap (Groq →
    Ollama) is measured in STEP-17. What this proves here is the mechanism: a
    failover costs a first-turn token/latency delta, recorded, never blended."""
    cfg_hash = results.config_hash(scenarios.resolved_config(scn))
    psets = scenarios.provider_sets()
    tasks = [load_task(p) for p in scenarios.task_paths(scn)]
    tools = list(full_candidate_tools())
    rows: list[dict] = []

    def one_turn(env: dict, task) -> dict:
        key = ROLE_KEYS[task.role]
        with GatewayStack(env, BASE_URL), GatewayClient(BASE_URL, key) as client:
            sid = f"s-{task.id}-fotax"
            res = client.chat(
                [{"role": "user", "content": f"{task.user} [fluxbench:{task.id}]"}],
                tools, strategy=scn.strategy, session_id=sid)
            return {"in": int(res.usage.get("prompt_tokens", 0) or 0),
                    "out": int(res.usage.get("completion_tokens", 0) or 0),
                    "ms": res.latency_ms, "provider": res.headers.get("provider", ""),
                    "failover": res.headers.get("failover", "0")}

    base_env_single = {**scenarios.base_env(), "FLUX_PROVIDERS": psets["single"]}
    fail_env = {**scenarios.base_env(), "FLUX_PROVIDERS": psets[scn.providers],
                "FLUX_CHAOS": scn.chaos, "FLUX_CHAOS_SEED": str(scn.seed)}

    with MockServer(TASKS_DIR):
        for task in tasks:
            base = one_turn(base_env_single, task)
            for cache_state in (scn.backup_cache or ["cold"]):
                fo = one_turn(fail_env, task)
                tax_tokens = fo["in"] - base["in"]
                tax_ms = round(fo["ms"] - base["ms"], 2)
                row = {
                    "ts": ts, "git_sha": sha, "scenario": scn.name, "config_hash": cfg_hash,
                    "seed": scn.seed, "upstream": "mock", "synthetic": True,
                    "item_id": task.id, "strategy": scn.strategy, "condition": f"failover_{cache_state}",
                    "turns": 1, "input_tokens": fo["in"], "output_tokens": fo["out"],
                    "cached_input_tokens": 0, "list_price_usd": None,
                    "latency_ms": {"p_turn": [fo["ms"]], "retrieval": {}},
                    "failover": {"happened": fo["failover"] != "0", "from": "mock-openai",
                                 "to": fo["provider"], "backup_cache": cache_state,
                                 "tax": {"tokens": tax_tokens, "ms": tax_ms, "usd": None,
                                         "dropped_blocks": 0}},
                    "baseline": {"input_tokens": base["in"], "ms": base["ms"],
                                 "provider": base["provider"]},
                    "tools_sent": 0, "prefix_changes": 0, "offloaded_bytes": 0, "deref_hops": 0,
                    "success": True, "assertion_failures": [], "unauthorized_visible": 0, "errors": [],
                }
                if dirty:
                    row["dirty"] = True
                rows.append(row)
    out = results.write_rows(rows, scenario=scn.name, sha=sha, ts=ts, dirty=dirty)
    return ScenarioResult(scn.name, str(out), len(rows),
                          note="cold==warm on mock (no server-side cache); real gap in STEP-17")


# ---- real-provider execution (STEP-17) -------------------------------------

# API-key env var per provider (docs/08 convention; the gateway resolves the
# NAME to the secret the user exports — the key never passes through the bench).
KEY_ENV = {"groq": "GROQ_API_KEY", "gemini": "GEMINI_API_KEY"}


def _provider_spec(provider: str, model: str) -> str:
    """A FLUX_PROVIDERS entry for a real provider, built from limits.yaml so the
    base_url/wire/completions_path are the cited ones (never invented)."""
    from .pricing import _limits
    prov = _limits()["providers"][provider]
    parts = [f"name={provider}", f"wire={prov['wire']}", f"url={prov['base_url']}", f"model={model}"]
    if prov.get("completions_path"):
        parts.append(f"path={prov['completions_path']}")
    if provider in KEY_ENV:
        parts.append(f"key={KEY_ENV[provider]}")
    return ",".join(parts)


def _backup_model(backup: str) -> str:
    from .pricing import _limits
    return next(iter(_limits()["providers"][backup].get("models", {})), "")


def _real_env(scn: Scenario, cond, chaos: str = "") -> dict:
    specs = [_provider_spec(scn.provider, scn.model)]
    if scn.backup:
        specs.append(_provider_spec(scn.backup, _backup_model(scn.backup)))
    env = dict(scenarios.base_env())
    env["FLUX_PROVIDERS"] = ";".join(specs)
    if chaos:
        env["FLUX_CHAOS"] = chaos
        env["FLUX_CHAOS_SEED"] = str(scn.seed)
    if cond is not None:
        env.update(cond.env)
    return env


def _primary_rpm(scn: Scenario) -> int:
    lim = budget.model_limits(scn.provider, scn.model)
    return int(lim.get("rpm", 0) or 0)


def run_real_agent(scn: Scenario, sha: str, ts: str, dirty: bool) -> ScenarioResult:
    """Run the agent against a real provider, one request at a time, RPM-paced.
    Infeasible (strategy x provider) cells are recorded as infeasible rows, never
    truncated (§7.5). real-free-tier forces failover with a seeded 429 on the
    primary so the Groq->Ollama path is exercised deterministically in a tiny run."""
    cfg_hash = results.config_hash(scenarios.resolved_config(scn))
    tasks = [load_task(p) for p in scenarios.task_paths(scn)]
    pacer = Pacer(_primary_rpm(scn))
    # The backup (Ollama) is a natural-failover safety net; we do NOT force a 429,
    # so Groq actually runs and its real tool-use/tokens/completion are measured.
    # A forced Groq->Ollama failover (for the M7 cold/warm tax) is opt-in via
    # FLUX_BENCH_FORCE_FAILOVER=1 (documented in STEP-17).
    chaos = "groq:p429=1.0,retry_after_s=1" if (scn.backup and os.getenv("FLUX_BENCH_FORCE_FAILOVER") == "1") else ""
    rows: list[dict] = []
    for cond in scn.conditions:
        k = int(cond.env.get("FLUX_RETRIEVE_K", budget.DEFAULT_K))
        ok, reason = budget.feasibility(cond.strategy, scn.provider, scn.model, k)
        if not ok:
            rows.append({"ts": ts, "git_sha": sha, "scenario": scn.name, "config_hash": cfg_hash,
                         "seed": scn.seed, "upstream": scn.provider, "synthetic": True,
                         "item_id": "-", "strategy": cond.strategy, "condition": cond.name,
                         "infeasible": True, "errors": [reason], **({"dirty": True} if dirty else {})})
            continue
        with GatewayStack(_real_env(scn, cond, chaos), BASE_URL):
            for task in tasks:
                key = ROLE_KEYS[task.role]
                for _ in range(scn.repeats):
                    with GatewayClient(BASE_URL, key, pacer=pacer) as client:
                        run = run_task(client, task, strategy=cond.strategy,
                                       upstream=scn.provider, seed=scn.seed)
                    # M6 completion-under-failover here; a clean cold/warm M7 tax
                    # is a separate paired measurement (do not fabricate a cache state).
                    rows.append(results.result_row(
                        run, scenario=scn.name, cfg_hash=cfg_hash, seed=scn.seed, sha=sha,
                        ts=ts, condition=cond.name, dirty=dirty, backup_cache=None))
    out = results.write_rows(rows, scenario=scn.name, sha=sha, ts=ts, dirty=dirty)
    return ScenarioResult(scn.name, str(out), len(rows))


def run_retrieval_scenario(scn: Scenario, dirty: bool) -> ScenarioResult:
    res = retrieval_run(dirty=dirty)  # writes its own file + schema
    return ScenarioResult(scn.name, res["out_path"], res["n"], note="delegated to retrieval_eval")


def run_scenario(name: str, *, dry_run: bool = False, allow_dirty: bool = False,
                 go: bool = False) -> list[ScenarioResult]:
    scn = scenarios.load(name)
    if scn.kind == "meta":
        out = []
        for sub in scn.includes:
            out += run_scenario(sub, dry_run=dry_run, allow_dirty=allow_dirty, go=go)
        return out

    # Real-upstream runs: always show the plan; run only with an explicit --go
    # (the human "run" gate). The budget guard still aborts if over limit.
    if scn.upstream == "real":
        print(budget.dry_run_table(scn))
        if dry_run or not go:
            if not go and not dry_run:
                print("\n(real run: pass --go to execute after reviewing the plan above)")
            return []
        budget.check_budget(scn)  # raises if over budget / non-synthetic / M2 bias
        dirty = results.tree_dirty()
        if dirty and not allow_dirty:
            raise RuntimeError("refusing to run on a dirty tree; commit or pass --allow-dirty")
        sha, ts = results.git_sha(), results.now_iso()
        return [run_real_agent(scn, sha, ts, dirty)]

    if dry_run:
        print(budget.dry_run_table(scn))
        return []

    dirty = results.tree_dirty()
    if dirty and not allow_dirty:
        raise RuntimeError("refusing to run: git tree is dirty (a result's git_sha must name "
                           "committed code). Commit, or pass --allow-dirty for a scratch run.")
    sha, ts = results.git_sha(), results.now_iso()

    if scn.kind == "retrieval":
        return [run_retrieval_scenario(scn, dirty)]
    if scn.kind == "failover_tax":
        return [run_failover_tax(scn, sha, ts, dirty)]
    return [run_agent_scenario(scn, sha, ts, dirty)]
