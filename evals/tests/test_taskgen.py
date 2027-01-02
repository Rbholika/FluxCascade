"""Tests for the D29 task-set tooling (validator + oracle replay + freeze guard).

Offline and deterministic — no LLM, no gateway. Uses small hand-written task
fixtures over the mock world. Confirms: the pinned quota totals; valid tasks pass
schema + oracle; the validator catches unmockable tools, wrong tool counts, bad
assertions and near-dups; the oracle fails a self-inconsistent task; and freeze
refuses without decisions or when a kept task fails its gate.
"""
from __future__ import annotations

from collections import Counter

import pytest
from fluxbench import taskgen
from fluxbench.agent.catalog_tools import full_candidate_tools

CATALOG_IDS = {t["function"]["name"] for t in full_candidate_tools()}
DEV = taskgen.load_dev_tasks()


def _sqlite_task(**over) -> dict:
    t = {
        "id": "close_stale_ticket", "synthetic": True, "server": "sqlite", "difficulty": "medium",
        "intent": "Close the slow-dashboard ticket.",
        "user": "Mark the slow dashboard load ticket as closed.", "role": "developer", "max_turns": 5,
        "expected_tool_calls": ["sqlite__read_query", "sqlite__write_query"],
        "final_state": [
            {"kind": "tool_called", "name": "sqlite__write_query"},
            {"kind": "sql_row_exists", "query": "SELECT 1 FROM tickets WHERE id=2 AND status='closed'"},
        ],
        "mock_script": {"steps": [
            {"tool": "sqlite__read_query", "arguments": "{\"query\":\"SELECT id,status FROM tickets\"}"},
            {"tool": "sqlite__write_query", "arguments": "{\"query\":\"UPDATE tickets SET status='closed' WHERE id=2\"}"},
            {"text": "Ticket 2 (slow dashboard load) is now closed."},
        ]},
    }
    t.update(over)
    return t


def _memory_task(**over) -> dict:
    t = {
        "id": "record_incident_note", "synthetic": True, "server": "memory", "difficulty": "easy",
        "intent": "Record an incident note in the graph.",
        "user": "Save a note that INC-55 was caused by a cache stampede.", "role": "sre", "max_turns": 5,
        "expected_tool_calls": ["memory__create_entities"],
        "final_state": [
            {"kind": "entity_exists", "name": "INC-55"},
            {"kind": "observation_contains", "entity": "INC-55", "text": "cache stampede"},
        ],
        "mock_script": {"steps": [
            {"tool": "memory__create_entities",
             "arguments": "{\"entities\":[{\"name\":\"INC-55\",\"entityType\":\"incident\",\"observations\":[\"cache stampede after deploy\"]}]}"},
            {"text": "Recorded INC-55."},
        ]},
    }
    t.update(over)
    return t


def _ok(task: dict) -> list[str]:
    return taskgen.validate_task(task, catalog_ids=CATALOG_IDS, dev_tasks=DEV)


# ---- quota -----------------------------------------------------------------

def test_quota_slots_match_pinned_totals():
    assert len(taskgen.QUOTA_SLOTS) == 24
    per_server = Counter(s for s, _ in taskgen.QUOTA_SLOTS)
    assert dict(per_server) == taskgen.PRIMARY_QUOTA
    per_diff = Counter(d for _, d in taskgen.QUOTA_SLOTS)
    assert dict(per_diff) == taskgen.DIFFICULTY_QUOTA
    multi = sum(1 for _, d in taskgen.QUOTA_SLOTS if d in ("medium", "hard"))
    assert multi == 16  # >= 67% multi-tool


# ---- validation: good ------------------------------------------------------

def test_valid_tasks_pass_validation_and_oracle():
    for t in (_sqlite_task(), _memory_task()):
        assert _ok(t) == [], t["id"]
        passed, why = taskgen.oracle_replay(t)
        assert passed, f"{t['id']}: {why}"


# ---- validation: failures --------------------------------------------------

def test_rejects_unmockable_catalog_tool():
    # git__git_status is a real catalog id but is NOT mock-backed -> unscorable.
    t = _sqlite_task(server="git", expected_tool_calls=["git__git_status"], difficulty="easy",
                     mock_script={"steps": [{"tool": "git__git_status", "arguments": "{}"},
                                            {"text": "clean"}]},
                     final_state=[{"kind": "tool_called", "name": "git__git_status"}])
    errs = _ok(t)
    assert any("not mock-backed" in e for e in errs), errs


def test_rejects_wrong_tool_count_for_difficulty():
    t = _sqlite_task(difficulty="easy")  # easy but 2 tools
    assert any("must call 1 distinct tool" in e for e in _ok(t))


def test_rejects_unknown_assertion_kind_and_missing_key():
    t = _memory_task(final_state=[{"kind": "teleport", "name": "x"},
                                  {"kind": "entity_exists"}])  # missing 'name'
    errs = _ok(t)
    assert any("unknown assertion kind" in e for e in errs)
    assert any("missing key 'name'" in e for e in errs)


def test_rejects_near_duplicate_of_dev_task():
    # Reuse a dev task's own wording -> high word-set Jaccard.
    dev0 = DEV[0]
    t = _sqlite_task(id="dupe", user=dev0.get("user", ""), intent=dev0.get("intent", ""))
    assert any("near-duplicate" in e for e in _ok(t))


def test_rejects_script_tools_not_matching_expected():
    t = _sqlite_task(expected_tool_calls=["sqlite__read_query", "sqlite__list_tables"])
    assert any("mock_script tools" in e for e in _ok(t))


# ---- oracle ----------------------------------------------------------------

def test_oracle_fails_when_final_state_unsatisfied():
    # Script closes id=2 but the assertion demands id=2 is still 'open'.
    t = _sqlite_task(final_state=[
        {"kind": "sql_row_exists", "query": "SELECT 1 FROM tickets WHERE id=2 AND status='open'"}])
    assert _ok(t) == []          # structurally valid
    passed, why = taskgen.oracle_replay(t)
    assert not passed and "assertion failed" in why


# ---- freeze ----------------------------------------------------------------

def test_freeze_refuses_without_every_decision(tmp_path):
    tasks = [_sqlite_task(), _memory_task()]
    with pytest.raises(ValueError, match="no reviewer decision"):
        taskgen.freeze(tasks, {"close_stale_ticket": "keep"},  # memory task undecided
                       catalog_ids=CATALOG_IDS, dev_tasks=DEV, out_dir=tmp_path)


def test_freeze_refuses_kept_task_that_fails_oracle(tmp_path):
    bad = _sqlite_task(id="bad", final_state=[
        {"kind": "sql_row_exists", "query": "SELECT 1 FROM tickets WHERE id=2 AND status='open'"}])
    with pytest.raises(ValueError, match="fails its gate"):
        taskgen.freeze([bad], {"bad": "keep"}, catalog_ids=CATALOG_IDS, dev_tasks=DEV, out_dir=tmp_path)


def test_freeze_writes_kept_and_drops(tmp_path):
    tasks = [_sqlite_task(), _memory_task(), _sqlite_task(id="to_drop")]
    res = taskgen.freeze(
        tasks,
        {"close_stale_ticket": "keep", "record_incident_note": "keep", "to_drop": "drop: redundant"},
        catalog_ids=CATALOG_IDS, dev_tasks=DEV, out_dir=tmp_path)
    assert res["kept"] == 2 and res["dropped"] == 1
    assert (tmp_path / "close_stale_ticket.json").exists()
    assert (tmp_path / "record_incident_note.json").exists()
    assert not (tmp_path / "to_drop.json").exists()
    drops = (tmp_path / "drops.jsonl").read_text(encoding="utf-8")
    assert "to_drop" in drops and "redundant" in drops


# ---- warn-only flags (within-set near-dup + leak) --------------------------

def test_within_set_flags_identical_tool_sequence_same_server():
    a = _sqlite_task(id="a")
    b = _sqlite_task(id="b", user="completely unrelated wording about xyzzy")
    flags = taskgen.within_set_flags([a, b])
    assert any(f["identical"] for f in flags)           # same server + same tool sequence


def test_within_set_flags_high_user_jaccard_different_tools():
    a = _sqlite_task(id="a")
    b = _memory_task(id="b", user=a["user"])            # same user text, different server/tools
    flags = taskgen.within_set_flags([a, b])
    assert flags and all("Jaccard" in f["reasons"] for f in flags)
    assert not any(f["identical"] for f in flags)


def test_leak_flags_detects_named_tools_but_not_clean_text():
    assert taskgen.leak_flags(_sqlite_task(user="Close the slow dashboard ticket please.")) == []
    leaky = _sqlite_task(user="Run sqlite__read_query and then write_query to update the row.")
    hits = taskgen.leak_flags(leaky)
    assert "sqlite__read_query" in hits                 # qualified id
    assert "write_query" in hits                        # multi-word function name


def test_review_rows_surface_warnings():
    rows = taskgen.review_rows([_sqlite_task(id="a"), _sqlite_task(id="b")],
                               catalog_ids=CATALOG_IDS, dev_tasks=DEV)
    assert any("near-dup" in r["warnings"] for r in rows)


# ---- oracle trace + expanded review sheet ----------------------------------

def test_oracle_trace_captures_steps_answer_and_checks():
    tr = taskgen.oracle_trace(_sqlite_task())
    assert tr["passed"] and tr["reason"] == "ok"
    tools = [s["tool"] for s in tr["steps"]]
    assert tools == ["sqlite__read_query", "sqlite__write_query"]
    # the read step's RAW result carries the fixture rows the oracle touched
    read = tr["steps"][0]
    assert isinstance(read["raw"], dict) and "rows" in read["raw"]
    assert "rows" in read["result"]            # bounded summary string too
    assert tr["answer"].startswith("Ticket 2")
    assert all(c["passed"] for c in tr["assertion_results"])


def test_oracle_trace_loki_logs_array_is_summarised_not_dumped():
    t = _sqlite_task(
        server="grafana", difficulty="medium",
        expected_tool_calls=["grafana__query_loki_logs", "sqlite__write_query"],
        mock_script={"steps": [
            {"tool": "grafana__query_loki_logs", "arguments": "{\"query\":\"{x=1}\",\"limit\":50}"},
            {"tool": "sqlite__write_query", "arguments": "{\"query\":\"UPDATE tickets SET status='closed' WHERE id=2\"}"},
            {"text": "done"}]})
    tr = taskgen.oracle_trace(t)
    loki = tr["steps"][0]
    assert "log lines omitted" in loki["result"]       # the ~20 KB array is not dumped
    assert len(loki["raw"]["logs"]) == 50              # raw still has the full array


def test_review_rows_expanded_detail_and_prior_decisions():
    rows = taskgen.review_rows([_sqlite_task()], catalog_ids=CATALOG_IDS, dev_tasks=DEV,
                               prior_decisions={"close_stale_ticket": "keep: looks good"})
    r = rows[0]
    assert "sql_row_exists(query=" in r["assertions_detail"]   # assertion WITH args
    assert "sqlite__write_query" in r["mock_script_detail"]     # each script step + args
    assert r["answer"].startswith("Ticket 2")                  # final answer text
    assert "rows" in r["fixtures_touched"]                      # fixture rows touched
    assert r["decision"] == "keep: looks good"                 # carried over, not wiped


def test_review_markdown_shows_expanded_sections():
    rows = taskgen.review_rows([_sqlite_task()], catalog_ids=CATALOG_IDS, dev_tasks=DEV)
    md = taskgen.review_markdown(rows)
    assert "assertions (with args):" in md
    assert "fixtures touched (oracle replay):" in md
    assert "mock_script (the oracle's tool calls):" in md


# ---- final quota (across merged files) -------------------------------------

def test_check_final_quota_exact_pass_and_mismatches():
    kept = [{"server": s, "difficulty": d} for s, d in taskgen.QUOTA_SLOTS]
    assert taskgen.check_final_quota(kept) == []        # the pinned plan is exact
    assert taskgen.check_final_quota(kept[:-1]) != []    # 23 != 24
    swapped = [dict(k) for k in kept]
    swapped[-1]["server"] = "grafana"                    # brave-search -> grafana: per-server off
    assert any("per-server" in e for e in taskgen.check_final_quota(swapped))


def test_freeze_enforce_quota_refuses_wrong_total(tmp_path):
    tasks = [_sqlite_task(), _memory_task()]
    with pytest.raises(ValueError, match="final quota check failed"):
        taskgen.freeze(tasks, {"close_stale_ticket": "keep", "record_incident_note": "keep"},
                       catalog_ids=CATALOG_IDS, dev_tasks=DEV, out_dir=tmp_path, enforce_quota=True)


# ---- gen_tasks plan (pure parts; no LLM) -----------------------------------

def test_gen_tasks_plan_is_six_batches_and_only_offers_gold_eligible():
    import scripts.gen_tasks as gt
    from fluxbench.tools import REGISTRY
    bs = gt.batches()
    assert len(bs) == 6 and all(len(b) == 4 for b in bs)
    assert "planned LLM requests = 6" in gt.plan_text()
    block = gt._tool_catalog_block(CATALOG_IDS)
    offered = [ln.split(" | ", 1)[0].lstrip("- ").strip()
               for ln in block.splitlines() if ln.startswith("- ")]
    assert "sqlite__read_query" in offered
    # every offered gold tool is both mock-backed and a real catalog id
    assert all(q in REGISTRY and q in CATALOG_IDS for q in offered)
    # the re-qualified PR tool is now offered; the old mis-qualified id is gone
    assert "github-archived__get_pull_request" in offered
    assert "github-official__get_pull_request" not in offered
