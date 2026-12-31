"""Summary statistics for flux-bench (STEP-16, docs/07 §7.1).

Rates are reported with a 95% Wilson score interval, not a bare percentage:
with small N a raw proportion overstates certainty and its normal-approximation
interval misbehaves near 0 and 1, where our rates (completion, failover) often
sit. Wilson stays inside [0,1] and is well-behaved there. Latencies use nearest-
rank percentiles. All helpers are pure so they are unit-testable (D8).
"""
from __future__ import annotations

import math


def mean(xs: list[float]) -> float:
    return sum(xs) / len(xs) if xs else 0.0


def percentile(xs: list[float], p: float) -> float:
    """Nearest-rank percentile (p in 0..100). Matches retrieval_eval._pct so the
    two evals report latencies the same way."""
    if not xs:
        return 0.0
    s = sorted(xs)
    i = min(len(s) - 1, max(0, round((p / 100) * (len(s) - 1))))
    return s[i]


def wilson(successes: int, n: int, z: float = 1.96) -> tuple[float, float]:
    """95% Wilson score interval for a binomial proportion. z=1.96 ≈ 95%.
    Returns (low, high), both clamped to [0,1]. n==0 returns (0,1): no evidence."""
    if n == 0:
        return 0.0, 1.0
    phat = successes / n
    z2 = z * z
    denom = 1 + z2 / n
    center = (phat + z2 / (2 * n)) / denom
    half = (z * math.sqrt(phat * (1 - phat) / n + z2 / (4 * n * n))) / denom
    return max(0.0, center - half), min(1.0, center + half)


def rate(successes: int, n: int) -> dict:
    """A rate with its N and Wilson interval, the shape summaries embed."""
    lo, hi = wilson(successes, n)
    return {"value": successes / n if n else 0.0, "n": n, "successes": successes,
            "wilson95": [round(lo, 4), round(hi, 4)]}
