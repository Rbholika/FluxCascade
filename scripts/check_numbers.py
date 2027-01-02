"""Fail if a hand-cited result number is not in docs/18-MEASUREMENTS-LOG.md.

Curated result numbers live between `<!-- CHECK_NUMBERS:BEGIN -->` and
`<!-- CHECK_NUMBERS:END -->` markers. Those are the numbers a human typed and claims;
this script asserts every one of them appears verbatim in the measurements log (D8:
the log is the single source of truth, and any doc may cite only it). The README
carries such a block, and so does every NEW doc that makes a measured claim — RESUME,
INTERVIEW-PREP and AUDIT — so their headline numbers are enforced on every run (a doc
may carry more than one block; all are scanned). A listed doc with NO marker is fine:
it makes no guarded numeric claim (structural numbers — ports, tool counts, ADR ids,
years, and "pending D29" placeholders — live OUTSIDE any block and are not checked).

What is NOT checked, by design:
  * anything inside inline-code spans (`like this`) in a block — those are commit
    SHAs, result-file names and ISO dates (provenance), not result numbers, and they
    legitimately contain digits; we strip them before extracting numbers;
  * the full auto-generated `analyze.py` tables in the README — those are regenerated
    from the published files (audited by regeneration, not by hand), and include
    mock-token and scratch-scenario numbers that are intentionally not headline metrics.

Number tokens are integers, decimals, and "a/b" fractions (e.g. 3/6). A token matches
the log only on a digit boundary, so "0.5" does not spuriously match "0.50".

Usage:  python scripts/check_numbers.py   (exit 0 = all cited numbers found)
"""
from __future__ import annotations

import re
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
README = ROOT / "README.md"
LOG = ROOT / "docs" / "18-MEASUREMENTS-LOG.md"

# Every doc that may carry a guarded results block. A file with no BEGIN marker is
# skipped (it cites no measured number). Add a new doc here when it starts citing one.
CHECKED_DOCS = [
    README,
    ROOT / "docs" / "RESUME.md",
    ROOT / "docs" / "INTERVIEW-PREP.md",
    ROOT / "AUDIT.md",
    ROOT / "docs" / "LEARNING-GUIDE.md",
    ROOT / "docs" / "DEMO.md",
]

BEGIN = "<!-- CHECK_NUMBERS:BEGIN -->"
END = "<!-- CHECK_NUMBERS:END -->"

# A number token: integer / decimal / simple fraction. No scientific notation needed.
NUM = re.compile(r"\d+(?:\.\d+)?(?:/\d+)?")
INLINE_CODE = re.compile(r"`[^`]*`")
LINK_TARGET = re.compile(r"\]\([^)]*\)")  # markdown link URL, e.g. ](docs/06-DECISIONS.md)


def blocks(text: str) -> list[str]:
    """Every BEGIN..END segment in a document (a doc may carry several)."""
    out, rest = [], text
    while BEGIN in rest:
        after = rest.split(BEGIN, 1)[1]
        if END not in after:
            sys.exit(f"check_numbers: a {BEGIN} has no matching {END}")
        seg, rest = after.split(END, 1)
        out.append(seg)
    return out


def numbers(segment: str) -> list[str]:
    # Drop inline-code spans (SHAs, file names, dates) and markdown link targets
    # (ADR/doc references) before extracting numbers.
    stripped = LINK_TARGET.sub(" ", INLINE_CODE.sub(" ", segment))
    # De-duplicate but keep order for a stable report.
    seen, out = set(), []
    for m in NUM.finditer(stripped):
        tok = m.group(0)
        if tok not in seen:
            seen.add(tok)
            out.append(tok)
    return out


def in_log(token: str, log: str) -> bool:
    # Match on a digit boundary so 0.5 != 0.50 and 6 != 60.
    return re.search(r"(?<!\d)" + re.escape(token) + r"(?!\d)", log) is not None


def main() -> int:
    log = LOG.read_text(encoding="utf-8")
    total = 0
    any_missing = False
    for doc in CHECKED_DOCS:
        if not doc.exists():
            continue
        segs = blocks(doc.read_text(encoding="utf-8"))
        if not segs:
            continue  # no guarded block -> no measured claim to check
        toks = numbers("\n".join(segs))
        total += len(toks)
        missing = [t for t in toks if not in_log(t, log)]
        rel = doc.relative_to(ROOT)
        print(f"check_numbers: {len(toks)} cited number(s) in {rel} "
              f"({len(segs)} block[s])")
        if missing:
            any_missing = True
            print(f"  MISSING from docs/18-MEASUREMENTS-LOG.md ({rel}):")
            for t in missing:
                print(f"    - {t}")
    print(f"checked against {LOG.relative_to(ROOT)}; {total} cited number(s) total")
    if any_missing:
        return 1
    print("OK: every cited number is in the measurements log.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
