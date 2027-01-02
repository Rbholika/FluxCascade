# 10 · Test strategy

| Layer | What | Tooling | Gate |
|---|---|---|---|
| Unit (Go) | breaker transitions with a fake clock; router failover paths; compiler determinism; offload projection; deref hop cap; redact cross-chunk | `go test -race`, table-driven | `make test` |
| Golden (Go) | transpiler round trips OpenAI ↔ canonical ↔ Anthropic; SSE encode/decode | `testdata/*.json`, `-update` flag | `make test` |
| Unit (Py) | RRF fusion math; mode switching; timings present; input validation | pytest | `make test` |
| Property | **RBAC: for every role bit and every seeded tool, retrieval never returns a tool outside the mask; gateway never sends one upstream** | pytest + Go test | `make test` (M10 must be 0) |
| Contract | gateway ↔ mock upstreams in both formats; gateway ↔ retrieval-py schema | Go integration tests with `-tags=integration` | `make test-int` (needs `make up`) |
| Chaos | 429 storm, TTFT spike, mid-stream cut with fixed seeds; asserts failover happens only before first byte | flux-bench `all-mock` | `make bench SCENARIO=all-mock` |
| Real smoke | one request per real provider, opt-in | `make smoke-real` | manual, budget-guarded |
| Load (light) | a few hundred mock requests for P50/P95, concurrency 8 | flux-bench | manual |
| D29 eval pipeline (Py) | task generation prompt + grounding gate (E45) + oracle replay + leak/dup flags; the D29 runner (ABBA order, budget stop, frozen-set refusal) and verdict (exact Wilcoxon/McNemar/Holm, >20%→INVALID) — all mock/synthetic, no real calls | `evals/tests/test_taskgen.py`, `test_taskaudit.py`, `test_gen_tasks.py`, `test_d29.py` | `make test` |

Rules: no network in unit tests; time is injected; seeds fixed; a failing RBAC property test blocks everything else.

**Live agent integration tests** (`evals/tests/test_agent.py::test_task_end_to_end_mock`, mirrored in `retrieval-py/tests`): these drive the reference agent against a **running** gateway and are gated by `_gateway_up()` (`127.0.0.1:8080`) — they **skip** in the standard `make test` when no gateway is up. When run, they need (a) the gateway configured with the **full role-key set** (`sk-developer`/`sk-sre`/`sk-admin`/`sk-analyst`/`sk-all` → role masks 1/2/4/8/15) so per-task roles authenticate, and (b) a **mock upstream that scripts the task's expected tool calls**. Pointed at an ad-hoc gateway (partial key set, or a mock that returns no tool calls) they fail with 401s or `tool_calls_per_turn=[[]]` assertion misses — an environment gap, not a code regression (reproducible on a clean checkout). Run them via the full integration setup, not the unit gate.

## Must-have test cases (checklist)
- [ ] Breaker: closed→open after N failures; open rejects; half-open allows exactly one probe; probe success closes; `Retry-After` extends cooldown
- [ ] Router: TTFT timeout → next provider; 429 before first byte → next; error after first byte → client error, no switch; all fail → 503 with attempts
- [ ] Router: cancelled upstream context actually stops the mock stream (goroutine leak check)
- [ ] Compiler: same input → byte-identical prefix; tool order independent of input order; volatile fields never in the prefix
- [ ] Offload: below threshold untouched; above → ref + projection; same content → same ref; cross-session deref → not found
- [ ] Deref: 0, 1, 2 hops; limit reached → note; mixed deref + client calls
- [ ] Transpiler: system, multi-tool-call turn, tool result with error, consecutive same-role merge, unsupported block → 400, thinking block dropped + counted
- [ ] Auth: unknown key 401; role from config only; header spoofing ignored
- [ ] Degradation: Redis down → per_turn fallback + no offloading, flagged; retrieval-py down at task start → 503
- [ ] Retrieval: each mode returns ≤ k; deterministic tie-break; timings present; role_mask 0 → 400
