# Appendix B — One-page cheat sheet

## Headline numbers (all from [docs/18](../18-MEASUREMENTS-LOG.md))
- **Retrieval:** hybrid recall@5 **0.683**, MRR **0.538** — best of 5 modes.
- **Selection F1:** per_task **0.633** vs full_catalog **0.211** at N=6 — *directional*
  (Wilson CIs overlap; scaled test **pending D29**).
- **Token reduction:** **14.3×** per turn (**17.7×** per task), per_task vs full_catalog.
- **Completion:** Gemini per_task **3/6** (0.50) vs full_catalog **1/6** (0.17).
- **Security:** unauthorized-tool visibility **0** across 150×4 roles×5 modes.
- **Gateway overhead:** p50 **1.13 ms** (passthrough) / **2.71 ms** (per_task) at 25 rps.
- **Real turn latency (Groq):** p50/p95 **515.8 / 1398.5 ms**.
- **Failover tax:** cold−warm prompt-eval **1157.3 ms** (cold/warm reported separately).
- **Implicit cache (streaming):** warm **94/95** cached vs cold **0/103**.
- **Hedge tail:** gap rule cut P(TTFT>100ms) **4.00% → 0.00%** (Holm p=2.7e-12), ships OFF.
- **D29 scored run:** **pending** — runner + verdict built and committed before any data.

## One-liners (the "why")
- **Per-task selection (D1):** freeze the tool set per task → stable prefix → cache hits;
  a `search_tools` escape covers a miss.
- **Offload + deref (D12):** big tool results → `ref://` pointer + projection; model pulls
  the full value back through a bounded loop, **max 2 hops**.
- **Failover before first byte (D11):** a clean error beats garbled/duplicate output.
- **History-stateless (D24):** client owns the transcript; Redis = working set only; any
  upstream can serve the next turn.
- **Own circuit breaker (D23):** ~100 lines, injected clock, every transition tested.
- **No LLM-as-judge (D20):** deterministic world-state scoring; caught a model narrating a
  read it never did.
- **RBAC in SQL (D13/D25):** role-mask predicate in every CTE, not a post-filter.
- **CRN (E35):** shared per-request nonce → FNV-1a → **splitmix64** finalizer → paired
  McNemar; the finalizer fixed clustered draws.
- **Pre-registration (D8/D29):** hypotheses/tests/thresholds fixed before data; every
  number traces to a clean-tree result file (`check_numbers.py` enforces).

## Shape of the system
Client → **gateway (Go)**: select tools (Tool-RAG) → compile canonical prefix → offload big
results → route (breaker + TTFT timer, failover pre-first-byte) → transpile to the
provider's wire format. **retrieval-py (Python/FastAPI)**: fastembed ONNX bge-small +
BM25 (ParadeDB) + pgvector, fused by RRF. **flux-bench (Python)** drives it and scores
deterministically.
