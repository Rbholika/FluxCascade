"""STEP-08 fix: eval provenance guard + reciprocal-rank scoring.

These are pure, offline checks (no service, no DB): a clean run must produce
byte-identical row schema to before (no ``dirty`` key), a dirty run must stamp
every row, and equivalence-aware reciprocal rank must credit a GitHub twin.
"""
from __future__ import annotations

from fluxbench.retrieval_eval import _result_row, _rr

RESP = {"timings_ms": {"embed": 1.0, "sql": 2.0, "total": 3.0}}


def _row(dirty: bool) -> dict:
    return _result_row("ts", "sha", "cfg", "q1", "bm25", RESP,
                        names=["github-official__list_issues"],
                        gold=["github-official__list_issues"], unauth=0, dirty=dirty)


def test_clean_run_omits_dirty_key() -> None:
    # A clean run's rows stay canonical, so a published file can't be confused
    # with a scratch one by the absence of the field.
    assert "dirty" not in _row(dirty=False)


def test_dirty_run_stamps_every_row() -> None:
    assert _row(dirty=True)["dirty"] is True


def test_reciprocal_rank_strict_vs_equiv() -> None:
    gold = ["github-official__list_issues"]
    # strict: only the exact id at rank 1 counts
    assert _rr(["github-official__list_issues", "x"], gold, equiv=False) == 1.0
    assert _rr(["github-archived__list_issues"], gold, equiv=False) == 0.0
    # equivalence-aware: the archived twin at rank 1 is a hit (same group)
    assert _rr(["github-archived__list_issues"], gold, equiv=True) == 1.0
    # rank 2 -> 0.5
    assert _rr(["x", "github-official__list_issues"], gold, equiv=False) == 0.5
