# STEP 12: Transpiler OpenAI ↔ canonical ↔ Anthropic, /v1/messages
**Day 4 · 90 min · depends on: STEP-03 · VERIFY: V7, V8**

## a) Goal and why it matters
Correct tool-call semantics across wire formats, which is what makes failover correct (D2, D14). Interview angle: "What's hard about cross-provider failover?" → tool-call IDs, role alternation, where tool results live, streaming event shapes, and blocks with no equivalent.

## b) Files
`gateway-go/internal/transpile/openai/*` (tools added), `gateway-go/internal/transpile/anthropic/{request.go,stream.go,response.go}`, `gateway-go/internal/provider/anthropiccompat/client.go`, `gateway-go/internal/httpapi/messages_anthropic.go`, `internal/mock/anthropic.go` (tool_use), `testdata/golden/*`.

## c) CODING-AGENT PROMPT
```
Implement STEP 12 of FluxCascade. Read CLAUDE.md, docs/03-LLD.md §3.11, docs/05-API-SPEC.md (both endpoint subsets + errors), docs/06-DECISIONS.md D14. Open V7 and V8 and cite the exact sections you used next to each mapping. If a field's shape is unclear in the docs, stop and ask me; don't guess.

Requirements:
1. OpenAI transpiler: add tools, tool_choice, assistant tool_calls, tool-role messages, streaming tool-call deltas (assemble partial arguments into complete JSON before emitting a canonical tool_call event), usage.
2. Anthropic transpiler: system, text/tool_use/tool_result blocks, tools with input_schema, tool_choice, streaming events → canonical events (assemble partial JSON input), usage, error body.
3. Rules from §3.11: merge consecutive same-role messages when the target needs alternation; tool results in a user message for Anthropic and as tool-role messages for OpenAI; tool-call ID handling: keep the original if it meets the target's format (check V8 for the constraint), else map to fc_<n> with a per-request map and map back on the response; unsupported blocks (image, document, thinking) in client input → 400 unsupported_field; thinking blocks from an upstream response are dropped and counted (canonical Usage or an event attribute) for the failover tax.
4. anthropiccompat provider (for the mock :8082 now, Ollama in STEP-14): same error mapping as openaicompat (429 → ErrRateLimited + Retry-After, 5xx → ErrUpstream).
5. POST /v1/messages for Anthropic-format clients, reusing the same pipeline (toolsel → compiler → offload → deref → router) as /v1/chat/completions; errors in the client's format.
6. Extend the Anthropic mock to stream scripted tool_use.
7. Golden tests: for at least 8 conversations (plain, system, single tool call, parallel tool calls, tool error result, multi-turn with results, same-role merge, unicode), OpenAI → canonical → Anthropic → canonical → OpenAI round-trips to the same canonical value; streaming fixtures for both formats decode to the same canonical event sequence.

Acceptance criteria: tests green; an OpenAI-format client can be served by the Anthropic-format mock (force it via config) with correct tool calls back in OpenAI format.
```

## d) Verification
```bash
make test
# config: route OpenAI-format requests to the Anthropic mock (:8082); send a request whose script triggers a tool_use;
# confirm the client receives OpenAI-format tool_calls with valid JSON arguments
```

## e) Defend-it
- *Why assemble streamed tool arguments before emitting?* Partial JSON can't be validated or translated safely; the canonical event is always a complete call.
- *What do you lose on failover?* Provider-specific blocks (thinking), caching, and sometimes ID formats; counted as failover tax.
- *Why 400 instead of silently dropping unsupported input?* Silent drops produce wrong answers that look right.

## f) Commit and report
`feat(gateway): canonical transpiler for OpenAI and Anthropic formats` · Paste back: golden test list + the cross-format curl output.
