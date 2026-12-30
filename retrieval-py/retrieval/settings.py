"""Service configuration, from the environment (FLUX_ prefix), defaults in code.

Every tunable that could affect a measurement is read here so it can be logged in
a result row's config_hash later. Secrets (none yet here) would come from the
environment, never a checked-in file.
"""
from __future__ import annotations

import os
from dataclasses import dataclass


@dataclass(frozen=True)
class Settings:
    # Postgres DSN. Default matches docker-compose (flux/flux, localhost:5432).
    pg_dsn: str = os.environ.get("FLUX_PG_DSN", "postgres://flux:flux@127.0.0.1:5432/flux")
    # Embedding model (D5, D18). VERIFY V11: fastembed supports this id at dim 384.
    embed_model: str = os.environ.get("FLUX_EMBED_MODEL", "BAAI/bge-small-en-v1.5")
    embed_dim: int = int(os.environ.get("FLUX_EMBED_DIM", "384"))
    embed_batch: int = int(os.environ.get("FLUX_EMBED_BATCH", "64"))
    # Hard cap on texts per /v1/embed request (DoS guard; internal client only).
    embed_max_texts: int = int(os.environ.get("FLUX_EMBED_MAX_TEXTS", "256"))
    # Local ONNX model cache (git-ignored); keeps the model out of the repo.
    cache_dir: str = os.environ.get("FLUX_EMBED_CACHE", ".fastembed_cache")
    host: str = os.environ.get("FLUX_RET_HOST", "127.0.0.1")
    port: int = int(os.environ.get("FLUX_RET_PORT", "8090"))
    # Reciprocal Rank Fusion constant (D18/§4.3) and default candidate depth per CTE.
    rrf_k: int = int(os.environ.get("FLUX_RRF_K", "60"))
    candidate_depth: int = int(os.environ.get("FLUX_CANDIDATE_DEPTH", "50"))


def get_settings() -> Settings:
    return Settings()
