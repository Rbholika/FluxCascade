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
from collections import deque
from dataclasses import dataclass, field
from typing import Self

import httpx


class Pacer:
    """RPM- and TPM-aware spacing between real-provider requests (STEP-17).

    Two constraints, whichever is tighter for a given request:
      * RPM: a minimum 60/rpm seconds between requests;
      * TPM: a rolling 60-second token window — before a request of ~est_tokens,
        wait until the tokens used in the last 60 s plus est_tokens fit under tpm.
    For a small TPM (Groq 8000) the token window, not the request count, is the
    real throttle. Shared across a scenario's clients; rpm<=0 and tpm<=0 disable
    pacing (mock runs)."""

    def __init__(self, rpm: int, tpm: int = 0):
        self.interval = (60.0 / rpm) if rpm and rpm > 0 else 0.0
        self.tpm = tpm if tpm and tpm > 0 else 0
        self._last = 0.0
        self._window: deque[tuple[float, int]] = deque()  # (ts, tokens) in last 60 s

    def _trim(self, now: float) -> int:
        while self._window and now - self._window[0][0] > 60.0:
            self._window.popleft()
        return sum(t for _, t in self._window)

    def wait(self, est_tokens: int = 0) -> None:
        if self.interval > 0:  # RPM floor
            gap = self.interval - (time.monotonic() - self._last)
            if gap > 0:
                time.sleep(gap)
        if self.tpm and est_tokens > 0:  # TPM rolling window
            while True:
                now = time.monotonic()
                used = self._trim(now)
                if not self._window or used + est_tokens <= self.tpm:
                    break
                # sleep until the oldest token entry ages out of the 60 s window
                time.sleep(max(0.05, 60.0 - (now - self._window[0][0])))
            self._window.append((time.monotonic(), est_tokens))
        self._last = time.monotonic()

    def correct_last(self, actual_tokens: int) -> None:
        """Replace the just-enqueued estimate with the actual tokens the provider
        billed (usage.prompt_tokens + completion_tokens). Keeps the rolling window
        honest: the pre-request figure is only an estimate of the UPSTREAM prompt."""
        if self.tpm and self._window and actual_tokens > 0:
            ts, _ = self._window[-1]
            self._window[-1] = (ts, actual_tokens)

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
    # Opaque, provider-scoped passthrough carried verbatim from the gateway response
    # (the OpenAI `extra_content`, e.g. Gemini 3's
    # {"google":{"thought_signature":"..."}}). The agent NEVER parses it; it echoes
    # it unchanged on the assistant tool-call message of the next turn, which Gemini
    # requires in multi-turn function calling (STEP-17). None when absent.
    extra_content: dict | None = None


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
            self.pacer.wait(64)  # the /v1/tasks call is tiny
        r = self._client.post(f"{self.base_url}/v1/tasks",
                              json={"session_id": session_id, "intent": intent, "strategy": strategy},
                              headers=headers)
        r.raise_for_status()
        return r.json()

    def chat(self, messages: list[dict], tools: list[dict], *, strategy: str,
             session_id: str, task_id: str = "", max_tokens: int = 0,
             est_tokens: int = 0, temperature: float | None = None) -> ChatResult:
        headers = {**self._auth(), "X-Flux-Strategy": strategy, "X-Flux-Session-Id": session_id}
        if task_id:
            headers["X-Flux-Task-Id"] = task_id
        body: dict = {"model": "flux", "stream": False, "messages": messages, "tools": tools}
        if max_tokens > 0:
            body["max_tokens"] = max_tokens
        # Sampling temperature. Real runs pin it to 0 for determinism; the gateway
        # passes it through to both wires unchanged (VERIFY V7 OpenAI / V8 Anthropic).
        # None = omit, so mock runs are unchanged. 0.0 is a real value, so test `is
        # not None` rather than truthiness.
        if temperature is not None:
            body["temperature"] = temperature
        if self.pacer:
            # Pace on what the gateway sends UPSTREAM, not the client body (which
            # always carries the full candidate catalog). The caller passes a
            # strategy-aware per-turn estimate; a fallback keeps mock paths working.
            est = est_tokens if est_tokens > 0 else (len(json.dumps(body, separators=(",", ":"))) + 3) // 4
            self.pacer.wait(est + max_tokens)
        t0 = time.perf_counter()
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
        calls = []
        for tc in msg.get("tool_calls") or []:
            fn = tc.get("function", {})
            raw = fn.get("arguments") or "{}"
            try:
                parsed = json.loads(raw) if isinstance(raw, str) else raw
            except json.JSONDecodeError:
                parsed = {}
            calls.append(ToolCall(id=tc.get("id", ""), name=fn.get("name", ""), arguments=parsed,
                                  extra_content=tc.get("extra_content")))
        usage = data.get("usage") or {}
        if self.pacer:  # correct the window with actual billed tokens (output incl.)
            actual = int(usage.get("prompt_tokens", 0) or 0) + int(usage.get("completion_tokens", 0) or 0)
            self.pacer.correct_last(actual)
        return ChatResult(
            content=msg.get("content") or "",
            tool_calls=calls,
            finish_reason=choice.get("finish_reason", ""),
            usage=usage,
            headers=flux,
            latency_ms=latency,
        )
