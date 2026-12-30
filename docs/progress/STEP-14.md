# STEP 14: Real providers (Groq, Ollama, Gemini) + chaos decorator

**HUMAN CHECKPOINT step.** Richa supplied: 16 GB RAM, 4 GB VRAM (RTX 3050 Laptop) + Ollama guardrails. Groq/Gemini console limits are still **pending a paste** (limits.yaml marks them TBD). **No real-provider calls were made** — `smoke-real` is built and its dry-run count reported; Richa runs it with keys + Ollama.

## VERIFIED (V1–V4, cited in code)
- **V1 Groq** (console.groq.com/docs/{rate-limits,tool-use,openai}): base URL `https://api.groq.com/openai/v1`; 429 + `retry-after` (seconds); headers `x-ratelimit-{limit,remaining,reset}-{requests,tokens}`; all models support tool use → primary `llama-3.3-70b-versatile`.
- **V2 Gemini** (ai.google.dev/gemini-api/docs/{openai,function-calling}): OpenAI-compat endpoint `https://generativelanguage.googleapis.com/v1beta/openai/` **supports function calling** → reuse openaicompat; completions path is `<base>/chat/completions` (no extra `/v1`). Free-tier numbers are dashboard-gated (pending paste). Cached usage: `cached_content_token_count` / `total_cached_tokens`.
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
Acceptance criteria needing live providers (Groq response, Ollama response, failover with
`X-Flux-Provider: ollama` + `X-Flux-Failover: 1`) run via `make smoke-real` on Richa's machine —
**not run here** (no keys, no Ollama; checkpoint).

## Defend-it
- *Decorator for chaos, not mocks?* Faults wrap a real provider, so the real-provider run exercises the exact production failover path; chaos is just another `Provider`.
- *Limits/prices in a dated file?* Free-tier limits and prices change; the bench records which values a run used. We never invent them.
- *Ollama as the Anthropic-format backup?* Free, local, and a second wire format — so the transpiler does real work on failover.

## Blocked / pending from Richa
- Paste Groq console limits (rpm/rpd/tpm) and Gemini AI Studio limits → fill `limits.yaml` TBDs with the date.
- `ollama pull llama3.2:3b` (or `qwen3:1.7b`), set the `setx` server vars, then `FLUX_SMOKE_REAL=1 make smoke-real`.

## Numbers produced
None. All measurement numbers remain `TBD (flux-bench)` until STEP-16/17.
