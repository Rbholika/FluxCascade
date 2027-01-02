#!/usr/bin/env python3
"""Build docs/FluxCascade-Study-Guide.pdf from the repo docs.

Assembles curated Markdown from the existing docs into ONE HTML page (print CSS +
mermaid.js), then prints it to PDF with headless Microsoft Edge (`--headless=new
--print-to-pdf`), falling back to Chrome. Mermaid diagrams are rendered in-page by
mermaid.js; `--virtual-time-budget` gives them time to finish. No LaTeX, no mermaid-cli,
no puppeteer. Only pip `markdown` + `pypdf` (into .venv) are needed.

Rebuildable after D29 with `make study-guide` — it re-reads whatever the docs say now
(e.g. the D29 "pending" stamps become real once the docs carry the scored numbers).

Usage: python scripts/build_study_guide.py [--keep-html]
"""
from __future__ import annotations

import html
import re
import subprocess
import sys
import tempfile
from datetime import UTC, date, datetime
from pathlib import Path

try:
    import markdown as md_lib
    from pypdf import PdfReader
except ImportError as e:  # pragma: no cover - environment guard
    sys.exit(f"missing dependency: {e}. Run `make venv` or "
             f"`.venv/Scripts/python -m pip install markdown pypdf`.")

ROOT = Path(__file__).resolve().parents[1]
DOCS = ROOT / "docs"
OUT_PDF = DOCS / "FluxCascade-Study-Guide.pdf"
MERMAID_CDN = "https://cdn.jsdelivr.net/npm/mermaid@10.9.3/dist/mermaid.min.js"

# Mermaid-source opener tokens. If any survive into the PDF text, a diagram did NOT render.
MERMAID_TOKENS = ["sequenceDiagram", "stateDiagram-v2", "stateDiagram", "flowchart TD",
                  "flowchart LR", "graph TD", "graph LR", "graph RL", "classDiagram",
                  "erDiagram", "gantt", "journey"]
# Strings that would mean a username / hostname / key leaked into the PDF.
SECRET_TOKENS = ["rbhol", "singhrricha", "AppData", "BEGIN PRIVATE KEY", "BEGIN RSA",
                 "C:\\Users\\", "sk-ant-", "api_key="]


# ---------------------------------------------------------------- source helpers
def read(rel: str) -> str:
    return (ROOT / rel).read_text(encoding="utf-8")


def strip_title(mdtext: str) -> str:
    """Drop a single leading `# Title` line (each doc owns its title; the Part heading
    supplies ours)."""
    lines = mdtext.splitlines()
    i = 0
    while i < len(lines) and not lines[i].strip():
        i += 1
    if i < len(lines) and lines[i].startswith("# "):
        del lines[i]
    return "\n".join(lines).strip()


def slice_md(rel: str, start: str, end: str | None = None) -> str:
    """Lines from the first containing `start` (inclusive) to the first later line
    containing `end` (exclusive), or to EOF."""
    lines = read(rel).splitlines()
    s = next((i for i, ln in enumerate(lines) if start in ln), None)
    if s is None:
        sys.exit(f"slice_md: start {start!r} not found in {rel}")
    if end is None:
        e = len(lines)
    else:
        e = next((i for i in range(s + 1, len(lines)) if end in lines[i]), len(lines))
    return "\n".join(lines[s:e]).strip()


def incident(ident: str) -> str:
    """One incident story: from `### <id> ` to the next `### ` or `## ` header."""
    lines = read("docs/INCIDENTS.md").splitlines()
    s = next((i for i, ln in enumerate(lines) if ln.startswith(f"### {ident} ")), None)
    if s is None:
        sys.exit(f"incident {ident} not found in docs/INCIDENTS.md")
    e = next((i for i in range(s + 1, len(lines))
              if lines[i].startswith("### ") or lines[i].startswith("## ")), len(lines))
    return "\n".join(lines[s:e]).strip()


# ---------------------------------------------------------------- the parts (learning path)
def build_parts() -> list[tuple[str, str, str]]:
    """(anchor, heading, markdown-body) in order. Cover + TOC are added by render()."""
    P: list[tuple[str, str, str]] = []

    def add(anchor: str, heading: str, body: str) -> None:
        P.append((anchor, heading, body.strip()))

    # 1 — problem + pitch
    add("part1", "Part 1 — The problem, and the pitch",
        slice_md("docs/LEARNING-GUIDE.md", "## 1. The problem", "## 2. A request")
        + "\n\n---\n\n"
        + slice_md("docs/INTERVIEW-PREP.md", "## 1. The pitch", "## 2. Likely questions"))

    # 2 — architecture
    add("part2", "Part 2 — Architecture",
        strip_title(read("docs/ARCHITECTURE.md"))
        + "\n\n---\n\n## Request lifecycle\n\n"
        + slice_md("docs/LEARNING-GUIDE.md", "## 2. A request's full lifecycle",
                   "## 3. The components")
        + "\n\n---\n\n# High-level design (HLD)\n\n"
        + strip_title(read("docs/02-HLD.md"))
        + "\n\n---\n\n# Low-level design (LLD)\n\n"
        + strip_title(read("docs/03-LLD.md")))

    # 3 — component walkthrough
    add("part3", "Part 3 — Component walkthrough",
        slice_md("docs/LEARNING-GUIDE.md", "## 3. The components",
                 "## 4. Every decision"))

    # 4 — concepts + metric catalogue
    add("part4", "Part 4 — Concepts & metric catalogue",
        strip_title(read("docs/CONCEPTS.md")))

    # 5 — decisions
    add("part5", "Part 5 — Decisions (D1–D29)",
        strip_title(read("docs/06-DECISIONS.md")))

    # 6 — results & evidence
    add("part6", "Part 6 — Results & evidence",
        slice_md("README.md", "## Results", "## Bugs the benchmark found")
        + "\n\n---\n\n# Results analysis\n\n"
        + strip_title(read("docs/RESULTS-ANALYSIS.md"))
        + "\n\n---\n\n# Measurements log (the evidence)\n\n"
        + strip_title(read("docs/18-MEASUREMENTS-LOG.md")))

    # 7 — statistics primer
    add("part7", "Part 7 — Statistics primer",
        slice_md("docs/LEARNING-GUIDE.md", "## 5. The statistics", "## 6. Glossary")
        + "\n\n"
        + strip_title(read("docs/study-guide/part-07-stats-supplement.md")))

    # 8 — incidents (12 stories + summary table)
    story_ids = ["E32", "E34", "E36", "E37", "E40", "E45",
                 "E43", "E10", "E11", "B3", "F1", "E28"]
    add("part8", "Part 8 — Incidents",
        "The twelve most instructive incidents, in full; the rest are in the summary "
        "table that follows.\n\n"
        + "\n\n".join(incident(i) for i in story_ids)
        + "\n\n---\n\n# All incidents (summary)\n\n"
        + slice_md("docs/INCIDENTS.md", "## Summary", "**Reading of the log."))

    # 9 — interview prep (Q&A + STAR; the pitch is already in Part 1)
    add("part9", "Part 9 — Interview prep (Q&A + STAR stories)",
        slice_md("docs/INTERVIEW-PREP.md", "## 2. Likely questions"))

    # 10 — résumé
    add("part10", "Part 10 — Résumé (both versions)",
        strip_title(read("docs/RESUME.md")))

    # 11 — demo
    add("part11", "Part 11 — Demo scripts",
        strip_title(read("docs/DEMO.md")))

    # 12 — references
    add("part12", "Part 12 — References",
        strip_title(read("docs/REFERENCES.md")))

    # 13 — glossary
    add("part13", "Part 13 — Glossary",
        slice_md("docs/LEARNING-GUIDE.md", "## 6. Glossary"))

    # appendices
    add("appA", "Appendix A — Answer key",
        strip_title(read("docs/study-guide/appendix-a-answer-key.md")))
    add("appB", "Appendix B — One-page cheat sheet",
        strip_title(read("docs/study-guide/appendix-b-cheatsheet.md")))
    add("appC", "Appendix C — Night before the interview",
        strip_title(read("docs/study-guide/appendix-c-night-before.md")))
    return P


# ---------------------------------------------------------------- markdown -> html
_MERMAID_RE = re.compile(r"^```mermaid[ \t]*\n(.*?)\n```[ \t]*$", re.MULTILINE | re.DOTALL)


def md_to_html(mdtext: str, conv: md_lib.Markdown) -> tuple[str, int]:
    """Convert one part to HTML, turning ```mermaid fences into <div class="mermaid">
    with HTML-escaped source (the browser's textContent restores the real characters for
    mermaid, so arrows/pipes survive)."""
    blocks: list[str] = []

    def stash(m: re.Match) -> str:
        blocks.append(m.group(1))
        return f"\n\nZZMERMAID{len(blocks) - 1}ZZ\n\n"

    staged = _MERMAID_RE.sub(stash, mdtext)
    conv.reset()
    out = conv.convert(staged)
    for i, src in enumerate(blocks):
        div = f'<div class="mermaid">{html.escape(src)}</div>'
        out = out.replace(f"<p>ZZMERMAID{i}ZZ</p>", div).replace(f"ZZMERMAID{i}ZZ", div)
    return out, len(blocks)


CSS = """
@page { size: A4; margin: 16mm 14mm 18mm 14mm; }
* { box-sizing: border-box; }
body { font-family: -apple-system,'Segoe UI',Roboto,Helvetica,Arial,sans-serif;
       font-size: 10.5pt; line-height: 1.45; color: #17202a; margin: 0; }
h1,h2,h3,h4 { line-height: 1.2; break-after: avoid; color: #0b1f33; }
h1 { font-size: 19pt; border-bottom: 2px solid #0b1f33; padding-bottom: 4px; margin: 0 0 12px; }
h2 { font-size: 14pt; margin: 18px 0 6px; }
h3 { font-size: 12pt; margin: 14px 0 4px; }
h4 { font-size: 10.5pt; margin: 10px 0 3px; }
p, li { orphans: 2; widows: 2; }
code { font-family: 'Cascadia Code',Consolas,'Courier New',monospace; font-size: 9pt;
       background: #eef2f7; padding: 0.5px 3px; border-radius: 3px; }
pre { background: #f5f7fa; border: 1px solid #d9e0ea; border-radius: 5px; padding: 8px 10px;
      font-size: 8.5pt; line-height: 1.35; overflow-wrap: anywhere; white-space: pre-wrap;
      break-inside: avoid; }
pre code { background: none; padding: 0; font-size: 8.5pt; }
table { border-collapse: collapse; width: 100%; font-size: 8.5pt; margin: 8px 0;
        break-inside: avoid; }
th, td { border: 1px solid #c7d0db; padding: 3px 6px; text-align: left; vertical-align: top; }
th { background: #eef2f7; }
blockquote { border-left: 3px solid #9fb3c8; margin: 8px 0; padding: 2px 12px; color: #33475b;
             background: #f7f9fc; }
a { color: #1a5276; text-decoration: none; }
hr { border: 0; border-top: 1px solid #d9e0ea; margin: 14px 0; }
.mermaid { text-align: center; break-inside: avoid; margin: 12px 0; }
.mermaid svg { max-width: 100%; height: auto; }
.cover { height: 252mm; display: flex; flex-direction: column; justify-content: center;
         align-items: center; text-align: center; page-break-after: always; }
.cover .title { font-size: 34pt; font-weight: 800; color: #0b1f33; }
.cover .sub { font-size: 14pt; color: #33475b; margin-top: 8px; }
.cover .meta { font-size: 11pt; color: #5b6b7b; margin-top: 30px; line-height: 1.8; }
.cover .stamp { margin-top: 18px; font-size: 12pt; font-weight: 700; color: #7a3b00;
                border: 2px solid #c2783c; border-radius: 6px; padding: 5px 14px; }
.toc { page-break-after: always; }
.toc h1 { border: none; }
.toc ol { font-size: 11pt; line-height: 1.9; }
section.part { page-break-before: always; }
"""


def render_html(parts: list[tuple[str, str, str]], sha: str, day: str) -> str:
    conv = md_lib.Markdown(extensions=["extra", "sane_lists", "admonition"])
    toc_items = "\n".join(
        f'<li><a href="#{a}">{html.escape(h)}</a></li>' for a, h, _ in parts)
    total_mermaid = 0
    sections = []
    for anchor, heading, body in parts:
        body_html, nmer = md_to_html(body, conv)
        total_mermaid += nmer
        sections.append(
            f'<section class="part" id="{anchor}"><h1>{html.escape(heading)}</h1>\n'
            f'{body_html}\n</section>')
    cover = f"""
<div class="cover">
  <div class="title">FluxCascade</div>
  <div class="sub">Study &amp; Interview Guide — AI gateway &amp; MCP tool virtualizer</div>
  <div class="meta">Ritwik<br>commit <code>{sha}</code> · {day}<br>
    one document; enough on its own to learn and interview on the whole project</div>
  <div class="stamp">D29: pending (scored run not yet performed)</div>
</div>"""
    toc = (f'<section class="toc" id="toc"><h1>Table of contents</h1><ol>{toc_items}'
           f'</ol><p style="font-size:9pt;color:#5b6b7b">Diagrams in this guide: '
           f'{total_mermaid} (rendered by mermaid.js).</p></section>')
    return f"""<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8">
<title>FluxCascade Study Guide</title>
<style>{CSS}</style>
</head><body>
{cover}
{toc}
{''.join(sections)}
<script src="{MERMAID_CDN}"></script>
<script>
  try {{
    mermaid.initialize({{ startOnLoad: false, securityLevel: 'loose', theme: 'neutral',
                          flowchart: {{ useMaxWidth: true, htmlLabels: true }} }});
    mermaid.run().then(function(){{ window.__mermaidDone = true; }})
                 .catch(function(e){{ window.__mermaidErr = String(e); }});
  }} catch (e) {{ window.__mermaidErr = String(e); }}
</script>
</body></html>"""


# ---------------------------------------------------------------- pdf engine
def find_browser() -> str:
    import shutil
    candidates = [
        r"C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe",
        r"C:\Program Files\Microsoft\Edge\Application\msedge.exe",
        r"C:\Program Files\Google\Chrome\Application\chrome.exe",
        r"C:\Program Files (x86)\Google\Chrome\Application\chrome.exe",
    ]
    for c in candidates:
        if Path(c).exists():
            return c
    for name in ("msedge", "chrome", "google-chrome", "chromium", "chromium-browser"):
        p = shutil.which(name)
        if p:
            return p
    sys.exit("no headless browser found (Microsoft Edge or Chrome required)")


def print_pdf(html_path: Path, browser: str) -> None:
    if OUT_PDF.exists():
        OUT_PDF.unlink()
    args = [browser, "--headless=new", "--disable-gpu", "--no-sandbox",
            "--no-pdf-header-footer", "--run-all-compositor-stages-before-draw",
            "--virtual-time-budget=60000",
            f"--print-to-pdf={OUT_PDF}", html_path.as_uri()]
    print("  engine:", browser)
    res = subprocess.run(args, check=False, capture_output=True, text=True, timeout=240)
    if not OUT_PDF.exists():
        sys.exit(f"PDF not produced.\nstdout:\n{res.stdout}\nstderr:\n{res.stderr}")


# ---------------------------------------------------------------- verify
def verify() -> int:
    reader = PdfReader(str(OUT_PDF))
    pages = len(reader.pages)
    text = "\n".join(p.extract_text() or "" for p in reader.pages)
    problems = []

    unrendered = sorted({t for t in MERMAID_TOKENS if t in text})
    if unrendered:
        problems.append(f"un-rendered mermaid source in PDF text: {unrendered}")

    if "Table of contents" not in text:
        problems.append("TOC not found in PDF text")

    leaked = sorted({t for t in SECRET_TOKENS if t in text})
    if leaked:
        problems.append(f"possible secret/username/hostname in PDF text: {leaked}")

    print(f"  pages: {pages}")
    print(f"  TOC present: {'Table of contents' in text}")
    print(f"  mermaid tokens left in text: {unrendered or 'none'}")
    print(f"  secret/username/hostname leak: {leaked or 'none'}")
    if problems:
        print("VERIFY FAILED:")
        for p in problems:
            print("  -", p)
        return 1
    print("VERIFY OK")
    return 0


def git(*a: str) -> str:
    return subprocess.run(["git", *a], check=False, cwd=ROOT,
                          capture_output=True, text=True).stdout.strip()


def main(argv: list[str]) -> int:
    keep = "--keep-html" in argv
    sha = git("rev-parse", "--short", "HEAD") or "unknown"
    day = git("log", "-1", "--date=short", "--format=%cd") or date.today().isoformat()
    print(f"building study guide @ {sha} ({day})")
    parts = build_parts()
    html_doc = render_html(parts, sha, day)

    tmp = Path(tempfile.mkdtemp(prefix="flux_sg_"))
    html_path = tmp / "study-guide.html"
    html_path.write_text(html_doc, encoding="utf-8")
    print(f"  html: {len(html_doc)//1024} KiB, {len(parts)} parts")

    print_pdf(html_path, find_browser())
    rc = verify()
    if keep:
        print(f"  (kept html at {html_path})")
    print(f"  wrote {OUT_PDF.relative_to(ROOT)} "
          f"({OUT_PDF.stat().st_size // 1024} KiB) at {datetime.now(UTC):%Y-%m-%dT%H:%MZ}")
    return rc


if __name__ == "__main__":
    raise SystemExit(main(sys.argv[1:]))
