# Concept mastery

The ideas behind FluxCascade, each tied to where it lives in the repo, why it was chosen,
how it was measured, the pitfall it hit, and how to defend it in an interview.

**Verification.** Every "where" cites a file, an ADR ([06-DECISIONS](06-DECISIONS.md)),
or a commit; every measured number cites a [docs/18](18-MEASUREMENTS-LOG.md) row; every
pitfall links an [INCIDENTS](INCIDENTS.md) ID. Papers are cited by title/author/year only
(no URL unless the repo already has one). Where a concept is **not implemented** (stretch)
it says so.

**Diagrams.** The visual companions to these concepts are Mermaid diagrams in the design
docs, each element traceable to a file path: system context / containers / deployment /
data-flow in [02-HLD](02-HLD.md); gateway component, class/UML, circuit-breaker state and
the request sequences (including all-429 → 429 and the Gemini thought_signature round-trip)
in [03-LLD](03-LLD.md); the ER diagram in [04-DATABASE-SCHEMA](04-DATABASE-SCHEMA.md); and
the bench run lifecycle + row-classification state machine in
[07-BENCHMARK-SPEC](07-BENCHMARK-SPEC.md).

## Table of contents
1. [Retrieval & ranking](#1--retrieval--ranking)
2. [Tool virtualization](#2--tool-virtualization)
3. [Context compiler & caching](#3--context-compiler--caching)
4. [Offloading](#4--offloading)
5. [Protocols & transpiling](#5--protocols--transpiling)
6. [Resilience](#6--resilience)
7. [Rate limits & pacing](#7--rate-limits--pacing)
8. [Evaluation methodology](#8--evaluation-methodology)
9. [Observability](#9--observability)
10. [Go engineering](#10--go-engineering)
11. [Local inference](#11--local-inference)
12. [Windows dev environment](#12--windows-dev-environment)
13. [Planned (not implemented)](#13--planned-not-implemented)
- [Interview cheat sheet](#interview-cheat-sheet)

---

## 1 · Retrieval & ranking

### BM25 + IDF via ParadeDB `pg_search`
- **What:** a lexical ranker that weights rare query terms (IDF) and normalizes by document length — strong on short text like tool descriptions.
- **Where:** [D9](06-DECISIONS.md); `bm25` mode in `retrieval-py/retrieval/retrieve.py`; ParadeDB image `paradedb/paradedb:0.28.4-pg18`.
- **Why / rejected:** Postgres `ts_rank_cd` is **not** BM25 (no IDF, different length norm), so it loses on short, rare-term descriptions. Kept `ts_rank_cd` (FTS) only as an ablation mode.
- **Measured:** recall@5 **0.587** ([docs/18](18-MEASUREMENTS-LOG.md)); re-seed range 0.580–0.587 (ParadeDB re-scores on rebuild, [B7]).
- **Pitfall:** [B5] (the FTS baseline was a straw man), [B7] (bm25 isn't deterministic), [B8] (false "ANN tie-breaking" claim).
- **Q:** *Why not just `ts_rank_cd`?* — "It has no IDF; on short tool descriptions the rare discriminating term is exactly what should dominate, and BM25 gives it weight. I measured both." **Q:** *Why did bm25 recall wobble?* — "ParadeDB re-scores on index rebuild, so I report a range, not a false constant."
- **Reference:** Robertson & Zaragoza, *The Probabilistic Relevance Framework: BM25 and Beyond*, 2009.

### Postgres FTS (`ts_rank_cd`)
- **What:** Postgres full-text ranking; the lexical baseline.
- **Where:** `fts_and` / `fts_or` modes, `retrieve.py`.
- **Measured:** `fts_and` recall@5 **0.013** (AND-semantics, weak); `fts_or` **0.527** (fair) ([docs/18](18-MEASUREMENTS-LOG.md)).
- **Pitfall:** [B5] — AND-only was an unfair straw man; `fts_or` added as the honest baseline.
- **Q:** *Why keep a baseline you beat?* — "A real improvement is only meaningful against a fair comparator; `fts_or` is that comparator."

### pgvector + exact scan (no ANN)
- **What:** dense vector similarity over embeddings, scanned **exactly** (no HNSW/IVF index).
- **Where:** [D13](06-DECISIONS.md); `vector` mode; pgvector 0.8.7; `spikes/hybrid_rrf_rbac.sql`.
- **Why / rejected:** an HNSW scan applies filters **after** the index scan, so a selective RBAC predicate can return fewer than k rows. At ~10²–10³ tools an exact scan is correct *and* fast. At-scale path: pgvector iterative index scans or partition by role.
- **Measured:** `vector` recall@5 **0.600**; M5a retrieval latency p50/p95 **41.8 / 52.6 ms** hybrid ([docs/18](18-MEASUREMENTS-LOG.md)).
- **Pitfall:** [B8] — the variance was wrongly blamed on "ANN tie-breaking"; there is no ANN.
- **Q:** *Why no ANN index?* — "Filtered ANN can under-return under a selective RBAC filter; at this N exact scan avoids the failure mode with no latency cost."

### Embeddings: fastembed ONNX, bge-small-en-v1.5, 384-d
- **What:** local CPU embeddings, no PyTorch.
- **Where:** [D18](06-DECISIONS.md), [D21](06-DECISIONS.md); `retrieval-py`; `search_text = name + description + param names`.
- **Measured:** env size **222 MB** (no PyTorch); RSS **222.4 MiB** after load; catalog embedding **3.6–3.7 s** for 258 tools ([docs/18](18-MEASUREMENTS-LOG.md) Environment facts).
- **Q:** *Why not an API embedder?* — "$0 budget and a laptop; ONNX CPU is small and reproducible, and embeddings are off the hot path ([D10])."

### Hybrid fusion: Reciprocal Rank Fusion, k=60
- **What:** combine BM25 and vector rankings by `Σ 1/(k + rank)`, k=60; robust to score-scale mismatch.
- **Where:** `rrf_fuse(...)`, `FLUX_RRF_K=60` (`retrieval-py/retrieval/settings.py`); tests `test_rrf.py`.
- **Measured:** hybrid recall@5 **0.683** (best mode), MRR 0.538; re-seed range 0.683–0.693 ([docs/18](18-MEASUREMENTS-LOG.md)).
- **Q:** *Why RRF over weighted score sums?* — "RRF uses ranks, not raw scores, so I don't have to calibrate two incomparable score scales; k=60 is the standard damping."
- **Reference:** Cormack, Clarke & Büttcher, *Reciprocal Rank Fusion outperforms Condorcet and individual rank learning methods*, 2009.

### RBAC bitmask inside every SQL CTE (M10)
- **What:** authorization enforced in the query itself — a `bigint` role mask AND-ed in **every** retrieval CTE, so an unauthorized tool can never be a candidate.
- **Where:** [D13](06-DECISIONS.md), [D25](06-DECISIONS.md); `retrieve.py`; role mask from server config keyed by API key (constant-time), never a client header.
- **Measured:** M10 unauthorized-tool visibility **0** across 150×4 roles×5 modes ([docs/18](18-MEASUREMENTS-LOG.md)).
- **Pitfall:** [C3] — the role mask's sign bit (bit 63) is reserved because Postgres `bigint` is signed.
- **Q:** *Why filter in SQL, not after?* — "Authorization is a query predicate; filtering after retrieval risks returning k−fewer rows and leaks existence. M10 proves zero visibility."

### recall@k, MRR, tie-breaking
- **What:** recall@5 = did a gold tool appear in the top 5; MRR = 1/rank of the first gold hit; ties broken deterministically.
- **Where:** `evals/` scoring; equivalence-aware variants ([B4]).
- **Measured:** every M1 row carries raw and equiv-aware recall + MRR ([docs/18](18-MEASUREMENTS-LOG.md)).
- **Tie-break:** `score DESC, name ASC` in every CTE, `-rrf, name` in fusion — deterministic, so re-runs are byte-equal ([docs/18](18-MEASUREMENTS-LOG.md) footnote).
- **Q:** *Why equivalence-aware?* — "Two GitHub servers ship interchangeable tools ([B4]); crediting any group member stops the metric punishing a correct pick."

## 2 · Tool virtualization

### MCP & tool schemas
- **What:** the Model Context Protocol exposes tools as JSON schemas an agent sends to the model each turn; many servers ⇒ a large, repeated tool list.
- **Where:** real catalog + distractors in `evals/data/`; 258 tools total.
- **Reference:** Anthropic Model Context Protocol (named in [docs/08-PROVIDERS](08-PROVIDERS.md) VERIFY list).

### Tool confusion & the strategies
- **What:** handing a model every schema every turn both bloats tokens and *confuses selection*. Strategies: `full_catalog` (send all), `per_turn` (select each turn), `per_task` (select once, freeze — [D1]), `core_plus_search` (stable core + a `search_tools` meta-tool).
- **Where:** [D1](06-DECISIONS.md); `internal/toolsel`; `run_task.py` strategy choice.
- **Why / rejected:** per-turn selection invalidates the provider prefix cache; the **task** is the selection unit, with `search_tools` as the escape hatch for a miss.
- **Measured:** M2 per_task F1 0.633 vs full_catalog 0.211 (third run, directional, CIs overlap); token reduction **17.7× per task / 14.3× per turn** ([docs/18](18-MEASUREMENTS-LOG.md), [RESULTS-ANALYSIS](RESULTS-ANALYSIS.md) §1).
- **Pitfall:** [B10] — the full_catalog baseline first sent only the client's ~10 tools; fixed so it sends the real catalog.
- **Q:** *Why per task, not per turn?* — "Retrieval accuracy and cache stability pull opposite ways; freezing per task keeps the prefix cacheable and `search_tools` covers a miss. I measured the tradeoff, not guessed it." **Q:** *What's the risk of per_task?* — "A selection miss lasts the whole task; that's why the core+search variant exists."

### Distractor tools & equivalence groups
- **What:** generated near-duplicate tools (flagged `synthetic`) raise selection difficulty; equivalence groups mark interchangeable real tools so scoring is fair.
- **Where:** [D7](06-DECISIONS.md); `config/equivalences.yaml` (17 groups, [B4], `695c105`).
- **Q:** *Why synthetic distractors?* — "Real schemas for realism, synthetic near-duplicates for difficulty, each row labelled which it is ([D7])."

## 3 · Context compiler & caching

### Canonical JSON + stable prefix hash
- **What:** the compiler renders tools→system→messages into a canonical form with a **stable prefix** and a **volatile tail**, then hashes the prefix; a stable hash means the provider's prefix cache can hit.
- **Where:** [D10](06-DECISIONS.md); `internal/compiler`; STEP-10; header `X-Flux-Prefix-Hash`.
- **Measured:** per_task keeps the same prefix hash across turns; per_turn differs (STEP-10 report).
- **Q:** *Why hash the prefix?* — "Providers cache in prefix order (tools→system→messages); if a frozen tool set produces a stable prefix hash, I can see cache-eligibility directly."

### History-stateless gateway (recompile per request)
- **What:** the gateway keeps **no conversation history** — the client owns the full transcript and sends it each turn; Redis holds only the **working set** (offload refs, session scratch), never the message log. Canonical form is therefore **recompiled from scratch per request**. This is the property that makes cross-provider failover correct: any upstream can serve the next turn because the complete state arrives in the request, not from a gateway-side copy that could drift.
- **Where:** [D22](06-DECISIONS.md)/[D24](06-DECISIONS.md); `internal/session` (working-set only); recompiled by `internal/compiler` each call.
- **Measured:** failover correctness — M6 chaos completion with the router vs without (Table D); a second upstream picks up mid-task because it receives the whole transcript.
- **Pitfall:** caching history server-side creates a **consistency bug** (two copies diverge) and breaks failover to a provider that never saw the earlier turns; statelessness trades a little recompute for correctness.
- **Q:** *Why recompile every request?* — "A stored copy is a liability — it can diverge and it ties the session to one upstream. Recompiling from the client's transcript is cheap (sub-ms, M5b) and makes any provider interchangeable."

### Provider prompt caching (implicit)
- **What:** providers may cache a repeated prompt prefix and bill the hit at a discount.
- **Where:** observed on Gemini OpenAI-compat; `usage.prompt_tokens_details.cached_tokens` → `cached_input_tokens` (`61523f7`).
- **Measured:** repeat call cached **29,132 / 31,178** tokens (≈93%), implicit ([docs/18](18-MEASUREMENTS-LOG.md) cache-probe).
- **Pitfall:** Findings §Gemini implicit caching — confirmed non-streaming only; the streaming path still needs confirmation. [E16] — chars/4 over-counts tokens ~28%, so it's a margin, not a billed figure.
- **Q:** *Did you prove caching helps?* — "I observed Gemini reports implicit cache hits and mapped the field; I have **not** yet cited a cached bench number because the gateway streams and the probe didn't — I don't claim what I haven't measured on the real path."

### llama.cpp / KV prompt cache, LCP similarity, cold vs warm, failover tax
- **What:** Ollama (llama.cpp) caches the evaluated prompt prefix (KV cache); `f_sim` is the longest-common-prefix similarity of a new prompt to the cached one. A failover to a cold backend re-evaluates the whole prefix.
- **Where:** [D2](06-DECISIONS.md), [D27](06-DECISIONS.md); M7 via `evals/fluxbench/ollama_log.py`.
- **Measured:** cold−warm prompt-eval = **1157.3 ms** (cold ~1329 / warm ~172); total-latency Δ 3561.8/2109.5 ms reported separately ([docs/18](18-MEASUREMENTS-LOG.md) M7).
- **Pitfall:** [E1] (a failover accidentally hit the warm cache), [E3]/[E4] (model load and warm-up leaked in), [E5] (nonce placement), [E7] (temp-0.8 confound). See also the ollama_log pairing guardrail.
- **Q:** *What's the "failover tax"?* — "A provider's prompt cache lives inside that provider; failover lands cold, so the first turn re-evaluates the prefix — ~1.2 s here. I report cold and warm separately and never blend them ([D27])." **Q:** *Why not preserve the cache across failover?* — "You can't — it's server-side to one provider; I keep the canonical state correct and quantify the cold cost instead ([D2])."

## 4 · Offloading

### Content-addressed, session-scoped `ref://` + bounded deref
- **What:** a large tool result is replaced by a content-addressed `ref://` id (stored in Redis, session-scoped); the client can ask the gateway to resolve it via `flux_deref`, a **bounded loop, max 2 hops**, each hop a span.
- **Where:** [D12](06-DECISIONS.md), [D22](06-DECISIONS.md); `internal/offload`, `internal/deref`; STEP-11; headers `X-Flux-Offloaded-Bytes`, `X-Flux-Deref-Hops`.
- **Why / rejected:** the client doesn't know about refs, so the gateway resolves them itself with a hard hop cap — bounded agency, no unbounded loops on someone else's budget.
- **Degrade:** if Redis is down, offloading degrades (sets `flux.degraded`) instead of 503-ing ([C1], `708dbd2`).
- **Q:** *Why cap deref at 2 hops?* — "It's infra-layer agency; an uncapped resolve loop on a model's budget is a denial-of-wallet. The cap is a hard invariant with a span per hop." **Q:** *Why session-scoped refs?* — "A ref from one session must not resolve in another — cross-session denial is tested (STEP-11 T2)."

## 5 · Protocols & transpiling

### Canonical model + OpenAI ↔ Anthropic transpiling
- **What:** both wire formats decode to one canonical request/response, so routing, failover and compiling are format-agnostic; re-encode to whichever provider is chosen.
- **Where:** [D14](06-DECISIONS.md); `internal/canonical`, `internal/transpile/{openai,anthropic}`; STEP-12; 8 golden round-trips + cross-format acceptance.
- **Scope ([D14]):** text, tool calls, tool results, schemas, system prompts. **Not** supported: images, audio, thinking blocks (dropped, counted in the failover tax), provider caching fields; unsupported input → **400**, never silently dropped.

### SSE streaming & streamed tool-call argument assembly
- **What:** responses stream as SSE; tool-call arguments arrive in fragments and must be re-assembled; the gateway forces streaming upstream even for a non-streaming client so it can time TTFT and parse usage.
- **Where:** `transpile/openai/stream.go`, `anthropic/stream.go`; `provider/openaicompat/client.go` forces `Accept: text/event-stream`.
- **Pitfall:** [C2] — non-stream tool calls were dropped until both paths were handled (`84649d4`).

### Tool-call ID remap, same-role merge, dropped-thinking tax
- **What:** OpenAI and Anthropic disagree on tool-call id shape and on whether consecutive same-role messages merge; thinking blocks have no canonical home and are dropped (and that cost is attributed to the failover tax).
- **Where:** `transpile/anthropic/request.go`, `response.go`; STEP-12.
- **Q:** *Why a narrow transpiler?* — "A small, fully-tested contract beats a wide leaky one; anything outside it 400s loudly ([D14])."

### Gemini thought signatures / `extra_content`, `max_tokens`, `temperature` passthrough
- **What:** Gemini 3 returns a `thought_signature` on `tool_calls[].extra_content` that **must** be echoed on the follow-up turn or the request 400s; `max_tokens` and `temperature` are carried canonical→both wires (cited V7/V8).
- **Where:** `d5cf2cf` (gateway passthrough), `176e97d`/`786ac4b` (agent echo); temperature field cites V7/V8 in `transpile/*/wire.go`.
- **Pitfall:** [F1] — the whole thought-signature saga; the signature must survive **gateway and client** or multi-turn dies.
- **Q:** *What broke Gemini multi-turn?* — "A stateful, opaque signature that has to round-trip; I surfaced the real 400 ([C5]), carried it through the gateway, then through the agent — end to end, zero 400s, Gemini completes tasks."

## 6 · Resilience

### Own circuit breaker (closed / open / half-open)
- **What:** a hand-written breaker — **closed** (pass), **open** (fail fast after a failure threshold), **half-open** (probe one request after a cooldown) — with an **injected clock** for deterministic tests.
- **Where:** [D23](06-DECISIONS.md); `internal/breaker` (`HalfOpen`, `Snapshot().State == "half-open"`); `/debug/breakers`; no third-party library.
- **Q:** *Why write your own?* — "It's ~100 lines and an interview topic; I can explain every transition because I wrote and tested it, clock injected so the timing is deterministic." **Q:** *Why half-open?* — "To probe recovery with a single request instead of slamming a recovering upstream."

### TTFT SLA & failover only before the first byte
- **What:** a time-to-first-token timer guards each upstream call; **failover is allowed only until the first byte has been forwarded** to the client — after that, errors go to the client. A later deref hop can fail over again (per-upstream-call rule).
- **Where:** [D11](06-DECISIONS.md); `internal/router`; `spikes/ttft/`; headers `X-Flux-Attempts`, `X-Flux-Failover`.
- **Q:** *Why not fail over mid-stream?* — "Duplicate or garbled output is worse than a clean error the client can retry; once a byte is out, I'm committed."

### Cache-aware hedged requests (gap rule, budget, censoring)
- **What:** to cut the latency **tail**, a second ("hedge") upstream request is raced against a slow first one — but **only when it will not break prefix-cache locality**, and only after a **delay** chosen by the **gap rule** (the largest gap in the sorted recent-latency sample splits "normal" from "tail", so the hedge fires only for genuine tail turns, not every turn). A **hedge budget** caps the extra load; the loser is **cancelled**, and a cancelled probe is **right-censored** in the latency stats (it is a lower bound on its own latency, not a completed sample). Ships **OFF** for real providers.
- **Where:** [D28](06-DECISIONS.md)/[D28.1](06-DECISIONS.md); `internal/router/hedge.go`; `cmd/hedgesweep`; censoring in `evals/fluxbench/stats.py`.
- **Measured:** pre-registered guarded **Run 3** — only the **gap-aware** delay rule cut a synthetic 10% injected tail, **P(TTFT>100ms) 4.00% → 0.00%** (Holm-adjusted p=2.7e-12, `8b142c5`, [docs/18](18-MEASUREMENTS-LOG.md)); a fixed-delay rule did not.
- **Pitfall:** hedging naïvely **destroys** provider prefix-cache hits (two divergent prompts) and can *raise* cost and tail both — hence cache-aware + gap-gated + budgeted, and OFF by default. Counting a cancelled probe as a completed sample biases the tail **down** — censor it.
- **Q:** *Why a gap rule, not a fixed percentile?* — "A fixed threshold mis-fires when the distribution shifts; the max-gap split (Jenks-style natural break) adapts to the sample, so I hedge tail turns and leave the body alone." **Q:** *Why off by default?* — "On a cache-friendly real provider the cache win dominates; hedging is for backends without implicit caching."

### Chaos decorator & 4xx / 429 / 5xx semantics
- **What:** a decorator injects failures (e.g. 429) to test the router; the gateway preserves status classes — a real 4xx is returned as that 4xx ([C5]), an all-429 failure returns **429 + Retry-After** ([C6]), not a blanket 503.
- **Where:** `internal/chaos` (`4476232`); `d2ff746` (429+Retry-After), `2c53068` (4xx surfaced); header `X-Flux-Chaos`.
- **Measured:** chaos-429 `with_router` 6/6 vs `without_router` 0/6 (mock, Table D); [E13] fixed the exclusion that wrongly dropped chaos-429 treatment rows.
- **Q:** *Why preserve the status class?* — "The client acts on it — a 429 means 'back off', a 503 means 'server broke'. Collapsing them erases the signal and the diagnosis."

## 7 · Rate limits & pacing

### RPM / TPM / RPD / TPD & the rolling token window
- **What:** free tiers cap requests and tokens per minute and per day; the client paces against a rolling token window so a burst doesn't 429.
- **Where:** `evals/fluxbench/budget.py`; `limits.yaml` (real console limits, 2026-12-30); [D17](06-DECISIONS.md).
- **Measured:** M5 turn latency excludes pacing wait ([docs/18](18-MEASUREMENTS-LOG.md)).

### History-aware estimate, budget guard, dry-run gate
- **What:** the per-turn token estimate now grows with history (tool schemas + accumulated messages), not a flat turn-1 figure; a budget guard refuses a run that would exceed limits; a dry-run prints the plan before any real request.
- **Where:** history-aware pacer `70b5635`; budget guard `budget.py` (`FLUX_BENCH_MAX_REAL_REQUESTS=60`); dry-run plan `f242d1e` (`_plan_failover_tax`).
- **Pitfall:** [E2] (paced from the client body, not the upstream prompt), [E9] (over-counted Groq for failover), [E16] (chars/4 over-counts). Guardrail: the budget guard flagged **planned 74 > cap 60** before spending.
- **Q:** *Why pace client-side?* — "The gateway is history-stateless ([D24]); the client owns the transcript and the request cadence, so it's where pacing belongs. I estimate the upstream prompt and reconcile with the real usage afterward."

### Free-tier economics
- **What:** Groq (primary, OpenAI format), Gemini (eval), Ollama (local backup) — $0, synthetic data only; cost reported as list-price equivalent.
- **Where:** [D17](06-DECISIONS.md); details in [COST-ANALYSIS](COST-ANALYSIS.md).

## 8 · Evaluation methodology

### Synthetic benchmark + labeled distractors + human check
- **What:** 258 tools (real MCP schemas + synthetic distractors), ~150 labeled queries; Ritwik hand-checks 30; agreement reported next to M1/M2.
- **Where:** [D7](06-DECISIONS.md), [D16](06-DECISIONS.md); human-check 30/30 (`c7238b0`).
- **Reference (interval):** Wilson, *Probable Inference, the Law of Succession, and Statistical Inference*, 1927 — all rates carry a 95% Wilson CI (wide at N=6, read directionally).

### No LLM-as-judge for primary metrics (D20) & world-state scoring
- **What:** every primary metric has deterministic ground truth; scoring is by tool-call names/args and **world-state** side effects, never an LLM judge. A judge is optional, calibrated, off the headline.
- **Where:** [D20](06-DECISIONS.md); `evals/` scorer.
- **Proof it matters:** on `per_task/post_deploy_note` the model *claimed* it checked a manifest it never read; `answer_contains` **passed**, but the `tool_called: filesystem__read_file` assertion **failed** — deterministic scoring caught what answer-text grading would not ([E14], [RESULTS-ANALYSIS](RESULTS-ANALYSIS.md)).
- **Q:** *Why no LLM judge?* — "Ground truth is deterministic; a judge adds cost, noise and bias. Side-effect scoring catches a model that narrates an action it never took."

### Bias guard, pre-registered vs post-hoc, exclusions with counts, provenance
- **What:** the query generator (`gemini-3.8-flash`) differs from the scored model (`gemini-3.5-flash-lite`) — a bias guard ([B3]); both **pre-registered** and **revised-after-run** scorings are reported with labelled reasons and counts; every published number is from a clean-tree `git_sha` (dirty-tree guard), `published/` wins over scratch, and `check_numbers.py` ties the README to [docs/18](18-MEASUREMENTS-LOG.md).
- **Where:** [D8](06-DECISIONS.md); `003eaf0` (pre-reg vs revised), `6d5b801`/`d10d584` (provenance), `01cc585` (check_numbers in CI).
- **Pitfall:** [B6] (uncommitted code), [B9] (dirty scratch in README), [E10]/[E11] (exclusion rules), [E12] (don't pick the flattering cause), [E13] (exclusion vs treatment).
- **Paired design + exact tests — NOW AN ADR (D29), pre-registered, runner built, run pending.** A paired per-task design scored with exact one-sided **Wilcoxon** (selection F1, H1) and exact one-sided **McNemar** (completion, H2), Holm-adjusted, is the decision of record in [D29](06-DECISIONS.md) (D28/D28.1 cover hedging). The 24-task confirmatory set is generated by a *different* model, reviewed blind to any selection output, and frozen before scoring; the runner + verdict are built and committed before any data (`make d29-run` / `make d29-verdict`, `evals/fluxbench/d29.py`, `evals/fluxbench/stats.py`). The scored run is **pending D29**.
- **Q:** *Why report two scorings?* — "The pre-registered number is honest about what I declared; the revised one is honest about what I learned, labelled so no one confuses them." **Q:** *Why McNemar (and Wilcoxon)?* — "Completion is paired and binary, so exact McNemar on the discordant pairs; selection F1 is paired and continuous with many ties, so exact Wilcoxon with Pratt zeros — both one-sided, Holm-adjusted across the two co-primaries (D29)."

### Exploratory vs confirmatory (and why it matters here)
- **What:** the N=6 selection result is **exploratory** — it shaped hypotheses and tuned the scorer's `answer_variants`, so its p-value is not inferential. D29 is the **confirmatory** run: hypotheses, tests, directions, thresholds and exclusions fixed **before** any data, on **fresh** tasks the scorer never saw.
- **Where:** [D8](06-DECISIONS.md), [D29](06-DECISIONS.md); exploratory numbers live in [RESULTS-ANALYSIS](RESULTS-ANALYSIS.md) labelled directional.
- **Pitfall:** reporting an exploratory p-value as if confirmatory is the classic overclaim ([E21](INCIDENTS.md)); keep the two sets and two labels separate.
- **Q:** *Why not just report the N=6 p-value?* — "Those tasks trained my scorer and my hypotheses — using them for inference is double-dipping. Confirmatory inference needs fresh, pre-registered tasks, which is exactly what D29 is."

### Oracle replay & the hard grounding gate (E45)
- **What:** a generated task's **gold** answer is validated by **replaying its gold tool calls through the mock world** (the *oracle*) and asserting the recorded `final_state` — so the gold is executable, not just plausible. On top of that a **hard grounding gate** rejects any task whose expected answer / posted-message / SQL-row value is **grounded in neither the prompt nor a read-tool result** (write-tool echoes excluded — that echo was the circular-oracle bug).
- **Where:** `evals/fluxbench/taskgen.py` (`oracle_trace`, `grounding_errors`, `_read_result_blob`); run via `make validate-tasks`; [E45](INCIDENTS.md).
- **Measured:** the gate turned a too-easy candidate set (22/24 "passing" via a circular oracle) into a **real 12/24**, and flagged 3 of 11 keeps for fabricated gold — all **blind to any selection output**.
- **Pitfall:** letting a write tool's own echo count as "grounding" makes the oracle **circular** (the task proves itself); exclude write echoes and require a prompt/read source.
- **Q:** *How do you know a synthetic gold is correct?* — "I execute it against the same mock the agent uses and assert the world state; and I refuse any gold value that isn't traceable to the prompt or a read result, so the task can't grade itself true."

### Common random numbers (CRN) — shared nonce, FNV-1a + splitmix64
- **What:** a **variance-reduction** technique for paired comparisons — the hedge-delay arms (`off` / `p95` / `gap` / `static`) are compared **within the same logical request**: each request carries a **nonce** (a header string) that is **identical across arms**, and the chaos decorator derives its injected tail/jitter as a **deterministic, order-free function of (seed, nonce)**, so every arm sees the **same** latency draw for the same request. Concretely the two uniform [0,1) draws (tail, jitter) are **FNV-1a over seed‖domain-byte‖nonce**, finalized through a **splitmix64 bit-mixer (`mix64`)** before the top 53 bits map to [0,1); the domain byte (`'t'`/`'j'`) de-correlates the two draws. The difference is then estimated over **common nonces**, cancelling the shared noise — far tighter than independent runs.
- **Where:** `gateway-go/internal/chaos/chaos.go` (`crnDraws` → `crnUnit` → `mix64`, the splitmix64 finalizer with constants `0xbf58476d1ce4e5b9` / `0x94d049bb133111eb`); the nonce flows from `cmd/hedgesweep/main.go` (its `-paired` analysis keys off it); seed recorded in every result row (`evals/fluxbench/results.py`); [D19](06-DECISIONS.md).
- **Measured:** the paired payoff is an **exact McNemar on the exceedance indicator over common nonces** (pooled within seed) plus a paired bootstrap p99 — the device behind the D28.1 accept/reject (`8b142c5`, [docs/18](18-MEASUREMENTS-LOG.md)).
- **Pitfall:** [E35] — FNV-1a's **high** bits barely avalanche across inputs that share a long common prefix (here seed+domain), so taking the top bits directly **clustered** the draws and the synthetic tail almost never fired; the implausible distribution was caught before any analysis trusted it, fixed with the splitmix64 finalizer and guarded by a chi-square uniformity test. Separately, comparing arms across *independent* runs lets the luck of the draw swamp a small tail effect — pairing on a shared nonce removes the between-run draw noise, which is why the paired McNemar is used for the exceedance comparison.
- **Q:** *Why hash, then splitmix64?* — "FNV-1a is a cheap, order-free way to fold (seed, nonce) into 64 bits, but it's a poor RNG — its high bits don't diffuse, so I run it through splitmix64's bijective finalizer before mapping to [0,1), and a chi-square test guards uniformity (E35)." **Q:** *Why CRN at all?* — "I'm estimating a within-request difference; giving both arms the same injected tail cancels the shared noise, so the paired McNemar sees the treatment, not the randomness."

## 9 · Observability

### OpenTelemetry → OTLP → Jaeger, spans & attributes
- **What:** every upstream call and deref hop is a traced span; traces export over OTLP/HTTP to Jaeger.
- **Where:** [11-OBSERVABILITY](11-OBSERVABILITY.md); `internal/telemetry`; OTLP HTTP 127.0.0.1:4318, Jaeger UI :16686; real runs set `OTEL_EXPORTER_OTLP_ENDPOINT`.
- **Pitfall:** [C4] — `localhost` resolved to `::1` while Jaeger bound IPv4; `loopbackToIPv4` fixed it.

### X-Flux-* headers & per-turn instrumentation
- **What:** response headers expose routing decisions for debugging and the bench: `X-Flux-Attempts`, `X-Flux-Chaos`, `X-Flux-Deref-Hops`, `X-Flux-Failover`, `X-Flux-Offloaded-Bytes`, `X-Flux-Prefix-Hash`, `X-Flux-Provider`, `X-Flux-Role`, `X-Flux-Session-Id`, `X-Flux-Strategy`, `X-Flux-Task-Id`, `X-Flux-Tools-Sent`, `X-Flux-Trace-Id`. Rows now record per-turn output/deref/upstream-calls/tool-call args (`b7cda0b`, `78924ed`).
- **Pitfall:** [E15] — per-turn latency was wrongly blamed on output length; instrumentation + tracing were added to explain the next run.
- **Q:** *Why expose headers?* — "They make a routing decision observable without a debugger — the bench reads `X-Flux-Attempts` to count failovers, `X-Flux-Prefix-Hash` to check cache-eligibility."

## 10 · Go engineering

### context cancellation, typed errors, injected clock, goroutine-leak checks
- **What:** `context.Context` is the first arg of anything doing I/O and cancels in-flight upstream calls; errors are wrapped (`%w`) and matched with `errors.Is/As` (e.g. `RejectedError` for a real 4xx); the breaker's clock is injected; goroutine-leak checks on the failover path.
- **Where:** CLAUDE.md conventions; `internal/breaker`, `internal/router`; `RejectedError` (`2c53068`).
- **Q:** *How does a client cancel reach the upstream?* — "The HTTP request's context propagates through the router into the provider call, so a client disconnect cancels the upstream and the draft goroutines."

### Race detector (cgo) & the stdlib load generator
- **What:** `go test -race` needs cgo; the laptop has no C toolchain, so race runs on **Linux CI**. A dependency-free load generator (`cmd/loadgen`) measures gateway overhead at a fixed send schedule with a **saturation guard**.
- **Where:** [A9]; `cmd/loadgen/main.go` (`375604a`); `make loadgen`.
- **Measured:** added latency p50 **0.77 ms** (passthrough) / **2.62 ms** (per_task) at 50 req/s, 0 errors, not saturated ([docs/18](18-MEASUREMENTS-LOG.md) gateway-overhead).
- **Q:** *Why a stdlib load generator?* — "$0 and no installs; it sends at a fixed rate, compares gateway vs mock-direct, and **aborts if it can't keep the schedule** so a CPU-pegged laptop never records a clean-looking number."

## 11 · Local inference

### Ollama: `num_ctx` / `OLLAMA_CONTEXT_LENGTH`, keep-alive, GPU offload, VRAM
- **What:** Ollama serves the Anthropic-format backup (`llama3.2:3b`); context length, keep-alive and GPU layer offload are tuned for a 4 GB-VRAM laptop.
- **Where:** [D17](06-DECISIONS.md), [D21](06-DECISIONS.md); STEP-14; [COST-ANALYSIS](COST-ANALYSIS.md), [09-RESOURCE-BUDGET](09-RESOURCE-BUDGET.md).
- **Measured:** ctx **4096**, **~2.9 GB** loaded, **~80% GPU (26/29 layers)**, VRAM **~3.8 GB** ([docs/18](18-MEASUREMENTS-LOG.md) / INCIDENTS [D1]).
- **Pitfall:** [D1] (default ctx 131072 → 18 GB RAM; `setx` ≠ process env), [D2] (context-shift silent truncation).
- **Q:** *Why pin a tiny context?* — "The default 131072 blew the laptop to 18 GB RAM; the backup only needs a small context, and I set the env where `ollama serve` actually starts, not with `setx`."

## 12 · Windows dev environment

- **Git Bash vs WSL vs CMD:** `bash` can mean WSL or Git Bash — different machines ([A1]); `#` is a comment in bash, an argument in CMD ([A4]).
- **CRLF / LF:** git normalizes line endings on commit (the `docs/18` CRLF→LF warnings are this); keep LF in the repo.
- **Exec bit:** Windows doesn't persist the Unix exec bit, so a `#!`-shebang script fails Ruff EXE001 on Linux CI — drop the shebang ([A8]).
- **`setx` vs process env:** `setx` writes the registry, not a running process's env; an already-running `ollama serve` never sees it ([D1]).
- **cp1252 stdout:** the Windows console is cp1252, not UTF-8 — `→`/`Δ` crash unless stdout is reconfigured ([A11]).
- **MSYS paths:** Git Bash rewrites `/c/...` and `/tmp/...` for native programs in arguments, but not inside scripts/heredocs — pass paths as args.
- **Q:** *What bit you most on Windows?* — "Assuming a Unix-y environment: the exec bit, UTF-8 stdout, and that `setx` reaches a running process — none hold, and each cost a CI or runtime failure."

## 13 · Planned (not implemented)

These are **not built** — no code exists for them in the repo; they are design/future work.

- **Scorer / cascade / real speculation with cancellation ([D3], [D4], M9).** Stretch tiers (heuristic → local small model → Jev); speculative draft cancelled via `context` on a frontier verdict. **No `scorer` package exists** (`internal/` has no `scorer`/`redact`); STEP-18–20 were not run. Marked stretch in [PROGRESS](progress/PROGRESS.md).
- **Cache-aware hedged requests — IMPLEMENTED ([D28]/[D28.1]), ships OFF for real providers.** Send a hedged second request only when it won't break prefix-cache locality, to cut tail latency (`internal/router/hedge.go`). A pre-registered, guarded Run 3 confirmed only the **gap-aware** delay rule cuts a synthetic 10% tail (4.00%→0.00%, Holm p=2.7e-12, `8b142c5`); it still ships OFF for real providers. Reference: Dean & Barroso, *The Tail at Scale*, 2013.
- **24-task scale-up with exact Wilcoxon + McNemar — NOW AN ADR (D29), run pending.** Widen N from 6 to 24 fresh confirmatory tasks and score the paired design with exact one-sided Wilcoxon (selection) + McNemar (completion), Holm-adjusted (§8, [D29](06-DECISIONS.md)). Runner + verdict built and committed before any data; the scored run is **pending D29**.
- **Other v2 parking-lot items ([17-RISKS](17-RISKS.md)):** semantic cache, embedding-based intent-shift detection, Postgres RLS, Prometheus metrics, PII vault, TLS+OAuth, Kubernetes, real prompt-cache measurement on a paid provider.

---

## Interview cheat sheet

The ten decisions most likely to be probed — one line and the anchor each.

1. **D1 — select tools per task, not per turn.** Retrieval accuracy vs cache stability; freeze per task, `search_tools` covers a miss. (`68f6705`)
2. **D2 / D27 — failover breaks the provider cache; report the tax, cold vs warm.** Cold−warm prompt-eval 1157 ms, never blended. (`fc40af2`, `195df47`)
3. **D11 — fail over only before the first forwarded byte.** A clean error beats garbled/duplicate output. (`7e6cf46`, `spikes/ttft/`)
4. **D12 — `flux_deref` bounded at 2 hops.** Infra-layer agency with a hard cap, a span per hop. (`1bd93c8`)
5. **D13 — exact vector scan, no ANN; `bigint` role mask 0–62.** Filtered ANN can under-return; exact scan is correct at this N. (`9627365`, `4416a83`)
6. **D14 — narrow transpiler; unsupported → 400.** A small fully-tested contract over a wide leaky one. (`84649d4`)
7. **D20 — no LLM judge; deterministic world-state scoring.** Caught a model narrating a manifest read it never did. (`f242d1e`, `786ac4b`)
8. **D23 — own circuit breaker, injected clock.** ~100 lines, every transition explained and tested. (`7e6cf46`)
9. **D24 — history-stateless gateway.** The client owns the transcript; a second copy is a consistency bug. (STEP-09)
10. **D8 — every number from a result file + clean commit.** Dirty-tree guard, `published/` wins, `check_numbers.py` in CI. (`d10d584`, `01cc585`)

---

## Metric catalogue

Every metric the benchmark reports, with why it exists and how it is judged. Linked from
[07-BENCHMARK-SPEC §7.1](07-BENCHMARK-SPEC.md). Values are the current published figure
with its [docs/18](18-MEASUREMENTS-LOG.md) row, or **pending D29** / **not built**. No
number here is outside docs/18.

| Metric | Definition | Why it's needed | Formula | Evaluated on | Test / interval | Current value (docs/18) |
|---|---|---|---|---|---|---|
| **M1 recall@5** | share of queries whose gold tool(s) appear in the top-5 retrieved | does retrieval surface the right tool at all | (#queries with ≥1 gold in top-k) / N | 150 synthetic queries, local, 5 modes | Wilson 95% CI | hybrid **0.683** (best of 5) |
| **MRR** (with M1) | mean reciprocal rank of the first gold tool | rewards ranking gold high, not just presence | mean(1 / rank of first gold) | same as M1 | Wilson 95% CI on rates alongside | hybrid **0.538** |
| **M2 tool-selection F1** | P/R of the tool calls the model makes vs gold, full_catalog vs per_task | the **central claim**: does per-task selection pick better tools | F1 = 2·P·R/(P+R), equivalence-group aware | 6 tasks, `gemini-3.5-flash-lite` | Wilson now; exact 1-sided **Wilcoxon** (H1) **pending D29** | per_task **0.633** vs full **0.211** (directional, CIs overlap) |
| **M3 input tokens/task** | provider-reported input tokens summed over turns | token **bloat** is the problem being solved | Σ input_tokens (and per-turn) | mock + real subset | ratio reported with the raw counts | **17.7×** per-task / **14.3×** per-turn reduction (8 336 vs 147 280) |
| **M4 cost/task** | list-price-equivalent spend | $ impact at scale (we pay $0) | Σ tokens × published price | same as M3 | n/a (deterministic) | $0 spent; list price **TBD** |
| **M5a retrieval latency** | end-to-end retrieve incl. embedding, p50/p95 | is retrieval fast enough to sit on the hot path | percentile(end-to-end ms) | 150 queries, local | reported p50/p95 | hybrid **41.8 / 52.6 ms** |
| **M5b gateway overhead p50** | added latency over a zero-TTFT mock | is the gateway itself cheap | percentile(gateway_total − mock_direct) | mock load test, 25/50 rps | p50/p95/p99 of the difference; SATURATED guard aborts | passthrough **1.13** / per_task **2.71 ms** @25 rps |
| **M5c real turn latency** | end-to-end turn on a real provider, p50/p95 | real-world turn cost | percentile(turn ms), pacing excluded | 18 turns, real Groq | reported p50/p95 | **515.8 / 1398.5 ms** |
| **M6 task completion** | share of tasks reaching their final-state assertion | does the agent actually **finish** | (#tasks final-state pass) / N | 6 tasks real; chaos on mock | Wilson now; exact 1-sided **McNemar** (H2) **pending D29** | Gemini per_task **3/6** vs full **1/6**; chaos with-router ≫ without |
| **M7 failover tax** | extra cost on the first turn after a cross-provider failover | failover breaks provider caching — quantify it | cold − warm prompt-eval ms (and Δ total, Δ tokens) | 6 tasks, real Groq→Ollama | paired; cold & warm reported **separately** (D27) | cache component **1157.3 ms**; total cold/warm **3561.8 / 2109.5 ms** |
| **M8 offloading effect** | bytes/tokens removed by refs, deref hops, completion on/off | does offload shrink context **without breaking tasks** | Σ offloaded bytes; hops/task | mock + real subset | on/off completion compared | per-run in result files (no headline row) |
| **M9 cascade** (stretch) | share routed cheap; wasted draft tokens; quality held | cost/quality of speculative cascade | — | — | — | **not built** (no `scorer` package) |
| **M10 unauthorized-tool visibility** | tools returned or sent upstream the role can't see | a hard **security invariant** | count; **must be 0** | 150×4 roles×5 modes | hard invariant + CI property test | **0** |
| **TTFT p50/p95/p99** | time to first token, cold vs warm, through the gateway | user-perceived latency + cache effect | percentiles of client-observed TTFT | ~100/class, real Gemini | bootstrap 95% CI; **Mann–Whitney U** + **KS** cold vs warm (p99 indicative only) | cold **1012 / 2163 / 3352**, warm **979 / 1458 / 1943 ms** |
| **Tail exceedance P(TTFT>100 ms)** | share of turns over a fixed 100 ms threshold | a **stable** tail metric where bootstrap-p99 CIs are not | (#TTFT>100 ms) / N | 1000/arm, synthetic tail | Wilson CI + exact 1-sided **McNemar** (paired), **Holm** | 10% tail: off **4.00%** → gap **0.00%** (Holm p=2.7e-12) |
| **Cached-token count** | share of prompt tokens billed as a cache hit | prove implicit prompt caching on the **streaming** path | cached_input_tokens / input_tokens | ~200 real Gemini, synthetic prefix | Wilson 95% CI | streaming warm **94/95**, cold **0/103** |

## References

Full annotated list with in-repo locations: [REFERENCES.md](REFERENCES.md). The load-bearing
ones, by area:
- **Tool-RAG / prompt bloat** — Gan & Sun, *RAG-MCP* (2025); Patil et al., *Gorilla* (2023); Qin et al., *ToolLLM* (2023); Liu et al., *Lost in the Middle* (2023).
- **Retrieval & ranking** — Cormack et al., *Reciprocal Rank Fusion* (SIGIR 2009); Robertson & Zaragoza, *BM25 and Beyond* (2009); Xiao et al., *C-Pack / BGE* (2023).
- **Statistics** — Wilson (1927); Wilcoxon (1945) + Pratt (1959); McNemar (1947); Holm (1979); Efron, *bootstrap* (1979); Mann & Whitney (1947); Kaplan & Meier (1958, censoring); Jenks natural breaks (1967, the gap rule).
- **Method & systems** — Nosek et al., *The preregistration revolution* (PNAS 2018); Zheng et al., *LLM-as-a-Judge* (2023, why we don't); Dean & Barroso, *The Tail at Scale* (CACM 2013, hedging); Steele, Lea & Flood, *Fast splittable PRNGs* (OOPSLA 2014, the splitmix64 CRN finalizer); Nygard, *Release It!* (circuit breaker); Model Context Protocol specification (Anthropic, 2024).
