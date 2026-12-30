"""STEP-09: GET /v1/catalog feeds the gateway's full_catalog, core set and
in-gateway role re-check. These checks run against the seeded DB (skipped when
Postgres is down, like the other retrieval DB tests)."""
from __future__ import annotations

from retrieval.retrieve import list_catalog


def test_catalog_carries_mask_core_and_schema(conn) -> None:
    rows = list_catalog(conn)
    assert rows, "catalog should not be empty on a seeded DB"
    # Every row carries exactly the fields the gateway needs.
    sample = rows[0]
    assert set(sample) == {"name", "role_mask", "is_core", "description", "input_schema"}
    # role_mask is the authorization bitmask (non-zero per the schema CHECK).
    assert all(r["role_mask"] > 0 for r in rows)
    # Unlike /v1/retrieve, the catalog is NOT role-filtered: it returns every tool
    # so the gateway can filter in-process. The seed has 258 tools.
    assert len(rows) >= 250


def test_catalog_order_is_stable(conn) -> None:
    # The gateway re-sorts tools in Go (codepoint order), so the catalog's exact
    # order is not a contract — but it must be deterministic across calls so the
    # gateway's startup/refresh snapshots don't churn.
    a = [r["name"] for r in list_catalog(conn)]
    b = [r["name"] for r in list_catalog(conn)]
    assert a == b and len(a) == len(set(a)), "catalog order must be stable and names unique"
