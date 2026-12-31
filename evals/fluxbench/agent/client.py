"""HTTP client for the gateway's OpenAI-compatible surface (docs/05 §5.1).

The agent uses the NON-streaming response: it is enough for a tool loop and it
lets the gateway return every X-Flux-* header (including deref hops, which the
streaming path can only emit as an SSE comment). The gateway still streams from
the upstream internally; buffering is the gateway's job, not ours.
"""
from __future__ import annotations

import contextlib
import json
import time
from dataclasses import dataclass, field
from typing import Self

import httpx


class Pacer:
    """Minimum spacing between real-provider requests, to respect RPM (STEP-17).
    Shared across a scenario's clients so the whole run stays under the limit;
    rpm<=0 disables pacing (mock runs)."""

    def __init__(self, rpm: int):
        self.interval = (60.0 / rpm) if rpm and rpm > 0 else 0.0
        self._last = 0.0

    def wait(self) -> None:
        if self.interval <= 0:
            return
        gap = self.interval - (time.monotonic() - self._last)
        if gap > 0:
            time.sleep(gap)
        self._last = time.monotonic()

# X-Flux-* response headers (gateway telemetry/headers.go). Kept here as the
# agent's contract with the gateway so a rename shows up as a test failure.
FLUX_HEADERS = {
    "provider": "X-Flux-Provider",
    "failover": "X-Flux-Failover",
    "attempts": "X-Flux-Attempts",
    "strategy": "X-Flux-Strategy",
    "tools_sent": "X-Flux-Tools-Sent",
    "prefix_hash": "X-Flux-Prefix-Hash",
    "offloaded_bytes": "X-Flux-Offloaded-Bytes",
    "deref_hops": "X-Flux-Deref-Hops",
    "session_id": "X-Flux-Session-Id",
    "trace_id": "X-Flux-Trace-Id",
}


@dataclass
class ToolCall:
    id: str
    name: str
    arguments: dict


@dataclass
class ChatResult:
    content: str
    tool_calls: list[ToolCall]
    finish_reason: str
    usage: dict  # {prompt_tokens, completion_tokens, total_tokens}
    headers: dict  # the X-Flux-* values, as strings
    latency_ms: float
    status: int = 200
    error: str = ""


@dataclass
class GatewayClient:
    base_url: str
    api_key: str
    timeout: float = 60.0
    pacer: Pacer | None = None       # RPM pacing for real providers (None = no pacing)
    _client: httpx.Client = field(default=None, repr=False)

    def __enter__(self) -> Self:
        self._client = httpx.Client(timeout=self.timeout)
        return self

    def __exit__(self, *exc) -> None:
        if self._client:
            self._client.close()

    def _auth(self) -> dict:
        return {"Authorization": f"Bearer {self.api_key}"}

    def open_task(self, intent: str, strategy: str, session_id: str) -> dict:
        """POST /v1/tasks: freeze a tool set for a task (per_task / core_plus_search),
        returning session_id + task_id to send on every later turn (D1)."""
        headers = {**self._auth(), "X-Flux-Strategy": strategy, "X-Flux-Session-Id": session_id}
        if self.pacer:
            self.pacer.wait()
        r = self._client.post(f"{self.base_url}/v1/tasks",
                              json={"session_id": session_id, "intent": intent, "strategy": strategy},
                              headers=headers)
        r.raise_for_status()
        return r.json()

    def chat(self, messages: list[dict], tools: list[dict], *, strategy: str,
             session_id: str, task_id: str = "") -> ChatResult:
        headers = {**self._auth(), "X-Flux-Strategy": strategy, "X-Flux-Session-Id": session_id}
        if task_id:
            headers["X-Flux-Task-Id"] = task_id
        body = {"model": "flux", "stream": False, "messages": messages, "tools": tools}
        t0 = time.perf_counter()
        if self.pacer:
            self.pacer.wait()
        r = self._client.post(f"{self.base_url}/v1/chat/completions", json=body, headers=headers)
        # Honor Retry-After once if the gateway returns 429 (all providers limited);
        # proactive RPM pacing should make this rare.
        if r.status_code == 429:
            ra = r.headers.get("Retry-After")
            with contextlib.suppress(TypeError, ValueError):
                time.sleep(min(60.0, float(ra)))
            r = self._client.post(f"{self.base_url}/v1/chat/completions", json=body, headers=headers)
        latency = (time.perf_counter() - t0) * 1000.0
        flux = {k: r.headers.get(h, "") for k, h in FLUX_HEADERS.items()}
        if r.status_code != 200:
            return ChatResult("", [], "error", {}, flux, latency, status=r.status_code,
                              error=r.text[:500])
        # A mid-stream cut (D11: no failover after the first byte) ends a
        # non-streaming response with a 200 and an empty/partial body. Treat an
        # unparseable body as a failed turn, not a crash — that is the correct
        # outcome for the chaos-midstream scenario (the task does not complete).
        try:
            data = r.json()
            choice = data["choices"][0]
        except (json.JSONDecodeError, KeyError, IndexError):
            return ChatResult("", [], "error", {}, flux, latency, status=200,
                              error="empty or malformed body (mid-stream cut?)")
        msg = choice.get("message", {})
        msg = choice.get("message", {})
        calls = []
        for tc in msg.get("tool_calls") or []:
            fn = tc.get("function", {})
            raw = fn.get("arguments") or "{}"
            try:
                parsed = json.loads(raw) if isinstance(raw, str) else raw
            except json.JSONDecodeError:
                parsed = {}
            calls.append(ToolCall(id=tc.get("id", ""), name=fn.get("name", ""), arguments=parsed))
        return ChatResult(
            content=msg.get("content") or "",
            tool_calls=calls,
            finish_reason=choice.get("finish_reason", ""),
            usage=data.get("usage") or {},
            headers=flux,
            latency_ms=latency,
        )
