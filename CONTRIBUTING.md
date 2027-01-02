# Contributing to FluxCascade

Thanks for your interest. FluxCascade is a measured reference implementation of an
AI gateway + MCP tool virtualizer; it values small, well-tested, well-explained
changes over large ones.

## Ground rules

- **Teach while building.** Non-obvious choices get a short code comment and a note
  in the commit body. No black-box code.
- **One logical change per pull request.** Keep the diff reviewable.
- **Every new behaviour gets a test.** Go tests run with `-race`; Python with
  `pytest` + `ruff`.
- **Never invent numbers.** Performance, cost, and accuracy figures live only in
  `evals/results/*.jsonl` and `docs/18-MEASUREMENTS-LOG.md`; elsewhere write
  `TBD (flux-bench)`. See `docs/06-DECISIONS.md` (D8).
- **Never invent external API fields.** Cite the official doc (the VERIFY list in
  `docs/08-PROVIDERS.md`) in a code comment before coding against a provider or
  extension.
- **Synthetic data only** goes to any hosted free tier. Never commit secrets — use
  `.env.example`, never `.env`.

## Development setup

```bash
make venv        # shared .venv for retrieval-py + evals
make up          # compose profile: core (postgres + redis)
make migrate     # apply sql/ migrations
make seed        # load tools + embeddings
make test        # go test -race ./... && pytest
make lint        # gofmt + go vet + ruff + README number-check
```

The gateway (Go) and retrieval service (Python) run natively; Docker Compose runs
infrastructure only. A mock-only benchmark run needs no external provider and no
keys — see `docs/DEMO.md`.

## Before you open a PR

1. `make lint` and `make test` are green.
2. Docs touched by your change are updated (source-of-truth docs are listed in
   `CLAUDE.md` / `docs/ARCHITECTURE.md`).
3. No `TODO` without an issue reference.
4. Conventional Commit messages (`feat(gateway): ...`, `fix(evals): ...`).

## Scope

FluxCascade deliberately refuses a set of v2 features (semantic cache, episodic
memory, PII vault, multi-tenant policy, doc-RAG, agent frameworks) — see
`docs/01-SCOPE.md`. A change that adds one of those will be declined on scope,
however good; open an issue to discuss first.

## Decisions

Architectural decisions are recorded in `docs/06-DECISIONS.md` (D1…D29). Do not
deviate from an accepted decision without flagging it in the PR and proposing an
amendment.

## Code of conduct

This project follows the [Contributor Covenant](CODE_OF_CONDUCT.md). By
participating you agree to uphold it.
