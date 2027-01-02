"""D29 pre-registered analysis: the verdict table for one scored-run result file.

Implements the D29 co-primary analysis VERBATIM (docs/06 D29); it invents no
hypothesis, direction or threshold and adds no wording beyond what D29 states.

  H1 - selection (docs/06 D29):
    "M2 selection F1, equivalence-aware, paired per task, per_task > full_catalog.
     ... per-task F1 is computed from the tools the model actually CALLED across all
     turns vs the task's expected_tool_calls, equivalence-aware - never the retrieved
     / offered set; a task where the model makes no tool calls scores F1 = 0. Test:
     EXACT one-sided Wilcoxon signed-rank ... with Pratt zero-handling."
    (f1_equiv on each row is exactly that: _prf over world.tool_names_called(), equiv=True.)

  H2 - completion (docs/06 D29):
    "M6 task completion, paired per task, exact one-sided McNemar (binomial sign test
     on the discordant pairs), per_task completes tasks full_catalog does not."

  Holm (docs/06 D29):
    "Order the two p-values ascending; compare the smaller to 0.05/2 = 0.025 and the
     larger to 0.05/1 = 0.05."

  Exclusions (docs/06 D29):
    "exclude rate_limited ..., pipeline_error ..., cap_truncated ...; report the
     pre-registered count (only genuine limits removed) and the revised count
     (post-hoc exclusions) side by side."  -- reuses analyze.py's rules.

  Pairing (docs/06 D29):
    "a task excluded in either arm drops that whole pair from both H1 and H2; the
     dropped-pair count is reported."

  Invalid-run rule (docs/06 D29):
    "If > 20% of rows in either arm are excluded ... the whole run is INVALID."

  Secondary (docs/06 D29): "the 30 combined are reported only as a secondary, labelled
  line"; plus "M2 F1 strict ...; per-turn input tokens ... with the reduction ratio;
  exact-match rate; per-arm Wilson CIs."

Run:  python -m scripts.d29_verdict evals/results/<date>_d29-confirmatory_<sha>.jsonl
"""
from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parents[1]))

import analyze  # reuse the SAME exclusion rules the README tables use (D29)
from fluxbench import stats

ARMS = ("full_catalog", "per_task")
ALPHA = 0.05
INVALID_FRACTION = 0.20  # D29: > 20% excluded in either arm -> INVALID


def _pre_excluded(r: dict) -> bool:
    """Pre-registered exclusions (analyze._split): a genuine provider 429, an Ollama
    ctx_risk turn, a truncated (finish_reason=length) turn, or an infeasible cell."""
    return bool(analyze._rate_limited_excluded(r) or r.get("ctx_risk")
                or r.get("truncated_output") or r.get("infeasible"))


def _revised_excluded(r: dict) -> bool:
    """Revised (post-hoc) exclusions: pre-registered PLUS pipeline_error and
    cap_truncated (analyze._revised)."""
    return bool(_pre_excluded(r) or analyze._pipeline_error(r) or analyze._cap_truncated(r))


def _arm_rows(rows: list[dict]) -> dict[str, dict[str, dict]]:
    """{arm: {item_id: row}} for the two arms (by the condition field)."""
    out: dict[str, dict[str, dict]] = {a: {} for a in ARMS}
    for r in rows:
        arm = r.get("condition") or r.get("strategy")
        if arm in out:
            out[arm][r["item_id"]] = r
    return out


def _pairs(rows: list[dict], excluded) -> tuple[list[tuple[dict, dict]], int, int]:
    """Paired (full_catalog, per_task) rows per item, dropping a pair if either arm's
    row is excluded or missing. Returns (pairs, dropped_pairs, n_items)."""
    byarm = _arm_rows(rows)
    items = sorted(set(byarm[ARMS[0]]) & set(byarm[ARMS[1]]))
    pairs, dropped = [], 0
    for it in items:
        rf, rp = byarm[ARMS[0]][it], byarm[ARMS[1]][it]
        if excluded(rf) or excluded(rp):
            dropped += 1
            continue
        pairs.append((rf, rp))
    # items present in only one arm also count as dropped pairs
    only_one = len(set(byarm[ARMS[0]]) ^ set(byarm[ARMS[1]]))
    return pairs, dropped + only_one, len(items) + only_one


def _invalid_run(rows: list[dict]) -> tuple[bool, dict[str, str]]:
    """> 20% excluded in EITHER arm -> INVALID (counts per arm, not paired)."""
    byarm = _arm_rows(rows)
    detail, invalid = {}, False
    for arm in ARMS:
        n = len(byarm[arm])
        exc = sum(1 for r in byarm[arm].values() if _revised_excluded(r))
        frac = exc / n if n else 0.0
        detail[arm] = f"{exc}/{n} ({frac*100:.0f}%)"
        if n and frac > INVALID_FRACTION:
            invalid = True
    return invalid, detail


def _co_primary(pairs: list[tuple[dict, dict]]) -> dict:
    """H1 (Wilcoxon on f1_equiv diffs) + H2 (McNemar on completion) + Holm."""
    diffs = [rp.get("f1_equiv", 0.0) - rf.get("f1_equiv", 0.0) for rf, rp in pairs]
    h1 = stats.wilcoxon_signed_rank_exact(diffs)
    b = sum(1 for rf, rp in pairs if rp.get("success") and not rf.get("success"))
    c = sum(1 for rf, rp in pairs if rf.get("success") and not rp.get("success"))
    h2 = stats.mcnemar_exact(b, c)
    holm = stats.holm({"H1": h1["p_value"], "H2": h2["p_value"]}, alpha=ALPHA)
    return {"n_pairs": len(pairs), "H1": h1, "H2": h2, "holm": holm}


def _descriptive(rows: list[dict]) -> dict:
    """Secondary descriptive per arm: F1 strict mean, exact-match rate (Wilson),
    completion (Wilson), per-turn input tokens; plus the per-turn reduction ratio."""
    byarm = _arm_rows(rows)
    out = {}
    per_turn_in = {}
    for arm in ARMS:
        rs = [r for r in byarm[arm].values() if not _pre_excluded(r)]
        n = len(rs)
        exact = sum(1 for r in rs if r.get("f1", 0.0) >= 0.999)
        succ = sum(1 for r in rs if r.get("success"))
        in_tok = sum(r.get("input_tokens", 0) for r in rs)
        turns = sum(r.get("turns", 0) for r in rs)
        pti = in_tok / turns if turns else 0.0
        per_turn_in[arm] = pti
        out[arm] = {
            "n": n,
            "f1_strict_mean": stats.mean([r.get("f1", 0.0) for r in rs]),
            "f1_equiv_mean": stats.mean([r.get("f1_equiv", 0.0) for r in rs]),
            "exact_match": stats.rate(exact, n),
            "completion": stats.rate(succ, n),
            "per_turn_input_tokens": pti,
        }
    ratio = (per_turn_in[ARMS[0]] / per_turn_in[ARMS[1]]
             if per_turn_in[ARMS[1]] else None)
    out["per_turn_token_reduction"] = ratio  # full_catalog / per_task (per-turn, E23)
    return out


def _fmt_co(label: str, co: dict) -> list[str]:
    h1, h2, holm = co["H1"], co["H2"], co["holm"]
    return [
        (f"| {label} | H1 Wilcoxon (per_task>full, f1_equiv) | "
         f"W+={h1['w_plus']:.1f}, n_nonzero={h1['n_nonzero']}/{h1['n_total']} | "
         f"p={h1['p_value']:.4f} | Holm thr={holm['H1']['threshold']:.4f} | "
         f"{'REJECT H0' if holm['H1']['reject'] else 'retain H0'} |"),
        (f"| {label} | H2 McNemar (per_task completes, full does not) | "
         f"b={h2['b']}, c={h2['c']}, n_disc={h2['n_discordant']} | "
         f"p={h2['p_value']:.4f} | Holm thr={holm['H2']['threshold']:.4f} | "
         f"{'REJECT H0' if holm['H2']['reject'] else 'retain H0'} |"),
    ]


def build_report(rows: list[dict]) -> str:
    conf = [r for r in rows if r.get("task_set", "confirmatory") == "confirmatory"]
    invalid, inv_detail = _invalid_run(conf)

    lines = ["# D29 verdict", "",
             "## Invalid-run check (> 20% excluded in either arm -> INVALID)",
             f"- full_catalog excluded: {inv_detail.get('full_catalog','-')}",
             f"- per_task excluded: {inv_detail.get('per_task','-')}",
             f"- **RUN {'INVALID — not published (re-run on another day)' if invalid else 'valid'}**",
             ""]

    # Primary (confirmatory 24), pre-registered and revised side by side.
    pre_pairs, pre_drop, _ = _pairs(conf, _pre_excluded)
    rev_pairs, rev_drop, _ = _pairs(conf, _revised_excluded)
    lines += ["## Co-primary verdict (confirmatory N=24, paired; Holm over {H1,H2}, alpha=0.05)",
              "",
              "| scoring | hypothesis | statistic | p | threshold | verdict |",
              "|---|---|---|---|---|---|"]
    lines += _fmt_co(f"pre-registered (pairs={len(pre_pairs)}, dropped={pre_drop})",
                     _co_primary(pre_pairs))
    lines += _fmt_co(f"revised (pairs={len(rev_pairs)}, dropped={rev_drop})",
                     _co_primary(rev_pairs))
    lines.append("")

    # Secondary labelled 30-task line (confirmatory + dev combined), same tests.
    if any(r.get("task_set") == "dev" for r in rows):
        all_pairs, all_drop, _ = _pairs(rows, _pre_excluded)
        lines += ["## Secondary (labelled): combined 30 = 24 confirmatory + 6 dev",
                  "",
                  "| scoring | hypothesis | statistic | p | threshold | verdict |",
                  "|---|---|---|---|---|---|"]
        lines += _fmt_co(f"secondary-30 (pairs={len(all_pairs)}, dropped={all_drop})",
                         _co_primary(all_pairs))
        lines.append("")
    else:
        lines += ["## Secondary (labelled): combined 30", "",
                  "_no dev-task rows in this file — 30-task line N/A_", ""]

    # Secondary descriptive (confirmatory), per arm with CIs.
    d = _descriptive(conf)
    lines += ["## Secondary descriptive (confirmatory, per arm; pre-registered exclusions)",
              "",
              ("| arm | N | F1 strict mean | F1 equiv mean | exact-match [95% Wilson] | "
               "completion [95% Wilson] | per-turn input tok |"),
              "|---|---|---|---|---|---|---|"]
    for arm in ARMS:
        a = d[arm]
        em, cp = a["exact_match"], a["completion"]
        lines.append(
            f"| {arm} | {a['n']} | {a['f1_strict_mean']:.3f} | {a['f1_equiv_mean']:.3f} | "
            f"{em['value']:.2f} [{em['wilson95'][0]:.2f}, {em['wilson95'][1]:.2f}] | "
            f"{cp['value']:.2f} [{cp['wilson95'][0]:.2f}, {cp['wilson95'][1]:.2f}] | "
            f"{a['per_turn_input_tokens']:.0f} |")
    ratio = d["per_turn_token_reduction"]
    lines.append("")
    lines.append("- per-turn input-token reduction (full_catalog / per_task) = "
                 + (f"{ratio:.1f}x" if ratio else "N/A"))
    return "\n".join(lines)


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description="D29 pre-registered verdict for a result file.")
    ap.add_argument("path")
    args = ap.parse_args(argv)
    path = Path(args.path)
    if not path.exists():
        print(f"ERROR: no such file: {path}")
        return 2
    rows = [json.loads(ln) for ln in path.read_text(encoding="utf-8").splitlines() if ln.strip()]
    rows = [r for r in rows if r.get("scenario") != "meta" and "item_id" in r]
    if hasattr(sys.stdout, "reconfigure"):
        sys.stdout.reconfigure(encoding="utf-8")
    print(build_report(rows))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
