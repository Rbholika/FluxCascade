"""D29 runner + pre-registered analysis tests (MOCK/synthetic only, no real calls)."""
from __future__ import annotations

import json

import pytest
from fluxbench import d29, stats
from fluxbench.agent.loop import Task

from scripts import d29_verdict


def _task(tid: str, max_turns: int = 5) -> Task:
    return Task(id=tid, intent=tid, user=tid, role="sre", max_turns=max_turns,
                expected_tool_calls=["grafana__query_loki_logs"], final_state=[], synthetic=True)


# ---- ABBA order ------------------------------------------------------------

def test_arm_order_alternates_first_arm_per_task():
    assert d29.arm_order(0) == ("full_catalog", "per_task")
    assert d29.arm_order(1) == ("per_task", "full_catalog")
    assert d29.arm_order(2) == ("full_catalog", "per_task")


def test_plan_units_abba_back_to_back():
    conf = [_task("t0"), _task("t1"), _task("t2")]
    units = d29.plan_units(conf, [])
    assert len(units) == 6
    # task 0: full_catalog then per_task
    assert (units[0].arm, units[0].order_in_task) == ("full_catalog", 0)
    assert (units[1].arm, units[1].order_in_task) == ("per_task", 1)
    # task 1: per_task first (ABBA)
    assert (units[2].arm, units[2].order_in_task) == ("per_task", 0)
    assert (units[3].arm, units[3].order_in_task) == ("full_catalog", 1)
    # both arms run back-to-back on the SAME task
    assert units[0].task.id == units[1].task.id == "t0"


def test_plan_units_dev_tagged_and_ordered_after_confirmatory():
    units = d29.plan_units([_task("c0")], [_task("d0")])
    assert [u.task_set for u in units] == ["confirmatory", "confirmatory", "dev", "dev"]


# ---- runtime budget guard (budget stop) ------------------------------------

def test_execute_stops_at_budget_and_marks_incomplete():
    units = d29.plan_units([_task("a"), _task("b"), _task("c")], [])  # 6 units, 5 turns each

    def run_one(u):
        return ({"item_id": u.task.id, "condition": u.arm}, 5)  # 5 requests each

    res = d29._execute(units, cap=12, run_one=run_one)
    assert res.incomplete is True
    assert res.requests <= 12            # never exceeds the cap
    assert len(res.rows) == 2            # 2 units * 5 = 10; a 3rd (15) would exceed 12


def test_execute_completes_under_ample_budget():
    units = d29.plan_units([_task("a")], [])

    def run_one(u):
        return ({"item_id": u.task.id, "condition": u.arm}, 3)

    res = d29._execute(units, cap=1000, run_one=run_one)
    assert res.incomplete is False
    assert len(res.rows) == 2


def test_execute_counts_infeasible_without_requests():
    units = d29.plan_units([_task("a")], [])

    def run_one(u):
        return ({"item_id": u.task.id, "condition": u.arm, "infeasible": True}, 0)

    res = d29._execute(units, cap=100, run_one=run_one)
    assert res.infeasible == 2 and res.requests == 0


# ---- refusal when not frozen ----------------------------------------------

def test_check_frozen_refuses_when_dir_missing(tmp_path, monkeypatch):
    monkeypatch.setattr(d29, "CONFIRMATORY_DIR", tmp_path / "nope")
    ok, reason = d29.check_frozen()
    assert ok is False and "no frozen set" in reason


def test_check_frozen_refuses_wrong_count(tmp_path, monkeypatch):
    d = tmp_path / "confirmatory"
    d.mkdir()
    for i in range(2):
        (d / f"t{i}.json").write_text(json.dumps(
            {"id": f"t{i}", "user": "u", "role": "sre", "max_turns": 5,
             "expected_tool_calls": ["x"], "final_state": []}), encoding="utf-8")
    monkeypatch.setattr(d29, "CONFIRMATORY_DIR", d)
    ok, reason = d29.check_frozen()
    assert ok is False and "need exactly 24" in reason


def test_run_go_refuses_when_not_frozen(tmp_path, monkeypatch):
    from fluxbench import budget
    monkeypatch.setattr(d29, "CONFIRMATORY_DIR", tmp_path / "nope")
    with pytest.raises(budget.BudgetError):
        d29.run(go=True)


# ---- exact Wilcoxon / McNemar / Holm (hand-computed) -----------------------

def test_wilcoxon_five_positive_ties():
    # five diffs of +0.5: all ranks average to 3.0, W+ = 15, only 1 of 2^5 sign
    # assignments reaches it -> p = 1/32.
    r = stats.wilcoxon_signed_rank_exact([0.5, 0.5, 0.5, 0.5, 0.5])
    assert r["w_plus"] == pytest.approx(15.0)
    assert r["n_nonzero"] == 5
    assert r["p_value"] == pytest.approx(1 / 32)


def test_wilcoxon_pratt_keeps_zeros_in_ranking():
    # two zeros + three positives: Pratt ranks |d| over ALL 5 (zeros get ranks 1,2),
    # positives get ranks 3,4,5 -> W+ = 12, n_nonzero = 3, p = P(sum>=12)= 1/8.
    r = stats.wilcoxon_signed_rank_exact([0.0, 0.0, 1.0, 2.0, 3.0])
    assert r["n_nonzero"] == 3
    assert r["w_plus"] == pytest.approx(12.0)
    assert r["p_value"] == pytest.approx(1 / 8)


def test_wilcoxon_all_zero_is_p1():
    r = stats.wilcoxon_signed_rank_exact([0.0, 0.0, 0.0])
    assert r["p_value"] == 1.0 and r["n_nonzero"] == 0


def test_mcnemar_hand_cases():
    assert stats.mcnemar_exact(5, 0)["p_value"] == pytest.approx(1 / 32)
    assert stats.mcnemar_exact(4, 0)["p_value"] == pytest.approx(1 / 16)
    assert stats.mcnemar_exact(7, 1)["p_value"] == pytest.approx(9 / 256)
    assert stats.mcnemar_exact(0, 0)["p_value"] == 1.0


def test_holm_rule():
    h = stats.holm({"H1": 0.02, "H2": 0.04})
    assert h["H1"]["reject"] and h["H2"]["reject"]
    # smaller p fails 0.025 -> neither is rejected (step-down stops)
    h2 = stats.holm({"H1": 0.03, "H2": 0.04})
    assert not h2["H1"]["reject"] and not h2["H2"]["reject"]
    # one strong, one weak
    h3 = stats.holm({"H1": 0.001, "H2": 0.30})
    assert h3["H1"]["reject"] and not h3["H2"]["reject"]


# ---- verdict: invalid-run rule + pairing -----------------------------------

def _row(item, arm, *, f1e=0.0, f1=0.0, success=False, intok=1000, turns=2, **extra):
    return {"item_id": item, "condition": arm, "upstream": "gemini", "synthetic": True,
            "f1_equiv": f1e, "f1": f1, "success": success, "input_tokens": intok,
            "turns": turns, "task_set": "confirmatory", **extra}


def test_invalid_run_over_20pct_excluded():
    rows = []
    for i in range(10):
        rows.append(_row(f"t{i}", "full_catalog"))
        # 3/10 per_task rows are genuine rate-limits (gemini, no injected chaos)
        rows.append(_row(f"t{i}", "per_task", rate_limited=(i < 3)))
    invalid, detail = d29_verdict._invalid_run(rows)
    assert invalid is True
    assert "30%" in detail["per_task"]


def test_valid_run_under_threshold():
    rows = []
    for i in range(10):
        rows.append(_row(f"t{i}", "full_catalog"))
        rows.append(_row(f"t{i}", "per_task", rate_limited=(i < 1)))  # 10%
    invalid, _ = d29_verdict._invalid_run(rows)
    assert invalid is False


def test_pairs_drop_when_excluded_in_either_arm():
    rows = [_row("t0", "full_catalog"), _row("t0", "per_task"),
            _row("t1", "full_catalog", rate_limited=True), _row("t1", "per_task")]
    pairs, dropped, _ = d29_verdict._pairs(rows, d29_verdict._pre_excluded)
    assert len(pairs) == 1 and dropped == 1


def test_co_primary_detects_clear_per_task_win():
    # per_task beats full_catalog on F1 and completion on every one of 6 tasks.
    rows = []
    for i in range(6):
        rows.append(_row(f"t{i}", "full_catalog", f1e=0.0, success=False))
        rows.append(_row(f"t{i}", "per_task", f1e=1.0, success=True))
    pairs, _, _ = d29_verdict._pairs(rows, d29_verdict._pre_excluded)
    co = d29_verdict._co_primary(pairs)
    assert co["H1"]["p_value"] == pytest.approx(1 / 64)   # 6 positive ties
    assert co["H2"]["p_value"] == pytest.approx(1 / 64)   # b=6, c=0
    assert co["holm"]["H1"]["reject"] and co["holm"]["H2"]["reject"]


def test_build_report_runs_and_labels_invalid(tmp_path):
    rows = [_row(f"t{i}", a, f1e=0.5, success=True)
            for i in range(3) for a in d29.ARMS]
    report = d29_verdict.build_report(rows)
    assert "D29 verdict" in report and "Co-primary verdict" in report
    assert "RUN valid" in report
