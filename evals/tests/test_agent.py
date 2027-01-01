"""Reference-agent tests (STEP-15).

Offline unit tests cover the deterministic pieces: the mock-tool registry, the
world mutations, and the scorers. The end-to-end test needs the live stack
(gateway + mock + retrieval), so it is skipped when the gateway is unreachable —
the same guard retrieval-py uses for its DB tests — and runs under `make test`
whenever the stack is up.
"""
from __future__ import annotations

import copy
import json
from pathlib import Path

import httpx
import pytest
from fluxbench.agent.client import ChatResult, GatewayClient, ToolCall
from fluxbench.agent.loop import ROLE_KEYS, Task, _check, _prf, load_task, run_task
from fluxbench.tools import REGISTRY, World, call_tool, tool_schemas

TASKS_DIR = Path(__file__).resolve().parents[1] / "data" / "tasks"
GATEWAY = "http://127.0.0.1:8080"


# ---- registry: determinism, mutation, size ---------------------------------

def test_decoy_tool_call_is_error_recorded_and_wrong(tmp_path):
    # A real model may call a decoy/distractor tool not in the registry. It must
    # get a tool-error result (never crash), be recorded, and count as a wrong
    # selection in F1 (STEP-17 fix #3).
    w = World()
    res = call_tool(w, "findit__brave_web_search", {"q": "x"})  # not in REGISTRY
    assert isinstance(res, dict) and "error" in res
    assert "findit__brave_web_search" in w.tool_names_called()
    prec, _, f1 = _prf({"grafana__query_loki_logs"},
                       {"grafana__query_loki_logs", "findit__brave_web_search"}, equiv=False)
    assert prec < 1.0 and f1 < 1.0, "a decoy call must lower precision/F1"


def test_rate_limited_turn_is_excluded_not_a_failure():
    # A 429 that survives the client retry is a budget outcome, excluded from
    # M2/M6 — not counted as a task failure (STEP-17 fix #4).
    class _RateLimited:
        def chat(self, *a, **k):
            return ChatResult("", [], "error", {}, {}, 1.0, status=429, error="rate limit")

    task = load_task(TASKS_DIR / "triage_5xx.json")
    run = run_task(_RateLimited(), task, strategy="per_turn", upstream="groq")  # per_turn: no open_task
    assert run.rate_limited and not run.success and run.turns == 1


def test_truncated_output_finish_length_excluded():
    # finish_reason=length (hit max_tokens, e.g. gpt-oss reasoning) → truncated_output,
    # excluded from M2/M6 with a count (STEP-17 fix #2).
    class _Truncated:
        def chat(self, *a, **k):
            return ChatResult("partial", [], "length",
                              {"prompt_tokens": 100, "completion_tokens": 1024},
                              {"provider": "groq"}, 5.0, status=200)

    task = load_task(TASKS_DIR / "triage_5xx.json")
    run = run_task(_Truncated(), task, strategy="per_turn", upstream="groq", max_tokens=1024)
    assert run.truncated_output and not run.success and run.turns == 1


def test_ollama_ctx_risk_flags_and_excludes():
    # An Ollama-served turn whose prompt leaves no room for max_tokens is flagged
    # ctx_risk (excluded from scoring, STEP-17 fix #4).
    class _BigPromptOllama:
        def chat(self, *a, **k):
            return ChatResult("done", [], "stop",
                              {"prompt_tokens": 3800, "completion_tokens": 10},
                              {"provider": "ollama"}, 5.0, status=200)

    task = load_task(TASKS_DIR / "triage_5xx.json")
    run = run_task(_BigPromptOllama(), task, strategy="per_turn", upstream="groq",
                   max_tokens=512, local_provider="ollama", local_ctx=4096)  # 3800 > 4096-512
    assert run.ctx_risk


def test_registry_deterministic_large_output():
    w1, w2 = World(), World()
    a = call_tool(w1, "grafana__query_loki_logs", {"query": "service=api", "limit": 200})
    b = call_tool(w2, "grafana__query_loki_logs", {"query": "service=api", "limit": 200})
    assert a == b, "same args must produce identical output (replayable)"
    assert len(json.dumps(a)) > 10_000, "log output should be large enough to exercise offloading"


def test_registry_write_tools_mutate_world():
    w = World()
    call_tool(w, "grafana__create_incident", {"title": "api 5xx spike", "severity": "sev2"})
    call_tool(w, "slack__slack_post_message", {"channel": "#deploys", "text": "canary live"})
    assert any("5xx" in i["title"] for i in w.incidents)
    assert w.messages[0]["channel"] == "#deploys"
    assert w.tool_names_called() == ["grafana__create_incident", "slack__slack_post_message"]


def test_unknown_tool_is_recorded_not_raised():
    w = World()
    out = call_tool(w, "does__not_exist", {})
    assert "error" in out
    assert w.tool_names_called() == ["does__not_exist"]


def test_tool_schemas_are_valid_function_tools():
    for s in tool_schemas():
        assert s["type"] == "function"
        assert s["function"]["name"] in REGISTRY
        assert s["function"]["parameters"]["type"] == "object"


# ---- scorers ---------------------------------------------------------------

def test_prf_perfect_and_partial():
    assert _prf({"a", "b"}, {"a", "b"}, equiv=False) == (1.0, 1.0, 1.0)
    p, r, f1 = _prf({"a", "b"}, {"a"}, equiv=False)
    assert r == 0.5 and p == 1.0 and abs(f1 - 2 / 3) < 1e-9


def test_prf_equivalence_aware_github_twins():
    # The two GitHub servers' same-named tools share an equivalence group (§7.1),
    # so an equiv-aware match treats one as the other; strict does not.
    exp = {"github-official__list_pull_requests"}
    act = {"github-archived__list_pull_requests"}
    assert _prf(exp, act, equiv=False)[2] == 0.0
    assert _prf(exp, act, equiv=True)[2] == 1.0


def test_check_assertions():
    w = World()
    call_tool(w, "grafana__create_incident", {"title": "api 5xx spike"})
    assert _check({"kind": "tool_called", "name": "grafana__create_incident"}, w, "")
    assert _check({"kind": "incident_created", "title_contains": "5xx"}, w, "")
    assert _check({"kind": "answer_contains", "text": "root cause"}, w, "The root cause was X")
    assert not _check({"kind": "answer_contains", "text": "missing"}, w, "nope")


def test_answer_contains_formatting_variant_equivalence():
    """answer_contains accepts a listed FORMATTING variant of the gold text (same
    literal fact, different surface form) but still rejects an absent fact (STEP-17)."""
    from fluxbench.datasets import equivalences
    w = World()
    # gold "p95" is satisfied by the spelled-out variant, and vice versa.
    assert _check({"kind": "answer_contains", "text": "p95"}, w, "tail latency at the 95th percentile rose")
    assert _check({"kind": "answer_contains", "text": "INC-42"}, w, "see incident INC 42 for detail")
    # an unrelated value is still a miss — no semantic loosening.
    assert not _check({"kind": "answer_contains", "text": "p95"}, w, "median latency rose")
    # a target in no group reduces to the literal substring (just itself).
    assert equivalences.answer_equivalents("root cause") == ["root cause"]
    assert set(equivalences.answer_equivalents("p95")) == {"p95", "95th percentile"}


# ---- thought-signature passthrough + auditability (STEP-17) ----------------

class _RecordingClient:
    """A fake GatewayClient: emits one tool call carrying `extra_content` on turn
    1, then a final answer, and records a deep copy of the messages handed to it
    each turn (the loop mutates the list in place, so we snapshot it)."""

    def __init__(self, extra: dict | None):
        self._extra = extra
        self._n = 0
        self.turns: list[list[dict]] = []

    def chat(self, messages, tools, **_kw) -> ChatResult:
        self.turns.append(copy.deepcopy(messages))
        self._n += 1
        if self._n == 1:
            return ChatResult(
                content="", finish_reason="tool_calls",
                tool_calls=[ToolCall(id="call_1", name="get_commit",
                                     arguments={"sha": "x"}, extra_content=self._extra)],
                usage={"prompt_tokens": 10, "completion_tokens": 2}, headers={}, latency_ms=1.0)
        return ChatResult(content="the p95 is 4ms", tool_calls=[], finish_reason="stop",
                          usage={"prompt_tokens": 5, "completion_tokens": 1}, headers={}, latency_ms=1.0)


def _sig_task() -> Task:
    return Task(id="sig", intent="get the commit", user="get the commit", role="sre",
                max_turns=4, expected_tool_calls=["get_commit"],
                final_state=[{"kind": "answer_contains", "text": "p95"}])


def test_agent_echoes_extra_content_on_followup():
    # The agent must carry a provider signature (extra_content) verbatim onto the
    # assistant tool_call it replays on the next turn — what Gemini 3 requires.
    extra = {"google": {"thought_signature": "EqQBabc"}}
    client = _RecordingClient(extra)
    run_task(client, _sig_task(), strategy="full_catalog", upstream="mock")
    turn2 = client.turns[1]  # messages the agent sent on the follow-up turn
    assistant = [m for m in turn2 if m["role"] == "assistant"][-1]
    assert assistant["tool_calls"][0]["extra_content"] == extra, "signature not echoed verbatim"


def test_agent_omits_extra_content_when_absent():
    # A provider that sends no signature must not gain a spurious extra_content key.
    client = _RecordingClient(None)
    run_task(client, _sig_task(), strategy="full_catalog", upstream="mock")
    assistant = [m for m in client.turns[1] if m["role"] == "assistant"][-1]
    assert "extra_content" not in assistant["tool_calls"][0]


def test_result_row_carries_answer_and_per_assertion_results():
    # Auditability (synthetic data only): the row keeps the final answer and a
    # per-assertion pass/fail list, not just the failures.
    from fluxbench.results import result_row
    run = run_task(_RecordingClient(None), _sig_task(), strategy="full_catalog", upstream="mock")
    row = result_row(run, scenario="t", cfg_hash="h", seed=1, sha="s", ts="2027-01-01T00:00:00Z")
    assert row["final_answer"] == "the p95 is 4ms"
    assert row["assertion_results"] == [{"assertion": {"kind": "answer_contains", "text": "p95"},
                                         "passed": True}]


# ---- task files are well-formed -------------------------------------------

@pytest.mark.parametrize("path", sorted(TASKS_DIR.glob("*.json")), ids=lambda p: p.stem)
def test_task_files_wellformed(path):
    t = load_task(path)
    assert t.synthetic is True
    assert t.role in ROLE_KEYS
    # Scripted tool calls must reference real registry tools; the final step is text.
    steps = t.raw["mock_script"]["steps"]
    assert steps and "text" in steps[-1]
    for s in steps[:-1]:
        assert s["tool"] in REGISTRY, f"{path.stem}: unknown scripted tool {s.get('tool')}"
        json.loads(s["arguments"])  # arguments must be a valid JSON string
    for name in t.expected_tool_calls:
        assert name in REGISTRY


# ---- end to end (needs the live stack) -------------------------------------

def _gateway_up() -> bool:
    try:
        return httpx.get(f"{GATEWAY}/healthz", timeout=1.0).status_code == 200
    except (httpx.HTTPError, OSError):
        return False


@pytest.mark.skipif(not _gateway_up(),
                    reason="gateway not reachable (make up, seed, run-ret, run-mock, run-gw)")
@pytest.mark.parametrize("path", sorted(TASKS_DIR.glob("*.json")), ids=lambda p: p.stem)
def test_task_end_to_end_mock(path):
    task = load_task(path)
    key = ROLE_KEYS[task.role]
    with GatewayClient(GATEWAY, key) as client:
        run = run_task(client, task, strategy="per_task", upstream="mock")
    assert run.success, f"{task.id} failed: {run.assertion_failures or run.errors}"
    assert run.f1 == 1.0, f"{task.id} scripted calls should match expected exactly"
