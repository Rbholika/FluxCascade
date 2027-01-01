# 06 · Architecture decision records (ADRs)

Format: **Status** · Context · Decision · Consequences · Measured by · Interview defense.
Statuses: *Accepted*, *Proposed* (needs Ritwik's OK), *Superseded*.
Any deviation from an Accepted ADR is proposed in chat first and then recorded here as a new ADR.
Incidents that tested these decisions are logged in [`INCIDENTS.md`](INCIDENTS.md); high-value ones are cross-referenced by ID below.

---
### D1 · Select tools per task, not per turn
**Accepted.** Context: Anthropic caches the prefix in the order tools → system → messages, so a tool list that changes every turn invalidates the cache, and other providers' prefix caching works the same way. Decision: tools are selected when a task starts and frozen for it; alternative `core_plus_search` = stable core set + `search_tools` meta-tool. Consequences: a selection miss lasts the whole task; mitigated by `search_tools`. Measured by: M2, M3, M4 across `per_turn` / `per_task` / `core_plus_search` / `full_catalog`. Defense: "Retrieval accuracy and cache stability pull in opposite directions; I chose the task as the unit and measured the tradeoff instead of guessing."

### D2 · Failover can't carry a provider's server-side cache
**Accepted.** Context: a prompt cache lives inside one provider. Decision: canonical state keeps conversation and tool-call semantics correct; the first turn after failover is cold. Consequences: we report a "failover tax" and never claim cache preservation. Measured by: M7. Incidents: [INCIDENTS](INCIDENTS.md) E1 (a failover accidentally hit the warm cache — the reason for D27). Defense: "Correct-but-cold beats fast-but-wrong; I quantified the cost."

### D3 · Scorer interface with heuristic fallback; Jev optional
**Accepted.** Context: an external routing model's API may change or be unavailable. Decision: Go `Scorer` interface; implementations in order: heuristic → local small model (Ollama) → Jev (only if free access exists and its docs are verified). Consequences: the project is complete without any external scorer. Measured by: M9 (stretch). Defense: "Depend on an interface, not a vendor."

### D4 · Real speculation with cancellation
**Accepted (stretch).** Decision: the Tier-1 draft and the scorer run concurrently in goroutines; the draft is cancelled via `context` if the scorer picks the frontier tier; the draft is buffered until the decision. Consequences: wasted draft tokens on a frontier verdict; measured. Measured by: M9. Defense: "Latency hiding with bounded waste, and cancellation propagates to the HTTP request."

### D5 · Retrieval latency includes query embedding
**Accepted.** Decision: report end-to-end retrieval latency (embed + SQL + fusion + network hop), with each component separate. Measured by: M5. Defense: "SQL-only latency hides the dominant cost."

### D6 · No semantic cache in v1
**Accepted.** Context: a semantically similar request can need a different tool call; replaying a cached mutating action is dangerous. Decision: no response caching of any kind. Defense: "The failure mode is a wrong action, not a slow answer."

### D7 · Benchmark data = real MCP schemas + labeled synthetic distractors
**Accepted.** Decision: tools extracted from public MCP servers (with source URL + license) plus generated near-duplicate distractors flagged `synthetic`. Defense: "Real schemas for realism, synthetic distractors for difficulty, and every row says which it is."

### D8 · Integrity rule for numbers
**Accepted.** Decision: every published number comes from flux-bench output and is labeled "on a synthetic N-task benchmark", with mock/real and N. Draft-doc percentages are hypotheses. Defense: "Every number links to a results file and a commit."

### D9 · BM25 via ParadeDB `pg_search` + pgvector, fused with RRF (k = 60)
**Accepted** (confirmed by Ritwik, STEP-01). Image pinned `paradedb/paradedb:0.28.4-pg18`; verified on first boot that it ships both `pg_search` 0.28.4 and `vector` (pgvector) 0.8.7. Note: `pg_search` is AGPL-3.0 — matters only if the image is redistributed (Day-7 README check). The pgvector/pg16 fallback in this ADR remains the documented escape hatch. Context: Postgres `ts_rank_cd` isn't BM25 (no IDF, different length normalization); tool descriptions are short and rare terms matter. Decision: BM25 + vector, fused with RRF; keep `ts_rank_cd` as a mode for the ablation. Fallback if rejected: Postgres 16 + pgvector with `fts` as the lexical mode, and stop calling it BM25. Measured by: M1 four-way ablation (fts, bm25, vector, hybrid). Defense: "IDF is why BM25 wins on short documents, and I measured it."

### D10 · Context compiler in Go; Python only embeds and retrieves
**Accepted.** Decision: compile on the hot path in Go; retrieval-py is called once per task (or on `search_tools`). Defense: "Python for the ML ecosystem off the hot path, Go for the request path."

### D11 · Failover only before the first byte is forwarded
**Accepted.** Decision: failover is allowed until the first event from an upstream call has been written to the client; after that, errors go to the client. Per-upstream-call rule: a later deref hop can fail over again. Proven in `spikes/ttft/` (vet + race clean). Defense: "Duplicate or garbled output is worse than an error the client can retry."

### D12 · `flux_deref` is a bounded loop inside the gateway (max 2 hops)
**Accepted.** Context: the client doesn't know about refs. Decision: the gateway resolves deref calls itself; each hop is a span; there's a hard cap. Defense: "Bounded agency at the infra layer: no unbounded loops on someone else's budget."

### D13 · Exact vector scan, no ANN index, `bigint` role mask
**Accepted.** Context: an HNSW scan applies filters after the index scan, so a selective RBAC filter can return fewer than k rows; the catalog is ~10² to 10³ rows. Decision: exact scan; the RBAC predicate is in every CTE; at most 64 roles. Usable role bits are 0..62: Go holds the mask in `uint64` but Postgres `bigint` is signed, so bit 63 is reserved to keep both representations equal (enforced in config validation). At-scale path: pgvector iterative index scans (VERIFY) or partitioning by role. Proven in `spikes/hybrid_rrf_rbac.sql`. Measured by: M5, M10. Incidents: [INCIDENTS](INCIDENTS.md) C3 (the sign-bit / default-bind fix), B8 (a false "ANN tie-breaking" claim removed — there is no ANN). Defense: "At this N an exact scan is both correct and fast; I know the failure mode of filtered ANN."

### D14 · Transpiler scope: text, tool calls, tool results, schemas, system prompts
**Accepted.** Not supported: images, audio, thinking blocks (dropped, counted in the failover tax), provider caching fields. Unsupported input → 400, never silently dropped. Incidents: [INCIDENTS](INCIDENTS.md) C2 (non-stream tool calls were once dropped), F2 (Groq gpt-oss reasoning structurally dropped — undocumented field, deferred). Defense: "A narrow, fully tested contract beats a wide, leaky one."

### D15 · Test the caching tradeoff below and above the minimum cacheable size
**Accepted.** Decision: bench scenarios at tool-set sizes below and above each provider's minimum cacheable prefix (VERIFY minimums per provider). Measured by: M3, M4, `prefix_hash` stability. Defense: "Small prompts can't be cached at all, so a cache benefit only shows above that threshold."

### D16 · Labeled query set with a human check
**Accepted.** Decision: ~150 LLM-generated queries (Gemini free tier), labeled synthetic, gold tool names attached; Ritwik hand-checks a random 30; agreement rate reported next to M1/M2. Defense: "I validated my labels before trusting my metric."

### D17 · Free-only providers
**Accepted.** Decision: Groq free tier = primary (OpenAI format); Ollama ≥ 0.14.0 local = backup (Anthropic Messages format); Gemini free tier = eval runs. Model names in config. Real free-tier 429s are used as a real chaos source. Only synthetic data goes to free tiers. Cost reported as list-price equivalent. Defense: "$0 and still a real multi-provider, multi-format failover."

### D18 · What we index per tool
**Accepted.** Decision: `search_text = name + description + param names`; embedded once at seed time; queries embedded at request time. Defense: "Parameter names carry intent (`repo`, `bucket`, `query`)."

### D19 · Reference agent as the benchmark client
**Accepted.** Decision: flux-bench drives a minimal agent loop (model → tool calls → mock MCP tools → repeat) against the gateway over HTTP; a baseline run calls the upstream through the gateway with `full_catalog`. Defense: "Same agent, same tasks, one variable."

### D20 · No LLM-as-judge for primary metrics
**Accepted.** Context: all primary metrics have deterministic ground truth. Decision: optional judge only for free-text answer quality: Gemini free tier, a different model family from the agent, calibrated on 30 of Ritwik's labels, agreement reported, never a headline number. Incidents: [INCIDENTS](INCIDENTS.md) E14 (world-state scoring caught a model claiming a manifest check it never performed — answer-text grading would not), E11 (a brittle substring match widened deterministically, no judge). Defense: "A judge adds cost, noise and bias; use it only where ground truth doesn't exist, and calibrate it."

### D21 · Low-footprint development setup
**Accepted.** Decision: Compose runs infra only (profiles `core`, `obs`, memory limits); Go/Python run natively in WSL; fastembed ONNX (measured: a 222 MB Python environment, no PyTorch); Ollama only for real-provider steps; mocks by default. Defense: "Reproducible on an ordinary laptop."

### D22 · Redis = working set, Postgres = system of record
**Accepted.** Decision: task tool sets, refs and snapshots in Redis with TTLs and an LRU cap; catalog, RBAC and embeddings in Postgres. Defense: "Hot, temporary, key-addressed data vs durable, queried data."

### D23 · Own circuit-breaker implementation
**Accepted.** Context: the breaker logic is an interview topic and small (~100 lines). Decision: implement in `internal/breaker` with an injected clock; no library. Defense: "I can explain every state transition because I wrote and tested it."

### D24 · History-stateless gateway; Redis holds session metadata, not the transcript
**Accepted** (Ritwik, STEP-09; refines the original "canonical session state in Redis"). Context: OpenAI chat and Anthropic messages clients send the full history every request. Decision: the gateway converts the history it receives to canonical form on every request (that's what makes failover correct); Redis stores task tool sets, refs and the last compiled snapshot. Consequences: no transcript divergence between client and gateway; failover works even if Redis loses a session (only refs and task sets are lost, and those can be rebuilt). Defense: "The client already owns the transcript; a second copy is a consistency bug waiting to happen."

### D25 · API key → role mask on the server side
**Accepted.** Decision: the role mask comes only from server config keyed by API key (constant-time comparison); no client-supplied role header. Measured by: M10 + an auth test. Defense: "Authorization data never comes from the caller."

### D26 · Go module directive is 1.26 (was planned as 1.23)
**Accepted** (Ritwik, STEP-04). Context: the original plan pinned the `go.mod` directive at 1.23. The OpenTelemetry OTLP/HTTP trace exporter (`otlptracehttp` v1.48) transitively requires `github.com/grpc-ecosystem/grpc-gateway/v2 v2.34.0` and `golang.org/x/net v0.63.0`, both of which declare `go 1.26.0` as their minimum, so `go mod tidy` forces the directive to 1.26 — there is no 1.24/1.25 middle ground with these versions. Decision: bump the directive to 1.26 and keep current OTel. Consequences: contributors and CI need Go ≥ 1.26 (CI already selects it via `go-version-file: gateway-go/go.mod`); preflight still passes (checks ≥ 1.23). Alternatives rejected: pinning an older coordinated OTel/grpc/x-net set (fragile, older OTel), or hand-writing an OTLP/HTTP-JSON exporter to avoid the deps (custom code to maintain). Incidents: [INCIDENTS](INCIDENTS.md) A6 (the forced bump), C4 (OTLP `localhost`→IPv4 loopback fix). Defense: "I kept the tracing stack current and let one explicit toolchain bump absorb its transitive requirements, instead of freezing observability deps or maintaining a bespoke exporter."

### D27 · Failover-tax runs must control the backup's prompt-cache state
**Accepted** (Ritwik, STEP-14 real smoke). Context: in the live smoke the forced Groq→Ollama failover hit Ollama's llama.cpp prompt cache (`f_sim 1.000`, 1094/1095 tokens cached, prompt-eval **36 ms** vs **732 ms** cold) because the immediately-preceding call shared the same prefix. A naive failover-tax number would therefore understate the real cost (a true failover usually lands on a cold backup). Decision: flux-bench failover scenarios **control the backup's cache state explicitly** — measure **cold** (fresh backup slot / distinct prefix) and **warm** (shared prefix) separately and **report both**, never a single blended number. Consequences: the scenario config records `backup_cache: cold|warm`; the budget/latency rows carry it. Incidents: [INCIDENTS](INCIDENTS.md) E1 (the warm-cache hit that motivated this), E3/E4/E5 (model-load, warm-up prefix, nonce placement), E8 (original log capture). Defense: "The failover tax depends on whether the backup is warm; I report cold and warm separately instead of quoting whichever the harness happened to produce."

---
## Measurements log
Moved to `18-MEASUREMENTS-LOG.md`.
