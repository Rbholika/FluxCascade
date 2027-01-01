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


# ---- budget: per-turn feasibility + TPM/TPD (STEP-17) ----------------------

def test_per_turn_feasibility_grows_with_history():
    # The worst-case turn (full log history) must exceed the first-turn estimate:
    # feasibility is per TURN, not first turn (§7.5).
    task = scenarios_task("triage_5xx")
    max_turn, total = budget.est_task_turn_tokens(task, "per_task", 8, offload_on=False)
    first_only = budget.est_prompt_tokens("per_task", 8)
    assert max_turn > first_only and total >= max_turn


def test_offload_off_breaks_ollama_context_but_on_fits():
    # Offloading must be ON for the Ollama backup: a full ~20KB log turn blows the
    # 4096 context; offloaded (ref + projection) it fits. Never rely on truncation.
    task = scenarios_task("triage_5xx")
    off, _, _ = budget.feasibility_task(task, "per_task", "ollama", "llama3.2:3b", 8,
                                        offload_on=False, threshold=4096)
    on, reason, _ = budget.feasibility_task(task, "per_task", "ollama", "llama3.2:3b", 8,
                                            offload_on=True, threshold=4096)
    assert not off, "full log history should overflow Ollama ctx 4096"
    assert on, reason


def test_plan_reports_tpd_and_effective_rpm():
    plan = budget.plan_requests(scenarios.load("real-free-tier"))
    assert plan["tpd"] == 200000 and plan["pct_tpd"] is not None
    assert plan["tokens"] > 0
    # Groq TPM 8000 throttles below its RPM 10 for ~1.6k-token requests.
    eff = [c["eff_rpm"] for c in plan["conditions"] if c["eff_rpm"]]
    assert eff and min(eff) < plan["rpm"]


def test_failover_tax_plan_counts_baselines_only():
    # The chaos 429 is injected at the gateway, so the forced-failover turns never
    # reach Groq; only the per-task baseline does. The plan must count baselines
    # against Groq's budget and report the backup turns separately (fix #5).
    plan = budget.plan_requests(scenarios.load("real-failover-tax"))
    n_tasks = len(scenarios.task_paths(scenarios.load("real-failover-tax")))
    assert plan["requests"] == n_tasks                      # baselines only on Groq
    assert plan["backup_requests"] == 1 + 2 * n_tasks       # warm-up + cold + warm
    assert plan["serving"] == "groq"                        # baseline is served by Groq
    # Groq budget uses the primary's max_tokens (1024), not the backup's (512).
    assert plan["tokens"] >= n_tasks * budget.provider_max_tokens("groq")
    assert plan["pct_rpd"] < 100  # well under RPD now, not the old over-count


def scenarios_task(name: str):
    from fluxbench.agent.loop import load_task
    return load_task(Path(__file__).resolve().parents[1] / "data" / "tasks" / f"{name}.json")


# ---- pacer: RPM floor + TPM window (STEP-17) -------------------------------

def test_pacer_per_task_on_groq_does_not_block_60s():
    import time as _t

    from fluxbench.agent.client import Pacer
    assert Pacer(600).interval == 0.1
    assert Pacer(0, 0).interval == 0.0
    # per_task ~1.6k-token requests on Groq TPM 8000: four fit the window, so no
    # 60s TPM stall (RPM pacing off here to isolate the token window).
    p = Pacer(0, 8000)
    t0 = _t.monotonic()
    for _ in range(4):
        p.wait(1631)
    assert _t.monotonic() - t0 < 1.0, "4 per_task requests must not trigger a 60s TPM wait"
    assert sum(t for _, t in p._window) == 4 * 1631


def test_pacer_correct_last_uses_actual_tokens():
    from fluxbench.agent.client import Pacer
    p = Pacer(0, 8000)
    p.wait(43000)              # a wrong (body-sized) estimate
    p.correct_last(1600)       # replaced by the real upstream usage
    assert p._window[-1][1] == 1600


def test_history_aware_estimate_paces_long_turn_more_than_turn1():
    """The per-turn pacing estimate is history-aware (Phase 2c): a turn with a long
    accumulated history estimates higher than turn 1, so it reserves more of the TPM
    window and thus paces more. Same tool-schema term for both (isolates history)."""
    from fluxbench.agent.client import Pacer
    from fluxbench.agent.loop import _est_upstream_turn_tokens
    tools_tok = 500
    turn1 = [{"role": "system", "content": "s"}, {"role": "user", "content": "u"}]
    long_hist = turn1 + [{"role": "assistant", "content": "a" * 4000},
                         {"role": "tool", "content": "t" * 8000}]
    e1 = _est_upstream_turn_tokens(turn1, tools_tok)
    en = _est_upstream_turn_tokens(long_hist, tools_tok)
    assert en > e1                       # history grew the estimate
    # A TPM pacer reserves the estimate in its rolling window, so the long-history turn
    # books more budget (and would wait longer under load) than turn 1.
    p = Pacer(rpm=0, tpm=1_000_000)
    p.wait(e1); reserved_turn1 = p._window[-1][1]
    p.wait(en); reserved_longhist = p._window[-1][1]
    assert reserved_longhist > reserved_turn1


# ---- cold/warm failover nonce (STEP-17, D27) -------------------------------

def test_failover_nonce_unique_and_prefix_leading():
    from fluxbench.runner import failover_prefix, run_nonce
    n1, n2 = run_nonce(), run_nonce()
    assert n1 != n2                                   # unique per run (no cached-prefix reuse, #2b)
    pfx = failover_prefix(n1, "triage_5xx")
    assert pfx.startswith(f"[session {n1}")           # nonce at the START (cold == cache miss)
    assert failover_prefix(n1, "triage_5xx") == pfx   # deterministic given the nonce
    assert failover_prefix(n1, "check_commit") != pfx  # per-task


def test_warmup_query_shares_no_prefix_with_any_task():
    # The M7 warm-up must not warm a measured task's cache: its text differs from
    # every task.user (and its "[warmup ...]" marker differs from "[session ...]").
    from fluxbench.agent.loop import load_task
    from fluxbench.runner import WARMUP_QUERY
    from fluxbench.scenarios import load, task_paths
    users = {load_task(p).user for p in task_paths(load("real-failover-tax"))}
    assert users, "real-failover-tax must resolve some tasks"
    assert WARMUP_QUERY not in users
    assert all(not u.startswith(WARMUP_QUERY) and not WARMUP_QUERY.startswith(u) for u in users)


# ---- analyze: rate-limited / infeasible excluded (STEP-17) -----------------

def test_analyze_split_excludes_rate_limited_and_infeasible():
    from analyze import _split
    # A genuine provider 429 (real upstream, no injected chaos) is excluded.
    rows = [{"f1": 1.0, "success": True}, {"rate_limited": True, "upstream": "groq"},
            {"infeasible": True}]
    scored, rl, inf = _split(rows)
    assert len(scored) == 1 and rl == 1 and inf == 1


def test_analyze_split_keeps_injected_chaos_429_but_drops_real_rate_limit():
    """A 429 is the TREATMENT in a chaos scenario, not a failure to hide: a mock
    (injected-chaos) rate_limited row is scored, so chaos-429-storm:without_router
    keeps its full N. A real-upstream rate_limited row is still excluded (a genuine
    provider limit), and the chaos_injected flag keeps a future real forced-429 row."""
    from analyze import _split
    rows = [
        {"f1": 0.0, "success": True, "rate_limited": True, "upstream": "mock"},   # chaos: keep
        {"f1": 0.0, "success": False, "rate_limited": True, "upstream": "mock"},  # chaos: keep
        {"rate_limited": True, "upstream": "groq"},                               # real limit: drop
        {"rate_limited": True, "upstream": "ollama", "chaos_injected": True},     # forced: keep
    ]
    scored, rl, inf = _split(rows)
    assert len(scored) == 3 and rl == 1 and inf == 0


def test_analyze_revised_excludes_pipeline_error_and_cap_truncation():
    """Post-hoc (revised-after-run) exclusions: an empty/malformed-body row (no
    usable model turn) and a single-turn row whose output hit the provider cap.
    Pre-registered _split keeps both (they stay in the labeled pre-registered
    number); _revised drops them with a reason count (STEP-17)."""
    from analyze import _revised, _split
    rows = [
        {"f1": 1.0, "success": True, "turns": 2, "upstream": "groq", "output_tokens": 200},
        {"f1": 0.0, "success": False, "turns": 1, "upstream": "gemini", "input_tokens": 0,
         "output_tokens": 0, "errors": ["empty or malformed body (mid-stream cut?)"]},
        {"f1": 0.0, "success": False, "turns": 1, "upstream": "groq", "output_tokens": 1024},
        # multi-turn total over the cap is NOT truncation (sum across turns), kept.
        {"f1": 1.0, "success": False, "turns": 7, "upstream": "groq", "output_tokens": 2062},
    ]
    assert len(_split(rows)[0]) == 4  # pre-registered keeps all four
    keep, counts = _revised(rows)
    assert len(keep) == 2
    assert counts["pipeline_error"] == 1 and counts["cap_truncated"] == 1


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


def test_ttft_trace_plan_counts_requests_against_rpd(monkeypatch):
    # Part C: the ttft-trace scenario plans exactly `requests` calls (no tasks),
    # counted against the M2 model's RPD; the small synthetic prompts keep tokens
    # tiny. The plan must be guard-able like any real run.
    scn = scenarios.load("ttft-trace")
    plan = budget.plan_requests(scn)
    assert plan["requests"] == scn.requests == 200
    assert plan["provider"] == "gemini" and plan["serving"] == "gemini"
    assert plan["rpd"] == 500 and abs(plan["pct_rpd"] - 40.0) < 1e-6
    # Prompt is now a sized prefix (prefix_tokens) above the implicit-cache minimum,
    # plus the fixed user turn and the short completion.
    assert scn.prefix_tokens == budget.TRACE_PROMPT_TOKENS == 2048
    per_req = scn.prefix_tokens + budget.TRACE_USER_TOKENS + budget.TRACE_MAX_TOKENS
    assert plan["tokens"] == 200 * per_req
    # 200 requests trips the default request cap (60) and passes when it is raised.
    monkeypatch.setenv("FLUX_BENCH_MAX_REAL_REQUESTS", "60")
    with pytest.raises(budget.BudgetError):
        budget.check_budget(scn)
    monkeypatch.setenv("FLUX_BENCH_MAX_REAL_REQUESTS", "300")
    assert budget.check_budget(scn)["ok"]


def test_int_env_treats_empty_as_unset(monkeypatch):
    # E38: a shell leaves FLUX_BENCH_MAX_REAL_REQUESTS="" after `export X=`; empty or
    # whitespace must mean UNSET (default), not crash int("").
    for blank in ("", "   ", "\t"):
        monkeypatch.setenv("FLUX_BENCH_MAX_REAL_REQUESTS", blank)
        assert budget.max_real_requests() == 60
    monkeypatch.setenv("FLUX_BENCH_MAX_REAL_REQUESTS", " 123 ")
    assert budget.max_real_requests() == 123
    monkeypatch.delenv("FLUX_BENCH_MAX_REAL_REQUESTS", raising=False)
    assert budget.max_real_requests() == 60


def test_int_env_non_integer_is_clear_error(monkeypatch):
    monkeypatch.setenv("FLUX_BENCH_MAX_REAL_REQUESTS", "lots")
    with pytest.raises(budget.BudgetError, match="not an integer"):
        budget.max_real_requests()


def test_ttft_trace_dry_run_shows_real_max_tokens():
    # E39: the dry-run used to print the generic provider max_tokens (1024) though
    # the trace sends TRACE_MAX_TOKENS (16); the plan now carries the real value and
    # the table shows it.
    plan = budget.plan_requests(scenarios.load("ttft-trace"))
    assert plan["max_tokens"] == budget.TRACE_MAX_TOKENS == 16
    table = budget.dry_run_table(scenarios.load("ttft-trace"))
    assert "max_tokens per request=16" in table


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


def test_result_row_records_per_turn_and_chaos_injected():
    """Per-turn arrays are persisted aligned 1:1 with the turns, and an injected-chaos
    row is flagged so its 429 is scored, not excluded (STEP-21)."""
    run = TaskRun(task_id="t1", strategy="per_task", upstream="mock", turns=2, success=True,
                  assertion_failures=[], precision=1.0, recall=1.0, f1=1.0, f1_equiv=1.0,
                  input_tokens=100, output_tokens=12, cached_input_tokens=0, tools_sent=9,
                  prefix_changes=0, offloaded_bytes=0, deref_hops=1, failover_happened=False,
                  failover_to=None, latency_ms_per_turn=[3.0, 4.0], errors=[], tool_calls_made=["x"],
                  output_tokens_per_turn=[5, 7], deref_hops_per_turn=[0, 1],
                  upstream_calls_per_turn=[1, 2],
                  tool_calls_per_turn=[[{"name": "slack__slack_post_message",
                                         "arguments": {"channel": "#deploys", "text": "canary ok"}}],
                                       []])
    row = results.result_row(run, scenario="chaos-429-storm", cfg_hash="sha256-abc", seed=42,
                             sha="deadbee", ts="2026-12-31T00:00:00+00:00",
                             condition="without_router", chaos_injected=True)
    pt = row["per_turn"]
    assert len(pt["output_tokens"]) == row["turns"] == len(row["latency_ms"]["p_turn"])
    assert pt["output_tokens"] == [5, 7] and pt["deref_hops"] == [0, 1]
    assert pt["upstream_calls"] == [1, 2]
    # Tool-call ARGUMENTS are captured per call (Phase 2a): a failed side-effect
    # assertion (wrong channel/text) is now auditable straight from the row.
    assert pt["tool_calls"][0][0]["arguments"]["channel"] == "#deploys"
    assert pt["tool_calls"][1] == []
    assert row["chaos_injected"] is True


def test_attempt_count_parses_flux_attempts_header():
    from fluxbench.agent.loop import _attempt_count
    assert _attempt_count(None) == 0 and _attempt_count("") == 0
    assert _attempt_count("groq:ok") == 1
    assert _attempt_count("groq:429,ollama:ok") == 2
    assert _attempt_count("groq:429, ollama:ok ,gemini:ok") == 3


def test_real_env_points_gateway_at_jaeger():
    """A real run exports spans to the compose obs Jaeger (OTLP/HTTP 4318), else the
    gateway exporter is a no-op and a slow turn can't be decomposed (STEP-21)."""
    from fluxbench.runner import _real_env
    scn = scenarios.load("real-free-tier")
    assert _real_env(scn, None)["OTEL_EXPORTER_OTLP_ENDPOINT"] == "http://127.0.0.1:4318"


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


@pytest.mark.skipif(not (_retrieval_up() and os.getenv("FLUX_BENCH_IT") == "1"),
                    reason="needs retrieval up + FLUX_BENCH_IT=1 (builds Go, starts gateway)")
def test_max_tokens_and_nonce_reach_upstream_both_wires(tmp_path):
    # Capture what the gateway forwards upstream and assert (#3) max_tokens reaches
    # the body on BOTH wires, and (#1) the nonce leads the forwarded system (the
    # compiler does not move it to the volatile tail).
    from fluxbench.agent.client import GatewayClient
    from fluxbench.runner import failover_prefix, run_nonce
    from fluxbench.stack import GatewayStack, MockServer

    nonce = run_nonce()
    sys_msg = failover_prefix(nonce, "probe") + "You are a test assistant."
    probe_tool = {"type": "function",
                  "function": {"name": "zzz_probe_tool", "description": "probe",
                               "parameters": {"type": "object", "properties": {}}}}
    wires = {
        "openai": "name=mock-openai,wire=openai,url=http://127.0.0.1:8081,model=mock",
        "anthropic": "name=mock-anthropic,wire=anthropic,url=http://127.0.0.1:8082,model=mock",
    }
    for wire, providers in wires.items():
        cap = tmp_path / wire
        env = {**scenarios.base_env(), "FLUX_PROVIDERS": providers}
        with MockServer(scenarios.TASKS_DIR, capture_dir=cap), \
                GatewayStack(env), GatewayClient("http://127.0.0.1:8080", "sk-sre") as c:
            c.chat([{"role": "system", "content": sys_msg},
                    {"role": "user", "content": "hi"}],
                   [probe_tool], strategy="full_catalog", session_id="s-probe", max_tokens=321)
        raw = (cap / f"{wire}-last.json").read_text(encoding="utf-8")
        body = json.loads(raw)
        # #3: max_tokens reached the upstream body on this wire.
        assert body.get("max_tokens") == 321, f"{wire}: max_tokens not forwarded: {body.get('max_tokens')}"
        # #1: the nonce leads the forwarded system (not pulled to the volatile tail)
        # AND precedes the tool schemas in the forwarded body bytes.
        system = body["system"] if wire == "anthropic" else body["messages"][0]["content"]
        system = system if isinstance(system, str) else json.dumps(system)
        assert system.lstrip().startswith(f"[session {nonce}"), \
            f"{wire}: nonce not leading system (volatile tail?): {system[:60]!r}"
        # the nonce precedes the tools field in the forwarded body bytes. (The gateway
        # role-mask policy drops the unknown probe tool and keeps the flux_deref tool,
        # so the tools field is present regardless.)
        assert 0 <= raw.find(f"[session {nonce}") < raw.find('"tools"'), \
            f"{wire}: nonce does not precede the tools field in the forwarded body"


@pytest.mark.skipif(not (_retrieval_up() and os.getenv("FLUX_BENCH_IT") == "1"),
                    reason="needs retrieval up + FLUX_BENCH_IT=1 (builds Go, starts gateway)")
def test_temperature_reaches_upstream_both_wires(tmp_path):
    """temperature=0 (what real runs send) is forwarded to the provider on BOTH the
    OpenAI and Anthropic wires (Phase 2b). 0.0 is a real value — `is not None` in the
    client ensures it isn't dropped as falsy."""
    from fluxbench.agent.client import GatewayClient
    from fluxbench.stack import GatewayStack, MockServer

    probe_tool = {"type": "function",
                  "function": {"name": "zzz_probe_tool", "description": "probe",
                               "parameters": {"type": "object", "properties": {}}}}
    wires = {
        "openai": "name=mock-openai,wire=openai,url=http://127.0.0.1:8081,model=mock",
        "anthropic": "name=mock-anthropic,wire=anthropic,url=http://127.0.0.1:8082,model=mock",
    }
    for wire, providers in wires.items():
        cap = tmp_path / wire
        env = {**scenarios.base_env(), "FLUX_PROVIDERS": providers}
        with MockServer(scenarios.TASKS_DIR, capture_dir=cap), \
                GatewayStack(env), GatewayClient("http://127.0.0.1:8080", "sk-sre") as c:
            c.chat([{"role": "system", "content": "You are a test assistant."},
                    {"role": "user", "content": "hi"}],
                   [probe_tool], strategy="full_catalog", session_id="s-temp", temperature=0.0)
        body = json.loads((cap / f"{wire}-last.json").read_text(encoding="utf-8"))
        assert body.get("temperature") == 0, f"{wire}: temperature not forwarded: {body.get('temperature')}"
