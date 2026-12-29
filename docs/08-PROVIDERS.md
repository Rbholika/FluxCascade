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
