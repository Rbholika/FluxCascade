"""Retrieval service HTTP API (docs/05 §5.2). STEP-07 ships /healthz and
/v1/embed; /v1/retrieve lands in the next step. Single uvicorn worker, bound to
localhost — the gateway is the only client on the internal network (v1).
"""
from __future__ import annotations

import logging
import os
from contextlib import asynccontextmanager

from fastapi import FastAPI, HTTPException
from pydantic import BaseModel, Field

from .db import connect
from .embed import Embedder, get_embedder
from .retrieve import Bm25Unavailable, Mode, list_catalog, retrieve
from .settings import get_settings

log = logging.getLogger("retrieval")

# Holds the loaded model between requests; populated in the lifespan handler.
_state: dict[str, Embedder] = {}


def _rss_mb() -> float | None:
    """Resident set size in MiB, for the startup log. psutil is cross-platform
    (the service runs natively, including on Windows where there is no /proc)."""
    try:
        import psutil

        return psutil.Process(os.getpid()).memory_info().rss / (1024 * 1024)
    except Exception:  # noqa: BLE001 - RSS is diagnostics only; never fail startup for it
        return None


@asynccontextmanager
async def lifespan(app: FastAPI):
    s = get_settings()
    log.info("loading embedding model %s (dim %d)…", s.embed_model, s.embed_dim)
    _state["embedder"] = get_embedder()
    rss = _rss_mb()
    log.info("model loaded; RSS=%s", f"{rss:.1f} MiB" if rss is not None else "unknown")
    # Also print so `make run-ret` surfaces it without a logging config.
    print(f"retrieval: model {s.embed_model} loaded, RSS={rss:.1f} MiB" if rss is not None
          else f"retrieval: model {s.embed_model} loaded, RSS=unknown", flush=True)
    yield
    _state.clear()


app = FastAPI(title="FluxCascade retrieval", version="0.0.0", lifespan=lifespan)


class EmbedRequest(BaseModel):
    texts: list[str] = Field(min_length=1)


class EmbedResponse(BaseModel):
    model: str
    dim: int
    vectors: list[list[float]]


@app.get("/healthz")
def healthz() -> dict:
    return {"status": "ok", "model_loaded": "embedder" in _state}


@app.post("/v1/embed", response_model=EmbedResponse)
def embed(req: EmbedRequest) -> EmbedResponse:
    s = get_settings()
    if len(req.texts) > s.embed_max_texts:
        raise HTTPException(status_code=400,
                            detail=f"too many texts ({len(req.texts)} > {s.embed_max_texts})")
    embedder = _state.get("embedder")
    if embedder is None:  # defensive: lifespan always sets it
        raise HTTPException(status_code=503, detail="model not loaded")
    vectors = embedder.embed(req.texts)
    return EmbedResponse(model=embedder.model_name, dim=embedder.dim, vectors=vectors)


class RetrieveRequest(BaseModel):
    query: str = Field(min_length=1)
    role_mask: int
    k: int = Field(default=8, ge=1, le=100)
    mode: Mode = "hybrid"
    candidate_depth: int | None = Field(default=None, ge=1, le=500)


class RetrievedTool(BaseModel):
    name: str
    description: str
    input_schema: dict
    rrf: float
    lex_rank: int | None = None
    vec_rank: int | None = None


class RetrieveResponse(BaseModel):
    tools: list[RetrievedTool]
    mode: Mode
    timings_ms: dict


@app.post("/v1/retrieve", response_model=RetrieveResponse)
def retrieve_endpoint(req: RetrieveRequest) -> RetrieveResponse:
    import time

    s = get_settings()
    if req.role_mask <= 0:  # non-zero required (docs/05 §5.2)
        raise HTTPException(status_code=400, detail="role_mask must be a non-zero bitmask")
    embedder = _state.get("embedder")
    if embedder is None:
        raise HTTPException(status_code=503, detail="model not loaded")
    depth = req.candidate_depth or s.candidate_depth

    t0 = time.perf_counter()
    try:
        with connect(s) as conn:
            tools, embed_s, sql_s = retrieve(
                conn, embedder, query=req.query, role_mask=req.role_mask, k=req.k,
                mode=req.mode, candidate_depth=depth, settings=s)
    except Bm25Unavailable:
        raise HTTPException(status_code=400, detail="bm25 unavailable on this database") from None
    total_s = time.perf_counter() - t0

    return RetrieveResponse(
        tools=[RetrievedTool(name=t["name"], description=t["description"],
                             input_schema=t["input_schema"], rrf=round(t["rrf"], 6),
                             lex_rank=t["lex_rank"], vec_rank=t["vec_rank"]) for t in tools],
        mode=req.mode,
        timings_ms={"embed": round(embed_s * 1000, 3), "sql": round(sql_s * 1000, 3),
                    "total": round(total_s * 1000, 3)},
    )


class CatalogTool(BaseModel):
    name: str
    role_mask: int
    is_core: bool
    description: str
    input_schema: dict


class CatalogResponse(BaseModel):
    tools: list[CatalogTool]


@app.get("/v1/catalog", response_model=CatalogResponse)
def catalog_endpoint() -> CatalogResponse:
    """Full tool catalog WITH role_mask (docs/03 §3.7, STEP-09). The gateway loads
    this once at startup and on a refresh timer so it can build full_catalog, the
    core set and the in-gateway role re-check without a Postgres driver of its own
    (keeps all SQL in retrieval-py per the repo's layering rule). Internal only —
    the service binds to localhost."""
    s = get_settings()
    with connect(s) as conn:
        rows = list_catalog(conn)
    return CatalogResponse(tools=[
        CatalogTool(name=r["name"], role_mask=r["role_mask"], is_core=r["is_core"],
                    description=r["description"], input_schema=r["input_schema"]) for r in rows])
