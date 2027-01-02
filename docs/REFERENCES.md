# References

Works whose ideas FluxCascade actually uses, each with one line on what it is and **where
it lives in this repo** (file / function / ADR). DOIs and arXiv ids are omitted because
none are recorded in the repo; title, authors, venue and year only (per the project's
"don't invent external fields" rule). A citation is listed only if the repo uses the idea.
CRN here pairs arms on a shared per-request nonce (`cmd/hedgesweep/main.go`); the nonce is
folded with FNV-1a (a standard non-cryptographic hash, no citation) and finalized with
**splitmix64** (`internal/chaos/chaos.go`), which is cited at its call site.

## Tool retrieval & prompt bloat (the thesis)
- **Gan & Sun, "RAG-MCP: Mitigating Prompt Bloat in LLM Tool Selection via Retrieval-Augmented Generation", 2025.** Retrieve the relevant MCP tools per task instead of sending the whole catalog. *Used as the project's core thesis:* per-task tool selection in `gateway-go/internal/toolsel/` (`select.go`, `retriever.go`); ADR **D1**; metric **M2**.
- **Patil, Zhang, Wang & Gonzalez, "Gorilla: Large Language Model Connected with Massive APIs", 2023.** Retrieval-aware tool/API use improves correct API calls. *Used for:* the retrieve-then-call design in `toolsel/`; motivation for **D1**.
- **Qin et al., "ToolLLM: Facilitating Large Language Models to Master 16000+ Real-world APIs", 2023.** Tool retrieval scales LLM tool use to thousands of APIs. *Used for:* the large synthetic tool catalogue (258 tools) and retrieval over it (`evals/data/`, `toolsel/catalog.go`).
- **Liu et al., "Lost in the Middle: How Language Models Use Long Contexts", 2023.** Models use the middle of long contexts poorly. *Used as:* the "why full catalogs hurt" argument behind selection (`docs/01-SCOPE.md` problem statement; `docs/CONCEPTS.md` §2).

## Retrieval & ranking
- **Cormack, Clarke & Büttcher, "Reciprocal Rank Fusion outperforms Condorcet and individual rank learning methods", SIGIR 2009.** RRF fuses ranked lists by Σ 1/(k+rank). *Used for:* hybrid fusion (k=60) in `retrieval-py/retrieval/retrieve.py`; `docs/CONCEPTS.md` §1.
- **Robertson & Zaragoza, "The Probabilistic Relevance Framework: BM25 and Beyond", 2009.** The BM25 lexical scoring function. *Used for:* the BM25 arm via ParadeDB `pg_search` (`retrieve.py`, `sql/` indexes).
- **Xiao et al., "C-Pack: Packaged Resources To Advance General Chinese Embedding", 2023.** Introduces the BGE embedding family. *Used for:* `bge-small-en-v1.5` (384-d) via fastembed ONNX in `retrieval-py/retrieval/embed.py`.

## Statistics
- **Wilson, "Probable inference, the law of succession, and statistical inference", JASA 1927.** The Wilson score interval for a binomial proportion. *Used for:* `wilson()` in `evals/fluxbench/stats.py`; every rate (M1, M2, M6, exceedance, cached-token) carries a 95% Wilson CI.
- **Wilcoxon, "Individual comparisons by ranking methods", Biometrics Bulletin 1945.** The signed-rank test for paired samples. *Used for:* D29 co-primary **H1**, `wilcoxon_signed_rank_exact()` in `stats.py`.
- **Pratt, "Remarks on zeros and ties in the Wilcoxon signed rank procedures", JASA 1959.** How to handle zero differences and ties in the signed-rank test. *Used for:* the Pratt zero handling inside `wilcoxon_signed_rank_exact()`.
- **McNemar, "Note on the sampling error of the difference between correlated proportions or percentages", Psychometrika 1947.** The paired test for two correlated proportions. *Used for:* D28.1 hedge verdict and D29 co-primary **H2**, `mcnemar_exact()` in `stats.py`.
- **Holm, "A simple sequentially rejective multiple test procedure", Scandinavian Journal of Statistics 1979.** Step-down control of the family-wise error rate. *Used for:* `holm()` in `stats.py`, across the D29 co-primaries {H1, H2} and the D28.1 hypotheses.
- **Efron, "Bootstrap methods: another look at the jackknife", Annals of Statistics 1979.** Resampling for interval estimation. *Used for:* bootstrap 95% CIs on TTFT p50/p95/p99 and the paired-p99 hedge analysis (`docs/18` TTFT row; `cmd/hedgesweep`).
- **Mann & Whitney, "On a test of whether one of two random variables is stochastically larger than the other", Annals of Mathematical Statistics 1947.** A rank test for two independent samples. *Used for:* cold-vs-warm TTFT distribution comparison (`docs/18` ttft-trace row).
- **Kaplan & Meier, "Nonparametric estimation from incomplete observations", JASA 1958.** The canonical treatment of right-censored observations. *Used as:* the basis for right-censoring cancelled hedge-loser probes as lower bounds in the latency stats (E34; `stats.py`, `cmd/hedgesweep`).
- **Jenks, natural-breaks (optimal data classification), 1967.** Split one-dimensional data at its largest natural gaps. *Used for:* the hedge **gap rule**'s largest-gap / natural-breaks split in log space (`gateway-go/internal/router/hedge.go`).
- **Steele, Lea & Flood, "Fast splittable pseudorandom number generators", OOPSLA 2014.** Introduces splitmix64 and its strong bijective finalizer. *Used for:* the `mix64` finalizer in `gateway-go/internal/chaos/chaos.go` (`crnUnit`) that diffuses FNV-1a's weak high bits so the CRN draws do not cluster (incident E35).

## Method & systems
- **Nosek, Ebersole, DeHaven & Mellor, "The preregistration revolution", PNAS 2018.** Fix hypotheses and analysis before seeing data to separate confirmation from exploration. *Used for:* the D29 pre-registration and the frozen confirmatory task set (ADR **D8**, **D29**; `evals/tasks/confirmatory/`).
- **Zheng et al., "Judging LLM-as-a-Judge with MT-Bench and Chatbot Arena", 2023.** Characterises the biases of using an LLM as an evaluator. *Used as:* the reason FluxCascade uses **no** LLM judge for primary metrics — deterministic world-state scoring instead (ADR **D20**).
- **Dean & Barroso, "The Tail at Scale", Communications of the ACM 2013.** Hedged requests cut latency tails in large systems. *Used for:* cache-aware hedging in `gateway-go/internal/router/hedge.go` (ADR **D28**/**D28.1**).
- **Nygard, "Release It! Design and Deploy Production-Ready Software".** Popularised the Circuit Breaker stability pattern. *Used for:* the hand-written breaker in `gateway-go/internal/breaker/` (ADR **D23**).
- **Model Context Protocol specification (Anthropic, 2024).** The MCP tool-schema and transport contract. *Used for:* the tool-schema shapes the gateway virtualizes and the mock MCP tools (`evals/` mock tools; `gateway-go/internal/toolsel/`).
