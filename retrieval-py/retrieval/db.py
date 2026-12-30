"""Postgres access helpers (psycopg 3). Kept tiny: a connection factory and the
pgvector text format, shared by the seed loader now and the retrieval queries
later. No ORM — the SQL is written by hand so it can be read and defended.
"""
from __future__ import annotations

import psycopg

from .settings import Settings, get_settings


def connect(settings: Settings | None = None) -> psycopg.Connection:
    s = settings or get_settings()
    return psycopg.connect(s.pg_dsn)


def to_pgvector(vec: list[float]) -> str:
    """pgvector accepts a text literal '[x,y,...]' cast to vector. Sending it as a
    string (not a Python list) avoids psycopg adapting it as a Postgres array."""
    return "[" + ",".join(repr(float(x)) for x in vec) + "]"
