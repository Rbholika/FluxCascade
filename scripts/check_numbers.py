#!/usr/bin/env python3
"""Fail if a hand-cited README result number is not in docs/18-MEASUREMENTS-LOG.md.

The README's curated results live between `<!-- CHECK_NUMBERS:BEGIN -->` and
`<!-- CHECK_NUMBERS:END -->`. Those are the numbers a human typed and claims; this
script asserts every one of them appears verbatim in the measurements log (D8: the
log is the single source of truth, and the README may cite only it).

What is NOT checked, by design:
  * anything inside inline-code spans (`like this`) in the block — those are commit
    SHAs, result-file names and ISO dates (provenance), not result numbers, and they
    legitimately contain digits; we strip them before extracting numbers;
  * the full auto-generated `analyze.py` tables elsewhere in the README — those are
    regenerated from the published files (audited by regeneration, not by hand), and
    they include mock-token and scratch-scenario numbers that are intentionally not
    headline metrics.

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

BEGIN = "<!-- CHECK_NUMBERS:BEGIN -->"
END = "<!-- CHECK_NUMBERS:END -->"

# A number token: integer / decimal / simple fraction. No scientific notation needed.
NUM = re.compile(r"\d+(?:\.\d+)?(?:/\d+)?")
INLINE_CODE = re.compile(r"`[^`]*`")
LINK_TARGET = re.compile(r"\]\([^)]*\)")  # markdown link URL, e.g. ](docs/06-DECISIONS.md)


def block(text: str) -> str:
    try:
        return text.split(BEGIN, 1)[1].split(END, 1)[0]
    except IndexError:
        sys.exit(f"check_numbers: markers {BEGIN} .. {END} not found in {README}")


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
    readme = README.read_text(encoding="utf-8")
    log = LOG.read_text(encoding="utf-8")
    toks = numbers(block(readme))
    missing = [t for t in toks if not in_log(t, log)]
    print(f"check_numbers: {len(toks)} cited number(s) in the README results block; "
          f"checked against {LOG.relative_to(ROOT)}")
    if missing:
        print("MISSING from docs/18-MEASUREMENTS-LOG.md:")
        for t in missing:
            print(f"  - {t}")
        return 1
    print("OK: every cited number is in the measurements log.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
