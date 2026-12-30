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

## Ollama guardrails (STEP-14 — laptop: 16 GB RAM, 4 GB VRAM, RTX 3050 Laptop)
1. **Model**: smallest reliably tool-capable model, ~1–3B params, 4-bit quant, never above 4B; must fit 4 GB VRAM with headroom (target ≤ 3 GB used). Chosen default: `llama3.2:3b` (Q4_K_M, ~2.0 GB, tools, no thinking mode). Smaller alternative: `qwen3:1.7b` (~1.4 GB, but defaults to a thinking mode). Verify 100% GPU with `ollama ps` after a call (V4).
2. **Context**: capped at 4096 via `OLLAMA_CONTEXT_LENGTH` (its default). Per-request `num_ctx` is not supported on `/v1/messages` (V3).
3. **Ollama server**: `OLLAMA_MAX_LOADED_MODELS=1`, `OLLAMA_NUM_PARALLEL=1`, `OLLAMA_KEEP_ALIVE=2m` (names verified in V3 FAQ; `setx` commands in docs/08 §8.4).
4. **Concurrency**: Ollama runs use concurrency 1; real Groq/Gemini runs use at most 2.
5. **Lifecycle**: start Ollama only for real-provider steps; all other tests use mocks. Quit Ollama (tray) after a real run.
6. **Docker**: keep postgres 512m / redis 128m; start Jaeger (profile `obs`) only to inspect traces; `make down` at every checkpoint.
7. **smoke-real** prints a one-line resource check: model name, `ollama ps` GPU/CPU split, and `nvidia-smi` VRAM used — nothing else about the system.

### Measured Ollama fit (2026-12-30, this laptop)
- `OLLAMA_CONTEXT_LENGTH` **unset** → `llama3.2:3b` loaded at **131072** context, **18 GB, 90% CPU** (off the GPU).
- Vars set + `ollama serve` from a shell that exports them → **2.9 GB, 26/29 layers on GPU (~80% GPU)**; only ~3.3 GB VRAM free, Ollama keeps ~1 GB headroom. Free RAM was ~2.8 GB → **keep Jaeger and other apps closed during real runs**.
- `setx` does not change a running tray app or an open shell; export the vars in the shell that starts `ollama serve`. Full detail + the smoke resource-check thresholds (FAIL if context > 4096 or GPU < 75%; WARN 75–100%) are in docs/08 §8.4.
