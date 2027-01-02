"""D29 pre-freeze AUDIT (report-only). Surfaces task-quality problems a reviewer
must see before freezing the confirmatory set; it changes nothing (not mocks, not
equivalences, not tasks, not the validator) — the reviewer decides what, if
anything, becomes a logged pre-freeze amendment.

Blind to selection by construction: the catalog is read straight from
`data/mcp_real/*.json` (the same verbatim schemas the mock layer mirrors), NEVER
from the retrieval service or any per_task/full_catalog output. World-dependent
facts come from replaying the task's own oracle (`taskgen.oracle_trace`) against
the deterministic mocks.

Per task it reports:
  a. memory reads that run on the (never-seeded) knowledge graph;
  b. brave-search queries: the matching fixture rule, and how 5 mechanically-derived
     paraphrases fare against the mock's substring match;
  c. for each expected tool, other catalog tools of overlapping purpose and whether
     they share an equivalence group (config/equivalences.yaml);
  d. sql_row_exists / answer_contains that demand an exact value the prompt does not
     state verbatim, or that no tool output grounds (possible fabricated gold);
  e. expected tools not pinned by any substantive assertion (gold may be non-minimal).
"""
from __future__ import annotations

import json
import math
import re
from collections import Counter
from pathlib import Path

from . import taskgen
from .datasets import equivalences
from .tools import World, call_tool

CATALOG_DIR = taskgen.EVALS_DIR / "data" / "mcp_real"
SEARCH_FIXTURE = Path(__file__).resolve().parent / "tools" / "fixtures" / "search.json"

MEM_READ_TOOLS = {"memory__search_nodes", "memory__read_graph", "memory__open_nodes"}
MEM_WRITE_TOOLS = {"memory__create_entities", "memory__add_observations"}
BRAVE_TOOLS = {"brave-search__brave_web_search", "brave-search__brave_local_search"}

# Which tool a substantive (non-tautological) assertion proves was genuinely used.
# `tool_called` is deliberately absent: it only restates expected_tool_calls and so
# verifies nothing about the tool's OUTPUT.
SIDE_EFFECT_TOOLS = {
    "message_posted": {"slack__slack_post_message"},
    "entity_exists": {"memory__create_entities"},
    "observation_contains": {"memory__create_entities", "memory__add_observations"},
    "incident_created": {"grafana__create_incident"},
}

# Numbers / versions / times / identifiers: an answer value in this shape is
# surface-form-sensitive (e.g. "21:00" vs "9:00 PM", "v3.2.0" vs "3.2.0").
_VALUEY = re.compile(r"\bv?\d+(?:[.:_-]\d+)+\b|\b\d{1,2}:\d{2}\b|\bv\d")

_STOP = {
    # grammar / glue
    "the", "a", "an", "of", "to", "for", "by", "with", "and", "or", "in", "on",
    "from", "is", "are", "be", "that", "this", "your", "you", "it", "its", "as",
    "at", "into", "via", "can", "will", "may", "must", "when", "if", "then",
    "not", "no", "any", "each", "both", "them", "they", "their", "one", "only",
    "every", "same", "whole", "whose", "over", "most", "more", "than", "out",
    "up", "off", "so", "but", "also", "does", "doe", "do", "done", "been",
    "have", "has", "had", "know", "need", "want", "see", "per", "such",
    # generic verbs/nouns that appear across many tool descriptions (boilerplate)
    "get", "list", "read", "write", "create", "update", "delete", "new", "all",
    "current", "given", "specified", "return", "returns", "use", "used", "set",
    "add", "show", "run", "name", "names", "number", "tool", "call", "calls",
    "result", "results", "value", "values", "parameter", "parameters", "option",
    "options", "default", "first", "last", "repeat", "multiple", "already",
    "earlier", "requested", "optionally", "asked", "hold", "unless", "support",
    "supported", "using", "prefer", "part", "touched", "touche", "exist",
    "existing", "information", "operation", "response", "data",
}


# ---- catalog (read directly from data/mcp_real, blind to selection) ---------

def load_catalog() -> dict[str, dict]:
    """{qualified_id: {server, name, description}} for every tool in the verbatim
    real catalog. Read straight from data/mcp_real/*.json — no gateway, no
    retrieval, no selection output."""
    cat: dict[str, dict] = {}
    for p in sorted(CATALOG_DIR.glob("*.json")):
        server = p.stem
        doc = json.loads(p.read_text(encoding="utf-8"))
        for t in doc.get("tools", []):
            cat[f"{server}__{t['name']}"] = {
                "server": server, "name": t["name"],
                "description": (t.get("description") or "").strip(),
            }
    return cat


def _tokens(entry: dict) -> set[str]:
    """Significant-word set of a tool (bare name + description), stop-words dropped
    and naive-singularised, for the overlapping-purpose heuristic (2c)."""
    text = entry["name"].replace("_", " ") + " " + entry["description"]
    toks = set()
    for w in re.findall(r"[a-z0-9]+", text.lower()):
        if len(w) < 3 or w in _STOP:
            continue
        toks.add(w[:-1] if w.endswith("s") and len(w) > 3 else w)
    return toks


def overlap_index(cat: dict[str, dict]) -> tuple[dict[str, set[str]], set[str]]:
    """Per-tool significant tokens and the set of tokens that are DISCRIMINATING
    (document frequency <= 40% of the catalog; generic tokens are dropped so the
    overlap signal is purposeful, not boilerplate)."""
    toks_by = {qid: _tokens(e) for qid, e in cat.items()}
    df = Counter()
    for s in toks_by.values():
        df.update(s)
    thresh = max(2, math.ceil(0.4 * len(cat)))
    discriminating = {t for t, n in df.items() if n <= thresh}
    return toks_by, discriminating


def overlapping_tools(target: str, cat: dict[str, dict], toks_by: dict[str, set[str]],
                      discriminating: set[str], *, cap: int = 8) -> list[dict]:
    """Other catalog tools whose purpose overlaps `target`. Each carries the shared
    discriminating tokens (the WHY) and whether it shares an equivalence group with
    the target (config/equivalences.yaml).

    Ranking puts the most selection-relevant overlaps first: equivalence-group
    members (always listed — they are the exact same purpose on another server), then
    CROSS-server look-alikes (the ambiguity that flips strict F1 when a model picks
    the right tool on the wrong server), then same-server cousins. A non-equiv
    candidate must share >= 2 discriminating tokens, so single generic-word overlaps
    are dropped."""
    tgt = toks_by.get(target, set()) & discriminating
    tgt_group = equivalences.canonical(target)
    tgt_server = cat[target]["server"] if target in cat else target.split("__")[0]
    out = []
    for qid, toks in toks_by.items():
        if qid == target:
            continue
        shared = sorted(tgt & toks & discriminating)
        same_group = equivalences.canonical(qid) == tgt_group and tgt_group != qid
        if not same_group and len(shared) < 2:
            continue
        out.append({
            "id": qid, "shared": shared, "score": len(shared),
            "same_equiv_group": same_group,
            "cross_server": cat[qid]["server"] != tgt_server,
        })
    # equiv-group first, then cross-server, then more shared tokens, then id.
    out.sort(key=lambda d: (not d["same_equiv_group"], not d["cross_server"],
                            -d["score"], d["id"]))
    return out[:cap]


# ---- per-task audits --------------------------------------------------------

def oracle_trace_for(task: dict) -> dict:
    """Thin re-export of taskgen.oracle_trace: the trace (per-step raw results +
    answer) that every finding helper below expects, without a second import."""
    return taskgen.oracle_trace(task)


def _args(step: dict) -> dict:
    raw = step.get("arguments", {})
    try:
        return json.loads(raw) if isinstance(raw, str) else dict(raw)
    except (json.JSONDecodeError, TypeError, ValueError):
        return {}


def memory_findings(task: dict, trace: dict) -> list[str]:
    """(2a) Any memory READ that runs on the knowledge graph. The KG is NEVER
    seeded (World.entities starts empty), so a read only sees what THIS task's
    script created in an earlier step; otherwise it runs on an empty graph."""
    out: list[str] = []
    seen_create = False
    for st in trace["steps"]:
        if st["tool"] in MEM_WRITE_TOOLS:
            seen_create = True
        if st["tool"] in MEM_READ_TOOLS:
            raw = st["raw"] if isinstance(st.get("raw"), dict) else {}
            n = len(raw.get("entities", []) or [])
            if n == 0:
                tail = ("" if not seen_create else
                        " (an earlier step created entities, but none matched this read)")
                out.append(f"{st['tool']} returned 0 entities: the memory KG is never "
                           f"seeded, so this read runs on an empty graph{tail}.")
            else:
                out.append(f"{st['tool']} returned {n} entity(ies), all created by an "
                           f"earlier step of THIS task (the KG starts empty).")
    return out


def _paraphrases(query: str) -> list[str]:
    """Five mechanically-derived paraphrases of a search query (NOT an LLM — simple,
    documented transforms). They show how the mock's substring matcher responds to
    rewordings: variants that still embed the fixture phrase match; true rewordings
    (reordered / synonym-swapped) do not."""
    syn = {"postgres": "postgresql", "postgresql": "postgres", "sizing": "size",
           "connection": "db connection", "pool": "pooling",
           "guidelines": "best practices", "config": "configuration"}
    words = query.split()
    cands = [
        f"how to choose {query}",
        f"best practices for {query}",
        " ".join(reversed(words)),
        " ".join(syn.get(w.lower(), w) for w in words),
        f"recommended {query} settings",
    ]
    seen, out = {query.lower()}, []
    for c in cands:
        if c.lower() not in seen:
            seen.add(c.lower())
            out.append(c)
    return out[:5]


def brave_findings(task: dict) -> dict | None:
    """(2b) For a brave-search task: the fixture key(s) that match the task's query
    under the mock's `key in q or q in key` rule, plus a hit/miss for 5 paraphrases
    run through the real mock. None if the task uses no brave tool."""
    step = next((s for s in task.get("mock_script", {}).get("steps", [])
                 if s.get("tool") in BRAVE_TOOLS), None)
    if step is None:
        return None
    tool = step["tool"]
    query = str(_args(step).get("query", ""))
    kind = "local" if tool.endswith("local_search") else "web"
    table = json.loads(SEARCH_FIXTURE.read_text(encoding="utf-8")).get(kind, {})
    ql = query.lower()
    matched = [k for k in table if k in ql or ql in k]

    def hits(q: str) -> int:
        return len(call_tool(World(), tool, {"query": q}).get("results", []) or [])

    probes = [{"query": query, "paraphrase": False, "results": hits(query)}]
    for p in _paraphrases(query):
        probes.append({"query": p, "paraphrase": True, "results": hits(p)})
    return {"tool": tool, "query": query, "matched_rule": matched, "probes": probes}


def _sql_literals(query: str) -> list[str]:
    """Single-quoted literals in a SQL string, with LIKE wildcards stripped
    ('%billing%' -> 'billing'). These are the exact values a row must carry."""
    return [m.strip("%").strip() for m in re.findall(r"'([^']*)'", query) if m.strip("%").strip()]


def value_findings(task: dict, trace: dict) -> list[str]:
    """(2d) answer_contains / sql_row_exists that demand an exact value the prompt
    does not state, or that nothing the oracle saw grounds. Uses the oracle's RAW
    tool results to tell 'ungrounded/fabricated gold' from 'format-sensitive'."""
    out: list[str] = []
    user = (task.get("user", "") or "").lower()
    result_blob = json.dumps([st.get("raw") for st in trace["steps"]],
                             ensure_ascii=False, default=str).lower()
    has_write = any(t == "sqlite__write_query" for t in task.get("expected_tool_calls", []))

    for st in trace["steps"]:
        raw = st.get("raw")
        if isinstance(raw, dict) and "error" in raw:
            out.append(f"step {st['tool']}({json.dumps(st['arguments'], ensure_ascii=False)}) "
                       f"returned a MOCK ERROR: {raw['error']!r}. The oracle still passes only "
                       f"because the scripted answer hard-codes the expected text — a real agent "
                       f"would get this error and could not produce the gold answer.")

    for a in task.get("final_state", []):
        kind = a.get("kind")
        if kind == "answer_contains":
            txt = str(a.get("text", ""))
            low = txt.lower()
            in_prompt = low in user
            in_results = low in result_blob
            if not in_prompt and not in_results:
                out.append(f"answer_contains {txt!r}: absent from the prompt AND from every tool "
                           f"result the oracle saw — the gold answer asserts a value the agent has "
                           f"no grounded way to produce (possible fabricated/ungrounded gold).")
            elif not in_prompt and _VALUEY.search(txt):
                out.append(f"answer_contains {txt!r}: comes from tool data, not the prompt, and is "
                           f"a number/version/time — a correct agent may use a different surface "
                           f"form (e.g. '9:00 PM' vs '21:00', '3.2.0' vs 'v3.2.0') and fail the "
                           f"literal substring check.")
        elif kind == "sql_row_exists" and has_write:
            missing = [lit for lit in _sql_literals(str(a.get("query", "")))
                       if lit.lower() not in user]
            if missing:
                out.append(f"sql_row_exists checks a WRITTEN row for value(s) {missing} the prompt "
                           f"does not state verbatim — a correct agent may write a different "
                           f"title/value (e.g. omit the discovered service name) and fail.")
    return out


def minimality_findings(task: dict, trace: dict) -> list[str]:
    """(2e) Expected tools not pinned by any substantive assertion. A tool is
    'verified' by a side-effect assertion (message_posted/entity_exists/...), by a
    write-backed sql_row_exists, or by a grounded answer_contains whose value appears
    in that tool's raw result. Expected tools verified only by a tautological
    `tool_called` (or by an ungrounded answer) change no checked outcome, so the task
    could be completed without genuinely using them — gold may be non-minimal."""
    expected = task.get("expected_tool_calls", [])
    user = (task.get("user", "") or "").lower()
    verified: set[str] = set()
    for a in task.get("final_state", []):
        kind = a.get("kind")
        if kind in SIDE_EFFECT_TOOLS:
            verified |= SIDE_EFFECT_TOOLS[kind] & set(expected)
        elif kind == "sql_row_exists":
            if "sqlite__write_query" in expected:
                verified.add("sqlite__write_query")
            else:
                verified |= {t for t in expected
                             if t.endswith("read_query") or t == "postgres__query"}
        elif kind == "answer_contains":
            low = str(a.get("text", "")).lower()
            if low in user:
                continue  # satisfiable from the prompt alone: verifies no tool
            for st in trace["steps"]:
                raw = st.get("raw")
                if isinstance(raw, dict) and low in json.dumps(raw, default=str).lower():
                    verified.add(st["tool"])
    out = []
    for t in expected:
        if t not in verified:
            out.append(f"{t}: pinned by no substantive assertion (only a `tool_called`/ungrounded "
                       f"`answer_contains`). Its output changes no checked outcome, so completion "
                       f"does not require genuinely using it.")
    return out


def tool_overlap_findings(task: dict, cat: dict, toks_by: dict, discriminating: set) -> list[str]:
    """(2c) For each expected tool, overlapping-purpose catalog tools + equiv group."""
    out = []
    for tool in task.get("expected_tool_calls", []):
        if tool not in cat:
            out.append(f"{tool}: not in the real catalog (data/mcp_real) — cannot compare purpose.")
            continue
        cands = overlapping_tools(tool, cat, toks_by, discriminating)
        if not cands:
            out.append(f"{tool}: no catalog tool shares a discriminating purpose token.")
            continue
        parts = []
        for c in cands:
            mark = " [SAME equiv-group]" if c["same_equiv_group"] else (
                " [cross-server]" if c["cross_server"] else "")
            shared = c["shared"][:8] + (["…"] if len(c["shared"]) > 8 else [])
            why = f" (shared: {', '.join(shared)})" if c["shared"] else " (same equiv-group only)"
            parts.append(f"{c['id']}{mark}{why}")
        out.append(f"{tool} overlaps -> " + "; ".join(parts))
    return out


def audit_task(task: dict, cat: dict, toks_by: dict, discriminating: set) -> dict:
    trace = taskgen.oracle_trace(task)
    return {
        "id": task.get("id", ""),
        "server": task.get("server", ""),
        "difficulty": task.get("difficulty", ""),
        "oracle": "PASS" if trace["passed"] else f"FAIL: {trace['reason']}",
        "a_memory": memory_findings(task, trace),
        "b_brave": brave_findings(task),
        "c_overlap": tool_overlap_findings(task, cat, toks_by, discriminating),
        "d_values": value_findings(task, trace),
        "e_minimality": minimality_findings(task, trace),
    }


# ---- report -----------------------------------------------------------------

def _fmt_brave(b: dict | None) -> list[str]:
    if b is None:
        return []
    out = [f"  b. brave-search `{b['tool']}` query={b['query']!r}",
           f"     matched fixture rule: {b['matched_rule'] or 'NONE (no key matched!)'}"]
    for pr in b["probes"]:
        tag = "paraphrase" if pr["paraphrase"] else "VERBATIM  "
        hit = f"{pr['results']} result(s)" if pr["results"] else "0 results (MISS)"
        out.append(f"     [{tag}] {pr['query']!r} -> {hit}")
    return out


def audit_report(audits: list[dict]) -> str:
    """Human-readable audit report (also printed by the CLI)."""
    total = Counter()
    lines = ["# D29 pre-freeze task audit (report-only)", "",
             ("Report-only: nothing here is changed — not mocks, equivalences, tasks or "
              "the validator. Catalog read directly from `data/mcp_real/*.json` (blind to "
              "selection); world facts from oracle replay against the deterministic mocks. "
              "The reviewer decides what, if anything, becomes a logged pre-freeze amendment."),
             "",
             ("Method note for (c): overlap is a LEXICAL heuristic — shared discriminating "
              "tokens in the tool name + description. It is a lead, not exhaustive: a tool "
              "with the same purpose but a terse catalog description (e.g. `postgres__query` "
              "vs the sqlite read tools) may show no overlap, while boilerplate wording can "
              "link weakly-related tools. Read it as 'worth checking', and rely on the "
              "[SAME equiv-group] tag for the authoritative equivalence relation."),
             ""]
    for au in audits:
        lines.append(f"## {au['id']}  ({au['server']} / {au['difficulty']}) — oracle {au['oracle']}")
        if au["a_memory"]:
            total["a"] += len(au["a_memory"])
            lines.append("  a. memory / knowledge-graph seeding:")
            lines += [f"     - {x}" for x in au["a_memory"]]
        if au["b_brave"] is not None:
            total["b"] += sum(1 for pr in au["b_brave"]["probes"]
                              if pr["paraphrase"] and not pr["results"])
            lines += _fmt_brave(au["b_brave"])
        lines.append("  c. overlapping-purpose catalog tools + equivalence group:")
        lines += [f"     - {x}" for x in au["c_overlap"]]
        if au["d_values"]:
            total["d"] += len(au["d_values"])
            lines.append("  d. exact-value / grounding concerns:")
            lines += [f"     - {x}" for x in au["d_values"]]
        if au["e_minimality"]:
            total["e"] += len(au["e_minimality"])
            lines.append("  e. minimality (unverified expected tools):")
            lines += [f"     - {x}" for x in au["e_minimality"]]
        lines.append("")
    lines += ["---", "",
              (f"Summary of flags: a(memory empty-graph)={total['a']}, "
               f"b(brave paraphrase misses)={total['b']}, d(value/grounding)={total['d']}, "
               f"e(unverified tools)={total['e']}. (c is informational for every task.)"),
              ""]
    return "\n".join(lines)


def run_audit(tasks: list[dict]) -> tuple[list[dict], str]:
    cat = load_catalog()
    toks_by, discriminating = overlap_index(cat)
    audits = [audit_task(t, cat, toks_by, discriminating) for t in tasks]
    return audits, audit_report(audits)
