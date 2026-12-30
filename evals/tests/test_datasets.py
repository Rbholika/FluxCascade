"""STEP-06 dataset tests: generator determinism, role-rule coverage, query
schema validation, and catalog (V10) shape."""
from __future__ import annotations

import json

import pytest
from fluxbench.datasets import catalog, distractors, roles
from fluxbench.datasets.gen_queries import QueryRow
from pydantic import ValidationError

RULES = roles.load_rules()
BIT = RULES.role_bits


def _mask(*role_names: str) -> int:
    m = 0
    for r in role_names:
        m |= 1 << BIT[r]
    return m


# ----- generator determinism -----------------------------------------------

def test_distractors_deterministic():
    cfg = distractors.load_config()
    reals = catalog.load_real_tools()
    a = distractors.generate(cfg, RULES, reals)
    b = distractors.generate(cfg, RULES, reals)
    assert json.dumps(a, sort_keys=True) == json.dumps(b, sort_keys=True)
    # synthetic stays at most ~50% of the catalog
    assert a["synthetic_fraction"] <= 0.5 + 1e-9


# ----- role-rule coverage + spot checks ------------------------------------

def test_every_tool_gets_nonzero_mask():
    reals = catalog.load_real_tools()
    cfg = distractors.load_config()
    dist = distractors.generate(cfg, RULES, reals)
    for t in reals:
        assert roles.role_mask(t.name, t.server, RULES) != 0, t.id
    for t in dist["tools"]:
        assert t["role_mask"] != 0, t["qualified_name"]


@pytest.mark.parametrize("name,server,expected", [
    ("delete_file", "filesys-pro", _mask("admin")),                 # destructive -> admin only
    ("delete_directory", "filesys-pro", _mask("admin")),
    ("get_file_contents", "github-official", _mask("developer", "sre", "admin")),
    ("create_pull_request", "github-official", _mask("sre", "admin")),   # write
    ("merge_pull_request", "github-official", _mask("sre", "admin")),
    ("query", "postgres", _mask("developer", "sre", "admin", "analyst")),  # data read -> analyst too
    ("list_incidents", "grafana", _mask("developer", "sre", "admin", "analyst")),
    ("git_status", "git", _mask("developer", "sre", "admin")),      # read, not a data server -> no analyst
])
def test_role_mask_spot_checks(name, server, expected):
    assert roles.role_mask(name, server, RULES) == expected


def test_admin_sees_everything():
    reals = catalog.load_real_tools()
    for t in reals:
        assert roles.role_mask(t.name, t.server, RULES) & (1 << BIT["admin"])


# ----- query schema ---------------------------------------------------------

def test_queryrow_accepts_valid():
    row = QueryRow(id="q0001", query="list open issues in the repo",
                   gold_tools=["github-archived__list_issues"], type="keyword")
    assert row.gold_tools == ["github-archived__list_issues"]
    assert row.synthetic is True and row.human_checked is False


def test_queryrow_rejects_bad():
    with pytest.raises(ValidationError):
        QueryRow(id="q", query="x", gold_tools=[])            # too few gold tools
    with pytest.raises(ValidationError):
        QueryRow(id="q", query="ok query", gold_tools=["a", "b", "c"])  # too many
    with pytest.raises(ValidationError):
        QueryRow(id="q", query="ok", gold_tools=["a"], extra="nope")    # extra field


def test_queries_file_valid_if_present():
    path = catalog.DATA_DIR / "queries.jsonl"
    if not path.exists():
        pytest.skip("queries.jsonl not generated yet (gated on the Gemini checkpoint)")
    real_ids = {t.id for t in catalog.load_real_tools()}
    seen = 0
    for line in path.read_text(encoding="utf-8").splitlines():
        if not line.strip() or json.loads(line).get("kind") == "meta":
            continue  # skip the leading provenance/metadata line
        row = QueryRow.model_validate_json(line)   # schema
        for g in row.gold_tools:
            assert g in real_ids, f"gold tool {g} not a real tool id"
        seen += 1
    assert seen > 0


# ----- catalog V10 shape ----------------------------------------------------

def test_real_catalog_v10_shape():
    reals = catalog.load_real_tools()
    assert len(reals) > 50
    ids = set()
    for t in reals:
        assert t.name and isinstance(t.description, str)
        assert t.input_schema.get("type") == "object"
        assert t.search_text().strip()
        assert t.id not in ids, f"duplicate id {t.id}"
        ids.add(t.id)


def test_ids_are_valid_function_names():
    # Every catalog id must be a legal OpenAI/Anthropic function name (V7/V8).
    reals = catalog.load_real_tools()
    dist = json.loads((catalog.DATA_DIR / "distractors" / "distractors.json").read_text(encoding="utf-8"))
    for tid in [t.id for t in reals] + [t["qualified_name"] for t in dist["tools"]]:
        assert catalog.ID_RE.match(tid), tid
        assert "__" in tid and "/" not in tid


def test_tool_descriptions_match_source_if_cached():
    # Re-check stored tool descriptions against the git-ignored _source cache.
    from fluxbench.datasets import _extract
    extracted = _extract.extract_tool_descriptions()
    if not extracted:
        pytest.skip("_source/ cache absent (git-ignored); descriptions were fixed at build time")
    for server, descs in extracted.items():
        doc = json.loads((catalog.MCP_REAL_DIR / f"{server}.json").read_text(encoding="utf-8"))
        stored = {t["name"]: t["description"] for t in doc["tools"]}
        for name, desc in descs.items():
            assert stored.get(name) == desc, f"{server}/{name} description drifted from source"
