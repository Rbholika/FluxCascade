"""Run scenarios and write result files (STEP-16, docs/07 §7.3-§7.6).

For a mock run the runner owns the stack: one shared MockServer, then a fresh
GatewayStack per condition (chaos/offload are gateway config). Rows are built by
results.result_row and written one file per scenario. Real scenarios go through
the budget guard and are driven in STEP-17; here `run` on a real scenario only
prints the dry run unless --go is given (and even then, STEP-17 wiring provides
the real provider env).
"""
from __future__ import annotations

import secrets
import subprocess
import time
from dataclasses import dataclass
from pathlib import Path

from . import budget, results, scenarios
from .agent.catalog_tools import full_candidate_tools
from .agent.client import GatewayClient, Pacer
from .agent.loop import ROLE_KEYS, SYSTEM_PROMPT, load_task, run_task
from .retrieval_eval import run as retrieval_run
from .scenarios import (
    TASKS_DIR,
    Scenario,
)
from .stack import GatewayStack, MockServer

BASE_URL = "http://127.0.0.1:8080"

# Per-condition gateway logs land here (gitignored), so an upstream failure in a
# real run (e.g. a Gemini 4xx) is debuggable after the fact. The gateway never
# logs request bodies or keys (gateway-go CLAUDE.md), so these are safe to keep.
LOGS_DIR = Path(__file__).resolve().parents[1] / "results" / "logs"


def _gw_log(scenario: str, condition: str) -> Path:
    return LOGS_DIR / f"{scenario}_{condition}.log"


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
            with GatewayStack(_condition_env(scn, cond), BASE_URL, log_path=_gw_log(scn.name, cond.name)):
                for task in tasks:
                    key = ROLE_KEYS[task.role]
                    for _ in range(scn.repeats):
                        with GatewayClient(BASE_URL, key) as client:
                            run = run_task(client, task, strategy=cond.strategy,
                                           upstream="mock", seed=scn.seed)
                        rows.append(results.result_row(
                            run, scenario=scn.name, cfg_hash=cfg_hash, seed=scn.seed,
                            sha=sha, ts=ts, condition=cond.name, dirty=dirty,
                            chaos_injected=bool(cond.chaos)))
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
        with GatewayStack(env, BASE_URL, log_path=_gw_log(scn.name, task.id)), GatewayClient(BASE_URL, key) as client:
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


def _ensure_obs() -> None:
    """Best-effort: bring up the compose `obs` profile (Jaeger) before a real run so
    the gateway's OTLP spans have a collector (_real_env points the gateway at 4318).
    Never aborts the run — if docker is unavailable the run still works, just without
    spans; we print a note so a missing collector isn't silently mistaken for a bug."""
    try:
        r = subprocess.run(["docker", "compose", "--profile", "obs", "up", "-d", "--wait", "jaeger"],
                           capture_output=True, text=True, timeout=120, check=False)
        if r.returncode != 0:
            print(f"(obs) could not start Jaeger; real run will have no spans: {r.stderr.strip()[:200]}")
    except (OSError, subprocess.SubprocessError) as e:
        print(f"(obs) docker unavailable; real run will have no spans: {e}")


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
    # Real runs export OTel spans to the compose `obs` Jaeger (OTLP/HTTP on 4318). The
    # gateway's exporter is a no-op unless this is set (telemetry/otel.go), so without
    # it a real run has no spans to decompose a slow turn with (the gap STEP-21 hit).
    env.setdefault("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:4318")
    if chaos:
        env["FLUX_CHAOS"] = chaos
        env["FLUX_CHAOS_SEED"] = str(scn.seed)
    if cond is not None:
        env.update(cond.env)
    return env


def _primary_rpm(scn: Scenario) -> int:
    lim = budget.model_limits(scn.provider, scn.model)
    return int(lim.get("rpm", 0) or 0)


def _primary_tpm(scn: Scenario) -> int:
    lim = budget.model_limits(scn.provider, scn.model)
    return int(lim.get("tpm", 0) or 0)


def _infeasible_row(scn, sha, ts, cfg_hash, cond_name, strategy, item_id, reason, dirty):
    return {"ts": ts, "git_sha": sha, "scenario": scn.name, "config_hash": cfg_hash,
            "seed": scn.seed, "upstream": scn.provider, "synthetic": True,
            "item_id": item_id, "strategy": strategy, "condition": cond_name,
            "infeasible": True, "errors": [reason], **({"dirty": True} if dirty else {})}


def run_real_agent(scn: Scenario, sha: str, ts: str, dirty: bool) -> ScenarioResult:
    """Run the agent against a real provider, one request at a time, RPM/TPM-paced.
    Feasibility is checked PER TURN PER TASK (worst-case turn, §7.5): an over-limit
    (task x strategy x provider) cell is recorded infeasible and skipped, never
    truncated. The backup is a natural-failover safety net; a 429 that survives the
    retry is recorded rate_limited and excluded from M2/M6 (not a task failure)."""
    cfg_hash = results.config_hash(scenarios.resolved_config(scn))
    tasks = [load_task(p) for p in scenarios.task_paths(scn)]
    pacer = Pacer(_primary_rpm(scn), _primary_tpm(scn))
    rows: list[dict] = []
    mt = budget.provider_max_tokens(scn.provider)  # primary generates on the happy path
    local_ctx = 0
    if scn.backup:
        blim = budget.model_limits(scn.backup, _backup_model(scn.backup))
        local_ctx = int(blim.get("context", 0) or 0)
    for cond in scn.conditions:
        k = int(cond.env.get("FLUX_RETRIEVE_K", budget.DEFAULT_K))
        offload_on, thr = budget.offload_params(cond.env)
        # Tool-schema tokens only; run_task now adds the live grown history per turn
        # (history-aware pacing), so system/user/history are counted from the real
        # messages instead of a flat +80 that ignored multi-turn growth.
        est = budget.est_prompt_tokens(cond.strategy, k)
        with GatewayStack(_real_env(scn, cond), BASE_URL, log_path=_gw_log(scn.name, cond.name)):
            for task in tasks:
                ok, reason, _ = budget.feasibility_task(task, cond.strategy, scn.provider, scn.model,
                                                        k, offload_on=offload_on, threshold=thr, reserve=mt)
                # Ollama backup must also fit its context (minus max_tokens) first.
                if ok and scn.backup:
                    ok, reason, _ = budget.feasibility_task(task, cond.strategy, scn.backup,
                                                            _backup_model(scn.backup), k,
                                                            offload_on=offload_on, threshold=thr, reserve=mt)
                if not ok:
                    rows.append(_infeasible_row(scn, sha, ts, cfg_hash, cond.name,
                                                cond.strategy, task.id, reason, dirty))
                    continue
                key = ROLE_KEYS[task.role]
                for _ in range(scn.repeats):
                    with GatewayClient(BASE_URL, key, pacer=pacer) as client:
                        # Real runs pin temperature=0 for determinism across conditions
                        # (the gateway passes it through to the provider, VERIFY V7/V8).
                        run = run_task(client, task, strategy=cond.strategy, upstream=scn.provider,
                                       seed=scn.seed, max_tokens=mt, est_turn_tokens=est,
                                       local_provider=scn.backup, local_ctx=local_ctx,
                                       temperature=0.0)
                    rows.append(results.result_row(
                        run, scenario=scn.name, cfg_hash=cfg_hash, seed=scn.seed, sha=sha,
                        ts=ts, condition=cond.name, dirty=dirty, backup_cache=None,
                        chaos_injected=bool(cond.chaos)))
    out = results.write_rows(rows, scenario=scn.name, sha=sha, ts=ts, dirty=dirty)
    return ScenarioResult(scn.name, str(out), len(rows))


# An unrelated synthetic warm-up query: it shares no prefix with any task.user and
# (under per_turn) retrieves a different tool set, so warming the model never warms
# a measured task's prompt cache (D27 cold validity).
WARMUP_QUERY = "Say OK."


def run_nonce() -> str:
    """A nonce unique to THIS run (ms clock + random), recorded in each row so a
    rerun can never reuse a cached Ollama prefix (D27 cold validity, fix #2b)."""
    return f"{int(time.time() * 1000)}-{secrets.token_hex(3)}"


def failover_prefix(nonce: str, task_id: str) -> str:
    """A session prefix with the nonce at the START, so on a COLD run the backup's
    prompt-prefix cache cannot match. The same string is reused for the WARM run and
    for the baseline, so Δtokens is pure failover, not nonce tokens (fix #2c)."""
    return f"[session {nonce}-{task_id}] "


def _ollama_model_loaded(model: str) -> bool | None:
    """Best-effort: is `model` resident per `ollama ps`? None if we can't tell.
    Recorded per measured row so a call made while the model was unloaded (and thus
    paying load time) is visible and can be excluded (fix #2a)."""
    try:
        r = subprocess.run(["ollama", "ps"], capture_output=True, text=True, timeout=5, check=False)
    except (OSError, subprocess.SubprocessError):
        return None
    return model.split(":")[0] in r.stdout


def run_real_failover_tax(scn: Scenario, sha: str, ts: str, dirty: bool) -> ScenarioResult:
    """M7 real cold/warm failover tax (D27). Per task: a baseline turn on the primary
    (Groq) with the SAME nonce prefix, then the primary is forced to 429 so the turn
    fails over to Ollama — COLD first (Ollama has never seen this run's nonce) then
    WARM (identical prefix re-sent). A throwaway warm-up call loads the model first so
    model-load time is excluded (recorded warmup_ms). Each row records the run nonce,
    warmup_ms, whether the model was loaded (ollama ps), and the tax vs baseline per
    cache state — never blended. Needs real keys + Ollama (user-run)."""
    cfg_hash = results.config_hash(scenarios.resolved_config(scn))
    tasks = [load_task(p) for p in scenarios.task_paths(scn)]
    tools = list(full_candidate_tools())
    pacer = Pacer(_primary_rpm(scn), _primary_tpm(scn))
    mt = budget.provider_max_tokens(scn.backup)  # the forced failover is served by Ollama
    est = budget.est_prompt_tokens(scn.strategy, budget.DEFAULT_K) + 80
    bmodel = _backup_model(scn.backup)
    base_env = _real_env(scn, None)                                        # primary, no chaos
    fail_env = _real_env(scn, None, chaos="groq:p429=1.0,retry_after_s=1")  # force failover
    nonce = run_nonce()
    rows: list[dict] = []

    def one_turn(env: dict, *, user_text: str, role: str, sid: str, prefix: str) -> dict:
        with GatewayStack(env, BASE_URL, log_path=_gw_log(scn.name, sid)), GatewayClient(BASE_URL, ROLE_KEYS[role], pacer=pacer) as client:
            res = client.chat(
                [{"role": "system", "content": prefix + SYSTEM_PROMPT},
                 {"role": "user", "content": user_text}],
                tools, strategy=scn.strategy, session_id=sid,
                max_tokens=mt, est_tokens=est, temperature=0.0)  # real run: pin temp (V7/V8)
            return {"in": int(res.usage.get("prompt_tokens", 0) or 0),
                    "out": int(res.usage.get("completion_tokens", 0) or 0),
                    "ms": res.latency_ms, "provider": res.headers.get("provider", ""),
                    "failover": res.headers.get("failover", "0")}

    # Warm-up: one failover call that shares NO prefix with any measured task — an
    # unrelated synthetic query (per_turn retrieval picks a different tool set) and a
    # distinct "[warmup ...]" marker. It only loads the Ollama model so its load time
    # is not charged to the first measured COLD call; it must not warm a task's cache.
    wu = one_turn(fail_env, user_text=WARMUP_QUERY, role="sre",
                  sid=f"s-warmup-{nonce}", prefix=f"[warmup {nonce}] ")
    warmup_ms = round(wu["ms"], 2)

    for task in tasks:
        pfx = failover_prefix(nonce, task.id)
        base = one_turn(base_env, user_text=task.user, role=task.role,
                        sid=f"s-{task.id}-fotax", prefix=pfx)              # baseline: SAME prefix
        for cache_state in ("cold", "warm"):
            loaded = _ollama_model_loaded(bmodel)                          # before the measured call
            fo = one_turn(fail_env, user_text=task.user, role=task.role,
                          sid=f"s-{task.id}-fotax", prefix=pfx)
            rows.append({
                "ts": ts, "git_sha": sha, "scenario": scn.name, "config_hash": cfg_hash,
                "seed": scn.seed, "upstream": scn.backup, "synthetic": True,
                "item_id": task.id, "strategy": scn.strategy, "condition": f"failover_{cache_state}",
                "turns": 1, "input_tokens": fo["in"], "output_tokens": fo["out"],
                "cached_input_tokens": 0, "list_price_usd": None, "temperature": 0,
                "latency_ms": {"p_turn": [fo["ms"]], "retrieval": {}},
                "failover": {"happened": fo["failover"] != "0", "from": scn.provider,
                             "to": fo["provider"], "backup_cache": cache_state,
                             "nonce": nonce, "warmup_ms": warmup_ms, "model_loaded": loaded,
                             "tax": {"tokens": fo["in"] - base["in"],
                                     "ms": round(fo["ms"] - base["ms"], 2), "usd": None,
                                     "dropped_blocks": 0}},
                "baseline": {"input_tokens": base["in"], "ms": base["ms"], "provider": base["provider"]},
                "tools_sent": 0, "prefix_changes": 0, "offloaded_bytes": 0, "deref_hops": 0,
                "success": fo["failover"] != "0", "assertion_failures": [],
                "unauthorized_visible": 0, "rate_limited": False, "ctx_risk": False, "errors": [],
                **({"dirty": True} if dirty else {}),
            })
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
        _ensure_obs()  # start Jaeger so the real run's gateway spans are collected
        if scn.kind == "failover_tax":
            return [run_real_failover_tax(scn, sha, ts, dirty)]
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
