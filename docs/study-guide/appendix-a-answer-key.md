# Appendix A — Answer key (Learning Guide self-checks)

Answers to every self-check question in the Learning Guide (Part 3), in order. No number
here is new: all trace to the measurements log.

## §1 — The problem
1. **Why does resending every schema hurt *selection*, not just cost?** A big tool list adds
   distractors, not just input tokens. The model must pick the right tool among many
   near-duplicates, and long contexts degrade mid-context attention ("lost in the middle"),
   so selection accuracy falls — tool *confusion*, not only spend. Directional evidence:
   per_task F1 0.633 vs full_catalog 0.211.
2. **What breaks when you fail over mid-response?** Once text or tool-call deltas are
   forwarded, switching upstream yields duplicated or garbled output and inconsistent
   tool-call formats the client can't reconcile. So failover is allowed only *before the
   first forwarded byte* (D11); after that, the error goes to the client.
3. **What is the unit of tool selection, and why not the turn?** The **task** — the tool set
   is frozen for the whole task. Freezing per task keeps the prompt prefix stable so the
   provider's prefix cache can hit; reselecting per turn changes the prefix each turn and
   breaks the cache (D1/D10). A `search_tools` escape hatch covers a selection miss.

## §2 — A request's lifecycle
1. **Where is the tool set frozen, and for how long?** In the gateway's selection step, for
   the whole task (all its turns) — not per turn (D1).
2. **Why recompile canonical form every request instead of caching it?** The gateway is
   history-stateless (D22/D24): the client owns the transcript. A server-side copy could
   diverge (a consistency bug) and would pin the session to one upstream, breaking
   cross-provider failover. Recompilation is sub-millisecond (overhead 1.13 / 2.71 ms p50).
3. **What two things are scored at the end of a task?** Tool-selection **F1** (the tools the
   model actually called vs gold, equivalence-group aware) and task **completion** (the
   world-state final-state assertion). Deterministic — no LLM-as-judge (D20).

## §3 — The components
1. **Which language owns the hot path, and why?** **Go** (`gateway-go`) owns the request
   path — streaming, routing, breaker, transpile, offload — for predictable latency, easy
   concurrency (goroutines), and `-race` testing. **Python** (`retrieval-py`) does
   embeddings and retrieval, off the hot path.
2. **Why is the gateway history-stateless, and what does Redis hold instead?** So any
   upstream can serve the next turn (failover correctness) and no divergent second copy of
   history exists. Redis holds only the **working set** — offload refs and session scratch —
   never the message history (D24).
3. **Why must RBAC be inside the SQL rather than a filter on the results?** A post-filter
   leaks: the unauthorized tool is still retrieved, ranked, perhaps silently truncated out
   of the top-k, and could be sent. A role-mask **predicate in every CTE** means an
   unauthorized tool is never even a candidate — measured unauthorized visibility **0**
   (D13/D25).

## §4 — Decisions
1. **Which decision does the whole D29 benchmark exist to test?** **D1** — select tools per
   task instead of sending the full catalog. D29 scales that central claim to a
   pre-registered paired test.
2. **Why "own circuit breaker" rather than a library?** It is ~100 lines, every transition
   (closed / open / half-open) is explainable and tested with an **injected clock**, and it
   keeps a third-party dependency off the hot path (D23).
3. **What does D8 forbid, concretely?** Inventing numbers. Every performance, cost or
   accuracy figure must already exist in [docs/18](../18-MEASUREMENTS-LOG.md), from a
   committed clean-tree result file; everywhere else you write `TBD` / `pending`.
   `check_numbers.py` fails the build otherwise, backed by the dirty-tree and
   published-wins guards.

## §5 — Statistics
1. **Why exact rather than normal-approximation Wilcoxon at N=24?** At small N with many
   tied differences, the normal approximation to the signed-rank distribution is
   inaccurate; the exact sign-flip permutation distribution gives a correct p-value.
2. **What is a "discordant pair", and why is it all McNemar counts?** A task that completes
   in one arm but not the other. Concordant pairs (both succeed or both fail) say nothing
   about *which* arm is better, so McNemar conditions on the discordant pairs:
   p = P(X ≥ b) for X ~ Binomial(n, ½) over the n discordant pairs.
3. **Why did the hedge verdict move from a bootstrap-p99 gate to a tail-exceedance
   proportion?** At n=1000 the p99 sat on a bimodal mass boundary, so its bootstrap CI was
   unstable (E34). A pre-registered tail-exceedance proportion, P(TTFT>100ms), has a stable
   Wilson CI and still captures the tail — off 4.00% → gap 0.00%.

## §6 — Glossary / wrap-up
1. **Define "failover tax" in one sentence.** The extra cost — prompt-eval time and tokens —
   on the first turn after a cross-provider failover, because the new provider's prompt
   cache is cold and must re-read the prefix (cache component 1157.3 ms; D27).
2. **What does the grounding gate prevent?** Fabricated gold — it rejects any expected
   answer / posted message / SQL-row value not traceable to the prompt or to data the agent
   actually **read** (write-tool echoes excluded), which killed the circular oracle (E45).
3. **What does pre-registration buy that post-hoc analysis can't?** It fixes hypotheses,
   tests, directions, thresholds and exclusions **before** seeing data, so the result is
   confirmatory rather than the product of metric-shopping. Post-hoc p-values on
   scorer-tuned data are not inferential (D8/D29).
