"""The reference agent loop and deterministic scoring (STEP-15, D19/D20).

Flow per task: optionally open a task (per_task/core_plus_search freezes the tool
set), then loop model -> tool calls -> mock MCP tools -> model until a final text
answer or max_turns. The gateway is history-stateless (D24), so we resend the whole
history each turn; the mock advances its script by counting tool results in it.

Scoring is deterministic ground truth, never an LLM judge (D20):
  * tool-selection F1 (M2): the set of tool names the model called vs the task's
    expected calls, strict and equivalence-aware (the GitHub twins, §7.1);
  * completion: every final-state assertion holds against the mutated world.
"""
from __future__ import annotations

import json
from dataclasses import dataclass, field
from pathlib import Path

from ..datasets import equivalences
from ..tools import World, call_tool, world_sql_has_rows
from .catalog_tools import full_candidate_tools
from .client import ChatResult, GatewayClient

# API key per role (D25: role lives in server config, keyed by the bearer token).
# The gateway must be started with the matching FLUX_API_KEYS (see run_task docs).
ROLE_KEYS = {
    "developer": "sk-developer", "sre": "sk-sre", "admin": "sk-admin",
    "analyst": "sk-analyst", "all": "sk-all",
}

SYSTEM_PROMPT = (
    "You are an on-call engineering assistant. Use the available tools to "
    "investigate and act, then give a short final answer. Call tools only when needed."
)


@dataclass
class Task:
    id: str
    intent: str
    user: str
    role: str
    max_turns: int
    expected_tool_calls: list[str]
    final_state: list[dict]
    synthetic: bool = True
    raw: dict = field(default_factory=dict)


def load_task(path: str | Path) -> Task:
    d = json.loads(Path(path).read_text(encoding="utf-8"))
    return Task(
        id=d["id"], intent=d.get("intent", d.get("user", "")), user=d.get("user", d.get("intent", "")),
        role=d.get("role", "sre"), max_turns=int(d.get("max_turns", 6)),
        expected_tool_calls=list(d.get("expected_tool_calls", [])),
        final_state=list(d.get("final_state", [])),
        synthetic=bool(d.get("synthetic", True)), raw=d,
    )


@dataclass
class TaskRun:
    task_id: str
    strategy: str
    upstream: str
    turns: int
    success: bool
    assertion_failures: list[str]
    precision: float
    recall: float
    f1: float
    f1_equiv: float
    input_tokens: int
    output_tokens: int
    cached_input_tokens: int
    tools_sent: int
    prefix_changes: int
    offloaded_bytes: int
    deref_hops: int
    failover_happened: bool
    failover_to: str | None
    latency_ms_per_turn: list[float]
    errors: list[str]
    tool_calls_made: list[str]
    rate_limited: bool = False  # a 429 survived the retry: excluded from M2/M6, not a failure
    ctx_risk: bool = False      # an Ollama turn's prompt left no room for max_tokens: excluded
    truncated_output: bool = False  # a turn hit finish_reason=length (hit max_tokens): excluded
    answer: str = ""            # the model's final answer text (auditability; synthetic only)
    assertion_results: list[dict] = field(default_factory=list)  # per-assertion pass/fail
    # Per-turn instrumentation, aligned 1:1 with latency_ms_per_turn, so a per-turn
    # latency can be read against the ONE turn's work that produced it (STEP-21). The
    # row-level output_tokens is a task SUM and cannot be attributed to a turn; these
    # can. upstream_calls is how many upstream attempts the gateway made that turn
    # (1 happy path; >1 = a failover/retry chain), from X-Flux-Attempts.
    output_tokens_per_turn: list[int] = field(default_factory=list)
    deref_hops_per_turn: list[int] = field(default_factory=list)
    upstream_calls_per_turn: list[int] = field(default_factory=list)
    # The tool calls the model made each turn, WITH arguments, in call order (STEP-21).
    # tool_calls_made keeps only names; this captures the args too, so a failed
    # side-effect assertion (e.g. a slack post to the wrong channel) is auditable from
    # the row. Synthetic data only — never run against real user content.
    tool_calls_per_turn: list[list[dict]] = field(default_factory=list)
    temperature: float | None = None  # sampling temperature sent upstream (real runs pin 0)


# ---- scoring ---------------------------------------------------------------

def _prf(expected: set[str], actual: set[str], equiv: bool) -> tuple[float, float, float]:
    if equiv:
        expected = {equivalences.canonical(x) for x in expected}
        actual = {equivalences.canonical(x) for x in actual}
    tp = len(expected & actual)
    prec = tp / len(actual) if actual else (1.0 if not expected else 0.0)
    rec = tp / len(expected) if expected else 1.0
    f1 = (2 * prec * rec / (prec + rec)) if (prec + rec) else 0.0
    return prec, rec, f1


def _check(assertion: dict, world: World, answer: str) -> bool:
    kind = assertion.get("kind")
    if kind == "tool_called":
        return assertion["name"] in world.tool_names_called()
    if kind == "incident_created":
        sub = assertion.get("title_contains", "").lower()
        return any(sub in i["title"].lower() for i in world.incidents)
    if kind == "message_posted":
        ch, txt = assertion.get("channel", ""), assertion.get("text_contains", "").lower()
        return any(ch in m["channel"] and txt in m["text"].lower() for m in world.messages)
    if kind == "answer_contains":
        # Literal substring, OR a listed FORMATTING variant of it (e.g. "p95" /
        # "95th percentile"). Formatting-only, never a paraphrase/LLM judge (D20).
        ans = answer.lower()
        return any(v in ans for v in equivalences.answer_equivalents(assertion.get("text", "")))
    if kind == "entity_exists":
        # memory KG: an entity with this exact name was created.
        return any(e.get("name") == assertion.get("name") for e in world.entities)
    if kind == "observation_contains":
        # memory KG: an entity has an observation containing this text (case-insensitive).
        nm, txt = assertion.get("entity"), assertion.get("text", "").lower()
        return any(e.get("name") == nm and any(txt in o.lower() for o in e.get("observations", []))
                   for e in world.entities)
    if kind == "sql_row_exists":
        # sqlite/postgres: the given SELECT returns ≥1 row against the task's World DB.
        return world_sql_has_rows(world, assertion.get("query", ""), assertion.get("db", "sqlite"))
    return False


def _tool_call_wire(tc) -> dict:
    """The OpenAI tool_call dict to replay upstream. Echoes `extra_content` verbatim
    when the provider sent one (opaque signature passthrough, STEP-17); omits it
    otherwise so a provider that sends none sees no spurious field."""
    w = {"id": tc.id, "type": "function",
         "function": {"name": tc.name, "arguments": json.dumps(tc.arguments)}}
    if getattr(tc, "extra_content", None) is not None:
        w["extra_content"] = tc.extra_content
    return w


# ---- the loop --------------------------------------------------------------

def run_task(client: GatewayClient, task: Task, *, strategy: str, upstream: str,
             seed: int = 42, max_tokens: int = 0, est_turn_tokens: int = 0,
             local_provider: str = "", local_ctx: int = 0,
             temperature: float | None = None) -> TaskRun:
    world = World()
    session_id = f"s-{task.id}-{strategy}-{seed}"
    task_id = ""
    if strategy in ("per_task", "core_plus_search"):
        resp = client.open_task(task.intent, strategy, session_id)
        session_id, task_id = resp["session_id"], resp["task_id"]

    # First user turn. In mock mode a benign marker tells the mock which task
    # script to replay; it is the only thing that reaches the mock through the
    # gateway (no client headers are forwarded). Real upstreams never see it.
    user_text = task.user
    if upstream == "mock":
        user_text = f"{user_text} [fluxbench:{task.id}]"
    messages: list[dict] = [
        {"role": "system", "content": SYSTEM_PROMPT},
        {"role": "user", "content": user_text},
    ]
    # A naive agent offers its whole catalog; the gateway decides what to send
    # upstream per strategy (full_catalog passes this through, per_task shrinks it).
    tools = list(full_candidate_tools())

    latencies: list[float] = []
    out_per_turn: list[int] = []      # completion tokens for THIS turn (not the task sum)
    deref_per_turn: list[int] = []    # deref hops the gateway did for THIS turn
    ucalls_per_turn: list[int] = []   # upstream attempts the gateway made for THIS turn
    calls_per_turn: list[list[dict]] = []  # {name, arguments} the model called THIS turn
    in_tok = out_tok = cached_tok = 0
    tools_sent = offloaded = deref = 0
    prefix_changes = 0
    last_prefix = ""
    failover_happened = False
    failover_to: str | None = None
    errors: list[str] = []
    rate_limited = False
    ctx_risk = False
    truncated_output = False
    answer = ""

    for _ in range(task.max_turns):
        # History-aware per-turn pacing estimate: tool schemas (est_turn_tokens, from
        # the runner) + the live grown history. Recomputed each turn so a long-history
        # turn reserves more TPM than turn 1 (the static figure did not grow).
        est_live = _est_upstream_turn_tokens(messages, est_turn_tokens)
        res: ChatResult = client.chat(messages, tools, strategy=strategy,
                                       session_id=session_id, task_id=task_id,
                                       max_tokens=max_tokens, est_tokens=est_live,
                                       temperature=temperature)
        latencies.append(res.latency_ms)
        h = res.headers
        # Per-turn instrumentation, recorded for EVERY turn (including an error turn)
        # so these arrays stay aligned 1:1 with latencies. On an error turn usage is
        # empty (0 tokens) but the gateway still reports its attempts/deref headers.
        out_per_turn.append(int(res.usage.get("completion_tokens", 0) or 0))
        deref_per_turn.append(_int(h.get("deref_hops")))
        ucalls_per_turn.append(_attempt_count(h.get("attempts")))
        calls_per_turn.append([{"name": tc.name, "arguments": tc.arguments} for tc in res.tool_calls])
        # Runtime Ollama context guard: if the backup served this turn and the
        # prompt alone left no room for the completion (prompt > ctx - max_tokens),
        # the turn is at risk of silent truncation — flag it, excluded from scoring.
        if local_provider and local_ctx and h.get("provider") == local_provider:
            ptok = int(res.usage.get("prompt_tokens", 0) or 0)
            if ptok > local_ctx - max_tokens:
                ctx_risk = True
        if res.status == 429:
            # A 429 that outlived the client's Retry-After retry is a budget
            # outcome, not a wrong answer: record it and exclude the run from
            # M2/M6 downstream (never count it as a task failure).
            rate_limited = True
            errors.append("rate_limited: 429 after retry")
            break
        if res.status != 200:
            errors.append(f"turn status {res.status}: {res.error}")
            break
        if res.finish_reason == "error":  # 200 but empty/partial body (mid-stream cut, D11)
            errors.append(res.error or "upstream error after first byte")
            break
        if res.finish_reason == "length":  # hit max_tokens (e.g. gpt-oss reasoning): truncated
            truncated_output = True
            errors.append("truncated_output: finish_reason=length (hit max_tokens)")
            break
        in_tok += int(res.usage.get("prompt_tokens", 0) or 0)
        out_tok += int(res.usage.get("completion_tokens", 0) or 0)
        cached_tok += int(res.usage.get("cached_input_tokens", 0) or 0)
        tools_sent = max(tools_sent, _int(h.get("tools_sent")))
        offloaded += _int(h.get("offloaded_bytes"))
        deref += _int(h.get("deref_hops"))
        if _int(h.get("failover")) > 0:
            failover_happened = True
            failover_to = h.get("provider") or failover_to
        ph = h.get("prefix_hash", "")
        if ph and last_prefix and ph != last_prefix:
            prefix_changes += 1
        if ph:
            last_prefix = ph

        if res.finish_reason == "tool_calls" and res.tool_calls:
            # Record the assistant message, then each tool result, then loop. Any
            # provider signature (extra_content) is echoed back VERBATIM on the
            # tool_call — Gemini 3 requires it on the follow-up turn (STEP-17); we
            # never parse it.
            messages.append({
                "role": "assistant", "content": res.content or None,
                "tool_calls": [_tool_call_wire(tc) for tc in res.tool_calls],
            })
            for tc in res.tool_calls:
                result = call_tool(world, tc.name, tc.arguments)
                messages.append({"role": "tool", "tool_call_id": tc.id,
                                 "content": json.dumps(result)})
            continue

        answer = res.content
        break

    # Score. Evaluate each final-state assertion once and keep a per-assertion
    # pass/fail list for auditability (STEP-17, synthetic data only), alongside the
    # failures-only list the scoring has always used.
    expected = set(task.expected_tool_calls)
    actual = set(world.tool_names_called())
    prec, rec, f1 = _prf(expected, actual, equiv=False)
    _, _, f1e = _prf(expected, actual, equiv=True)
    checks = [(a, _check(a, world, answer)) for a in task.final_state]
    failures = [json.dumps(a) for a, ok in checks if not ok]
    assertion_results = [{"assertion": a, "passed": ok} for a, ok in checks]

    return TaskRun(
        task_id=task.id, strategy=strategy, upstream=upstream,
        turns=len(latencies), success=not failures and not errors,
        assertion_failures=failures, precision=prec, recall=rec, f1=f1, f1_equiv=f1e,
        input_tokens=in_tok, output_tokens=out_tok, cached_input_tokens=cached_tok,
        tools_sent=tools_sent, prefix_changes=prefix_changes, offloaded_bytes=offloaded,
        deref_hops=deref, failover_happened=failover_happened, failover_to=failover_to,
        latency_ms_per_turn=latencies, errors=errors,
        tool_calls_made=world.tool_names_called(), rate_limited=rate_limited,
        ctx_risk=ctx_risk, truncated_output=truncated_output,
        answer=answer, assertion_results=assertion_results,
        output_tokens_per_turn=out_per_turn, deref_hops_per_turn=deref_per_turn,
        upstream_calls_per_turn=ucalls_per_turn, tool_calls_per_turn=calls_per_turn,
        temperature=temperature,
    )


def _int(s: str | None) -> int:
    try:
        return int(s) if s else 0
    except (TypeError, ValueError):
        return 0


def _est_upstream_turn_tokens(messages: list[dict], tools_tok: int) -> int:
    """History-aware upstream prompt estimate for the CURRENT turn: the strategy's
    tool-schema tokens (what the gateway forwards, passed in) plus the live grown
    conversation so far (chars/4). Same decomposition as budget.est_task_turn_tokens
    (tool schemas + accumulated history), but measured from the REAL messages, so it
    rises every turn — the static turn-1 figure under-estimates multi-turn history and
    can let the pacer under-reserve on a tight-TPM provider (RESULTS-ANALYSIS follow-up).
    (Lives here, not in budget, because budget imports this module — avoiding a cycle.)"""
    hist = sum((len(json.dumps(m, separators=(",", ":"))) + 3) // 4 for m in messages)
    return tools_tok + hist


def _attempt_count(s: str | None) -> int:
    """Upstream attempts the gateway made for one client turn, from X-Flux-Attempts
    (comma-separated `provider:outcome`, e.g. "groq:429,ollama:ok"). 1 on the happy
    path; >1 means a failover/retry chain folded into that single client turn."""
    if not s:
        return 0
    return len([p for p in s.split(",") if p.strip()])
