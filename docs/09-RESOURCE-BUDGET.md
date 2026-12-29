# 09 · Resource budget (keep the laptop light)

| Component | Where it runs | Limit | When it runs |
|---|---|---|---|
| Postgres (ParadeDB or pgvector image) | Docker, profile `core` | `mem_limit: 512m`, `shared_buffers=128MB` | Day 2 onward, while working |
| Redis | Docker, profile `core` | `mem_limit: 128m`, `maxmemory 100mb`, LRU | Day 3 onward |
| Jaeger all-in-one | Docker, profile `obs` | `mem_limit: 256m`, in-memory storage | only when looking at traces |
| gateway, mockupstream | native Go in WSL | n/a (small) | while working |
| retrieval-py | native Python venv | single uvicorn worker | while working |
| fastembed + bge-small (ONNX) | inside retrieval-py | measured: 222 MB venv for fastembed + FastAPI + psycopg | loaded once at startup |
| Ollama | Windows app (GPU if present) or WSL | smallest tool-capable model (V4) | **only** STEP-14 onward and real runs |

## Rules
1. `make up` starts only `core`. `make up-obs` adds Jaeger. `make down` at the end of every session.
2. No PyTorch, no CUDA wheels, no sentence-transformers.
3. Mocks are the default upstream for tests and most scenarios.
4. Builds run natively; no Docker builds of Go/Python images during development (the optional `Dockerfile`s for the README demo come on Day 7).
5. Real-provider runs are batched and guarded by the request budget (07 §7.5).

## Suggested `%UserProfile%\.wslconfig` (adjust memory to about half your RAM)
```ini
[wsl2]
memory=6GB
processors=4
networkingMode=mirrored   # lets WSL reach Windows Ollama on localhost:11434
```
Run `wsl --shutdown` after editing. Check Docker Desktop → Settings → Resources too.
