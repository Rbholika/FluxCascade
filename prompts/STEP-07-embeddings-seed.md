# STEP 07: Embedding service and seed loader
**Day 2 · 60 min · depends on: STEP-05, STEP-06 · VERIFY: V11**

## a) Goal and why it matters
Local, free, light embeddings (D5, D18, D21). Interview angle: "Why not an embedding API?" → $0, no data egress, predictable latency, and query-embedding time is included in what we report.

## b) Files
`retrieval-py/retrieval/{app.py,embed.py,db.py,settings.py}`, `retrieval-py/retrieval/seed.py`, `retrieval-py/tests/test_embed.py`, Makefile `run-ret`, `seed`.

## c) CODING-AGENT PROMPT
```
Implement STEP 07 of FluxCascade. Read CLAUDE.md, retrieval-py/CLAUDE.md, docs/05-API-SPEC.md §5.2, docs/04-DATABASE-SCHEMA.md, docs/06-DECISIONS.md D5, D18, D21. Check V11 (fastembed model name and dimension).

Requirements:
1. embed.py: load fastembed TextEmbedding("BAAI/bge-small-en-v1.5") once at startup (model cache in ./.fastembed_cache, git-ignored); assert the output dim is 384; expose embed(texts) -> list[list[float]] with batching (batch size from settings).
2. app.py (FastAPI, single uvicorn worker): GET /healthz {"status":"ok","model_loaded":bool}; POST /v1/embed per docs/05 §5.2. Bind 127.0.0.1:8090.
3. seed.py: read evals/data/mcp_real/*.json and evals/data/distractors/distractors.json; build name as "<server>__<tool>"; search_text = name + description + parameter names (D18); param_names from the schema's properties; insert mcp_servers and tools with role_mask, synthetic and embedding; idempotent (upsert by name); print counts and total embedding time.
4. Mark is_core for a small set of generic tools (config list) used by the core_plus_search strategy later.
5. Makefile: run-ret (uvicorn retrieval.app:app --host 127.0.0.1 --port 8090), seed (python -m retrieval.seed).
6. Tests: dim check, batching, search_text construction, idempotent seed (on a test schema or a transaction rolled back).

Acceptance criteria: make seed loads the full catalog; re-running changes nothing; /v1/embed returns 384-d vectors; RSS of the service printed at startup (psutil optional, or /proc/self/status).
```

## d) Verification
```bash
make up && make migrate && make seed && make seed
docker compose exec -T postgres psql -U flux -d flux -c "select synthetic, count(*) from tools group by 1;"
make run-ret & sleep 5
curl -s localhost:8090/healthz
curl -s localhost:8090/v1/embed -H 'content-type: application/json' -d '{"texts":["list open pull requests"]}' | head -c 120; echo
grep VmRSS /proc/$(pgrep -f "uvicorn retrieval.app")/status
kill %1
```

## e) Defend-it
- *Why bge-small and ONNX?* Small, strong on short text retrieval, and runs on CPU without PyTorch (laptop budget).
- *Why index parameter names?* They carry intent words like repo, bucket, query that descriptions often omit (D18).
- *Why embed at seed time?* Catalog vectors are static; only queries are embedded per request.

## f) Commit and report
`feat(retrieval): local ONNX embeddings and idempotent catalog seed` · Paste back: counts + RSS line. Log the RSS as an environment fact in docs/18.
