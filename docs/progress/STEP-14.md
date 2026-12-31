# STEP 14: Real providers (Groq, Ollama, Gemini) + chaos decorator — ✅ ACCEPTANCE COMPLETE

**HUMAN CHECKPOINT step.** Ritwik supplied: 16 GB RAM, 4 GB VRAM (RTX 3050 Laptop) + Ollama guardrails, then the real Groq/Gemini console limits (in `limits.yaml`, from console 2026-12-30) and ran the live smoke (2026-12-31). All acceptance criteria now pass against real providers.

## Live smoke result — PASS (2026-12-31, synthetic prompts only, dry-run count 3)
| Scenario | X-Flux-Provider | X-Flux-Failover | X-Flux-Attempts |
|---|---|---|---|
| Groq primary (`:8080`) | `groq` | 0 | `groq:ok` |
| Ollama primary (`:8081`) | `ollama` | 0 | `ollama:ok` |
| Forced failover (`:8082`, chaos `groq:p429=1`) | `ollama` | **1** | `groq:429,ollama:ok` |

- `X-Flux-Prefix-Hash = fec1f209f5cf` identical across all three (per_task, 9 tools sent) — the compiler's stable prefix survives a cross-format (OpenAI→Anthropic) failover.
- **Resource check: WARN** — 80% GPU (26/29 layers), context 4096, 2.9 GB loaded, VRAM 3825 MiB. Expected on the 4 GB laptop (WARN band 75–100%); `llama3.2:3b` 100% GPU is not reachable with only ~3.3 GB free.
- **Backup prompt-cache finding:** the failover call hit Ollama's llama.cpp prompt cache (`f_sim 1.000`, 1094/1095 cached, prompt-eval **36 ms** warm vs **732 ms** cold) because the `:8081` call just before it shared the prefix. Recorded as **D27**: flux-bench failover-tax runs must control the backup's cache state (cold vs warm) and report both separately.
- **OTLP export errors** in the gateway logs were only because the `obs` profile (Jaeger) was down — not a defect. Follow-up fixed: `OTEL_EXPORTER_OTLP_ENDPOINT` with a `localhost` host resolved to `::1` on Windows while Jaeger binds IPv4; `telemetry.Init` now normalizes a loopback host to `127.0.0.1` (helper `loopbackToIPv4`, unit-tested).

## VERIFIED (V1–V4, cited in code)
- **V1 Groq** (console.groq.com/docs/{rate-limits,tool-use,openai}): base URL `https://api.groq.com/openai/v1`; 429 + `retry-after` (seconds); headers `x-ratelimit-{limit,remaining,reset}-{requests,tokens}`. Primary `openai/gpt-oss-20b` (tool use ✅, parallel ❌); `llama-3.3-70b-versatile` is not available on this account.
- **V2 Gemini** (ai.google.dev/gemini-api/docs/{openai,function-calling}): OpenAI-compat endpoint `https://generativelanguage.googleapis.com/v1beta/openai/` **supports function calling** → reuse openaicompat; completions path is `<base>/chat/completions` (no extra `/v1`). Free-tier numbers recorded in `limits.yaml` (from AI Studio, 2026-12-30). Cached usage: `cached_content_token_count` / `total_cached_tokens`.
- **V3 Ollama** (docs.ollama.com/api/anthropic-compatibility + /faq): `/v1/messages` on `http://localhost:11434`; **`tool_choice` unsupported**; token counts approximate; `OLLAMA_CONTEXT_LENGTH` default 4096; per-request `num_ctx` not for `/v1/messages`; server env `OLLAMA_{MAX_LOADED_MODELS,NUM_PARALLEL,KEEP_ALIVE}`.
- **V4 model** (ollama.com/search?c=tools + library pages): `llama3.2:3b` Q4_K_M ~2.0 GB, tools, 3.21B (≤4B), no thinking mode → fits 4 GB VRAM at 4k ctx. Alt `qwen3:1.7b` ~1.4 GB (thinking mode).

## Built
- **config**: `ProviderSpec.KeyEnv` (env-var NAME of the key, never the secret) + optional `Path`; `FLUX_CHAOS` / `FLUX_CHAOS_SEED` → per-provider `ChaosProfile`. Parsers with range checks.
- **provider/{groq,ollama,gemini}.go**: cited base-URL/model/key constants + the Ollama V3 differences. *Constants, not constructors* — a constructor would import the compat subpackage, which imports `provider` → an import cycle; the gateway builds clients in `cmd/gateway`. (Minor, forced deviation from the step's "thin config constructor"; flagged.)
- **openaicompat**: `NewWithPath` (Gemini's path); `recordRateLimitHeaders` puts Groq's `x-ratelimit-*`/`retry-after` on the span as `flux.ratelimit.*` (verified names; skipped when absent).
- **chaos/chaos.go**: decorator `Provider` — seeded RNG, profiles (p429, retry_after_s, extra_ttft_ms, p_midstream_cut, window). Injected faults use the real error types (`ErrRateLimited`, `ErrUpstream`), so router/breaker can't tell them from real ones. `window>0` limits injection to the first N calls (fault storm). Wired in `cmd/gateway` as a build-time decorator per `FLUX_CHAOS`.
- **cmd/gateway**: resolves each key via `os.Getenv(KeyEnv)` and **fails fast** (naming the var) if a routed provider's key is missing; applies `spec.Path`; wraps providers in chaos.
- **evals/config/limits.yaml**: per provider/model rpm/rpd/tpm + list-price (V14) fields, each with `source` + `read_on`; Groq/Gemini = `TBD — from console (pending)`, Ollama = local/none.
- **scripts/smoke_real.sh + `make smoke-real`**: refuses unless `FLUX_SMOKE_REAL=1`; prints the **dry-run count (3)** and the plan before any call; synthetic prompt only; one request each to Groq, Ollama, and a forced Groq→Ollama failover (config chaos `groq:p429=1`); prints `X-Flux-*` headers + a one-line resource check (`ollama ps`, `nvidia-smi` VRAM). Self-documents the three `make run-gw` invocations.
- **docs/08 §8.4** (env wiring + Ollama differences + `setx` commands) and **docs/09** (the 7 guardrails).

## Verification
```
make test → all Go packages ok (incl. new chaos, config, cmd/gateway tests)
chaos: deterministic sequence per seed; p429=1 → RateLimitError(retry_after); extra_ttft
  respects ctx cancel; p_midstream_cut=1 → first event then ErrUpstream; window=1 → only
  the first call injects.
config: FLUX_PROVIDERS key=/path= parsed; FLUX_CHAOS parsed; bad probability / unknown field
  rejected; empty → nil.
cmd/gateway: routed provider with an unset key env → startup error naming the var; keyless and
  set-key providers build.
scripts/smoke_real.sh: `bash -n` clean. limits.yaml: parses.
```
Acceptance criteria needing live providers — **PASS** via `make smoke-real` on Ritwik's machine
(2026-12-31): Groq response, Ollama response, and failover with `X-Flux-Provider: ollama` +
`X-Flux-Failover: 1` (see the live-smoke table at the top). Console limits are now recorded in
`limits.yaml` (from console, 2026-12-30). Also verified later: `telemetry.loopbackToIPv4` unit test.

## Defend-it
- *Decorator for chaos, not mocks?* Faults wrap a real provider, so the real-provider run exercises the exact production failover path; chaos is just another `Provider`.
- *Limits/prices in a dated file?* Free-tier limits and prices change; the bench records which values a run used. We never invent them.
- *Ollama as the Anthropic-format backup?* Free, local, and a second wire format — so the transpiler does real work on failover.

## Done / remaining
- ✅ Console limits recorded (`limits.yaml`, from console 2026-12-30): Groq free tier (gpt-oss-20b/120b, qwen3.8-27b TPM 8000, RPD 100; llama-3.3-70b unavailable); Gemini flash/flash-lite ids + limits.
- ✅ Live smoke PASS (Groq, Ollama, forced failover); resource check WARN (expected).
- Remaining (not STEP-14 blockers): list prices in `limits.yaml` are `TBD (V14, STEP-16)`; flux-bench wiring of the RPD/TPM budget guard lands with STEP-16.

## Numbers produced
Environment facts in docs/18 (estimated tokens: full_catalog ≈ 42,426 vs per_task k=8 ≈ 1,316). All M-series measurement numbers remain `TBD (flux-bench)` until STEP-16/17. The smoke's timing figures (warm 36 ms vs cold 732 ms backup prompt-eval) are a single-run observation behind D27, not a published benchmark number.
