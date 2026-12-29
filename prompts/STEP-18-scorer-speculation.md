# STEP 18 (stretch): Scorer interface, heuristic scorer, concurrent speculation
**Day 6 · 90 min · depends on: STEP-14, STEP-17 (only start if STEP-17 is done)**

## a) Goal and why it matters
Latency hiding with bounded waste (D3, D4). Interview angle: "How do you cancel in-flight work in Go?" → context propagation all the way into the HTTP request, verified by a test.

## b) Files
`gateway-go/internal/scorer/{scorer.go,heuristic.go}` (+ tests), `gateway-go/internal/router/cascade.go` (+ tests), config, bench scenario `cascade` enabled.

## c) CODING-AGENT PROMPT
```
Implement STEP 18 of FluxCascade. Read CLAUDE.md, docs/03-LLD.md §3.3 (Scorer), §3.12, docs/06-DECISIONS.md D3, D4, docs/07-BENCHMARK-SPEC.md M9.

Requirements:
1. scorer.Scorer interface + Decision type per §3.3. HeuristicScorer: features from the canonical request only (number of tools sent, presence of tool results, conversation length, user-message length, keyword lists from config); rules in config; returns cheap|frontier with a reason.
2. Cascade (enabled by config): tiers = cheap provider/model and frontier provider/model (both free; e.g., a small and a large Groq model, or Ollama as cheap). Run the cheap draft and Score concurrently (errgroup or goroutines + channels); the draft is buffered (not forwarded) until the decision or a scorer budget (config ms) expires (then the heuristic decides). Frontier → cancel the draft ctx and Route to the frontier; cheap → flush the buffer and continue streaming. Record flux.cascade.decision, flux.cascade.draft_wasted_tokens, decision latency on spans.
3. The cascade composes with the router (each tier uses Route, so breakers/failover still apply) and with the deref loop.
4. Tests: concurrency (both paths), cancellation actually stops the draft (goroutine check + mock sees ctx cancel), scorer timeout → heuristic, -race clean.
5. Enable the cascade scenario in scenarios.yaml (mock first).

Acceptance criteria: tests green; make bench SCENARIO=cascade (mock) writes rows with decision and wasted-token fields.
```

## d) Verification
```bash
make test && make bench SCENARIO=cascade
```

## e) Defend-it
- *Why buffer the draft instead of streaming it?* Streaming it would make a frontier decision impossible without violating the first-byte rule (D11).
- *What's the cost of being wrong?* Wasted draft tokens on frontier decisions; measured as M9.
- *Why a heuristic first?* Zero-dependency baseline; any model scorer must beat it to justify itself.

## f) Commit and report
`feat(gateway): speculative cascade with heuristic scorer` · Paste back: test output + cascade summary.
