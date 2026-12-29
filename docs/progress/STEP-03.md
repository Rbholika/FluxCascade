# STEP 03: Canonical model, Provider interface, mock upstreams

## Built
- `internal/canonical`: provider-neutral types (Role, PartType, Part, ToolCall, ToolResult, Message, Tool, Request, Event, Usage, WireFormat) per LLD §3.2; `Request.Clone()` deep-copies (for per-attempt rewrites during failover); `Message.Text()` helper. No internal imports. Note: `Request` deliberately has no model field — model aliasing is a routing concern (D24).
- `internal/provider`: `Provider` + `EventStream` interfaces; `ErrRateLimited`/`ErrUpstream` sentinels; typed `RateLimitError{RetryAfter}` that unwraps to `ErrRateLimited`.
- `internal/transpile/openai` (text only; tools in STEP-12): `EncodeRequest`/`DecodeRequest` (system folds into `Request.System`; model dropped), `DecodeStream` (OpenAI SSE → canonical events; `[DONE]` → done, usal-chunk → usage), `EncodeEvent` (canonical → OpenAI client SSE). Shared wire structs in `wire.go`.
- `internal/provider/openaicompat`: a `Provider` that POSTs OpenAI format with streaming; maps 429→`RateLimitError` (Retry-After), 5xx/conn→`ErrUpstream`, 4xx→a plain error (NOT a failover case); ctx cancellation closes the body. Reused for mock :8081 now and Groq in STEP-14.
- `internal/mock` + `cmd/mockupstream`: deterministic OpenAI (:8081) and Anthropic (:8082) mocks, streaming + non-streaming, with seeded chaos knobs (ttft_ms, inter_token_ms, tokens, p429, retry_after_s, p_midstream_cut, seed, script) via `X-Mock-Profile` or `FLUX_MOCK_*`. Input tokens = ceil(len(body)/4), labeled "mock tokens, not a real tokenizer".
- Makefile `run-mock`.

## VERIFY checked (URLs cited in code)
- **V7 OpenAI** (`platform.openai.com/docs/api-reference/chat`): request `model`/`messages[{role,content}]`/`stream`/`max_tokens`(+`stream_options.include_usage`); stream chunk `object:"chat.completion.chunk"`, `choices[].delta.content`, terminator `data: [DONE]`, final usage chunk has empty `choices`; `usage{prompt_tokens,completion_tokens,total_tokens}`; error `{"error":{message,type,param,code}}`, 429 + `Retry-After`.
- **V8 Anthropic** (`docs.claude.com/en/api/messages` + streaming): events `message_start`/`content_block_start`/`content_block_delta{delta:{type:text_delta,text}}`/`content_block_stop`/`message_delta{usage}`/`message_stop` (+`ping`); `usage{input_tokens,output_tokens}`; tool IDs `toolu_…`; error `{"type":"error","error":{type,message}}`, 429 `rate_limit_error`.

## Verification (trimmed raw output)
- `go test ./...` → canonical, config, httpapi, mock, openaicompat, transpile/openai all `ok`; `go vet` + gofmt clean.
- Live mock: OpenAI stream emitted role-first delta, 5 tokens, finish chunk, usage chunk (`prompt_tokens:19,completion_tokens:5`), `data: [DONE]`; `p429:1` → `http=429 retry_after=2`; Anthropic stream emitted the full `message_start…message_stop` event sequence.
- `make lint test` green.

## Deviations / notes
- Canonical `Request` carries no model (model is config/routing state, D24) — `EncodeRequest` takes model as a parameter; `DecodeRequest` drops it.
- Mock emits deterministic bytes (`created:0`, constant id `chatcmpl-mock`) so same seed+request → identical output.
- Anthropic mock is text-only this step; `tool_use` events come in STEP-12 (D14).

## Teach-back (3 choices, ≤ 3 lines each)
1. **One canonical model, not N² translators.** Each wire format needs only an encode/decode to canonical; failover correctness is tested once, on the canonical form, instead of on every format pair (D2/D24).
2. **Seeded, deterministic mocks.** Content and chaos (429, mid-stream cut, TTFT) are driven by a seeded RNG, so a failing benchmark run replays byte-for-byte — free and reproducible (D7/D8).
3. **Error class decides failover.** The OpenAI client maps 429→RateLimitError and 5xx→ErrUpstream (failover candidates) but a 4xx to a plain error, so the router never fails over on a request bug (LLD §3.6).

## Defend-it (answered with what we built)
- *Why canonical instead of OpenAI→Anthropic directly?* `transpile/openai` only ever converts to/from `canonical`; adding Anthropic means one more adapter, not a new pairwise translator, and the canonical value is what the round-trip test checks.
- *Why seeded mocks?* `Profile.Seed` seeds a `*rand.Rand` used for both token content and chaos draws, so `X-Mock-Profile {"seed":1,...}` always yields the same stream — proven by `TestOpenAIDeterminism`.
- *How do you prove cancellation works?* `TestStreamOpenAICancellation` runs the producer with a huge token count, cancels the ctx, and asserts the goroutine returns within 2s via a done channel — no leak.

## Numbers produced
None (mock token counts are labeled "mock tokens", not benchmark results).
