"""Cold-vs-warm TTFT statistics for a ttft-trace file (Part C, D28.1).

Mechanical (script, not by hand): per class n, p50/p90/p95/p99 with percentile
bootstrap 95% CIs, cached-hit share with a Wilson 95% CI, and two cold-vs-warm
difference tests (Mann-Whitney U and two-sample Kolmogorov-Smirnov, two-sided
p-values). Also prints each class's min TTFT (the warm-min > cold-min oddity is
reported, not explained away). TTFT is client-observed THROUGH the gateway
(~1-3 ms overhead). numpy only (no scipy); MWU uses the tie-corrected normal
approximation and KS the asymptotic Kolmogorov distribution.

Usage: python scripts/ttft_stats.py <trace.jsonl> [n_boot]
"""
import json
import math
import sys

import numpy as np

PCTS = (50, 90, 95, 99)


def load(path):
    cold, warm = [], []
    cold_cached = warm_cached = 0
    cold_n = warm_n = 0
    errors = 0
    with open(path, encoding="utf-8") as fh:
        for line in fh:
            line = line.strip()
            if not line:
                continue
            r = json.loads(line)
            is_warm = (r.get("warm") is True) or (r.get("cache") == "warm")
            if r.get("status") != "ok" or r.get("ttft_ms") is None:
                errors += 1
                continue
            cached = int(r.get("cached_input_tokens", 0) or 0) > 0
            if is_warm:
                warm.append(float(r["ttft_ms"]))
                warm_n += 1
                warm_cached += cached
            else:
                cold.append(float(r["ttft_ms"]))
                cold_n += 1
                cold_cached += cached
    return (np.array(cold), np.array(warm), errors,
            (cold_cached, cold_n), (warm_cached, warm_n))


def boot_pcts(x, pcts, n_boot, rng):
    """Percentile bootstrap 95% CI for each requested percentile."""
    n = len(x)
    idx = rng.integers(0, n, size=(n_boot, n))
    samples = x[idx]  # (n_boot, n)
    out = {}
    for q in pcts:
        point = float(np.percentile(x, q))
        bs = np.percentile(samples, q, axis=1)
        lo, hi = np.percentile(bs, [2.5, 97.5])
        out[q] = (point, float(lo), float(hi))
    return out


def wilson(k, n, z=1.96):
    if n == 0:
        return 0.0, 0.0, 0.0
    p = k / n
    den = 1 + z * z / n
    c = (p + z * z / (2 * n)) / den
    h = z * math.sqrt(p * (1 - p) / n + z * z / (4 * n * n)) / den
    return p, c - h, c + h


def _phi(z):
    return 0.5 * (1 + math.erf(z / math.sqrt(2)))


def mann_whitney_u(a, b):
    """Two-sided MWU with tie-corrected normal approximation + continuity
    correction. Returns (U, z, p). U is for sample `a`."""
    n1, n2 = len(a), len(b)
    allv = np.concatenate([a, b])
    order = np.argsort(allv, kind="mergesort")
    ranks = np.empty(len(allv), float)
    sv = allv[order]
    i = 0
    while i < len(sv):
        j = i
        while j + 1 < len(sv) and sv[j + 1] == sv[i]:
            j += 1
        ranks[order[i:j + 1]] = (i + j) / 2.0 + 1.0  # average rank (1-based)
        i = j + 1
    r1 = ranks[:n1].sum()
    u1 = r1 - n1 * (n1 + 1) / 2.0
    mu = n1 * n2 / 2.0
    # tie correction
    _, counts = np.unique(allv, return_counts=True)
    n = n1 + n2
    tie = (counts ** 3 - counts).sum()
    sigma = math.sqrt(n1 * n2 / 12.0 * ((n + 1) - tie / (n * (n - 1))))
    if sigma == 0:
        return u1, 0.0, 1.0
    z = (u1 - mu + (0.5 if u1 < mu else -0.5)) / sigma  # continuity correction
    p = 2 * (1 - _phi(abs(z)))
    return u1, z, min(1.0, p)


def ks_2samp(a, b):
    """Two-sample KS: D = max|F1-F2|; asymptotic p (Kolmogorov distribution)."""
    a, b = np.sort(a), np.sort(b)
    allv = np.concatenate([a, b])
    cdf_a = np.searchsorted(a, allv, side="right") / len(a)
    cdf_b = np.searchsorted(b, allv, side="right") / len(b)
    d = float(np.max(np.abs(cdf_a - cdf_b)))
    n1, n2 = len(a), len(b)
    en = math.sqrt(n1 * n2 / (n1 + n2))
    lam = (en + 0.12 + 0.11 / en) * d
    # Q_ks(lam) = 2 sum_{k>=1} (-1)^{k-1} exp(-2 k^2 lam^2)
    p = 2 * sum((-1) ** (k - 1) * math.exp(-2 * k * k * lam * lam) for k in range(1, 101))
    return d, max(0.0, min(1.0, p))


def main():
    path = sys.argv[1]
    n_boot = int(sys.argv[2]) if len(sys.argv) > 2 else 10000
    cold, warm, errors, (cc, cn), (wc, wn) = load(path)
    rng = np.random.default_rng(42)  # reproducible bootstrap

    print(f"TTFT cold-vs-warm stats — {path}")
    print("TTFT = client-observed THROUGH the gateway (~1-3 ms overhead). "
          f"errors/excluded={errors}. bootstrap B={n_boot}, seed 42.\n")

    for name, x, (k, n) in [("COLD", cold, (cc, cn)), ("WARM", warm, (wc, wn))]:
        bp = boot_pcts(x, PCTS, n_boot, rng)
        p, lo, hi = wilson(k, n)
        print(f"=== {name} ===  n={len(x)}  min={x.min():.1f} ms  max={x.max():.1f} ms")
        print(f"    cached-hit share: {k}/{n} = {p*100:.1f}% [Wilson {lo*100:.1f}, {hi*100:.1f}]")
        for q in PCTS:
            pt, clo, chi = bp[q]
            print(f"    p{q:<2} = {pt:7.1f} ms  [95% boot {clo:7.1f}, {chi:7.1f}]")
        # At n~=100 the p99 sits on the top 1-2 order statistics, so its bootstrap
        # CI upper bound is pinned at the observed max: the p99 is indicative only.
        p99_hi = bp[99][2]
        if len(x) < 300 and p99_hi >= float(x.max()) - 1e-6:
            print(f"    note: p99 CI upper bound == observed max ({x.max():.1f} ms) "
                  f"at n={len(x)} — p99 is indicative only, not a stable tail estimate.")
        print()

    print(f"min-TTFT oddity: warm min {warm.min():.1f} ms > cold min {cold.min():.1f} ms "
          f"(reported, not explained).")
    u, z, pu = mann_whitney_u(cold, warm)
    d, pk = ks_2samp(cold, warm)
    print("\ncold vs warm difference tests (two-sided):")
    print(f"    Mann-Whitney U = {u:.0f}  z = {z:.3f}  p = {pu:.4g}")
    print(f"    KS            D = {d:.3f}            p = {pk:.4g}")
    print(f"    medians: cold {np.median(cold):.1f} vs warm {np.median(warm):.1f} ms")


if __name__ == "__main__":
    main()
