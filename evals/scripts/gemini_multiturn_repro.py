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


def main() -> int:
    key = os.getenv("GEMINI_API_KEY")
    if not key:
        print("Set GEMINI_API_KEY in your environment first (this script never reads .env).",
              file=sys.stderr)
        return 2
    url = endpoint()
    print(f"endpoint: {url}\nmodel:    {MODEL}")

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
