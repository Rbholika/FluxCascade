# 16 · 3-minute demo script

| Time | Show | Say |
|---|---|---|
| 0:00-0:20 | README hero diagram | "Agents with many tools waste tokens and pick the wrong tool, and provider hiccups break them. FluxCascade fixes both and measures it." |
| 0:20-0:50 | Terminal: `make up && make run-*`, then the reference agent on one task with `full_catalog` | "Baseline: every tool schema goes upstream." Point to `X-Flux-Tools-Sent`. |
| 0:50-1:20 | Same task with `per_task` | "Tool-RAG per task: [N] tools instead of [M], same answer." Point to the tokens line from the agent output. |
| 1:20-1:50 | Start the chaos profile `ttft-spike` on the primary; run again | "Primary misses the TTFT SLA, so we fail over before the first byte." Show `X-Flux-Failover: 1` and the Jaeger trace with two attempts. |
| 1:50-2:20 | Jaeger: offload + deref spans | "Large tool output becomes a ref; the model dereferences only the slice it needs, max two hops." |
| 2:20-2:50 | README results tables | "Every number comes from flux-bench on a synthetic benchmark; here's the failover tax we pay." |
| 2:50-3:00 | Decisions doc | "All decisions and tradeoffs are in ADRs." |
Prep: pre-seed the DB, warm the embedding model, have Jaeger open, use mocks (no network risk).
