"""STEP-07 tests: embedding dim/batching, catalog row construction (D18), and
an idempotent-seed check that skips when no DB is reachable."""
from __future__ import annotations

import pytest
from retrieval import seed as seedmod
from retrieval.embed import get_embedder
from retrieval.settings import get_settings

# ---- catalog construction (pure: no DB, no model) --------------------------


def test_build_catalog_shape_and_rules():
    core = {"fetch__fetch", "git__git_status"}
    servers, tools = seedmod.build_catalog(core_tools=core)
    assert len(servers) >= 12
    reals = [t for t in tools if not t["synthetic"]]
    syn = [t for t in tools if t["synthetic"]]
    assert len(reals) == 129 and len(syn) >= 1
    # Every tool has a non-zero mask (DB CHECK) and a non-empty search_text.
    for t in tools:
        assert t["role_mask"] != 0
        assert t["search_text"].strip()
    # D18: search_text uses the bare tool name, never the qualified id.
    ff = next(t for t in tools if t["name"] == "fetch__fetch")
    assert "__" not in ff["search_text"]
    assert ff["is_core"] is True
    # A tool outside the core set is not flagged.
    assert next(t for t in tools if t["name"] == "time__get_current_time")["is_core"] is False


def test_search_text_is_name_desc_params():
    assert seedmod._search_text("n", "d", ["a", "b"]) == "n d a b"
    assert seedmod._search_text("n", "d", []) == "n d"


# ---- embedding model -------------------------------------------------------


def test_embed_dim_and_batching():
    emb = get_embedder()
    assert emb.dim == 384
    out = emb.embed(["list open pull requests", "read a file", "what time is it"])
    assert len(out) == 3
    assert all(len(v) == 384 for v in out)
    assert all(isinstance(x, float) for x in out[0])
    assert emb.embed([]) == []


# ---- idempotent seed (DB integration; skipped when DB is down) -------------


def _db_up() -> bool:
    import psycopg
    try:
        with psycopg.connect(get_settings().pg_dsn, connect_timeout=2):
            return True
    except Exception:  # noqa: BLE001 - any connection failure means "skip"
        return False


@pytest.mark.skipif(not _db_up(), reason="postgres not reachable (make up && make migrate)")
def test_seed_is_idempotent():
    import psycopg

    def tool_count() -> int:
        with psycopg.connect(get_settings().pg_dsn) as c, c.cursor() as cur:
            cur.execute("select count(*) from tools")
            return cur.fetchone()[0]

    seedmod.seed()
    first = tool_count()
    seedmod.seed()
    assert tool_count() == first  # re-running adds nothing
