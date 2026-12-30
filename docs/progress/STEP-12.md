# STEP 12: Transpiler OpenAI ↔ canonical ↔ Anthropic, /v1/messages

## Built
- **OpenAI transpiler (completed tool calls)** — `EncodeRequest`/`DecodeRequest` now carry `tool_choice` (none/auto/required↔canonical Any/tool), assistant `tool_calls`, tool-role messages, and `tools`. **Streaming assembly**: `DecodeStream` buffers `delta.tool_calls` fragments by `index` (id/name first, `arguments` in pieces) and emits a complete canonical `tool_call` only at `finish_reason` / `[DONE]` — parallel calls kept in first-seen order; a no-arg call becomes `{}`. Unsupported client content blocks (image, audio, …) are refused → 400 `unsupported_field` (§3.11: a silent drop is a wrong answer that looks right).
- **Anthropic transpiler (new)** — `transpile/anthropic/{wire,request,stream,response}.go`:
  - `EncodeRequest`: system, tools (`input_schema`), `tool_choice` (`auto`/`any`/`none`/`tool`), text/`tool_use` blocks; tool results ride in a **user** message; consecutive same-role canonical messages **merge** for alternation; `max_tokens` floor applied (Anthropic requires it). **ID remap**: ids are kept when they match V8's `^[a-zA-Z0-9_-]+$` (OpenAI `call_…` does), else mapped to `fc_<n>` via a per-request map shared by a `tool_use` and its `tool_result`.
  - `DecodeStream`: SSE `data:` objects keyed by `type`; `input_json_delta.partial_json` is assembled and emitted as one `tool_call` at `content_block_stop`; `thinking`/`redacted_thinking` blocks are **dropped and counted** (`Usage.ThinkingDropped`, the failover tax); `message_delta` → usage, `message_stop` → done, `error` event → canonical error.
  - `StreamEncoder` + `EncodeMessage`: render a canonical stream back to a client as the Anthropic SSE sequence (`message_start` → per-block start/delta/stop → `message_delta` → `message_stop`) or one non-streaming Message (`stop_reason` `tool_use` when it ended on a call).
- **anthropiccompat provider** — speaks Messages to any base URL (mock :8082 now, Ollama STEP-14); same error mapping as openaicompat (429 → RateLimited+Retry-After, 5xx → ErrUpstream, `anthropic-version` header per V8).
- **/v1/messages** — Anthropic-format endpoint reusing the one pipeline. Extracted `httpapi/pipeline.go` (`prepare` = identity → selection → offload → compile; `setFluxHeaders`; `searchFuncFor`) so both endpoints share it; only decode/encode/error body differ.
- **mock** — the Anthropic mock streams scripted `tool_use` (and non-streaming), terminating the loop once a `tool_result` for its own `tool_use_id` returns.
- **canonical** — added `ToolChoice` (+`ToolChoiceMode`) and `Usage.ThinkingDropped`.

## VERIFY (fields cited, not invented)
- V7 OpenAI (https://platform.openai.com/docs/api-reference/chat): `tool_calls[].{id,type,function.{name,arguments(JSON string)}}`; tool message `role:"tool"` + `tool_call_id`; `tools[].function.{name,description,parameters}`; `tool_choice` none/auto/required/{type:function,function:{name}}; chunk `delta.tool_calls[].index` with id/name first and `arguments` fragmented; `finish_reason:"tool_calls"`; usage in final empty-choices chunk; `[DONE]`.
- V8 Anthropic (https://docs.claude.com/en/api/messages, …/streaming, …/errors): content blocks `text` / `tool_use{id,name,input}` / `tool_result{tool_use_id,content,is_error}` (tool_result in a user message); `tools[].{name,description,input_schema}`; `tool_choice{type:auto|any|tool|none}`; id pattern `^[a-zA-Z0-9_-]+$`; stream events message_start / content_block_start / content_block_delta(`text_delta`,`input_json_delta.partial_json`) / content_block_stop / message_delta(`stop_reason`,`usage`) / message_stop / ping / error; error body `{type:"error",error:{type,message}}`.

## Verification
```
make test → all Go packages ok + pytest 28 passed (10 DB tests skip, Postgres down)
Golden round-trips (OpenAI→canonical→Anthropic→canonical→OpenAI, C1==C3), 8 conversations:
  plain · system · single tool call · parallel tool calls · tool error result ·
  multi-turn with results · unicode · text+tool call together
Streaming fixtures: an Anthropic SSE and an OpenAI SSE of the same response
  decode to the SAME canonical event sequence (text + assembled tool call + usage + done).
Directional: consecutive same-role messages merge for Anthropic; thinking blocks dropped+counted;
  unsupported client block → error.
Cross-format acceptance (TestCrossFormat_OpenAIClientServedByAnthropicMock): an OpenAI client,
  served by the Anthropic mock, gets finish_reason "tool_calls" and get_weather({"city":"SF"})
  back in OpenAI format with valid JSON arguments.
Non-streamed OpenAI tool-call fidelity + /v1/messages (non-stream text, streamed tool_use) tested.
```

## Defend-it
- *Why assemble streamed tool arguments before emitting?* Partial JSON can't be validated or translated; the canonical `tool_call` is always a complete, parseable call.
- *What do you lose on failover?* Provider-specific blocks (thinking), caching, sometimes id formats — counted as the failover tax (`Usage.ThinkingDropped`).
- *Why 400 on an unsupported block, not drop it?* A silent drop yields a confidently wrong answer.
- *Why does one pipeline serve both endpoints?* Failover correctness: the request is canonical, so any provider can serve any client format.

## Numbers produced
None. Token/latency effects of cross-format failover (incl. thinking-tax) are M-series bench outputs (STEP-16/17).
