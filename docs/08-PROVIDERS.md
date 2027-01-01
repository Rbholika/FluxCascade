# 08 · Providers (free stack) and the VERIFY list

## 8.1 Stack
| Provider | Role | Wire format | Used for | Data policy note |
|---|---|---|---|---|
| Groq free tier | primary | OpenAI-compatible chat | real turns, real 429s | free tier, rate-limited per org and per model |
| Ollama (local, ≥ 0.14.0) | backup / failover target | Anthropic Messages (compatibility subset) | failover, local scorer (stretch) | local, no data leaves the laptop |
| Gemini API free tier | evaluation | Gemini native or its OpenAI-compatible endpoint (VERIFY which supports what you need) | M2 runs, query-set generation, optional judge | free-tier data may be used to improve Google products → synthetic data only |
| Mock upstreams | default | OpenAI + Anthropic | tests, chaos, most bench runs | n/a |
| Jev (TypeSafe) | optional scorer | own Decisions API | stretch only, if free access exists | VERIFY everything first |
Not used: OpenRouter free models (50 req/day without a purchase as of late 2026, too low for a benchmark), any paid API.

## 8.2 Rules
- Model names, base URLs and limits live in config. Free-tier models get deprecated.
- Copy your account's real limits from each console into `evals/config/limits.yaml` on Day 4. Don't trust blog numbers.
- 429 handling: honor `Retry-After`; the breaker counts 429 as a failure; the bench budget guard aborts early.
- Never send real logs, code or personal data to Groq or Gemini.

## 8.3 VERIFY before coding (check the doc, cite the URL in a code comment)
| # | Item | Doc | Step |
|---|---|---|---|
| V1 | Groq rate limits, headers (`retry-after`, `x-ratelimit-*`), tool-calling support for the chosen model | https://console.groq.com/docs/rate-limits · https://console.groq.com/docs/tool-use | STEP-14 |
| V2 | Gemini free-tier limits for the chosen model (shown in AI Studio); function-calling format; cached-token field in usage | https://ai.google.dev/gemini-api/docs/rate-limits · https://ai.google.dev/gemini-api/docs/function-calling | STEP-06, STEP-14 |
| V3 | Ollama Anthropic compatibility: supported fields, tool use, streaming events, differences | https://docs.ollama.com/api/anthropic-compatibility | STEP-14 |
| V4 | Ollama models that support tool calling, and the smallest suitable one for your RAM | https://ollama.com/search?c=tools | STEP-14 |
| V5 | ParadeDB `pg_search`: BM25 index creation, query operator, score function, combining with WHERE filters | https://docs.paradedb.com | STEP-05, STEP-08 |
| V6 | pgvector: distance operators, exact scan behavior, iterative index scans (for the at-scale note) | https://github.com/pgvector/pgvector | STEP-08 |
| V7 | OpenAI chat completions: messages, tools, tool_calls, streaming chunk shape, error body | https://platform.openai.com/docs/api-reference/chat | STEP-03, STEP-12 |
| V8 | Anthropic messages: content blocks, tool_use/tool_result, streaming event types, error body, tool ID format | https://docs.claude.com/en/api/messages | STEP-03, STEP-12 |
| V9 | Anthropic prompt caching: prefix order and minimum cacheable length (for D1/D15 reasoning) | https://docs.claude.com/en/docs/build-with-claude/prompt-caching | STEP-10 |
| V10 | MCP tool definition shape (`name`, `description`, `inputSchema`) | https://modelcontextprotocol.io/specification | STEP-06 |
| V11 | fastembed model name and output dim for bge-small-en-v1.5 | https://github.com/qdrant/fastembed | STEP-07 |
| V12 | OpenTelemetry Go SDK + OTLP HTTP exporter setup; Jaeger OTLP ports | https://opentelemetry.io/docs/languages/go/ · https://www.jaegertracing.io/docs/ | STEP-04 |
| V13 | Jev / TypeSafe Decisions API: auth, request/response, limits, free access | official TypeSafe docs | STEP-19 |
| V14 | Published list prices for the models used (for list-price-equivalent cost), with date | each provider's pricing page | STEP-16 |
| V15 | Gemini implicit-caching **minimum prompt size** for the M2 model (so a repeated prefix can actually be cache-warm) | https://ai.google.dev/gemini-api/docs/caching · https://cloud.google.com/vertex-ai/generative-ai/docs/context-cache/context-cache-overview | Part C |

**V15 note (implicit-cache minimum).** Google's docs do **not** publish a minimum for `gemini-3.5-flash-lite` specifically. The closest verifiable anchors: the 2.5 launch post reduced the implicit-cache minimum to **1,024 tokens (2.5 Flash)** / 2,048 (2.5 Pro) (developers.googleblog.com, May 2025), and **Vertex AI states 2.5 Flash-Lite requires a minimum of 2,048 tokens** for caching; a developer-forum report says Flash-Lite returns `cached_content_token_count = 0` until ~3,000 tokens (anecdotal, unconfirmed). Our own evidence: the ~31k-token probe cached (incident [C8]/docs/18). So the ttft-trace prefix size is a **scenario knob** (`prefix_tokens`, default **2,048** = the documented Flash-Lite minimum); if a real run shows `cached_input_tokens = 0` on warm rows, raise it (≈3,000) and re-run. We never code a minimum as fact for a model the docs don't list.

## 8.4 Environment wiring and Ollama differences (STEP-14)

### Env vars (add the keys to `.env`; never commit `.env`)
| Var | Purpose | Example |
|---|---|---|
| `GROQ_API_KEY` | Groq bearer key (V1) | *(from Groq console)* |
| `GEMINI_API_KEY` | Gemini key (eval only, V2) | *(from AI Studio)* |
| `FLUX_PRIMARY_MODEL` | Groq model (tool-capable, V1) | `openai/gpt-oss-20b` |
| `FLUX_BACKUP_MODEL` | Ollama model (V4) | `llama3.2:3b` |
| `FLUX_EVAL_MODEL` | Gemini M2 eval model (V2) | `gemini-3.5-flash-lite` |
| `FLUX_PROVIDERS` | ordered route; `key=` is the env-var NAME, never the secret | `name=groq,wire=openai,url=https://api.groq.com/openai,model=openai/gpt-oss-20b,key=GROQ_API_KEY;name=ollama,wire=anthropic,url=http://localhost:11434,model=llama3.2:3b` |

**Model choices (2026-12-30, from console; limits in `evals/config/limits.yaml`).**
- **Primary — Groq `openai/gpt-oss-20b`**: supports tool use (V1 tool-use table: tool use ✅, parallel ❌); `llama-3.3-70b-versatile` is **not available** on this account. Fallback `qwen/qwen3.8-27b` (tool + parallel). **gpt-oss reasoning** is returned in a separate `choices[0].message.reasoning` field (V1 `/docs/reasoning`); our OpenAI decoder's `Delta`/`ChatMessage` have no reasoning field, so reasoning is structurally dropped from client output and never re-sent upstream on failover — no special code. Counting it as dropped-reasoning tax is **deferred**: the streaming reasoning delta field is undocumented (V1), and we do not code against unverified fields.
- **Backup — Ollama `llama3.2:3b`** (Anthropic wire, context 4096).
- **M2 eval — Gemini `gemini-3.5-flash-lite`** (RPD 500): it must differ from the query generator `gemini-3.8-flash` (docs/07 §7.2 bias guard). Alternate: `gemini-3.1-flash-lite`.
| `FLUX_CHAOS` | fault injection per provider (STEP-14) | `groq:p429=1,retry_after_s=1` |
| `FLUX_CHAOS_SEED` | deterministic fault RNG seed | `42` |

A routed provider that names a `key=` env var the gateway can't resolve is a **fatal startup error** (it names the missing var). Keyless providers (mock, local Ollama) need no `key=`.

Gemini's OpenAI-compat endpoint uses a different completions path, so its `FLUX_PROVIDERS` entry adds `path=/chat/completions` with `url=https://generativelanguage.googleapis.com/v1beta/openai` (V2). Gemini is **eval-only** and not in the default route (D17); only synthetic data goes to it.

### Ollama Anthropic-Messages differences that affect us (V3, https://docs.ollama.com/api/anthropic-compatibility)
- **`tool_choice` is not supported** — we cannot force/forbid tool use on the Ollama backup. Acceptable: the backup follows the task's existing tool flow; our transpiler still emits `tool_choice` and Ollama ignores it.
- **Token counts are approximate** (from the model's tokenizer), so Ollama `usage` numbers are not comparable to Groq/Gemini billing counts.
- **Context length is server-side** via `OLLAMA_CONTEXT_LENGTH` (default 4096). The per-request `num_ctx` option is documented only for `/api/{generate,chat}`, **not** `/v1/messages`, so we rely on the 4096 default.
- `stop_reason` may be `model_context_window_exceeded`; an error after the stream starts arrives as an SSE `error` event (handled by `DecodeStream`).
- Unsupported: `metadata`, prompt caching (`cache_control`), the count-tokens endpoint, batches, citations, PDF document blocks.

### Ollama server settings for the 4 GB-VRAM laptop (verify names in V3 FAQ; run these in PowerShell)
```
setx OLLAMA_MAX_LOADED_MODELS 1      # one model resident at a time
setx OLLAMA_NUM_PARALLEL 1           # one request at a time (concurrency 1)
setx OLLAMA_KEEP_ALIVE 2m            # unload from the GPU after 2 min idle
setx OLLAMA_CONTEXT_LENGTH 4096      # cap context so it stays on the GPU
```
(Close and reopen the terminal / restart the Ollama tray app for `setx` to take effect.) Verify GPU share after a call with `ollama ps`.

### Empirical fit on the 4 GB-VRAM laptop (measured 2026-12-30)
- With `OLLAMA_CONTEXT_LENGTH` **unset**, the tray app loaded `llama3.2:3b` at **131072** context → **18 GB**, **90% CPU** (does not fit the GPU).
- With `OLLAMA_CONTEXT_LENGTH=4096` + `OLLAMA_KEEP_ALIVE=2m` + `OLLAMA_MAX_LOADED_MODELS=1` + `OLLAMA_NUM_PARALLEL=1`, started with `ollama serve` **from a shell that has the vars exported**, it loads at **2.9 GB, 26/29 layers on GPU (~80% GPU)** — only ~3.3 GB VRAM is free and Ollama keeps ~1 GB headroom. Free system RAM was ~2.8 GB, so **close Jaeger and other apps** during real runs.
- `setx` writes the user environment but does **not** affect an already-running tray app or an open shell; export the vars in the shell you launch `ollama serve` from (or restart the app after `setx` and reopen the terminal).

### smoke-real resource-check thresholds
`make smoke-real` reads `ollama ps` and reports:
- **FAIL** if the loaded context > 4096, or the GPU share < 75%.
- **WARN** if the GPU share is ≥ 75% but < 100% (expected here: ~80%).
- **OK** at 100% GPU and context ≤ 4096.
