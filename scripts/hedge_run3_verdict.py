#!/usr/bin/env python3
"""D28.1 Run-3 mechanical verdict (pre-registered in 06-DECISIONS D28.1, 8b142c5).

Reads a hedge-sweep JSONL with arms off|p95|gap at tails 3% and 10% (one seed),
and computes, exactly as pre-registered:

  - per-arm tail-exceedance P(TTFT>100ms) with a Wilson 95% CI;
  - paired discordant counts vs `off` on common CRN nonces (b = off-slow/arm-fast,
    c = off-fast/arm-slow);
  - an EXACT one-sided McNemar p-value (binomial on the discordant pairs) for each
    hypothesis, then HOLM adjustment across H1-H3 at alpha=0.05;
  - side constraints (p50 regression, extra-request rate, wasted-input PROXY, errors);
  - H1/H2/H3 PASS/FAIL and the ACCEPT/REJECT verdict.

No third-party deps (stdlib only), so it runs in the repo's venv or bare python.
Usage: python scripts/hedge_run3_verdict.py evals/results/<run3>.jsonl
"""
import json
import math
import sys

EXCEED_MS = 100.0
ALPHA = 0.05
NI_MARGIN_PP = 0.5  # H3 non-inferiority margin, percentage points


def load(path):
    rows = {}
    with open(path, encoding="utf-8") as fh:
        for line in fh:
            line = line.strip()
            if not line:
                continue
            r = json.loads(line)
            rows[(round(r["tail_frac"], 4), r["arm"])] = r
    return rows


def wilson(k, n, z=1.96):
    if n == 0:
        return 0.0, 0.0, 0.0
    p = k / n
    den = 1 + z * z / n
    c = (p + z * z / (2 * n)) / den
    h = z * math.sqrt(p * (1 - p) / n + z * z / (4 * n * n)) / den
    return p, c - h, c + h


def exceed_map(row):
    """nonce -> 1 if TTFT>threshold else 0, from the row's paired map."""
    return {n: (1 if ms > EXCEED_MS else 0) for n, ms in row.get("paired", {}).items()}


def discordant(a, b):
    """Pairs over common nonces. Returns (b_cnt, c_cnt, n_common) where
    b_cnt = a-slow & b-fast (b improves over a), c_cnt = a-fast & b-slow."""
    common = set(a) & set(b)
    bc = cc = 0
    for n in common:
        if a[n] == 1 and b[n] == 0:
            bc += 1
        elif a[n] == 0 and b[n] == 1:
            cc += 1
    return bc, cc, len(common)


def mcnemar_exact_one_sided(b, c):
    """Exact one-sided McNemar: under H0 each discordant pair is 50/50, so the
    number of 'wrong-way' pairs c ~ Binomial(b+c, 0.5). Evidence that the arm
    improves = c surprisingly small: p = P(X <= c). Returns 1.0 if no discordant."""
    n = b + c
    if n == 0:
        return 1.0
    p = sum(math.comb(n, k) for k in range(c + 1)) * (0.5 ** n)
    return min(1.0, p)


def holm(pvals):
    """Holm step-down adjusted p-values, returned in the original order."""
    idx = sorted(range(len(pvals)), key=lambda i: pvals[i])
    m = len(pvals)
    adj = [0.0] * m
    running = 0.0
    for rank, i in enumerate(idx):
        a = (m - rank) * pvals[i]
        running = max(running, a)
        adj[i] = min(1.0, running)
    return adj


def exc(row):
    ttfts = row["ttfts_ms"]
    k = sum(1 for v in ttfts if v > EXCEED_MS)
    return k, len(ttfts)


def main():
    path = sys.argv[1]
    rows = load(path)

    def get(tail, arm):
        return rows[(round(tail, 4), arm)]

    # --- per-hypothesis exact one-sided McNemar p (gap vs off, gap vs p95) ---
    # H1: gap vs off @10% ; H2: gap vs off @3% ; H3: gap vs p95 @3% (gap no worse)
    off10, gap10 = exceed_map(get(0.10, "off")), exceed_map(get(0.10, "gap"))
    off03, gap03, p9503 = exceed_map(get(0.03, "off")), exceed_map(get(0.03, "gap")), exceed_map(get(0.03, "p95"))
    b1, c1, _ = discordant(off10, gap10)
    b2, c2, _ = discordant(off03, gap03)
    # H3 direction: gap no worse than p95 -> treat p95 as baseline 'a'
    b3, c3, _ = discordant(p9503, gap03)
    p1 = mcnemar_exact_one_sided(b1, c1)
    p2 = mcnemar_exact_one_sided(b2, c2)
    p3 = mcnemar_exact_one_sided(b3, c3)
    ph1, ph2, ph3 = holm([p1, p2, p3])

    # --- arms table per tail ---
    print(f"D28.1 Run 3 — confirmatory verdict (pre-registered 8b142c5)  file={path}")
    print(f"exceedance = P(TTFT>{EXCEED_MS:.0f}ms); paired vs off on common CRN nonces; exact 1-sided McNemar; Holm across H1-H3; alpha={ALPHA}\n")
    for tail in (0.03, 0.10):
        off = get(tail, "off")
        ok, no = exc(off)
        pOff, loOff, hiOff = wilson(ok, no)
        print(f"=== tail = {tail*100:.0f}% ===  off exceedance={pOff*100:.2f}% [{loOff*100:.2f},{hiOff*100:.2f}] (n={no}) p50={off['p50_ms']:.1f}ms")
        print(f"  {'arm':4} {'exceedance [95% CI]':24} {'b/c':9} {'p50 Δ':7} {'extra':6} {'wasted*':7} {'err':5}")
        offmap = exceed_map(off)
        for arm in ("p95", "gap"):
            r = get(tail, arm)
            k, n = exc(r)
            p, lo, hi = wilson(k, n)
            bb, cc, _ = discordant(offmap, exceed_map(r))
            p50d = (r["p50_ms"] - off["p50_ms"]) / off["p50_ms"] * 100 if off["p50_ms"] else 0
            extra = r["hedged_rate"] * 100
            err = r["errors"] / r["n"] * 100
            ci = f"{p*100:.2f}% [{lo*100:.2f},{hi*100:.2f}]"
            print(f"  {arm:4} {ci:24} {f'{bb}/{cc}':9} {p50d:+6.1f}% {extra:5.1f}% {extra:6.1f}% {err:4.1f}%")
        print()

    # --- hypotheses ---
    def exc_rate(tail, arm):
        k, n = exc(get(tail, arm))
        return k / n if n else 0.0

    e_off10, e_gap10 = exc_rate(0.10, "off"), exc_rate(0.10, "gap")
    e_off03, e_gap03, e_p9503 = exc_rate(0.03, "off"), exc_rate(0.03, "gap"), exc_rate(0.03, "p95")
    H1 = (e_gap10 <= 0.5 * e_off10) and (ph1 < ALPHA)
    H2 = (e_gap03 <= 0.5 * e_off03) and (ph2 < ALPHA)
    H3 = (e_gap03 <= e_p9503 + NI_MARGIN_PP / 100.0)  # margin inequality (p3 reported, Holm-adjusted)

    print("--- hypotheses (exact McNemar raw p -> Holm) ---")
    print(f"  H1 gap>off @10%: exceedance {e_gap10*100:.2f}% <= 0.5*off {0.5*e_off10*100:.2f}% = {e_gap10 <= 0.5*e_off10}; b/c={b1}/{c1} p={p1:.3g} holm={ph1:.3g}  => {'PASS' if H1 else 'FAIL'}")
    print(f"  H2 gap>off @3% : exceedance {e_gap03*100:.2f}% <= 0.5*off {0.5*e_off03*100:.2f}% = {e_gap03 <= 0.5*e_off03}; b/c={b2}/{c2} p={p2:.3g} holm={ph2:.3g}  => {'PASS' if H2 else 'FAIL'}")
    print(f"  H3 gap NI p95 @3%: gap {e_gap03*100:.2f}% <= p95 {e_p9503*100:.2f}% + {NI_MARGIN_PP}pp = {H3}; (gap-vs-p95 b/c={b3}/{c3} p={p3:.3g} holm={ph3:.3g})  => {'PASS' if H3 else 'FAIL'}")

    # --- side constraints ---
    print("\n--- side constraints (every hedged arm, both tails) ---")
    side_ok = True
    for tail in (0.03, 0.10):
        off = get(tail, "off")
        for arm in ("p95", "gap"):
            r = get(tail, arm)
            p50d = (r["p50_ms"] - off["p50_ms"]) / off["p50_ms"] * 100 if off["p50_ms"] else 0
            extra = r["hedged_rate"]
            err = r["errors"] / r["n"]
            budget = r.get("budget", 0.10)
            ok_p50 = p50d <= 5.0
            ok_extra = extra <= budget + 1e-9
            ok_waste = extra <= 0.10  # wasted PROXY = hedged rate
            ok_err = err <= 0.005
            cell_ok = ok_p50 and ok_extra and ok_waste and ok_err
            side_ok = side_ok and cell_ok
            print(f"  tail={tail*100:.0f}% {arm}: p50Δ {p50d:+.1f}%<=5 {ok_p50} | extra {extra*100:.1f}%<=budget {budget*100:.0f}% {ok_extra} | wasted {extra*100:.1f}%<=10 {ok_waste} | err {err*100:.2f}%<=0.5 {ok_err} => {'ok' if cell_ok else 'VIOLATED'}")

    verdict = H1 and H2 and H3 and side_ok
    print(f"\n=== VERDICT: {'ACCEPT' if verdict else 'REJECT'} D28.1 === (H1={H1} H2={H2} H3={H3} side={side_ok})")
    pred = "gap ACCEPT both tails; p95 no improvement @10% (|net|<1pp); p95 improves @3%"
    net_p95_10 = (e_off10 - exc_rate(0.10, "p95")) * 100
    print(f"prediction: {pred}")
    print(f"  p95 @10% net = {net_p95_10:+.2f}pp (|net|<1pp => {'hit' if abs(net_p95_10)<1 else 'miss'})")


if __name__ == "__main__":
    main()
