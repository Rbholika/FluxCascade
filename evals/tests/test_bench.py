"""flux-bench harness tests (STEP-16).

Pure tests (stats, budget guard, config-hash stability, pricing, row schema) run
always. The full-stack all-mock run is gated behind retrieval reachability + an
opt-in env, since it builds Go binaries and starts the gateway.
"""
from __future__ import annotations

import json
import os
from pathlib import Path

import httpx
import pytest
from fluxbench import budget, pricing, results, scenarios, stats
from fluxbench.agent.loop import TaskRun

# ---- stats -----------------------------------------------------------------

def test_wilson_known_values():
    # 1/1: the point estimate is 1.0 but the lower bound is well below 1.
    lo, hi = stats.wilson(1, 1)
    assert hi == 1.0 and 0.0 < lo < 0.9
    # Symmetric around 0.5 at n=10, 5 successes.
    lo, hi = stats.wilson(5, 10)
    assert abs((lo + hi) / 2 - 0.5) < 1e-9 and lo > 0.2 and hi < 0.8
    assert stats.wilson(0, 0) == (0.0, 1.0)  # no evidence


def test_percentile_and_mean():
    xs = [10, 20, 30, 40, 50]
    assert stats.mean(xs) == 30
    assert stats.percentile(xs, 50) == 30
    assert stats.percentile(xs, 95) == 50
    assert stats.percentile([], 50) == 0.0


# ---- config hash -----------------------------------------------------------

def test_config_hash_stable_and_distinct():
    a1 = results.config_hash(scenarios.resolved_config(scenarios.load("strategy-sweep")))
    a2 = results.config_hash(scenarios.resolved_config(scenarios.load("strategy-sweep")))
    b = results.config_hash(scenarios.resolved_config(scenarios.load("offload-on-off")))
    assert a1 == a2 and a1 != b
    assert a1.startswith("sha256-")


# ---- budget: feasibility + estimates ---------------------------------------

def test_token_estimates_match_docs18():
    full = budget.est_prompt_tokens("full_catalog")
    per_task = budget.est_prompt_tokens("per_task", k=8)
    assert 38_000 < full < 46_000, full          # docs/18 ≈ 42,426
    assert 1_000 < per_task < 1_700, per_task     # docs/18 ≈ 1,316


def test_full_catalog_infeasible_on_groq_and_ollama():
    ok, reason = budget.feasibility("full_catalog", "groq", "openai/gpt-oss-20b")
    assert not ok and "TPM" in reason
    ok, _ = budget.feasibility("full_catalog", "ollama", "llama3.2:3b")
    assert not ok
    ok, _ = budget.feasibility("per_task", "groq", "openai/gpt-oss-20b")
    assert ok
    ok, _ = budget.feasibility("full_catalog", "gemini", "gemini-3.5-flash-lite")
    assert ok  # Gemini TPM 250000 fits


def test_missing_limit_refuses():
    with pytest.raises(budget.BudgetError):
        budget.model_limits("groq", "no-such-model")


# ---- budget: M2 bias guard -------------------------------------------------

def test_m2_bias_guard():
    assert budget.query_generator_model() == "gemini-3.8-flash"
    with pytest.raises(budget.BudgetError):
        budget.assert_m2_model_differs("gemini-3.8-flash")
    budget.assert_m2_model_differs("gemini-3.5-flash-lite")  # must not raise


# ---- budget: abort over limit ----------------------------------------------

def test_check_budget_aborts_over_max(monkeypatch):
    monkeypatch.setenv("FLUX_BENCH_MAX_REAL_REQUESTS", "5")
    with pytest.raises(budget.BudgetError):
        budget.check_budget(scenarios.load("real-free-tier"))


def test_check_budget_ok_under_limit(monkeypatch):
    monkeypatch.setenv("FLUX_BENCH_MAX_REAL_REQUESTS", "500")
    plan = budget.check_budget(scenarios.load("real-free-tier"))
    assert plan["ok"] and plan["requests"] > 0


# ---- pricing ---------------------------------------------------------------

def test_pricing_tbd_until_pasted():
    assert pricing.list_price_usd("groq", "openai/gpt-oss-20b", 1000, 100) is None
    assert "groq.com/pricing" in pricing.price_source("groq").get("source", "")


# ---- result row schema -----------------------------------------------------

def test_result_row_has_required_fields():
    run = TaskRun(task_id="t1", strategy="per_task", upstream="mock", turns=2, success=True,
                  assertion_failures=[], precision=1.0, recall=1.0, f1=1.0, f1_equiv=1.0,
                  input_tokens=100, output_tokens=5, cached_input_tokens=0, tools_sent=9,
                  prefix_changes=0, offloaded_bytes=1234, deref_hops=0, failover_happened=False,
                  failover_to=None, latency_ms_per_turn=[3.0, 4.0], errors=[], tool_calls_made=["x"])
    row = results.result_row(run, scenario="strategy-sweep", cfg_hash="sha256-abc", seed=42,
                             sha="deadbee", ts="2026-12-31T00:00:00+00:00", condition="per_task")
    for key in ("ts", "git_sha", "scenario", "config_hash", "seed", "upstream", "synthetic",
                "item_id", "strategy", "turns", "input_tokens", "tools_sent", "offloaded_bytes",
                "success", "failover", "list_price_usd"):
        assert key in row
    assert row["synthetic"] is True and row["list_price_usd"] is None


# ---- all-mock scenario wiring ----------------------------------------------

def test_all_mock_includes_mock_scenarios():
    scn = scenarios.load("all-mock")
    assert scn.kind == "meta"
    for s in ("retrieval-ablation", "strategy-sweep", "chaos-429-storm", "failover-tax"):
        assert s in scn.includes
    for s in scn.includes:  # every include resolves and is a mock/none upstream
        assert scenarios.load(s).upstream in ("mock", "none")


# ---- gated full-stack smoke -------------------------------------------------

def _retrieval_up() -> bool:
    try:
        return httpx.get("http://127.0.0.1:8090/healthz", timeout=1.0).status_code == 200
    except (httpx.HTTPError, OSError):
        return False


@pytest.mark.skipif(not (_retrieval_up() and os.getenv("FLUX_BENCH_IT") == "1"),
                    reason="needs retrieval up + FLUX_BENCH_IT=1 (builds Go, starts gateway)")
def test_chaos_midstream_writes_valid_rows():
    from fluxbench.runner import run_scenario
    res = run_scenario("chaos-midstream", allow_dirty=True)
    assert res and res[0].n_rows > 0
    rows = [json.loads(line) for line in Path(res[0].out_path).read_text().splitlines() if line]
    assert all(r["scenario"] == "chaos-midstream" and r["synthetic"] for r in rows)
