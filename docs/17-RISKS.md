# 17 · Risks, mitigations and future work

| Risk | Likelihood | Impact | Mitigation | Trigger to act |
|---|---|---|---|---|
| Free-tier limits too small or a model deprecated | high | medium | mocks by default; budget guard; model names in config; spread real runs | 429s before the budget is reached |
| Groq free tier too small for full_catalog (TPM 8000 vs ~42k-token full catalog; RPD 100/day; llama-3.3-70b unavailable) | high (confirmed 2026-12-30) | medium | full_catalog-vs-ToolRAG M2 runs on Gemini Flash-Lite (TPM 250k); Groq runs only small per_task + the 429/failover runs; budget guard reads limits.yaml rpd/tpm; primary = openai/gpt-oss-20b | any Groq run that would exceed TPM/RPD in limits.yaml |
| ParadeDB image / pg_search issues on WSL | medium | medium | fallback to pgvector image + `fts` mode (D9 fallback) | STEP-01 check fails |
| Ollama too slow on CPU | medium | low | smallest tool-capable model; only for failover scenarios; mock Anthropic upstream covers most tests | first-token time unusable |
| Transpiler edge cases eat time | medium | high | narrow subset (D14), golden tests first, unsupported → 400 | STEP-12 > 90 min |
| Schedule slip | medium | high | cut order (01-SCOPE); Day 6 buffer | Day 5 end without bench |
| Over-claiming in README/resume | low | very high | D8, traceability matrix, final audit in STEP-22 | any number without evidence |
| Laptop overload | medium | medium | 09-RESOURCE-BUDGET, `make down` | fans/RAM pressure |

## Future work (v2 parking lot)
Semantic cache with mutation guard · embedding-based intent-shift detection · Postgres RLS instead of bitmask · iterative ANN at scale · Prometheus metrics · multi-tenant policies · PII vault · TLS + OAuth · real prompt-cache measurement on paid providers · Kubernetes deployment.
