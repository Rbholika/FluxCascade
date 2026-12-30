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

// Groq is FluxCascade's primary (OpenAI wire). All Groq-hosted models support
// tool calling (V1, https://console.groq.com/docs/tool-use); a good default
// primary is a tool- and parallel-tool-capable model such as
// "llama-3.3-70b-versatile" (set via FLUX_PRIMARY_MODEL). Groq's rate-limit
// headers (x-ratelimit-*, retry-after) are recorded onto the span by the
// openaicompat client (V1). 429 → provider.RateLimitError so the breaker and
// router treat a real 429 exactly like an injected one.
const GroqDefaultModel = "llama-3.3-70b-versatile"
