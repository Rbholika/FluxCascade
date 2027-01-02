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


# ---- pre-registered paired tests for D29 (docs/06 D29) ---------------------
# These back the two co-primary hypotheses. They are EXACT (permutation / binomial),
# never the normal approximation, because N = 24 is small and ties are expected
# (D29: "Exact is required because N is small and many per-task differences will
# tie"). Pure and deterministic so the verdict can be unit-tested against
# hand-computed small cases.


def _avg_ranks(xs: list[float]) -> list[float]:
    """Ranks of xs (1-based), ties given the average of the ranks they span. Used
    to rank |d| for the signed-rank statistic."""
    order = sorted(range(len(xs)), key=lambda i: xs[i])
    ranks = [0.0] * len(xs)
    i = 0
    while i < len(order):
        j = i
        while j + 1 < len(order) and xs[order[j + 1]] == xs[order[i]]:
            j += 1
        avg = (i + 1 + j + 1) / 2.0  # average of the 1-based positions i..j
        for k in range(i, j + 1):
            ranks[order[k]] = avg
        i = j + 1
    return ranks


def wilcoxon_signed_rank_exact(diffs: list[float]) -> dict:
    """EXACT one-sided Wilcoxon signed-rank test, alternative: median(diff) > 0.

    Implements D29 H1 verbatim: "EXACT one-sided Wilcoxon signed-rank — the
    permutation (sign-flip) distribution of the signed-rank statistic, not the
    normal approximation — with Pratt zero-handling (zero-difference pairs are
    kept and ranked, contributing 0 to the statistic)."

    PRATT: |d| is ranked over ALL pairs INCLUDING zeros (so a zero pair pushes the
    nonzero ranks up), but a zero contributes 0 to W+ and its sign is never flipped.
    The p-value is the exact sign-flip permutation distribution of W+ (the sum of
    ranks of positive differences): under H0 each NONZERO pair's sign is +/- with
    prob 1/2. p = P(W+_perm >= W+_observed). Computed by an exact subset-sum DP over
    the nonzero ranks (ranks doubled to integers to carry .5 tie-ranks), so it is
    exact without enumerating all 2**m sign assignments.

    Returns {w_plus, p_value, n_nonzero, n_total}. All-zero diffs -> p=1.0 (no signal).
    """
    absd = [abs(d) for d in diffs]
    ranks = _avg_ranks(absd)                         # Pratt: rank incl. zeros
    nonzero = [(r, d) for r, d in zip(ranks, diffs, strict=True) if d != 0]
    m = len(nonzero)
    w_plus = sum(r for r, d in nonzero if d > 0)
    if m == 0:
        return {"w_plus": 0.0, "p_value": 1.0, "n_nonzero": 0, "n_total": len(diffs)}
    # Double the ranks so any .5 (from tie averaging) becomes an integer for the DP.
    scaled = [round(2 * r) for r, _ in nonzero]   # round() -> int in py3
    target = round(2 * w_plus)
    # counts[s] = number of sign-subsets whose included (positive) ranks sum to s.
    counts = [0] * (sum(scaled) + 1)
    counts[0] = 1
    for w in scaled:
        for s in range(len(counts) - 1, w - 1, -1):
            counts[s] += counts[s - w]
        # entries below w are unchanged (not choosing this rank as positive)
    total = 2 ** m
    ge = sum(counts[s] for s in range(target, len(counts)))
    return {"w_plus": w_plus, "p_value": ge / total, "n_nonzero": m, "n_total": len(diffs)}


def _binom_coeff(n: int, k: int) -> int:
    return math.comb(n, k)


def mcnemar_exact(b: int, c: int) -> dict:
    """EXACT one-sided McNemar test, alternative: b > c (D29 H2).

    Implements D29 H2 verbatim: "exact one-sided McNemar (binomial sign test on the
    discordant pairs), per_task completes tasks full_catalog does not." b = pairs
    where per_task completes and full_catalog does not; c = the reverse. Only the
    n = b + c DISCORDANT pairs carry signal; under H0 each is +/- with prob 1/2, so
    p = P(X >= b), X ~ Binomial(n, 1/2). n == 0 -> p = 1.0.
    """
    n = b + c
    if n == 0:
        return {"b": b, "c": c, "n_discordant": 0, "p_value": 1.0}
    p = sum(_binom_coeff(n, k) for k in range(b, n + 1)) / (2 ** n)
    return {"b": b, "c": c, "n_discordant": n, "p_value": p}


def holm(pvalues: dict[str, float], alpha: float = 0.05) -> dict[str, dict]:
    """Holm step-down over a family of hypotheses (D29: family-wise alpha=0.05 over
    {H1, H2}). Order p ascending; the i-th smallest (1-based) is compared to
    alpha / (m - i + 1); reject while each in turn passes, and STOP at the first that
    fails (no later hypothesis is rejected once an earlier one is retained). For
    m = 2 this is exactly D29's rule: the smaller p vs 0.05/2 = 0.025, the larger vs
    0.05/1 = 0.05, but only if the smaller already passed.

    Returns {name: {p_value, threshold, reject}} for each hypothesis.
    """
    m = len(pvalues)
    ordered = sorted(pvalues.items(), key=lambda kv: kv[1])
    out: dict[str, dict] = {}
    still_rejecting = True
    for i, (name, p) in enumerate(ordered):
        thr = alpha / (m - i)
        reject = still_rejecting and p <= thr
        if not reject:
            still_rejecting = False
        out[name] = {"p_value": p, "threshold": thr, "reject": reject}
    return out
