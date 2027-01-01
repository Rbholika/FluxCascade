#!/usr/bin/env python
"""Reproduce the select-full-vs-rag follow-up-turn failure against Gemini, and
reveal the raw OpenAI-format upstream response (STEP-17, commit 3a).

WHY: every select-full-vs-rag follow-up turn returned `503 gemini:rejected`. The
gateway did not capture the upstream body, and the hypothesis is that Gemini 3
requires a "thought signature" echoed on the assistant tool-call message in
multi-turn function calling (ai.google.dev/gemini-api/docs/thought-signatures:
"you must pass back thought signatures during function calling, otherwise you
will get a validation error (4xx status code)"). The OpenAI-compat page
(ai.google.dev/gemini-api/docs/openai) says Gemini 3 supports signatures over the
OpenAI-compat endpoint but does NOT name the OpenAI-format field. We do not invent
a field name (CLAUDE.md rule 2) — this script PRINTS the raw response so we can
see the actual field Gemini returns and how to echo it.

WHAT IT DOES: two direct requests to Gemini's OpenAI-compat endpoint:
  turn 1 — a user message + one function tool -> expect a tool call back;
  turn 2 — echo the assistant tool-call message verbatim + a tool result -> this
           is the turn that 503'd through the gateway.
It prints the full status + JSON body of both, so you can inspect whether a
signature field is present on turn 1 and whether turn 2 succeeds or 400s.

RUN IT YOURSELF (Claude never reads .env): set the key in your shell, then run
with the repo venv. Synthetic data only, free tier, $0 (D17).

    export GEMINI_API_KEY=...            # you provide this; the script reads env
    .venv/Scripts/python evals/scripts/gemini_multiturn_repro.py

    # Implicit-cache probe: send the SAME ~40k-token prompt twice, print raw usage.
    .venv/Scripts/python evals/scripts/gemini_multiturn_repro.py --cache-probe

Model + endpoint are read from evals/config/limits.yaml (the cited V2 values), so
they never drift from the run config.
"""
from __future__ import annotations

import json
import os
import sys
from pathlib import Path

import httpx
import yaml

CONFIG = Path(__file__).resolve().parents[1] / "config" / "limits.yaml"
MODEL = "gemini-3.5-flash-lite"  # the M2 scored model (limits.yaml role: m2_eval)


def endpoint() -> str:
    g = yaml.safe_load(CONFIG.read_text(encoding="utf-8"))["providers"]["gemini"]
    return g["base_url"].rstrip("/") + g["completions_path"]


TOOLS = [{
    "type": "function",
    "function": {
        "name": "get_commit",
        "description": "Return metadata for a git commit by sha.",
        "parameters": {
            "type": "object",
            "properties": {"sha": {"type": "string", "description": "commit sha"}},
            "required": ["sha"],
        },
    },
}]


def post(url: str, key: str, messages: list[dict]) -> httpx.Response:
    return httpx.post(
        url,
        headers={"Authorization": f"Bearer {key}", "Content-Type": "application/json"},
        json={"model": MODEL, "messages": messages, "tools": TOOLS, "stream": False},
        timeout=60.0,
    )


def show(label: str, resp: httpx.Response) -> dict:
    print(f"\n===== {label}: HTTP {resp.status_code} =====")
    try:
        body = resp.json()
        print(json.dumps(body, indent=2, ensure_ascii=False))
        return body
    except ValueError:
        print(resp.text)
        return {}


def _post_plain(url: str, key: str, messages: list[dict]) -> httpx.Response:
    """A plain chat call (no tools), temperature 0, for the cache probe."""
    return httpx.post(
        url,
        headers={"Authorization": f"Bearer {key}", "Content-Type": "application/json"},
        json={"model": MODEL, "messages": messages, "stream": False, "temperature": 0},
        timeout=120.0,
    )


def cache_probe(url: str, key: str) -> int:
    """Send the SAME ~40k-token prompt twice and print the raw usage objects, to see
    whether Gemini reports implicit prompt caching over its OpenAI-compat endpoint.

    We do NOT assume a field name (CLAUDE.md rule 2). The candidate fields to look for
    are the OpenAI-compat `usage.prompt_tokens_details.cached_tokens`
    (https://platform.openai.com/docs/api-reference/chat/object, `usage`) and Gemini's
    native `cached_content_token_count` (V2, https://ai.google.dev/gemini-api/docs/openai).
    This script only REVEALS the raw usage; it claims nothing about caching."""
    # ~40k-token stable prefix via chars/4: ~160k chars of synthetic filler. Implicit
    # caching (if any) keys on the repeated prefix, so the identical big system message
    # is sent both times; the user turn is tiny and identical.
    unit = "Synthetic reference line for an implicit-cache probe; contains no real data. "
    filler = (unit * (160_000 // len(unit) + 1))[:160_000]
    messages = [{"role": "system", "content": filler},
                {"role": "user", "content": "Reply with the single word OK."}]
    approx = sum(len(m["content"]) for m in messages) // 4
    print(f"cache probe: the SAME ~{approx}-token prompt, sent twice (temperature=0).")
    for i in (1, 2):
        r = _post_plain(url, key, messages)
        body = show(f"CACHE PROBE call {i}", r)
        usage = body.get("usage") or {}
        print(f"--- call {i} usage (raw):            {json.dumps(usage, ensure_ascii=False)}")
        print(f"--- call {i} prompt_tokens_details:  "
              f"{json.dumps(usage.get('prompt_tokens_details'), ensure_ascii=False)}")
    print(
        "\nHOW TO READ THIS:\n"
        "  * If call 2's usage shows a cached-tokens field > 0 (e.g.\n"
        "    prompt_tokens_details.cached_tokens, or a Gemini cached_content_token_count),\n"
        "    that is the implicit-cache signal. THEN map that exact field into the\n"
        "    gateway's usage as cached_input_tokens, citing it (provider/openaicompat\n"
        "    response usage parse) — and only then may we state Gemini implicit caching.\n"
        "  * If neither call reports a cached field (or it stays 0), Gemini is NOT\n"
        "    reporting implicit cache over the OpenAI-compat endpoint here — say exactly\n"
        "    that and claim no caching. The gateway does not emit cached_input_tokens\n"
        "    from any observed field yet, so it stays 0 until this probe shows one.")
    return 0


def main() -> int:
    key = os.getenv("GEMINI_API_KEY")
    if not key:
        print("Set GEMINI_API_KEY in your environment first (this script never reads .env).",
              file=sys.stderr)
        return 2
    url = endpoint()
    print(f"endpoint: {url}\nmodel:    {MODEL}")
    if "--cache-probe" in sys.argv:
        return cache_probe(url, key)

    # Turn 1: prompt the model to call the tool.
    messages = [
        {"role": "system", "content": "You are a git assistant. Use the tool to answer."},
        {"role": "user", "content": "What is the author of commit abc123? Call get_commit."},
    ]
    r1 = post(url, key, messages)
    body1 = show("TURN 1 (expect a tool call)", r1)
    if r1.status_code != 200:
        print("\nTurn 1 did not return 200 — inspect the body above.")
        return 0

    choice = (body1.get("choices") or [{}])[0]
    assistant_msg = choice.get("message") or {}
    tool_calls = assistant_msg.get("tool_calls") or []
    if not tool_calls:
        print("\nNo tool_calls on turn 1; nothing to echo. Inspect the body above.")
        return 0

    # INSPECT: does any signature-like field ride on the assistant message or its
    # tool_calls? Print the keys so we can see the exact OpenAI-format field name
    # (the docs do not name it). This is the discovery the fix depends on.
    print("\n--- assistant message keys:", sorted(assistant_msg.keys()))
    print("--- tool_calls[0] keys:    ", sorted(tool_calls[0].keys()))
    if "function" in tool_calls[0]:
        print("--- tool_calls[0].function keys:", sorted(tool_calls[0]["function"].keys()))

    # Turn 2: echo the assistant message VERBATIM (so any signature field it carried
    # is passed back exactly as received), then add the tool result. This is the turn
    # that 503'd through the gateway.
    tc = tool_calls[0]
    messages.append(assistant_msg)
    messages.append({
        "role": "tool",
        "tool_call_id": tc.get("id", ""),
        "content": json.dumps({"sha": "abc123", "author": "alice", "message": "fix bug"}),
    })
    r2 = post(url, key, messages)
    show("TURN 2 (echo assistant + tool result — the 503 turn)", r2)
    if r2.status_code == 200:
        print("\nTurn 2 SUCCEEDED when the assistant message is echoed verbatim.\n"
              "=> The fix is to pass the assistant tool-call message through the\n"
              "   gateway transpiler unchanged (carry whatever field turn 1 returned).")
    else:
        print("\nTurn 2 FAILED — read the error message above for the exact field the\n"
              "upstream says is missing, then carry that field (opaque, provider-scoped)\n"
              "through canonical -> openaicompat on the assistant tool-call message.")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
