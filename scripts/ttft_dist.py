"""Print a TTFT trace's distribution per cold/warm class (Part C, D28.1).

Reads a ttft-trace JSONL (the flux-bench `ttft-trace` scenario output, or any file
with `ttft_ms` + a `cache`/`warm` label) and prints, per class: count, error count,
cached-hit share, p50/p90/p95/p99, a log-scale histogram, and the gap-probe result
(best upper-half adjacent ratio, the fast-mode edge, and whether it clears the
threshold). The gap probe mirrors the router's ttftRing.gapProbe
(gateway-go/internal/router/hedge.go) exactly, so this answers the one question
Part C exists to ask BEFORE any Run 4 pre-registration: is a real provider's TTFT
even bimodal, cold or warm?

stdlib only. Usage: python scripts/ttft_dist.py <trace.jsonl> [gap_ratio]
(gap_ratio default 3.0 = FLUX_HEDGE_GAP_RATIO default.)
"""
import json
import math
import sys

DEFAULT_GAP_RATIO = 3.0  # FLUX_HEDGE_GAP_RATIO default (config.go defaultGapRatio)


def load(path):
    cold, warm, errors = [], [], 0
    cold_cached = warm_cached = 0
    with open(path, encoding="utf-8") as fh:
        for line in fh:
            line = line.strip()
            if not line:
                continue
            r = json.loads(line)
            is_warm = (r.get("warm") is True) or (r.get("cache") == "warm")
            ttft = r.get("ttft_ms")
            status = r.get("status", "ok")
            if ttft is None or ttft <= 0 or (status and status != "ok"):
                errors += 1
                continue
            cached = int(r.get("cached_input_tokens", 0) or 0) > 0
            if is_warm:
                warm.append(float(ttft))
                warm_cached += cached
            else:
                cold.append(float(ttft))
                cold_cached += cached
    return cold, warm, errors, cold_cached, warm_cached


def pct(xs, q):
    """Nearest-rank percentile, matching the gateway's percentile() (hedge.go)."""
    if not xs:
        return 0.0
    s = sorted(xs)
    rank = math.ceil(q / 100.0 * len(s)) - 1
    rank = max(0, min(rank, len(s) - 1))
    return s[rank]


def gap_probe(xs, ratio):
    """Largest adjacent ratio in the UPPER HALF (both samples >= median), and
    whether it clears `ratio`. Mirrors ttftRing.gapProbe: median = sorted[n//2],
    scan consecutive pairs with lo >= median, best = hi/lo, found = best >= ratio."""
    n = len(xs)
    if n < 4 or ratio <= 1:
        return 0.0, 0.0, False
    s = sorted(xs)
    median = s[n // 2]
    best, edge = 0.0, 0.0
    for i in range(n - 1):
        lo, hi = s[i], s[i + 1]
        if lo < median or lo <= 0:
            continue
        gr = hi / lo
        if gr > best:
            best, edge = gr, lo
    return best, edge, best >= ratio


def histogram(xs, bins=12, width=40):
    """Log-scale histogram (TTFT spans orders of magnitude), as ASCII bars."""
    if not xs:
        return ["    (no samples)"]
    lo, hi = min(xs), max(xs)
    if hi <= lo:
        return [f"    all samples ~{lo:.1f} ms (n={len(xs)})"]
    llo, lhi = math.log10(max(lo, 0.1)), math.log10(hi)
    step = (lhi - llo) / bins
    counts = [0] * bins
    for v in xs:
        b = int((math.log10(max(v, 0.1)) - llo) / step)
        counts[min(b, bins - 1)] += 1
    peak = max(counts) or 1
    out = []
    for b in range(bins):
        edge_lo = 10 ** (llo + b * step)
        edge_hi = 10 ** (llo + (b + 1) * step)
        bar = "#" * round(width * counts[b] / peak)
        out.append(f"    {edge_lo:8.1f}-{edge_hi:8.1f} ms | {bar:<{width}} {counts[b]}")
    return out


def report(name, xs, cached, ratio):
    print(f"=== {name}  (n={len(xs)}) ===")
    if not xs:
        print("    (no usable samples)\n")
        return
    print(f"    cached-hit share: {cached}/{len(xs)} = {cached / len(xs) * 100:.1f}%")
    print(f"    p50={pct(xs,50):.1f}  p90={pct(xs,90):.1f}  p95={pct(xs,95):.1f}  "
          f"p99={pct(xs,99):.1f} ms   (min={min(xs):.1f} max={max(xs):.1f})")
    best, edge, found = gap_probe(xs, ratio)
    verdict = f"BIMODAL (gap >= {ratio})" if found else f"unimodal (no gap >= {ratio})"
    print(f"    gap-probe: best upper-half ratio={best:.2f}  edge={edge:.1f} ms  found={found}  -> {verdict}")
    print("    log-scale histogram:")
    for line in histogram(xs):
        print(line)
    print()


def main():
    if len(sys.argv) < 2:
        print(__doc__)
        sys.exit(2)
    path = sys.argv[1]
    ratio = float(sys.argv[2]) if len(sys.argv) > 2 else DEFAULT_GAP_RATIO
    cold, warm, errors, cc, wc = load(path)
    print(f"TTFT trace distribution — {path}  (gap_ratio={ratio})")
    print("TTFT = client-observed THROUGH the gateway (includes ~1-3 ms gateway overhead), "
          "not the provider's own first-token time.")
    print("warm cached-hit share should be > 0 if implicit caching is working; "
          "0 means the prefix did not clear the cache minimum.")
    print(f"usable: cold={len(cold)} warm={len(warm)}  errors/skipped={errors}\n")
    report("COLD (unique prefix)", cold, cc, ratio)
    report("WARM (repeated prefix)", warm, wc, ratio)
    any_bimodal = gap_probe(cold, ratio)[2] or gap_probe(warm, ratio)[2]
    print("summary: a real provider's TTFT here is "
          + ("BIMODAL in at least one class — the D28.1 gap rule has a fast mode to target."
             if any_bimodal else
             "NOT bimodal at this threshold — the gap rule would fall back to percentile."))


if __name__ == "__main__":
    main()
