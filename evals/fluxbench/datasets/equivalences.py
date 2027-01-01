"""Equivalence-group scoring helpers (STEP-06, added after query generation).

github-archived and github-official expose functionally identical tools and the
queries are server-agnostic, so a scorer should count returning either server's
tool as a hit. Metrics report BOTH:
  * strict: the retrieved/called id equals a gold id;
  * equivalence-aware: the retrieved/called id shares an equivalence group with a
    gold id (via `canonical`).
Config: config/equivalences.yaml (see docs/07 §7.1). A tool not listed is its own
singleton group, so equivalence-aware reduces to strict for everything but GitHub.
"""
from __future__ import annotations

from functools import cache
from pathlib import Path

import yaml

from . import catalog

EQUIV_PATH = catalog.DATA_DIR.parent / "config" / "equivalences.yaml"


@cache
def _member_to_group(path: Path | str = EQUIV_PATH) -> dict[str, str]:
    """Map each grouped member id -> its group id. Cached (immutable result)."""
    if not Path(path).exists():
        return {}
    doc = yaml.safe_load(Path(path).read_text(encoding="utf-8")) or {}
    out: dict[str, str] = {}
    for g in doc.get("groups", []):
        for m in g["members"]:
            out[m] = g["id"]
    return out


def canonical(tool_id: str, path: Path | str = EQUIV_PATH) -> str:
    """The group id a tool belongs to (its own id if it is in no group)."""
    return _member_to_group(path).get(tool_id, tool_id)


def _canon_set(ids: list[str], path: Path | str = EQUIV_PATH) -> set[str]:
    return {canonical(i, path) for i in ids}


@cache
def _answer_variant_groups(path: Path | str = EQUIV_PATH) -> tuple[frozenset[str], ...]:
    """Each `answer_variants` group as a frozenset of lower-cased surface forms."""
    if not Path(path).exists():
        return ()
    doc = yaml.safe_load(Path(path).read_text(encoding="utf-8")) or {}
    return tuple(frozenset(str(v).lower() for v in grp)
                 for grp in doc.get("answer_variants", []))


def answer_equivalents(text: str, path: Path | str = EQUIV_PATH) -> list[str]:
    """All accepted surface forms of an answer_contains target: the target itself
    plus any FORMATTING variants it is grouped with in config (lower-cased). A target
    in no group returns just itself, so scoring reduces to the literal substring. This
    is formatting-only and never an LLM judge (D20)."""
    low = text.lower()
    out = {low}
    for grp in _answer_variant_groups(path):
        if low in grp:
            out |= grp
    return sorted(out)


def is_hit(predicted_id: str, gold_ids: list[str], *, equivalence_aware: bool,
           path: Path | str = EQUIV_PATH) -> bool:
    """Does a single predicted id satisfy any gold id? Strict = exact match;
    equivalence-aware = same group as a gold id."""
    if not equivalence_aware:
        return predicted_id in gold_ids
    return canonical(predicted_id, path) in _canon_set(gold_ids, path)


def recall_at_k(ranked_ids: list[str], gold_ids: list[str], k: int, *,
                equivalence_aware: bool, path: Path | str = EQUIV_PATH) -> float:
    """Fraction of gold tools covered by the top-k retrieved ids. Under
    equivalence-aware, a gold tool counts as covered when any top-k id shares its
    group (so GitHub-twin hits count)."""
    if not gold_ids:
        return 0.0
    topk = ranked_ids[:k]
    if equivalence_aware:
        got = _canon_set(topk, path)
        gold = _canon_set(gold_ids, path)
    else:
        got, gold = set(topk), set(gold_ids)
    return len(gold & got) / len(gold)


def selection_prf(called_ids: list[str], gold_ids: list[str], *,
                  equivalence_aware: bool, path: Path | str = EQUIV_PATH
                  ) -> tuple[float, float, float]:
    """Precision/recall/F1 of the tools a model called vs gold, on canonical ids
    (equivalence-aware) or raw ids (strict). Deduped per set."""
    if equivalence_aware:
        called = _canon_set(called_ids, path)
        gold = _canon_set(gold_ids, path)
    else:
        called, gold = set(called_ids), set(gold_ids)
    if not called and not gold:
        return (1.0, 1.0, 1.0)
    tp = len(called & gold)
    precision = tp / len(called) if called else 0.0
    recall = tp / len(gold) if gold else 0.0
    f1 = 2 * precision * recall / (precision + recall) if (precision + recall) else 0.0
    return (precision, recall, f1)
