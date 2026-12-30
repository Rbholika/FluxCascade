package provider

// Cited "thin config" for Gemini (STEP-14, D17) — constants + documentation
// only. Gemini is for EVAL runs, not the default gateway route (D17); only
// synthetic data ever goes to it (its free tier may train on inputs, docs/08).

// GeminiBaseURL is Gemini's OpenAI-compatibility base URL, verbatim from V2
// (https://ai.google.dev/gemini-api/docs/openai):
// base_url="https://generativelanguage.googleapis.com/v1beta/openai/".
// Function calling works through this endpoint in OpenAI chat-completions
// format, so it reuses openaicompat with the least new code. Unlike Groq, the
// completions path is <base>/chat/completions (no extra /v1 segment), so the
// client must be built with openaicompat.NewWithPath(..., GeminiCompletionsPath).
const GeminiBaseURL = "https://generativelanguage.googleapis.com/v1beta/openai"

// GeminiCompletionsPath is appended to GeminiBaseURL (V2).
const GeminiCompletionsPath = "/chat/completions"

// GeminiKeyEnv is the env var the key is read from (V2 uses GEMINI_API_KEY).
const GeminiKeyEnv = "GEMINI_API_KEY"

// Model is chosen via FLUX_EVAL_MODEL; a current flash model is typical. Free
// tier RPM/RPD/TPM are shown in the AI Studio dashboard (V2) and recorded in
// evals/config/limits.yaml with the date. Cached-token usage is reported under
// cached_content_token_count / total_cached_tokens (V2).
