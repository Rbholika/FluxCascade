"""Verbatim tool-description extraction from cached upstream source (STEP-06).

Tool-level `description` values are static string literals in source, so we can
recover them byte-for-byte. This module is the single source of that logic: the
build step uses it to fill the catalog JSONs, and a test re-runs it against the
git-ignored cache at evals/data/mcp_real/_source/ to prove the stored
descriptions still match source.

Not covered: inputSchema PARAM descriptions. Some are assembled at runtime in
source (e.g. the filesystem `pathField` helper appends a shared PATH_RULE), so
there is no single static string to copy. Param descriptions do not feed
retrieval (D18 uses param names), and are left transcribed (see extract_notes.md).
"""
from __future__ import annotations

import re
from pathlib import Path

from . import catalog

SOURCE_DIR = catalog.MCP_REAL_DIR / "_source"

# Which cached file holds each server's tool descriptions, and how to parse it.
TS_FILES = {"filesystem": "filesystem_server.ts", "memory": "memory_index.ts"}
PY_ENUM_FILES = {"git": ("git_server.py", "GitTools"), "time": ("time_server.py", "TimeTools")}
FETCH_FILE = "fetch_server.py"


def _parse_js_concat(expr: str) -> str:
    """Concatenate a JS expression of adjacent string/template literals joined by
    '+'. Double-quoted strings are unescaped; template literals (backtick) are
    kept literally, including any ${...} (a runtime value we cannot resolve)."""
    out: list[str] = []
    i, n = 0, len(expr)
    while i < n:
        c = expr[i]
        if c == '"':
            j = i + 1
            buf = []
            while j < n and expr[j] != '"':
                if expr[j] == "\\":
                    nxt = expr[j + 1]
                    buf.append({"n": "\n", "t": "\t", "r": "\r", '"': '"', "\\": "\\"}.get(nxt, nxt))
                    j += 2
                else:
                    buf.append(expr[j])
                    j += 1
            out.append("".join(buf))
            i = j + 1
        elif c == "`":
            j = i + 1
            while j < n and expr[j] != "`":
                j += 1
            out.append(expr[i + 1:j])
            i = j + 1
        else:
            i += 1
    return "".join(out)


def _ts_tool_descriptions(text: str) -> dict[str, str]:
    # registerTool("name", { [title: ...] description: <expr>, <next-key>: ... })
    pat = re.compile(
        r'registerTool\(\s*"(?P<name>[^"]+)"\s*,\s*\{\s*'
        r'(?:title:[^\n]*\n\s*)?'
        r'description:\s*(?P<expr>.*?),\n\s+(?:inputSchema|outputSchema|annotations|title):',
        re.DOTALL,
    )
    return {m.group("name"): _parse_js_concat(m.group("expr")) for m in pat.finditer(text)}


def _py_enum_map(text: str, enum_cls: str) -> dict[str, str]:
    start = text.find(f"class {enum_cls}")
    if start < 0:
        return {}
    # Class body runs to the next top-level `class ` (blank lines inside the
    # enum must not terminate it).
    nxt = text.find("\nclass ", start + 1)
    body = text[start: nxt if nxt > 0 else len(text)]
    return {m.group("member"): m.group("val")
            for m in re.finditer(r'(?P<member>[A-Z_]+)\s*=\s*"(?P<val>[^"]+)"', body)}


def _py_tool_descriptions(text: str, enum_cls: str) -> dict[str, str]:
    members = _py_enum_map(text, enum_cls)
    out: dict[str, str] = {}
    # For each tool, find its `name=Enum.MEMBER.value,` then the following
    # `description=<expr>` (expr runs to the next field: annotations=/inputSchema=
    # or the closing paren). This tolerates comment lines between the two.
    name_re = re.compile(rf"name={enum_cls}\.(?P<member>\w+)\.value,")
    desc_re = re.compile(r"description=(?P<expr>.*?),\n\s*(?:annotations=|inputSchema=|\))", re.DOTALL)
    for nm in name_re.finditer(text):
        name = members.get(nm.group("member"))
        if not name:
            continue
        dm = desc_re.search(text, nm.end())
        if dm:
            out[name] = _parse_py_concat(dm.group("expr"))
    return out


def _parse_py_concat(expr: str) -> str:
    expr = expr.strip()
    if expr.startswith("(") and expr.endswith(")"):
        expr = expr[1:-1]
    # adjacent "..." literals
    parts = re.findall(r'"((?:[^"\\]|\\.)*)"', expr)
    decoded = [p.encode().decode("unicode_escape") for p in parts]
    return "".join(decoded)


def _fetch_tool_description(text: str) -> str:
    m = re.search(r'FETCH_TOOL_DESCRIPTION\s*=\s*"""(?P<d>.*?)"""', text, re.DOTALL)
    return m.group("d") if m else ""


def extract_tool_descriptions(source_dir: Path | str = SOURCE_DIR) -> dict[str, dict[str, str]]:
    """{server: {tool_name: verbatim_description}} for the current reference
    servers, parsed from the cached source. Only servers whose source is present
    are included."""
    src = Path(source_dir)
    out: dict[str, dict[str, str]] = {}
    for server, fname in TS_FILES.items():
        f = src / fname
        if f.exists():
            out[server] = _ts_tool_descriptions(f.read_text(encoding="utf-8"))
    for server, (fname, enum_cls) in PY_ENUM_FILES.items():
        f = src / fname
        if f.exists():
            out[server] = _py_tool_descriptions(f.read_text(encoding="utf-8"), enum_cls)
    fetch_f = src / FETCH_FILE
    if fetch_f.exists():
        out["fetch"] = {"fetch": _fetch_tool_description(fetch_f.read_text(encoding="utf-8"))}
    return out
