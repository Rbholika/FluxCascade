# STEP 03: Canonical model, Provider interface, mock upstreams, minimal OpenAI path
**Day 1 · 90 min · depends on: STEP-02 · VERIFY: V7, V8**

## a) Goal and why it matters
The canonical model is the heart of failover correctness (D2, D24). Mock upstreams make every later test and most benchmarks free and deterministic. Interview angle: "How do you test a system whose dependencies are flaky and paid?" → deterministic mocks with seeded chaos knobs.

## b) Files
`gateway-go/internal/canonical/types.go` (+ test), `gateway-go/internal/provider/provider.go`, `gateway-go/internal/transpile/openai/{request.go,stream.go}` (text-only for now, + tests), `gateway-go/internal/provider/openaicompat/client.go` (+ test with httptest), `gateway-go/cmd/mockupstream/main.go`, `gateway-go/internal/mock/{openai.go,anthropic.go,profile.go}` (+ tests), Makefile run-mock.

## c) CODING-AGENT PROMPT
```
Implement STEP 03 of FluxCascade. Read CLAUDE.md, docs/03-LLD.md §3.2, §3.3, §3.11, docs/05-API-SPEC.md §5.3, docs/08-PROVIDERS.md V7, V8 (open the OpenAI chat-completions and Anthropic messages API reference pages and cite them in comments; if you cannot read them, stop and tell me).

Requirements:
1. internal/canonical: the types from docs/03-LLD.md §3.2 (Role, PartType, Part, ToolCall, ToolResult, Message, Tool, Request, EventType, Event, Usage, WireFormat). Pure data + small helpers (e.g., Request.Clone()). No imports of other internal packages.
2. internal/provider: Provider and EventStream interfaces + sentinel errors ErrRateLimited (with RetryAfter via a typed error), ErrUpstream, as in §3.3.
3. internal/transpile/openai (text only in this step; tools come in STEP-12): EncodeRequest(canonical) → OpenAI chat JSON; DecodeStream(io.Reader) → EventStream of text_delta/usage/done; EncodeEvent for writing SSE to OpenAI clients; DecodeRequest(body) → canonical for text messages. Golden tests in testdata/.
4. internal/provider/openaicompat: a Provider that POSTs to a base URL in OpenAI format with streaming; maps HTTP 429 (+ Retry-After) to ErrRateLimited and 5xx/connection errors to ErrUpstream; respects ctx cancellation (closing the body on cancel). This client is reused for mock :8081 now and Groq in STEP-14.
5. cmd/mockupstream + internal/mock: two listeners, :8081 (OpenAI chat format) and :8082 (Anthropic messages format), streaming and non-streaming. Profile knobs (header X-Mock-Profile as JSON or env defaults): ttft_ms, inter_token_ms, tokens, p429, retry_after_s, p_midstream_cut, seed, script (path to a scripted turn file with text and/or tool calls). Deterministic: the same seed + request → the same output. Usage: report input tokens = ceil(len(request bytes)/4) and label it in a comment as "mock tokens, not a real tokenizer".
   The Anthropic-format mock may implement the text path now; tool_use events come in STEP-12.
6. Tests: mock determinism; 429 path; mid-stream cut; ctx cancellation stops the mock stream (assert the goroutine exits, e.g., with a done channel and a timeout); openaicompat against httptest + against the mock.
7. Makefile run-mock.

Acceptance criteria: make test green with -race; curl to :8081 streams tokens after ~ttft_ms; p429=1 returns 429 with Retry-After.
```

## d) Verification
```bash
make test
make run-mock &
sleep 1
curl -sN localhost:8081/v1/chat/completions -H 'content-type: application/json' \
  -H 'X-Mock-Profile: {"ttft_ms":300,"tokens":5,"seed":1}' \
  -d '{"model":"mock","stream":true,"messages":[{"role":"user","content":"hi"}]}'
curl -s -o /dev/null -w "%{http_code}\n" localhost:8081/v1/chat/completions \
  -H 'X-Mock-Profile: {"p429":1}' -d '{"model":"mock","messages":[{"role":"user","content":"hi"}]}'   # 429
kill %1
```

## e) Defend-it
- *Why a canonical model instead of translating OpenAI → Anthropic directly?* N formats need N translators instead of N² pairs, and the canonical form is where correctness is tested.
- *Why seeded mocks?* Reproducible chaos: a failing benchmark run can be replayed exactly.
- *How do you prove cancellation works?* A test that cancels mid-stream and asserts the producing goroutine exits.

## f) Commit and report
`feat(gateway): canonical model, provider interface, mock upstreams` · Paste back: test output + the curl stream.
