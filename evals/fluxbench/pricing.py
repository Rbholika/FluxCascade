"""List-price-equivalent cost (STEP-16, M4, docs/07 §7.1, V14).

We pay $0 (D17); a "list-price equivalent" makes token cost comparable without
pretending we paid. Prices come only from limits.yaml, copied from each
provider's pricing page with a date — never invented. Today those entries are
TBD (V14), so cost is None everywhere and summaries print "TBD" until the user
pastes cited per-token prices into limits.yaml.
"""
from __future__ import annotations

from functools import cache
from pathlib import Path

import yaml

LIMITS_PATH = Path(__file__).resolve().parents[1] / "config" / "limits.yaml"


@cache
def _limits(path: Path | str = LIMITS_PATH) -> dict:
    return yaml.safe_load(Path(path).read_text(encoding="utf-8"))


def price_source(provider: str, path: Path | str = LIMITS_PATH) -> dict:
    """The list_price block for a provider (source URL + date) for citation."""
    return (_limits(path).get("providers", {}).get(provider, {}) or {}).get("list_price", {}) or {}


def per_million(provider: str, model: str, path: Path | str = LIMITS_PATH) -> tuple[float, float] | None:
    """(input, output) USD per 1M tokens for a model, or None if not priced yet.
    Reads optional numeric keys input_usd_per_1m / output_usd_per_1m under the
    model, which the user adds from the pricing page (with list_price.read_on)."""
    models = (_limits(path).get("providers", {}).get(provider, {}) or {}).get("models", {}) or {}
    m = models.get(model) or {}
    i, o = m.get("input_usd_per_1m"), m.get("output_usd_per_1m")
    if isinstance(i, (int, float)) and isinstance(o, (int, float)):
        return float(i), float(o)
    return None


def list_price_usd(provider: str, model: str, input_tokens: int, output_tokens: int,
                   path: Path | str = LIMITS_PATH) -> float | None:
    """List-price-equivalent USD for a call, or None (TBD) when unpriced."""
    pm = per_million(provider, model, path)
    if pm is None:
        return None
    i, o = pm
    return round(input_tokens / 1e6 * i + output_tokens / 1e6 * o, 6)
