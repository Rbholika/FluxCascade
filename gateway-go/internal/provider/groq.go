package provider

// This file is the cited "thin config" for Groq (STEP-14, D17). It holds only
// constants + documentation, not a constructor: a constructor would have to
// import the openaicompat subpackage, which imports this package, so that would
// be an import cycle. The gateway (cmd/gateway) builds the Groq client from
// FLUX_PROVIDERS using GroqBaseURL as the configured URL.

// GroqBaseURL is Groq's OpenAI-compatibility base URL. Verbatim from V1
// (https://console.groq.com/docs/openai): base_url="https://api.groq.com/openai/v1".
// The openaicompat client appends "/v1/chat/completions", so the configured
// base stops at "/openai" to yield .../openai/v1/chat/completions.
const GroqBaseURL = "https://api.groq.com/openai"

// GroqKeyEnv is the env var the key is read from (V1 example uses GROQ_API_KEY).
const GroqKeyEnv = "GROQ_API_KEY"

// Groq is FluxCascade's primary (OpenAI wire). The default primary is
// "openai/gpt-oss-20b": it supports tool use (V1 tool-use table: tool use yes,
// parallel tool use no) and is available on Ritwik's free tier, where
// llama-3.3-70b-versatile is NOT (console, 2026-12-30; see limits.yaml). A
// tool+parallel-capable fallback is "qwen/qwen3.8-27b". Set via
// FLUX_PRIMARY_MODEL. Groq's rate-limit headers (x-ratelimit-*, retry-after)
// are recorded onto the span by the openaicompat client (V1); a 429 →
// provider.RateLimitError so the breaker/router treat a real 429 like an
// injected one.
const GroqDefaultModel = "openai/gpt-oss-20b"

// gpt-oss reasoning handling (V1 https://console.groq.com/docs/reasoning):
// Groq returns gpt-oss reasoning in a SEPARATE field, choices[0].message.reasoning
// (non-stream), controlled by the request field include_reasoning (default true).
// We do NOT forward or store it, and it never goes upstream on failover — and
// that is guaranteed structurally, with no special code: the OpenAI stream
// decoder's Delta struct (transpile/openai/wire.go) has only role/content/
// tool_calls, and the outbound ChatMessage likewise has no reasoning field, so
// any reasoning text is simply ignored on decode and can never be re-encoded.
// We do NOT parse-and-COUNT reasoning as dropped-reasoning tax, because the
// STREAMING reasoning delta field is undocumented (V1 api-reference/text-chat
// show only delta.content) and we never invent external API fields (CLAUDE.md).
// Counting is deferred until the streaming field is confirmed from a live chunk.
