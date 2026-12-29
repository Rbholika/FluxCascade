# STEP 19 (stretch): Ollama scorer; Jev only if free and verified
**Day 6 · 60 min · depends on: STEP-18 · VERIFY: V13 (Jev)**

## a) Goal and why it matters
Prove the interface pays off: swap scorers by config (D3). Interview angle: "How do you avoid vendor lock-in?" → depend on interfaces; every implementation is benchmarked against the heuristic.

## b) Files
`gateway-go/internal/scorer/ollama.go` (+ test), optionally `gateway-go/internal/scorer/jev.go` (+ test), config.

## c) CODING-AGENT PROMPT
```
Implement STEP 19 of FluxCascade. Read CLAUDE.md, docs/06-DECISIONS.md D3, docs/08-PROVIDERS.md V3, V4, V13.

Requirements:
1. OllamaScorer: asks the local small model to classify the request as cheap or frontier using a fixed prompt and a constrained output (tool call or strict JSON; validate and fall back to the heuristic on any parse error or timeout). Only a compact feature summary of the request is sent, not the whole history.
2. Jev: FIRST ask me whether I have free access. If not, skip and write "skipped: no free access" in docs/06 D3. If yes, read the official TypeSafe docs (V13), cite the URLs, implement JevScorer strictly from them, never from memory, with the same fallback behavior; key from env; no real data.
3. Config: FLUX_SCORER=heuristic|ollama|jev.
4. Tests with httptest fakes for each scorer; fallback paths.
5. Run make bench SCENARIO=cascade for each available scorer (mock upstreams for tiers; the scorer itself is real for Ollama).

Acceptance criteria: scorers swap by config; cascade results exist per scorer with N.
```

## d) Verification
```bash
make test
FLUX_SCORER=ollama make bench SCENARIO=cascade
```

## e) Defend-it
- *Why constrain the scorer's output?* Free-form text breaks parsing; fallbacks keep the gateway up when the scorer misbehaves.
- *How do you decide a scorer is worth it?* It must beat the heuristic on M9 (quality held, less waste or latency) with N stated.
- *Why skip Jev if access isn't free?* $0 constraint; the interface already shows the design.

## f) Commit and report
`feat(gateway): pluggable model scorers with heuristic fallback` · Paste back: cascade tables per scorer.
