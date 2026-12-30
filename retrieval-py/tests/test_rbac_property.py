"""RBAC property test (M10 = 0): for every role bit and combination, across modes
and a sample of queries, no returned tool is one the caller's mask can't see; plus
a direct check that an admin-only tool best-matching a query is absent for a
developer. Authorization is structural (predicate in every CTE), so this should
hold by construction — the test proves it."""
from __future__ import annotations

import itertools

from retrieval.retrieve import MODES, bm25_available, retrieve
from retrieval.settings import get_settings

BITS = [0, 1, 2, 3]  # developer, sre, admin, analyst
QUERIES = [
    "read a text file from disk",
    "delete a file permanently",
    "list open pull requests",
    "search the web for news",
    "what time is it in Tokyo",
]


def _masks_for_dict(conn) -> dict[str, int]:
    with conn.cursor() as cur:
        cur.execute("SELECT name, role_mask FROM tools")
        return dict(cur.fetchall())


def test_no_unauthorized_tool_ever_returned(conn, embedder):
    s = get_settings()
    name_mask = _masks_for_dict(conn)
    # single-bit roles plus a couple of combinations
    masks = [1 << b for b in BITS] + [0b0011, 0b0101, 0b1111]
    unauthorized = 0
    for mask, query, mode in itertools.product(masks, QUERIES, MODES):
        if mode == "bm25" and not bm25_available(conn):
            continue
        tools, _, _ = retrieve(conn, embedder, query=query, role_mask=mask, k=8,
                               mode=mode, candidate_depth=50, settings=s)
        for t in tools:
            if (name_mask[t["name"]] & mask) == 0:
                unauthorized += 1
    assert unauthorized == 0


def test_admin_only_tool_absent_for_developer(conn, embedder):
    s = get_settings()
    developer, admin = 1 << 0, 1 << 2
    kw = {"query": "delete a file permanently", "k": 10, "mode": "fts_and",
          "candidate_depth": 50, "settings": s}
    dev_names = {t["name"] for t in retrieve(conn, embedder, role_mask=developer, **kw)[0]}
    admin_names = {t["name"] for t in retrieve(conn, embedder, role_mask=admin, **kw)[0]}
    # filesystem__delete_file is admin-only (destructive verb → admin, role_mask=4).
    assert "filesystem__delete_file" in admin_names
    assert "filesystem__delete_file" not in dev_names
