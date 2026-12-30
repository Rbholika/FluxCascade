"""Each mode returns ≤ k tools in a deterministic order (DB integration)."""
from __future__ import annotations

import pytest
from retrieval.retrieve import MODES, bm25_available, retrieve
from retrieval.settings import get_settings

ALL_ROLES = (1 << 4) - 1  # bits 0..3 → every gold tool visible


@pytest.mark.parametrize("mode", MODES)
def test_mode_returns_at_most_k_and_is_deterministic(conn, embedder, mode):
    if mode == "bm25" and not bm25_available(conn):
        pytest.skip("pg_search not installed")
    s = get_settings()
    # terms all present in the catalog text so FTS (websearch AND-semantics) matches
    kw = {"query": "read text file", "role_mask": ALL_ROLES, "k": 5,
          "mode": mode, "candidate_depth": 50, "settings": s}
    tools1, embed_s, sql_s = retrieve(conn, embedder, **kw)
    tools2, _, _ = retrieve(conn, embedder, **kw)
    assert len(tools1) <= 5
    assert [t["name"] for t in tools1] == [t["name"] for t in tools2]  # deterministic
    assert embed_s >= 0 and sql_s >= 0
    # non-vector modes don't embed; vector/hybrid do.
    if mode in ("fts_and", "fts_or", "bm25"):
        assert embed_s == 0.0
    # rrf is populated and sorted descending.
    rrfs = [t["rrf"] for t in tools1]
    assert rrfs == sorted(rrfs, reverse=True)
    if mode == "hybrid":
        assert any(t["lex_rank"] is not None for t in tools1)
        assert any(t["vec_rank"] is not None for t in tools1)
