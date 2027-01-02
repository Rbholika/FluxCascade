# Appendix C — Night before the interview

One calm page. Don't cram the numbers; rehearse the *story* and the *honesty*.

## The 30-second story
"FluxCascade is an AI gateway and MCP tool virtualizer. Agents with many MCP tools resend
every schema each turn — that's token bloat *and* tool confusion — and failing over between
providers breaks provider caching and tool-call formats. FluxCascade selects the right
tools per task, offloads large tool outputs behind pointers, and fails over only before the
first byte. It's a measured prototype: every number traces to a committed result file, and
the central claim is being re-tested under a pre-registered benchmark (D29)."

## Three things to nail
1. **The problem is selection, not just cost.** Big catalogs add distractors; long contexts
   lose the middle. That's why per-task selection, not just compression.
2. **Correctness of failover comes from being history-stateless.** The client owns the
   transcript, so any upstream can take the next turn — and you only fail over before the
   first forwarded byte.
3. **The discipline is the point.** Deterministic scoring (no LLM judge), pre-registration,
   `check_numbers.py`, and an incident log of every way a number could have been quietly
   wrong.

## Say it honestly (limitations, unprompted)
- The N=6 selection result is **directional**, not significant — the Wilson intervals
  overlap. That's why D29 exists; the scored run is **pending**.
- Numbers are on **synthetic** tasks and **free-tier** models; the gateway overhead is over
  a **zero-TTFT mock**, so it's a floor, not production latency.
- Hedging ships **OFF** for real providers — on a cache-friendly provider the cache win
  dominates; hedging is for backends without implicit caching.
- No cross-gateway benchmark, no cost figures (list price TBD), cascade/scorer not built.

## If asked about X, reach for Y
- *"Is per-task actually better?"* → 0.633 vs 0.211 F1, **directional**, 14.3× fewer tokens;
  pending D29 for significance.
- *"How do you know the eval is honest?"* → deterministic world-state scoring; the circular
  oracle (E45) and the post-hoc relabel (E32) are in the incident log, caught in review.
- *"Biggest bug you caught?"* → pick one STAR story (E34 censored tail, E37 shared warmth,
  E45 circular oracle) and tell detection → fix → lesson.
- *"What would you do next?"* → run D29, then add the cascade tier and a real-provider
  prompt-cache measurement.

## Final reminder
A "no effect" is a measurement to explain, not an explanation to assume. That sentence is
the whole project.
