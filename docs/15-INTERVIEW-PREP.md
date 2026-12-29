# 15 · Interview prep (defend every decision)

Short answer sketches; expand with your own measured numbers once you have them.

## Architecture
- **Why a gateway instead of a library in the agent?** One enforcement point for RBAC, retries and cost control; works with any client that can change its base URL; language-agnostic. Cost: one extra hop (measured in M5b).
- **Why Go + Python?** Go for the concurrent streaming hot path; Python only for embedding/retrieval, which runs once per task (D10).
- **Why Postgres and not Pinecone/Qdrant/Elasticsearch?** At 10²-10³ tools, one transactional store keeps RBAC and the index consistent, in one query. A dedicated store pays off around 10⁶ vectors or heavy write load (D9, D13).
- **Redis vs Postgres?** Hot, temporary, key-addressed data with TTLs vs durable, queried data (D22).
- **Why is the gateway history-stateless?** Clients already send the full history; a second copy invites divergence. Redis keeps only what the client can't (refs, task tool sets) (D24).

## Retrieval
- **Why hybrid and why RRF?** Lexical catches exact names/rare terms; vectors catch paraphrases. RRF fuses ranks without calibrating score scales; k = 60 damps the top-rank dominance. Measured in M1.
- **Why BM25 over ts_rank_cd?** IDF + length normalization matter for short descriptions (D9).
- **How can RBAC never leak?** The predicate is in every CTE, the role comes from server config, the gateway intersects again, and a property test checks every role bit (T1, M10).
- **Filtered ANN pitfall?** HNSW filters after the index scan, so a selective filter can return fewer than k rows; we use an exact scan at this N; at scale, iterative scans or partitioning (D13).
- **How did you label ground truth?** LLM-generated, 30 hand-checked, agreement reported (D16).

## Context engineering
- **Per-task vs per-turn?** Cache-prefix stability vs selection freshness; measured with four strategies (D1).
- **What is stable-prefix ordering?** Deterministic tools → static system → history; volatile data never in the prefix; prefix hash tracked.
- **Why content-addressed refs?** The same output resent every turn maps to the same bytes, so the prefix stays stable and storage is deduplicated.
- **What if the model needs the full output?** Bounded `flux_deref` with a path and max_chars; max 2 hops (D12).

## Reliability
- **Why fail over only before the first byte?** After that, switching duplicates or garbles output. Per upstream call, so later deref hops can still switch (D11).
- **What counts as a breaker failure?** 429, 5xx, connection error, TTFT timeout; not 400/401/422 (03 §3.5).
- **Why your own breaker?** Small, testable with a fake clock, and I can explain every transition (D23).
- **What is the failover tax?** First post-failover turn is cold: extra tokens, latency and dropped provider-specific blocks (D2, M7).
- **How do you avoid goroutine leaks on cancellation?** Every upstream stream takes a ctx; the router cancels losers; a test checks the goroutine count.

## Evals
- **Why no LLM-as-judge?** Ground truth exists for every primary metric; a judge adds cost, noise and self-preference bias. Used only for free-text quality, calibrated (D20).
- **How do you make benchmark numbers trustworthy?** Seeds, config hash, git SHA and trace ID per row; raw rows kept; labels for synthetic/mock/real and N (D8).
- **What would you do with a paid budget?** Repeat M2-M4 on frontier models with real prompt caching to measure cached-token savings directly.

## Behavioral hooks
- "Tell me about a design you changed after measuring." → whichever strategy or retrieval mode lost in your data.
- "A time you said no to scope." → semantic cache (D6) and v2 list.
