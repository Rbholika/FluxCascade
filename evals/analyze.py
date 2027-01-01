"""Summarize flux-bench result files into the README tables (STEP-17, docs/07 §7.7).

Reads result rows (latest file per scenario by default, or explicit paths) and
emits Tables A-E in Markdown. Every cell carries its N and a mock/real label;
every table is footnoted with the result file names + commit SHAs and the
"on a synthetic N-task benchmark" label. This file does no measuring and invents
no numbers — it only aggregates rows other tools wrote (D8). Rates get a 95%
Wilson interval; a metric with too few samples is shown with its N so the reader
can judge it.

Run:  python evals/analyze.py --markdown
"""
from __future__ import annotations

import argparse
import collections
import glob
import json
import os
import sys
from pathlib import Path

from fluxbench import (
    budget,
    ollama_log,
    stats,  # evals/ (this file's dir) is on sys.path when run as a script
)

RESULTS_DIR = Path(__file__).resolve().parent / "results"
PUBLISHED_DIR = RESULTS_DIR / "published"


def _load(path: Path) -> list[dict]:
    return [json.loads(ln) for ln in path.read_text(encoding="utf-8").splitlines() if ln.strip()]


def latest_per_scenario(results_dir: Path = RESULTS_DIR) -> dict[str, Path]:
    """Newest result file per scenario (by filename date, then mtime). A PUBLISHED
    file (results/published/) is authoritative and wins over any scratch re-run of
    the same scenario, so a committed number is never shadowed by a later local run.
    Dirty-tagged files are included but their rows carry "dirty": true (footnoted)."""
    best: dict[str, tuple] = {}
    for p in glob.glob(str(results_dir / "*.jsonl")):
        path = Path(p)
        # filename: <date>_<scenario>_<sha>.jsonl  (scenario may contain '-')
        stem = path.stem
        date, _, rest = stem.partition("_")
        scenario, _, _sha = rest.rpartition("_")
        key = (date, os.path.getmtime(p))
        if scenario not in best or key > best[scenario][0]:
            best[scenario] = (key, path)
    scratch = {s: v[1] for s, v in best.items()}
    # Overlay published/ (authoritative): newest published file per scenario wins.
    pub: dict[str, tuple] = {}
    for p in glob.glob(str(PUBLISHED_DIR / "*.jsonl")):
        path = Path(p)
        date, _, rest = path.stem.partition("_")
        scenario, _, _sha = rest.rpartition("_")
        key = (date, os.path.getmtime(p))
        if scenario not in pub or key > pub[scenario][0]:
            pub[scenario] = (key, path)
    scratch.update({s: v[1] for s, v in pub.items()})
    return scratch


def _attach_ollama_prompt_eval(files: dict[str, Path], rows_by: dict[str, list[dict]]) -> None:
    """For real-failover-tax, pair the rows with the sibling Ollama server log and
    stamp each row with `_prompt_eval_ms` (the server-measured prompt-eval time). This
    is the clean cache signal: cold−warm prompt-eval ms is the Ollama prompt-cache
    component, unconfounded by output length (which temp-0.8 generation varies). The
    pairing asserts the cold/warm cache state and raises if the log doesn't line up,
    so a mismatched log can never be reported as valid M7 (fix #1, #2)."""
    for scn, path in files.items():
        if scn != "real-failover-tax":
            continue
        log = path.parent / (path.stem + ".ollama.log")
        if not log.exists():
            continue
        for row, req in ollama_log.pair_with_rows(ollama_log.parse_file(log), rows_by[scn]):
            row["_prompt_eval_ms"] = req.prompt_eval_ms


def _upstream_label(rows: list[dict]) -> str:
    ups = sorted({r.get("upstream", "?") for r in rows})
    return "mock" if ups == ["mock"] else "/".join(ups)


def _dirty(rows: list[dict]) -> bool:
    return any(r.get("dirty") for r in rows)


def _hybrid_rc_mrr(path: Path) -> tuple[float, float] | None:
    """(recall@5, MRR) for the hybrid mode in a retrieval-ablation file, or None."""
    hyb = [r for r in _load(path) if r.get("strategy") == "hybrid"]
    if not hyb:
        return None
    return (stats.mean([r["recall_at_5"] for r in hyb]),
            stats.mean([r["reciprocal_rank"] for r in hyb]))


def _retrieval_reproduction_note() -> str:
    """Compare the published retrieval-ablation run with any scratch re-run, computing
    BOTH values from the files (no hardcoded numbers). We use an exact scan (pg_search
    BM25 + pgvector, no ANN), so the note only reports the two values + SHAs; it makes
    no tie/ANN claim (fix #3)."""
    pub = [Path(p) for p in glob.glob(str(PUBLISHED_DIR / "*_retrieval-ablation_*.jsonl"))]
    scr = [Path(p) for p in glob.glob(str(RESULTS_DIR / "*_retrieval-ablation_*.jsonl"))]
    if not pub or not scr:
        return ""
    pp, sp = max(pub), max(scr)  # lexical max = newest by date-prefixed filename
    pr, sr = _hybrid_rc_mrr(pp), _hybrid_rc_mrr(sp)
    if not pr or not sr:
        return ""
    psha, ssha = pp.stem.rpartition("_")[2], sp.stem.rpartition("_")[2]
    return (f"\n\n_Table A retrieval cites the published run. Published ({psha}): hybrid "
            f"recall@5={pr[0]:.3f}, MRR={pr[1]:.3f}. STEP-17 re-run ({ssha}): recall@5={sr[0]:.3f}, "
            f"MRR={sr[1]:.3f}. Both computed from the files; retrieval is an exact scan (no ANN)._")


def _footnote(files: dict[str, Path], rows_by: dict[str, list[dict]]) -> str:
    parts = []
    for scn, path in files.items():
        sha = path.stem.rpartition("_")[2]
        tag = " (DIRTY/scratch)" if _dirty(rows_by.get(scn, [])) else ""
        parts.append(f"`{path.name}` sha={sha}{tag}")
    note = "_On a synthetic benchmark. Sources: " + "; ".join(parts) + "._"
    if "retrieval-ablation" in files:
        note += _retrieval_reproduction_note()
    return note


# ---- tables ----------------------------------------------------------------

def _rate_limited_excluded(r: dict) -> bool:
    """A surviving 429 is excluded ONLY when it is a genuine provider rate limit —
    i.e. a real upstream (groq/gemini/ollama) with no injected chaos. In a chaos
    scenario the 429 is the *treatment*: the whole point is that the router must
    still complete (with_router) or visibly fail (without_router), so those rows
    must be scored, never dropped. Injected chaos runs on the mock upstream for the
    agent scenarios; `chaos_injected` is the belt-and-braces flag for any future
    real run that forces a 429 (the row carries it from STEP-21 on)."""
    if not r.get("rate_limited"):
        return False
    # Keep it (don't exclude) when the 429 was injected: mock upstream, or a row that
    # explicitly marks injected chaos. Exclude only a genuine real-provider limit.
    return not (r.get("upstream") == "mock" or r.get("chaos_injected"))


def _split(rows: list[dict]) -> tuple[list[dict], int, int]:
    """(scored rows, excluded count, infeasible count). A genuine 429 that survived
    the retry, an Ollama ctx_risk turn, a truncated (finish_reason=length) turn, and
    an infeasible cell are not task failures — they are excluded from M2/M6 and
    reported as counts (§7.2, §7.5). An *injected*-chaos 429 is NOT excluded (it is
    the treatment) — see _rate_limited_excluded."""
    def _excluded(r: dict) -> bool:
        return bool(_rate_limited_excluded(r) or r.get("ctx_risk") or r.get("truncated_output"))
    scored = [r for r in rows if not _excluded(r) and not r.get("infeasible")]
    excl = sum(1 for r in rows if _excluded(r))
    inf = sum(1 for r in rows if r.get("infeasible"))
    return scored, excl, inf


# ---- revised-after-run scoring (STEP-17, post-hoc, labeled in docs) ---------
# The headline tables use _split (the PRE-REGISTERED scoring declared before the
# run). Two failures found on inspection were neither a wrong selection nor a real
# completion, so after the run we also exclude them — always labeled "revised after
# run (reason: …)", never silently folded into the pre-registered number.

def _pipeline_error(r: dict) -> bool:
    """Empty/malformed upstream body: the task got no usable model turn at all (no
    tokens in either direction but an error was recorded). Scoring it F1/completion=0
    would blame the model for a transport cut, so it is excluded and counted."""
    return bool(r.get("errors")) and not r.get("input_tokens") and not r.get("output_tokens")


def _cap_truncated(r: dict) -> bool:
    """A single-turn row whose output hit the provider max_tokens cap. The loop only
    flags truncated_output on finish_reason=length; gpt-oss can exhaust the cap with
    reasoning and return another reason, so that detector misses it. output_tokens is
    a row-level SUM across turns, so this is only safe to read on single-turn rows
    (where the sum is that one turn); multi-turn totals legitimately exceed the
    per-turn cap. Excluded and counted, not a model miss."""
    up = r.get("upstream", "")
    if up not in budget.PROVIDER_MAX_TOKENS or r.get("turns") != 1:
        return False
    return int(r.get("output_tokens") or 0) >= budget.provider_max_tokens(up)


def _revised(rows: list[dict]) -> tuple[list[dict], collections.Counter]:
    """Scored rows after ALSO applying the post-hoc exclusions, with a reason count.
    Pre-registered exclusions apply first (via _split)."""
    scored, _e, _i = _split(rows)
    counts: collections.Counter = collections.Counter()
    keep = []
    for r in scored:
        if _pipeline_error(r):
            counts["pipeline_error"] += 1
        elif _cap_truncated(r):
            counts["cap_truncated"] += 1
        else:
            keep.append(r)
    return keep, counts


def _rate_line(scored: list[dict], metric: str) -> str:
    """'value [wilson] (N=.., F1mean=..)' for a set of scored rows. metric is 'f1'
    (exact-match rate of F1>=0.999) or 'success' (completion)."""
    if not scored:
        return "N=0"
    if metric == "f1":
        k = sum(1 for x in scored if x.get("f1", 0.0) >= 0.999)
        extra = f", F1mean={stats.mean([x.get('f1', 0.0) for x in scored]):.3f}"
    else:
        k = sum(1 for x in scored if x.get("success"))
        extra = ""
    w = stats.rate(k, len(scored))
    return (f"{w['value']:.2f} [{w['wilson95'][0]:.2f}, {w['wilson95'][1]:.2f}] "
            f"(N={len(scored)}{extra})")


def _revision_notes(scn: str, rows_by: dict[str, list[dict]], metric: str) -> list[str]:
    """Labeled pre-registered-vs-revised lines for a scenario's conditions, only where
    a post-hoc exclusion actually changed the set."""
    lines: list[str] = []
    for cond, rows in _by_condition(rows_by.get(scn, [])).items():
        keep, counts = _revised(rows)
        posthoc = counts["pipeline_error"] + counts["cap_truncated"]
        if not posthoc:
            continue
        pre_scored, _e, _i = _split(rows)
        reason = ", ".join(f"{n}×{name}" for name, n in sorted(counts.items()) if n)
        lines.append(
            f"- `{scn}:{cond}` — **pre-registered** {_rate_line(pre_scored, metric)}; "
            f"**revised after run** {_rate_line(keep, metric)} (reason: excludes {reason}).")
    return lines


def table_a(files, rows_by) -> str:
    """Retrieval modes (recall@5/MRR) + selection F1 (M2) with N, exact-match rate
    and its 95% Wilson interval. Rate-limited / infeasible rows are excluded with a
    count (never counted as a wrong selection)."""
    out = ["### Table A — Retrieval & selection _(synthetic benchmark; N per row)_", "",
           "| mode / condition | recall@5 | MRR | F1 strict | F1 equiv | exact-match [95% Wilson] | N | excl | upstream |",
           "|---|---|---|---|---|---|---|---|---|"]
    ra = rows_by.get("retrieval-ablation", [])
    by_mode = collections.defaultdict(list)
    for r in ra:
        by_mode[r["strategy"]].append(r)
    for mode, rs in by_mode.items():
        r5 = stats.mean([x["recall_at_5"] for x in rs])
        mrr = stats.mean([x["reciprocal_rank"] for x in rs])
        out.append(f"| {mode} | {r5:.3f} | {mrr:.3f} | – | – | – | {len(rs)} | – | local |")
    # selection F1 (M2) from agent scenarios that score tool calls
    for scn in ("select-full-vs-rag", "strategy-sweep"):
        for cond, rows in _by_condition(rows_by.get(scn, [])).items():
            scored, excl_n, inf = _split(rows)
            if not scored:
                excl = f"excl={excl_n},inf={inf}"
                out.append(f"| {scn}:{cond} | – | – | – | – | – | 0 | {excl} | {_upstream_label(rows)} |")
                continue
            f1 = stats.mean([x.get("f1", 0.0) for x in scored])
            f1e = stats.mean([x.get("f1_equiv", 0.0) for x in scored])
            exact = sum(1 for x in scored if x.get("f1", 0.0) >= 0.999)
            w = stats.rate(exact, len(scored))
            excl = f"excl={excl_n},inf={inf}" if (excl_n or inf) else "0"
            out.append(f"| {scn}:{cond} | – | – | {f1:.3f} | {f1e:.3f} | "
                       f"{w['value']:.2f} [{w['wilson95'][0]:.2f}, {w['wilson95'][1]:.2f}] | "
                       f"{len(scored)} | {excl} | {_upstream_label(scored)} |")
    notes = _revision_notes("select-full-vs-rag", rows_by, "f1")
    if notes:
        out += ["", ("_M2 selection rows above are **pre-registered** scoring. "
                "Revised-after-run adjustments (post-hoc, labeled):_"), *notes]
        # Token reduction = mean full_catalog input / mean per_task input, per_task
        # mean taken over the REVISED set (pipeline-error row carries 0 input tokens
        # and would deflate the mean). Both means computed from the rows (D8).
        byc = _by_condition(rows_by.get("select-full-vs-rag", []))
        full = [r["input_tokens"] for r in byc.get("full_catalog", [])]
        per_all = byc.get("per_task", [])
        per_rev = [r["input_tokens"] for r in per_all if not _pipeline_error(r)]
        per_inc = [r["input_tokens"] for r in per_all]
        if full and per_rev and per_inc:
            fm, pr, pi = stats.mean(full), stats.mean(per_rev), stats.mean(per_inc)
            out.append(
                f"- token reduction = mean(full_catalog input {fm:.0f}) / "
                f"mean(per_task input {pr:.0f}, N={len(per_rev)} excl. pipeline-error row) = "
                f"**{fm/pr:.0f}×** (incl. the 0-token row: {fm/pi:.0f}×).")
    return "\n".join(out)


def _by_condition(rows: list[dict]) -> dict[str, list[dict]]:
    d = collections.defaultdict(list)
    for r in rows:
        d[r.get("condition") or r.get("strategy", "?")].append(r)
    return d


def table_b(files, rows_by) -> str:
    """Tokens, prefix-change rate, offloaded bytes, cost (TBD) per strategy."""
    out = ["### Table B — Tokens & cost per task", "",
           ("| scenario:condition | input tokens (mean) | prefix-change turns (mean) | "
            "offloaded bytes (mean) | list price | N | upstream |"),
           "|---|---|---|---|---|---|---|"]
    for scn in ("strategy-sweep", "offload-on-off", "cache-threshold", "select-full-vs-rag"):
        for cond, rs in _by_condition(rows_by.get(scn, [])).items():
            intok = stats.mean([x["input_tokens"] for x in rs])
            pch = stats.mean([x.get("prefix_changes", 0) for x in rs])
            off = stats.mean([x.get("offloaded_bytes", 0) for x in rs])
            priced = [x["list_price_usd"] for x in rs if x.get("list_price_usd") is not None]
            price = f"${stats.mean(priced):.4f}" if priced else "TBD"
            lab = _upstream_label(rs)
            tok = f"{intok:.0f}{' (mock)' if lab == 'mock' else ''}"
            out.append(f"| {scn}:{cond} | {tok} | {pch:.1f} | {off:.0f} | {price} | {len(rs)} | {lab} |")
    return "\n".join(out)


def table_c(files, rows_by) -> str:
    """Latency P50/P95 per turn (and retrieval stage where present)."""
    out = ["### Table C — Latency (ms)", "",
           "| scenario:condition | turn P50 | turn P95 | N turns | upstream |",
           "|---|---|---|---|---|"]
    for scn in ("strategy-sweep", "select-full-vs-rag", "real-free-tier"):
        for cond, rs in _by_condition(rows_by.get(scn, [])).items():
            turns = [t for x in rs for t in x.get("latency_ms", {}).get("p_turn", [])]
            if not turns:
                continue
            out.append(f"| {scn}:{cond} | {stats.percentile(turns, 50):.1f} | "
                       f"{stats.percentile(turns, 95):.1f} | {len(turns)} | {_upstream_label(rs)} |")
    return "\n".join(out)


def table_d(files, rows_by) -> str:
    """Completion under chaos (with/without router) + failover tax (cold/warm)."""
    out = ["### Table D — Resilience & failover tax _(synthetic benchmark; completion = M6)_", "",
           "| scenario:condition | completion | 95% Wilson | N | excl | upstream |",
           "|---|---|---|---|---|---|"]
    for scn in ("chaos-429-storm", "chaos-ttft-spike", "chaos-midstream", "real-free-tier"):
        for cond, rows in _by_condition(rows_by.get(scn, [])).items():
            scored, excl_n, inf = _split(rows)
            if not scored:
                out.append(f"| {scn}:{cond} | – | – | 0 | excl={excl_n},inf={inf} | {_upstream_label(rows)} |")
                continue
            succ = sum(1 for x in scored if x.get("success"))
            r = stats.rate(succ, len(scored))
            excl = f"excl={excl_n},inf={inf}" if (excl_n or inf) else "0"
            out.append(f"| {scn}:{cond} | {r['value']:.2f} | "
                       f"[{r['wilson95'][0]:.2f}, {r['wilson95'][1]:.2f}] | {len(scored)} | "
                       f"{excl} | {_upstream_label(scored)} |")
    m6_notes = _revision_notes("real-free-tier", rows_by, "success")
    if m6_notes:
        out += ["", ("_M6 completion rows above are **pre-registered** scoring. "
                "Revised-after-run adjustments (post-hoc, labeled):_"), *m6_notes]
    # failover tax (mock failover-tax + real-failover-tax). N = tasks per cache state.
    for scn in ("failover-tax", "real-failover-tax"):
        ft = rows_by.get(scn, [])
        if not ft:
            continue
        # Exclude measured calls made while the model was unloaded (paying load time).
        unloaded = sum(1 for r in ft if r["failover"].get("model_loaded") is False)
        ft = [r for r in ft if r["failover"].get("model_loaded") is not False]
        note = f" (excluded {unloaded} rows: model_loaded=false)" if unloaded else ""
        out += ["", (f"**{scn}** — provider tax vs baseline (same nonce prefix), per cache state{note}. "
                     "Δ ms is TOTAL request latency (Groq baseline → Ollama failover), which at temp 0.8 "
                     "is confounded by output length; the cache component below uses prompt-eval ms only:"), "",
                "| tax | backup cache | Δ tokens (mean) | Δ ms total-latency (mean) | Δ usd | N tasks | upstream |",
                "|---|---|---|---|---|---|---|"]
        by_cache: dict[str, list[dict]] = collections.defaultdict(list)
        for r in ft:
            by_cache[r["failover"].get("backup_cache", "?")].append(r)
        tax_tok = {}
        tax_ms = {}
        peval = {}  # mean server prompt-eval ms per cache state (from the log), if attached
        for cache, rs in by_cache.items():
            tax_tok[cache] = stats.mean([x["failover"]["tax"]["tokens"] for x in rs])
            tax_ms[cache] = stats.mean([x["failover"]["tax"]["ms"] for x in rs])
            pe = [x["_prompt_eval_ms"] for x in rs if x.get("_prompt_eval_ms") is not None]
            if pe:
                peval[cache] = stats.mean(pe)
            out.append(f"| M7 | {cache} | {tax_tok[cache]:.0f} | {tax_ms[cache]:.1f} | TBD | "
                       f"{len(rs)} | {_upstream_label(rs)} |")
        # Cache component = cold−warm PROMPT-EVAL ms (the KV-prefix rebuild cost on the
        # backup), isolated from generation time (fix #2). Falls back to the total-latency
        # delta only when no server log is paired (e.g. the mock scenario, where cold==warm).
        n_pair = min(len(by_cache.get("cold", [])), len(by_cache.get("warm", [])))
        if "cold" in peval and "warm" in peval:
            out.append(f"| M7 cache (cold−warm prompt-eval, from log) | Ollama only | – | "
                       f"{peval['cold']-peval['warm']:.1f} | – | {n_pair} | ollama |")
        elif "cold" in tax_ms and "warm" in tax_ms:
            out.append(f"| M7 cache (cold−warm total-latency) | Ollama only | {tax_tok['cold']-tax_tok['warm']:.0f} | "
                       f"{tax_ms['cold']-tax_ms['warm']:.1f} | – | {n_pair} | ollama |")
        wm = [r["failover"].get("warmup_ms") for r in ft if r["failover"].get("warmup_ms") is not None]
        if wm:
            out.append(f"\n_Excluded from the pairs — warm-up request total: warmup_ms={wm[0]:.1f} "
                       f"(one unrelated request, includes ~4.5 s model load per the log's "
                       f"'llama-server started in 4.53 seconds'; not a per-request cost)._")
    return "\n".join(out)


def table_e(files, rows_by) -> str:
    return "### Table E — Cascade (stretch)\n\n_Not run (stretch, STEP-18+)._"


def build(paths: list[str] | None, markdown: bool = True) -> str:
    if paths:
        files = {}
        for p in paths:
            path = Path(p)
            scn = path.stem.partition("_")[2].rpartition("_")[0]
            files[scn] = path
    else:
        files = latest_per_scenario()
    rows_by = {scn: _load(path) for scn, path in files.items()}
    _attach_ollama_prompt_eval(files, rows_by)
    tables = [t(files, rows_by) for t in (table_a, table_b, table_c, table_d, table_e)]
    body = "\n\n".join(tables)
    return body + "\n\n" + _footnote(files, rows_by)


def main() -> int:
    ap = argparse.ArgumentParser(description="Summarize flux-bench results into tables")
    ap.add_argument("--markdown", action="store_true", help="emit Markdown (default)")
    ap.add_argument("paths", nargs="*", help="explicit result files (default: latest per scenario)")
    args = ap.parse_args()
    # Markdown has en-dashes and Δ; force UTF-8 so it prints/redirects on the
    # Windows cp1252 console too.
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8")
    print(build(args.paths or None, markdown=True))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
