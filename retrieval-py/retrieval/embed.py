"""Local ONNX text embeddings (D5, D18, D21).

fastembed runs bge-small-en-v1.5 on onnxruntime — no PyTorch, CPU-only, so it fits
the laptop budget and keeps query-embedding latency predictable (we report it).
The model is loaded once and reused; query embedding happens per request, catalog
embedding happens once at seed time.

VERIFY V11 (fastembed model registry, confirmed 2026-12-30 on fastembed 0.10.0):
`TextEmbedding.list_supported_models()` lists `BAAI/bge-small-en-v1.5` with dim 384.
https://qdrant.github.io/fastembed/examples/Supported_Models/
"""
from __future__ import annotations

from functools import lru_cache

from fastembed import TextEmbedding

from .settings import Settings, get_settings


class Embedder:
    """Wraps a single loaded TextEmbedding. Construction loads (and, first time,
    downloads to the cache) the ONNX model, then asserts the output dimension so a
    model/dim mismatch fails loud at startup, not at query time."""

    def __init__(self, settings: Settings | None = None):
        self.settings = settings or get_settings()
        self.model_name = self.settings.embed_model
        self.dim = self.settings.embed_dim
        self._model = TextEmbedding(model_name=self.model_name, cache_dir=self.settings.cache_dir)
        probe = next(iter(self._model.embed(["dimension probe"])))
        got = len(probe)
        if got != self.dim:
            raise RuntimeError(
                f"embedding dim {got} != configured {self.dim} for {self.model_name}; "
                "check FLUX_EMBED_MODEL/FLUX_EMBED_DIM"
            )

    def embed(self, texts: list[str]) -> list[list[float]]:
        """Embed texts in config-sized batches. Returns one 384-float vector per
        input, in order. fastembed yields numpy arrays; we hand back plain lists
        so callers (JSON, SQL) need no numpy."""
        if not texts:
            return []
        vectors = self._model.embed(texts, batch_size=self.settings.embed_batch)
        return [v.tolist() for v in vectors]


@lru_cache(maxsize=1)
def get_embedder() -> Embedder:
    """Process-wide singleton so the model is loaded exactly once."""
    return Embedder()
