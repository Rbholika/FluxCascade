package provider

// Cited "thin config" for Ollama (STEP-14, D17) — constants + documentation
// only (a constructor would import anthropiccompat, which imports this package:
// an import cycle). The gateway builds the Ollama client from FLUX_PROVIDERS
// with wire=anthropic and URL=OllamaBaseURL.

// OllamaBaseURL is the local Ollama server. The Anthropic-compat endpoint is
// <base>/v1/messages (V3, https://docs.ollama.com/api/anthropic-compatibility).
// Ollama runs on Windows; WSL/containers reach it via localhost when networking
// is mirrored (docs/09).
const OllamaBaseURL = "http://localhost:11434"

// OllamaDefaultModel is the chosen backup model: the smallest reliably
// tool-capable model that fits a 4 GB-VRAM GPU at a 4k context (V4,
// https://ollama.com/search?c=tools). llama3.2:3b is Q4_K_M (~2.0 GB download),
// lists the "tools" capability, is 3.21B params (≤4B), and has no thinking mode.
// Set via FLUX_BACKUP_MODEL; a smaller alternative is "qwen3:1.7b" (~1.4 GB).
const OllamaDefaultModel = "llama3.2:3b"

// Differences from the real Anthropic Messages API that affect us (V3,
// https://docs.ollama.com/api/anthropic-compatibility), documented in docs/08:
//
//   - tool_choice is NOT supported: we cannot force or forbid tool use on the
//     Ollama backup. Acceptable — the backup follows the task's existing tool
//     flow; our transpiler still emits tool_choice and Ollama ignores it.
//   - metadata, prompt caching (cache_control), token counting endpoint,
//     batches, citations and PDF document blocks are unsupported.
//   - Token counts in usage are approximations from the model's tokenizer, so
//     Ollama usage numbers are not comparable to Groq/Gemini billing counts.
//   - Context length is set server-side via OLLAMA_CONTEXT_LENGTH (default 4096);
//     the per-request num_ctx option is documented only for /api/{generate,chat},
//     NOT for /v1/messages, so we rely on the server default of 4096.
//   - stop_reason may be "model_context_window_exceeded"; an error after the
//     stream starts arrives as an SSE "error" event (handled by DecodeStream).
const _ollamaDifferencesDoc = "see docs/08 §8.4"
