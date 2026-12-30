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

from .embed import Embedder, get_embedder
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
