"""Tests for the D29 pre-freeze audit (report-only).

Offline and deterministic. Confirm the audit reads the real catalog directly,
ranks the equivalence twin and cross-server look-alikes first (2c), and raises
each class of finding the reviewer must see: memory reads on the unseeded graph
(2a), brittle brave-search matching (2b), exact-value / ungrounded-gold / mock-error
concerns (2d), and expected tools no assertion verifies (2e).
"""
from __future__ import annotations

from fluxbench import taskaudit

CAT = taskaudit.load_catalog()
TOKS, DISCR = taskaudit.overlap_index(CAT)


def _task(**over) -> dict:
    t = {
        "id": "t", "synthetic": True, "server": "sqlite", "difficulty": "easy",
        "intent": "x", "user": "x", "role": "developer", "max_turns": 5,
        "expected_tool_calls": ["sqlite__read_query"],
        "final_state": [{"kind": "tool_called", "name": "sqlite__read_query"}],
        "mock_script": {"steps": [
            {"tool": "sqlite__read_query", "arguments": "{\"query\":\"SELECT 1\"}"},
            {"text": "ok"}]},
    }
    t.update(over)
    return t


# ---- catalog (read directly from data/mcp_real) ----------------------------

def test_load_catalog_has_real_ids_and_descriptions():
    assert "github-official__list_pull_requests" in CAT
    assert "filesystem__read_file" in CAT
    assert CAT["filesystem__read_file"]["server"] == "filesystem"
    assert CAT["filesystem__read_file"]["description"]          # non-empty


# ---- 2c overlap ------------------------------------------------------------

def test_overlap_lists_equivalence_twin_first():
    ov = taskaudit.overlapping_tools("github-official__list_pull_requests", CAT, TOKS, DISCR)
    assert ov, "expected at least one overlap"
    assert ov[0]["id"] == "github-archived__list_pull_requests"
    assert ov[0]["same_equiv_group"] is True


def test_overlap_surfaces_cross_server_file_reader_not_equiv_grouped():
    ov = taskaudit.overlapping_tools("filesystem__read_file", CAT, TOKS, DISCR)
    gfc = next((c for c in ov if c["id"] == "github-official__get_file_contents"), None)
    assert gfc is not None                      # the cross-server file reader surfaces
    assert gfc["cross_server"] is True
    assert gfc["same_equiv_group"] is False     # but it is NOT equivalence-grouped


# ---- 2a memory seeding -----------------------------------------------------

def test_memory_read_on_empty_graph_is_flagged():
    t = _task(server="memory", expected_tool_calls=["memory__search_nodes"],
              user="search the graph for billing",
              final_state=[{"kind": "tool_called", "name": "memory__search_nodes"}],
              mock_script={"steps": [
                  {"tool": "memory__search_nodes", "arguments": "{\"query\":\"billing\"}"},
                  {"text": "done"}]})
    flags = taskaudit.memory_findings(t, taskaudit.oracle_trace_for(t))
    assert any("empty graph" in f for f in flags)


# ---- 2b brave-search -------------------------------------------------------

def test_brave_matched_rule_and_paraphrase_misses():
    t = _task(server="brave-search", expected_tool_calls=["brave-search__brave_web_search"],
              user="search online",
              final_state=[{"kind": "tool_called", "name": "brave-search__brave_web_search"}],
              mock_script={"steps": [
                  {"tool": "brave-search__brave_web_search",
                   "arguments": "{\"query\":\"postgres connection pool sizing\"}"},
                  {"text": "ok"}]})
    b = taskaudit.brave_findings(t)
    assert b["matched_rule"] == ["postgres connection pool sizing"]
    assert b["probes"][0]["results"] >= 1                         # verbatim matches
    assert any(p["paraphrase"] and p["results"] == 0 for p in b["probes"])  # a reworded miss


def test_brave_findings_none_when_no_brave_tool():
    assert taskaudit.brave_findings(_task()) is None


# ---- 2d exact-value / grounding --------------------------------------------

def test_ungrounded_answer_value_flagged():
    # The fixture's only closed ticket is 'Typo in onboarding email'; this gold
    # answer asserts a title that is in neither the prompt nor any tool result.
    t = _task(server="sqlite", user="title and assignee of closed tickets",
              expected_tool_calls=["sqlite__read_query"],
              final_state=[{"kind": "answer_contains", "text": "Fix database connection leak"}],
              mock_script={"steps": [
                  {"tool": "sqlite__read_query",
                   "arguments": "{\"query\":\"SELECT title, assignee FROM tickets WHERE status='closed'\"}"},
                  {"text": "Fix database connection leak / alice"}]})
    flags = taskaudit.value_findings(t, taskaudit.oracle_trace_for(t))
    assert any("ungrounded" in f or "fabricated" in f for f in flags)


def test_mock_error_step_flagged():
    t = _task(server="filesystem", user="what version is in VERSION",
              expected_tool_calls=["filesystem__read_file"],
              final_state=[{"kind": "answer_contains", "text": "v2.14.0"}],
              mock_script={"steps": [
                  {"tool": "filesystem__read_file", "arguments": "{\"path\":\"VERSION\"}"},
                  {"text": "The version is v2.14.0."}]})
    flags = taskaudit.value_findings(t, taskaudit.oracle_trace_for(t))
    assert any("MOCK ERROR" in f for f in flags)


def test_surface_form_value_flagged():
    t = _task(server="time", user="what is the current time in Tokyo",
              expected_tool_calls=["time__get_current_time"],
              final_state=[{"kind": "answer_contains", "text": "21:00"}],
              mock_script={"steps": [
                  {"tool": "time__get_current_time", "arguments": "{\"timezone\":\"Asia/Tokyo\"}"},
                  {"text": "It is 2026-12-31T21:00:00 in Tokyo."}]})
    flags = taskaudit.value_findings(t, taskaudit.oracle_trace_for(t))
    assert any("surface" in f for f in flags)


def test_written_row_value_not_in_prompt_flagged():
    t = _task(server="memory", difficulty="hard", user="check for failed deployments and open a ticket",
              expected_tool_calls=["postgres__query", "sqlite__write_query"],
              final_state=[{"kind": "sql_row_exists",
                            "query": "SELECT * FROM tickets WHERE title LIKE '%billing%'"}],
              mock_script={"steps": [
                  {"tool": "postgres__query", "arguments": "{\"sql\":\"SELECT service FROM deployments WHERE status='failed'\"}"},
                  {"tool": "sqlite__write_query", "arguments": "{\"query\":\"INSERT INTO tickets (title,status,assignee,priority) VALUES ('Investigate billing','open','x','high')\"}"},
                  {"text": "done"}]})
    flags = taskaudit.value_findings(t, taskaudit.oracle_trace_for(t))
    assert any("billing" in f and "WRITTEN" in f for f in flags)


# ---- 2e minimality ---------------------------------------------------------

def test_unverified_tool_flagged_when_only_tool_called():
    # Two tools, both only `tool_called`; answer_contains value is in the prompt,
    # so it grounds no tool -> both tools are unverified.
    t = _task(server="grafana", difficulty="medium",
              user="check worker CPU and recent deploys",
              expected_tool_calls=["grafana__query_prometheus", "postgres__query"],
              final_state=[{"kind": "tool_called", "name": "grafana__query_prometheus"},
                           {"kind": "tool_called", "name": "postgres__query"},
                           {"kind": "answer_contains", "text": "worker"}],
              mock_script={"steps": [
                  {"tool": "grafana__query_prometheus", "arguments": "{\"expr\":\"x\"}"},
                  {"tool": "postgres__query", "arguments": "{\"sql\":\"SELECT 1\"}"},
                  {"text": "worker looks busy"}]})
    flags = taskaudit.minimality_findings(t, taskaudit.oracle_trace_for(t))
    joined = " ".join(flags)
    assert "grafana__query_prometheus" in joined and "postgres__query" in joined


def test_message_posted_verifies_slack_so_not_flagged():
    t = _task(server="slack", difficulty="easy",
              user="post to #ops that the check is done",
              expected_tool_calls=["slack__slack_post_message"],
              final_state=[{"kind": "message_posted", "channel": "#ops", "text_contains": "done"}],
              mock_script={"steps": [
                  {"tool": "slack__slack_post_message", "arguments": "{\"channel\":\"#ops\",\"text\":\"check done\"}"},
                  {"text": "posted"}]})
    assert taskaudit.minimality_findings(t, taskaudit.oracle_trace_for(t)) == []


# ---- end-to-end report -----------------------------------------------------

def test_run_audit_builds_report_over_several_tasks():
    tasks = [_task(id="a"), _task(id="b", server="brave-search",
                                  expected_tool_calls=["brave-search__brave_web_search"],
                                  mock_script={"steps": [
                                      {"tool": "brave-search__brave_web_search",
                                       "arguments": "{\"query\":\"postgres connection pool sizing\"}"},
                                      {"text": "ok"}]},
                                  final_state=[{"kind": "tool_called",
                                                "name": "brave-search__brave_web_search"}])]
    audits, report = taskaudit.run_audit(tasks)
    assert len(audits) == 2
    assert report.startswith("# D29 pre-freeze task audit")
    assert "Summary of flags" in report
