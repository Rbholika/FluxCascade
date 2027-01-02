## Summary

<!-- What this PR changes and why. Keep it to one logical change. -->

## Type

- [ ] feat
- [ ] fix
- [ ] docs
- [ ] refactor / chore
- [ ] test

## Checklist

- [ ] `make lint` is green (gofmt + go vet + ruff + README number-check)
- [ ] `make test` is green (Go tests run with `-race`; pytest + ruff)
- [ ] New behaviour has a test
- [ ] Docs touched by this change are updated
- [ ] No invented numbers — measured figures live only in `evals/results/*.jsonl`
      and `docs/18-MEASUREMENTS-LOG.md`; elsewhere `TBD (flux-bench)`
- [ ] No invented external API fields — cited the VERIFY doc in a code comment
- [ ] No secrets committed (`.env.example` only); synthetic data only to free tiers
- [ ] No `TODO` without an issue reference
- [ ] If this touches an accepted decision (`docs/06-DECISIONS.md`), it's flagged below

## Decisions / measurements affected

<!-- Name any ADR (D1…D29) or docs/18 row this changes, or "none". -->

## How tested

<!-- Commands run; prefer mock-only / offline. Paste result summaries, not secrets. -->
