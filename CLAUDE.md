# FluxCascade: Claude Code context

FluxCascade is an **AI gateway and MCP tool virtualizer** that sits underneath production agents. It is a 7-day portfolio project that its author (Ritwik, backend engineer) must be able to defend line by line in interviews. **Teach while building: no black-box code.** Explain non-obvious choices in short code comments and in the commit body.

It solves two problems:
1. **Token bloat and tool confusion:** agents with many MCP tools resend every schema each turn, and large tool outputs get resent on later turns.
2. **429s and TTFT spikes:** failing over between providers breaks provider caching and tool-call formats.

## Repo map
| Path | What lives there | Language |
|---|---|---|
| `gateway-go/` | HTTP gateway, router, circuit breaker, TTFT timer, transpiler, context compiler, deref loop, chaos decorator, scorer, mock upstreams | Go 1.23+ |
| `retrieval-py/` | Embedding (fastembed ONNX, bge-small-en-v1.5, 384-d) + hybrid retrieval API | Python 3.12, FastAPI |
| `sql/` | Numbered migrations, seed loaders | SQL |
| `evals/` | flux-bench harness, reference agent, mock MCP tools, datasets, results | Python 3.12 |
| `docs/` | Design source of truth (read before changing behavior) | Markdown |
| `prompts/` | Step prompts; the current step is the one being implemented | Markdown |
| `spikes/` | Throwaway proofs of patterns (do not import) | SQL, Go |

## Source-of-truth documents
- Architecture: start at `docs/ARCHITECTURE.md` (one page), then `docs/02-HLD.md`, `docs/03-LLD.md`, `docs/04-DATABASE-SCHEMA.md`, `docs/05-API-SPEC.md`
- Decisions: `docs/06-DECISIONS.md` (D1-D25). **Do not deviate without flagging it first** and asking.
- Scope: `docs/01-SCOPE.md`. **Refuse v2 features** (semantic cache, episodic memory, PII vault, multi-tenant policy, doc-RAG, agent frameworks).
- Benchmarks: `docs/07-BENCHMARK-SPEC.md`. Providers and VERIFY list: `docs/08-PROVIDERS.md`.
- Tests: `docs/10-TEST-STRATEGY.md`. Observability: `docs/11-OBSERVABILITY.md`. Security: `docs/12-SECURITY.md`.

## Non-negotiable rules
1. **Never invent numbers.** Performance, cost or accuracy figures exist only in `evals/results/*.jsonl` and `docs/18-MEASUREMENTS-LOG.md`. Elsewhere write `TBD (flux-bench)`.
2. **Never invent external API fields.** Before coding against Groq, Gemini, Ollama, ParadeDB, pgvector, MCP or Jev, read the official doc in the VERIFY list and cite the URL in a code comment. If you can't reach the doc, stop and say so.
3. **$0 budget.** No paid APIs. Only synthetic data goes to free tiers.
4. **Low laptop load.** Compose runs infrastructure only (profiles `core`, `obs`, with memory limits). Go and Python run natively. No PyTorch. Ollama runs only for real-provider steps.
5. **Never read, print or commit `.env`.** Use `.env.example` for keys.
6. **One step at a time.** Implement only the current `prompts/STEP-NN` file. Don't refactor unrelated code.
7. Failover only before the first byte of an upstream response has been forwarded (D11). Mutating behavior is never cached (D6).
8. Every new behavior gets a test; Go tests run with `-race`.

## Commands (defined from STEP-00 on)
```
make preflight   # environment checks
make venv        # shared .venv for retrieval-py + evals
make up          # compose profile core (postgres + redis)
make up-obs      # + jaeger
make down        # stop everything
make migrate     # apply sql/ migrations
make seed        # load tools + embeddings
make test        # go test -race ./... && pytest
make run-gw      # run gateway natively
make run-ret     # run retrieval service natively
make run-mock    # run mock upstreams
make bench SCENARIO=<name>   # flux-bench, writes evals/results/
```

## Conventions
- **Go:** standard library first; `context.Context` is the first parameter of anything that does I/O; `log/slog` JSON logs (never log request bodies or keys); table-driven tests; errors wrapped with `%w`; interfaces defined where they're consumed; no global state except config loaded once.
- **Python:** type hints everywhere, `ruff` + `pytest`, `httpx`, pydantic models for API types.
- **SQL:** `sql/NNN_description.sql`, idempotent where possible.
- **Commits:** Conventional Commits (`feat(gateway): ...`), one step per commit or a few small ones.
- **Config:** env vars with a `FLUX_` prefix; defaults in code; every tunable that affects a measurement is logged in result files.

## Definition of done for a step
Acceptance criteria in the step prompt pass, `make test` is green, docs touched by the step are updated, and no TODOs are left in code without an issue reference.
