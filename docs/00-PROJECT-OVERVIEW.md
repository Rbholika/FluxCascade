# 00 · Project overview

## One line
FluxCascade is an AI gateway that makes any agent **cheaper (fewer input tokens), more accurate (fewer, better-chosen tools) and more reliable (failover that keeps tool calls correct)**, and proves each claim with its own benchmark.

## Problems
| # | Problem | Symptom in production | FluxCascade answer |
|---|---|---|---|
| P1 | Tool bloat | An agent with 80+ MCP tools sends every schema on every turn; selection accuracy drops; large tool outputs are resent each turn | Tool-RAG per task (hybrid BM25 + vector, RRF, RBAC in the query), stable-prefix compiler, pointer offloading |
| P2 | Provider instability | 429s and multi-second TTFT spikes; failover breaks caching and tool-call formats | Circuit breaker + TTFT SLA timer + failover before the first byte + OpenAI↔Anthropic transpiler, with the failover tax measured |

## Who uses it
An agent (our reference agent, or any OpenAI- or Anthropic-format client) points its base URL at FluxCascade instead of at the provider. No other code change is needed.

## What we claim (only after measurement)
Every claim is a row in `07-BENCHMARK-SPEC.md` with a metric ID (M1-M10). The README results table is filled only from `evals/results/`. Until then every value is `TBD`.

## Constraints
- 7 days × ~4-5 hours.
- $0: Groq free tier, Gemini free tier, local Ollama, local embeddings.
- Laptop: Windows + WSL2 + Docker Desktop. Low resource use (see `09-RESOURCE-BUDGET.md`).

## Target roles and the story
- **SWE / Backend:** concurrency (goroutines, context cancellation), resilience patterns, streaming proxies, protocol translation, Postgres query design, Redis, tracing, chaos testing.
- **AI Engineer / FDE:** RAG over tools, embeddings, context engineering, prompt caching economics, model routing and cascades, evals with ground truth.
- **Narrative:** "I built the infra layer under my agent platform (DevIntel), measured where tokens and latency actually go, and fixed the two biggest causes, with numbers from my own benchmark."

## Doc map
Start with `ARCHITECTURE.md` (one-page overview with diagrams, components, invariants, failure modes).

`01-SCOPE` · `02-HLD` · `03-LLD` · `04-DATABASE-SCHEMA` · `05-API-SPEC` · `06-DECISIONS` · `07-BENCHMARK-SPEC` · `08-PROVIDERS` · `09-RESOURCE-BUDGET` · `10-TEST-STRATEGY` · `11-OBSERVABILITY` · `12-SECURITY` · `13-PLAN` · `14-RESUME-TRACEABILITY` · `15-INTERVIEW-PREP` · `16-DEMO-SCRIPT` · `17-RISKS` · `18-MEASUREMENTS-LOG` · `19-GLOSSARY` · `templates/`
