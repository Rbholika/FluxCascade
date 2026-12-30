"""RRF fusion math on a hand-built example (pure; no DB, no model)."""
from __future__ import annotations

from retrieval.retrieve import rrf_fuse


def test_rrf_sum_and_deterministic_tiebreak():
    cands = [
        {"name": "a", "lex_rank": 1, "vec_rank": 2},     # 1/61 + 1/62
        {"name": "b", "lex_rank": 2, "vec_rank": 1},     # 1/62 + 1/61  (ties a)
        {"name": "c", "lex_rank": None, "vec_rank": 3},  # 1/63
    ]
    out = rrf_fuse(cands, k=60, limit=10)
    assert [c["name"] for c in out] == ["a", "b", "c"]   # a before b: tie broken by name
    assert abs(out[0]["rrf"] - (1 / 61 + 1 / 62)) < 1e-12
    assert abs(out[2]["rrf"] - (1 / 63)) < 1e-12


def test_rrf_respects_limit():
    cands = [{"name": n, "lex_rank": i + 1, "vec_rank": None} for i, n in enumerate("abcde")]
    out = rrf_fuse(cands, k=60, limit=3)
    assert [c["name"] for c in out] == ["a", "b", "c"]  # already rank order
    assert len(out) == 3
