# STEP 20 (stretch): SSE secret-redaction guard
**Day 6 · 60 min · depends on: STEP-12**

## a) Goal and why it matters
Stop secrets leaking through streamed output even when split across chunks. Interview angle: "Why is streaming redaction harder than batch?" → a match can straddle chunk boundaries; you need a tail window and must not emit it early.

## b) Files
`gateway-go/internal/redact/{redact.go,patterns.go}` (+ tests, fuzz test), wiring as a response-stream middleware, config.

## c) CODING-AGENT PROMPT
```
Implement STEP 20 of FluxCascade. Read CLAUDE.md, docs/03-LLD.md §3.13, docs/12-SECURITY.md T4.

Requirements:
1. redact.Stream: wraps the canonical event stream for text deltas (and tool-call arguments before they go to the client); keeps a tail of maxPatternLen-1 runes; scans tail+chunk with the configured regex set; replaces matches with [REDACTED:<kind>]; emits all but the new tail; flushes at done. Patterns live in config with a short comment each; include a generic high-entropy rule only if it has an allowlist to avoid false positives.
2. Bound memory (cap on tail and pattern length); work on runes, not bytes.
3. Tests: every split offset of a secret across two and three chunks is redacted; no false positives on a corpus of normal text and code; a Go fuzz test (FuzzRedact) asserting no secret from the seed list survives any chunking; latency overhead per chunk measured in a benchmark (go test -bench) and logged as an environment fact.
4. Enable via FLUX_REDACT=1; span attr flux.redactions.

Acceptance criteria: tests + fuzz (short run) green; enabling it doesn't change output for clean text.
```

## d) Verification
```bash
make test
(cd gateway-go && go test ./internal/redact -run=^$ -fuzz=FuzzRedact -fuzztime=30s)
(cd gateway-go && go test ./internal/redact -bench=. -benchmem)
```

## e) Defend-it
- *Why hold back a tail?* A secret's first half can arrive in chunk N and the rest in chunk N+1; emitting chunk N fully would leak the first half.
- *What's the latency cost?* At most the tail window of characters is delayed; measured by the benchmark.
- *Why fuzz?* Chunk boundaries are adversarial input; fuzzing explores splits you didn't think of.

## f) Commit and report
`feat(gateway): streaming secret redaction across chunk boundaries` · Paste back: fuzz + bench output.
