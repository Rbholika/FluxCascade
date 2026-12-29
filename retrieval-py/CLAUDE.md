# retrieval-py
**Owns:** embedding (fastembed, `BAAI/bge-small-en-v1.5`, 384-d, ONNX, no PyTorch) and hybrid retrieval (`POST /v1/retrieve`, `POST /v1/embed`, `GET /healthz`). Modes: `hybrid` (BM25 + vector, RRF k=60), `bm25`, `fts` (`ts_rank_cd`), `vector`.
**Decisions:** D5, D9, D13, D18.
**Contract:** `docs/05-API-SPEC.md` section "Retrieval service". Must return `timings_ms` {embed, sql, total}.
**Tests:** `pytest`; the RBAC property test must check every role bit 0..N against the seeded catalog.
**Must not live here:** prompt compilation, provider calls, benchmark scoring.
**Rule:** the RBAC filter appears in every retrieval CTE. Never filter in Python after the query.
