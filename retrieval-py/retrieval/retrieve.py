"""Hybrid tool retrieval with authorization inside the query (D9, D13, D18).

Five modes: fts_and | fts_or | bm25 | vector | hybrid. The RBAC predicate
`(role_mask & $mask) <> 0` appears in EVERY ranking CTE — authorization is
structural, never a Python post-filter, so an unauthorized tool cannot be ranked
in the first place (let alone returned). hybrid fuses a lexical and a vector
ranking with Reciprocal Rank Fusion; ranks don't need score calibration, which is
why RRF beats a weighted score sum across BM25 and cosine scales.

Each CTE does the RBAC-filtered ranking in SQL; the RRF sum and deterministic
tie-break are the pure `rrf_fuse` helper below, so the fusion math is unit-tested
on a hand-built example while the ranking + authorization stay in the database.

VERIFY V5 (ParadeDB pg_search, confirmed live on pg_search 0.28.4, 2026-12-30):
  lexical BM25 = `id @@@ paradedb.match('search_text', $q)` (the match builder takes
  the query as plain terms, so punctuation in a natural-language query can't be
  misread as query syntax — the bare `@@@ $text` form 500s on ':' or '('); score is
  `pdb.score(id)` (`paradedb.score` is the deprecated V1 name). https://docs.paradedb.com
VERIFY V6 (pgvector, confirmed live): cosine distance `embedding <=> $qv`; with no
  vector index the planner does a Seq Scan — the exact scan v1 wants (D13).
  https://github.com/pgvector/pgvector
"""
from __future__ import annotations

from typing import Literal

import psycopg

from .db import to_pgvector
from .embed import Embedder
from .settings import Settings

Mode = Literal["fts_and", "fts_or", "bm25", "vector", "hybrid"]
MODES: tuple[Mode, ...] = ("fts_and", "fts_or", "bm25", "vector", "hybrid")


class Bm25Unavailable(Exception):
    """bm25 mode requested but pg_search is not installed (D9 fallback path)."""


# ---- RRF fusion (pure, unit-tested) ----------------------------------------

def rrf_fuse(candidates: list[dict], k: int, limit: int) -> list[dict]:
    """Fuse per-source ranks into a Reciprocal Rank Fusion score and return the
    top `limit`. Each candidate carries lex_rank and/or vec_rank (1-based, or
    None if that source didn't rank it); rrf = Σ 1/(k + rank) over present ranks.
    Ties break by name, so the order is deterministic (§4.3)."""
    for c in candidates:
        c["rrf"] = sum(1.0 / (k + r) for r in (c.get("lex_rank"), c.get("vec_rank")) if r is not None)
    candidates.sort(key=lambda c: (-c["rrf"], c["name"]))
    return candidates[:limit]


# ---- SQL (RBAC predicate in every CTE) -------------------------------------

# fts_and: websearch_to_tsquery → every term required (AND). Weak on NL queries
# that don't share all tokens with a tool's text, but a clean baseline.
_LEX_FTS_AND = """
lex AS (
  SELECT id, row_number() OVER (ORDER BY ts_rank_cd(tsv, q) DESC, name) AS r
  FROM tools, websearch_to_tsquery('english', %(q)s) q
  WHERE tsv @@ q AND (role_mask & %(mask)s) <> 0
  ORDER BY ts_rank_cd(tsv, q) DESC, name
  LIMIT %(depth)s
)"""

# fts_or: same lexemes (stopwords removed + stemmed by the 'english' config via
# websearch_to_tsquery), but OR instead of AND — swap the '&' operators for '|'.
# A fairer lexical baseline: a tool matches if it shares ANY query term.
_LEX_FTS_OR = """
lex AS (
  SELECT t.id, row_number() OVER (ORDER BY ts_rank_cd(t.tsv, q.q) DESC, t.name) AS r
  FROM tools t,
       (SELECT replace(websearch_to_tsquery('english', %(q)s)::text, '&', '|')::tsquery AS q) q
  WHERE t.tsv @@ q.q AND (t.role_mask & %(mask)s) <> 0
  ORDER BY ts_rank_cd(t.tsv, q.q) DESC, t.name
  LIMIT %(depth)s
)"""

_LEX_BM25 = """
lex AS (
  SELECT id, row_number() OVER (ORDER BY pdb.score(id) DESC, name) AS r
  FROM tools
  WHERE id @@@ paradedb.match('search_text', %(q)s) AND (role_mask & %(mask)s) <> 0
  ORDER BY pdb.score(id) DESC, name
  LIMIT %(depth)s
)"""

_VEC = """
vec AS (
  SELECT id, row_number() OVER (ORDER BY embedding <=> %(qv)s, name) AS r
  FROM tools
  WHERE (role_mask & %(mask)s) <> 0
  ORDER BY embedding <=> %(qv)s, name
  LIMIT %(depth)s
)"""

# Collect per-tool ranks from whichever CTEs the mode uses.
_SELECT = """
SELECT t.id, t.name, t.description, t.input_schema,
       min(x.r) FILTER (WHERE x.src = 'lex') AS lex_rank,
       min(x.r) FILTER (WHERE x.src = 'vec') AS vec_rank
FROM ({union}) x
JOIN tools t USING (id)
GROUP BY t.id, t.name, t.description, t.input_schema
"""


def _sql_for(mode: Mode, bm25_lex: bool) -> str:
    """Build the SQL for a mode. `bm25_lex` selects the lexical arm: hybrid fuses
    BM25 + vector on the ParadeDB path (bm25_lex=True) and FTS + vector otherwise,
    as the step requires — FTS alone is a weak baseline (websearch AND-semantics)."""
    lex_union = "SELECT id, r, 'lex' AS src FROM lex"
    vec_union = "SELECT id, r, 'vec' AS src FROM vec"
    if mode == "fts_and":
        return "WITH " + _LEX_FTS_AND + _SELECT.format(union=lex_union)
    if mode == "fts_or":
        return "WITH " + _LEX_FTS_OR + _SELECT.format(union=lex_union)
    if mode == "bm25":
        return "WITH " + _LEX_BM25 + _SELECT.format(union=lex_union)
    if mode == "vector":
        return "WITH " + _VEC + _SELECT.format(union=vec_union)
    # hybrid: BM25 (preferred) or FTS-AND lexical arm, fused with the vector arm.
    # (Hybrid's lexical arm is unchanged by the fts_or addition.)
    lex = _LEX_BM25 if bm25_lex else _LEX_FTS_AND
    return ("WITH " + lex + "," + _VEC
            + _SELECT.format(union=f"{lex_union} UNION ALL {vec_union}"))


def bm25_available(conn: psycopg.Connection) -> bool:
    with conn.cursor() as cur:
        cur.execute("SELECT 1 FROM pg_extension WHERE extname = 'pg_search'")
        return cur.fetchone() is not None


def list_catalog(conn: psycopg.Connection) -> list[dict]:
    """Return every tool with its role_mask, is_core flag and schema (NO RBAC
    filter here — the caller is the gateway, which holds no DB driver and needs
    the masks to build `full_catalog`, assemble the core set and re-check the
    caller's role in-process, docs/03 §3.7). This is the one place the catalog's
    role_mask leaves Postgres; `/v1/retrieve` never exposes it because its results
    are already RBAC-filtered. Ordered by name for a deterministic payload (the
    gateway re-sorts in Go, so this order is not itself a contract)."""
    with conn.cursor() as cur:
        cur.execute(
            "SELECT name, role_mask, is_core, description, input_schema "
            "FROM tools ORDER BY name")
        cols = [d.name for d in cur.description]
        return [dict(zip(cols, r, strict=True)) for r in cur.fetchall()]


def retrieve(conn: psycopg.Connection, embedder: Embedder, *, query: str, role_mask: int,
             k: int, mode: Mode, candidate_depth: int, settings: Settings) -> tuple[list[dict], float, float]:
    """Run one retrieval. Returns (tools, embed_seconds, sql_seconds). The caller
    validates role_mask != 0 and the mode. bm25 uses pg_search; hybrid's lexical
    CTE uses bm25 (or fts_and as a portable fallback), so it works with or without
    pg_search."""
    import time

    bm25_ok = bm25_available(conn)
    if mode == "bm25" and not bm25_ok:
        raise Bm25Unavailable

    params: dict = {"mask": role_mask, "depth": candidate_depth}
    embed_s = 0.0
    if mode in ("fts_and", "fts_or", "bm25", "hybrid"):
        params["q"] = query
    if mode in ("vector", "hybrid"):
        t0 = time.perf_counter()
        params["qv"] = to_pgvector(embedder.embed([query])[0])
        embed_s = time.perf_counter() - t0

    sql = _sql_for(mode, bm25_lex=bm25_ok)
    uses_bm25 = mode == "bm25" or (mode == "hybrid" and bm25_ok)
    t0 = time.perf_counter()
    with conn.cursor() as cur:
        if uses_bm25:
            # Silence ParadeDB's perf-only planner warnings (RBAC post-filter +
            # name tie-break are intentional at this N — D13). Correctness holds.
            cur.execute("SET LOCAL paradedb.planner_warnings = 'off'")
        cur.execute(sql, params)
        rows = cur.fetchall()
        cols = [d.name for d in cur.description]
    sql_s = time.perf_counter() - t0

    candidates = [dict(zip(cols, r, strict=True)) for r in rows]
    tools = rrf_fuse(candidates, settings.rrf_k, k)
    return tools, embed_s, sql_s
