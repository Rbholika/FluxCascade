"""Shared fixtures for the DB-integration retrieval tests. The `conn` fixture
skips cleanly when Postgres is not reachable (CI without infra); locally the tests
run against the seeded catalog (make up && make migrate && make seed)."""
from __future__ import annotations

import psycopg
import pytest
from retrieval.embed import get_embedder
from retrieval.settings import get_settings


@pytest.fixture
def conn():
    try:
        c = psycopg.connect(get_settings().pg_dsn, connect_timeout=2)
    except Exception as e:  # noqa: BLE001 - any connection failure means skip
        pytest.skip(f"postgres not reachable ({e.__class__.__name__}); make up && migrate && seed")
    with c:
        yield c


@pytest.fixture(scope="session")
def embedder():
    return get_embedder()
