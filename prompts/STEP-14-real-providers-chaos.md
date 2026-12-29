# STEP 14: Real providers (Groq, Ollama, Gemini) + chaos decorator
**Day 4 · 90 min · depends on: STEP-13 · VERIFY: V1, V2, V3, V4 · needs keys + Ollama installed**

## a) Goal and why it matters
Real multi-provider, multi-format failover at $0 (D17), and fault injection that wraps any provider. Interview angle: "Decorator pattern for chaos: why?" → the same code path runs in tests and production; chaos is just another Provider.

## b) Files
`gateway-go/internal/provider/{groq.go,ollama.go,gemini.go}` (thin configs over the compat clients where possible), `gateway-go/internal/chaos/chaos.go` (+ tests), `evals/config/limits.yaml`, `scripts/smoke_real.sh`, Makefile `smoke-real`.

## c) CODING-AGENT PROMPT
```
Implement STEP 14 of FluxCascade. Read CLAUDE.md, docs/08-PROVIDERS.md (all), docs/06-DECISIONS.md D17, docs/09-RESOURCE-BUDGET.md. Open V1-V4 and cite them. Ask me to paste (a) my Groq console limits for the chosen model, (b) my Gemini AI Studio limits, (c) my RAM, before choosing models.

Requirements:
1. Groq: an openaicompat configuration (base URL, key from GROQ_API_KEY, model from FLUX_PRIMARY_MODEL), choosing a model that supports tool calling per V1; parse rate-limit headers per V1 into span attributes (no guessing header names).
2. Ollama: an anthropiccompat configuration at OLLAMA_BASE_URL (/v1/messages per V3), model FLUX_BACKUP_MODEL chosen as the smallest tool-capable model that fits my RAM (V4). Document the known differences from V3 that affect us (e.g., token counts are approximate) in docs/08.
3. Gemini (eval only, not in the default route): use whichever endpoint (native or its OpenAI-compatible endpoint, per V2) supports function calling for the chosen model with the least new code; key GEMINI_API_KEY; model FLUX_EVAL_MODEL.
4. chaos.Provider decorator: wraps any Provider; seeded; profiles from config (name → p429, retry_after_s, extra_ttft_ms, p_midstream_cut, window); activated via config or X-Flux-Chaos when overrides are allowed. Injected faults go through the same error types as real ones.
5. evals/config/limits.yaml: per provider and model: rpm, rpd, tpm (as I give them, with the date and "from console"), plus list prices with source URL and date (V14) for list-price-equivalent cost.
6. scripts/smoke_real.sh + make smoke-real: ONE short request per real provider through the gateway (plus one forced failover Groq → Ollama using a chaos profile on Groq); refuses to run unless FLUX_SMOKE_REAL=1; prints headers and usage. Synthetic prompt only.
7. Tests: chaos determinism and each fault type; provider config validation (missing key → clear startup error only when that provider is in the route).

Acceptance criteria: make test green; make smoke-real shows a Groq response, an Ollama response, and a failover response with X-Flux-Provider: ollama, X-Flux-Failover: 1.
```

## d) Verification
```bash
make test
ollama pull <model chosen>           # on the machine that runs Ollama
FLUX_SMOKE_REAL=1 make smoke-real
```

## e) Defend-it
- *Why a decorator for chaos instead of mocks only?* It lets you inject faults in front of real providers, so the real-provider run exercises the exact production path.
- *Why put limits and prices in a file with dates?* Free-tier limits and prices change; the benchmark records which values it used.
- *Why Ollama as the Anthropic-format backup?* It's free and local, and it speaks a second wire format, so the transpiler does real work.

## f) Commit and report
`feat(gateway): Groq, Ollama and Gemini adapters plus chaos decorator` · Paste back: smoke-real output (no keys!).
