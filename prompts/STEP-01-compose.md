# STEP 01: docker-compose with profiles and memory limits
**Day 1 · 60 min · depends on: STEP-00 · decision needed: D9 (ParadeDB/PG18 vs pgvector/PG16)**

## a) Goal and why it matters
Infrastructure in containers, everything else native, with hard memory caps (D21). Interview angle: "How do you keep a dev stack reproducible and light?" → pinned images, profiles, limits, health checks.

## b) Files
`docker-compose.yml`, `infra/redis.conf`, `infra/postgres-init/00-extensions.sql`, `Makefile` (up, up-obs, down, psql, redis-cli, ps).

## c) CODING-AGENT PROMPT
```
Implement STEP 01 of FluxCascade. Read CLAUDE.md, docs/09-RESOURCE-BUDGET.md, docs/02-HLD.md §2.3, docs/06-DECISIONS.md D9/D21/D22.

First ask me: "D9 confirmed (ParadeDB image, Postgres 18) or fallback (pgvector image, Postgres 16)?" and use the answer.

Requirements:
1. docker-compose.yml with three services:
   - postgres, profile core: image from env FLUX_PG_IMAGE with a pinned default tag.
     ParadeDB path: check the current paradedb/paradedb tags on Docker Hub / docs.paradedb.com and pin one explicitly (VERIFY V5); confirm the image ships pgvector.
     Fallback path: pgvector/pgvector with a pinned pg16 tag.
     mem_limit 512m; command sets shared_buffers=128MB; user/password/db = flux; port 5432 bound to 127.0.0.1 only; named volume; healthcheck with pg_isready.
     Mount infra/postgres-init/ to /docker-entrypoint-initdb.d: CREATE EXTENSION IF NOT EXISTS vector; and, ParadeDB path only, the pg_search extension per the docs.
   - redis, profile core: pinned redis 7.4 image; mem_limit 128m; mounts infra/redis.conf (maxmemory 100mb, maxmemory-policy allkeys-lru, appendonly no); 127.0.0.1:6379; healthcheck redis-cli ping.
   - jaeger, profile obs: pinned Jaeger image that accepts OTLP over HTTP (VERIFY V12 for the current image name, OTLP enablement and ports); mem_limit 256m; in-memory storage; UI 127.0.0.1:16686, OTLP HTTP 127.0.0.1:4318.
2. Makefile: up = `docker compose --profile core up -d --wait`; up-obs adds --profile obs; down = `docker compose --profile core --profile obs down`; psql; redis-cli; ps = `docker compose ps` + `docker stats --no-stream`.
3. Add a comment at the top of docker-compose.yml with the doc URLs you used for each image.

Acceptance criteria:
- `make up` → postgres and redis healthy within ~60 s
- `make psql -c "select extname, extversion from pg_extension"` lists vector (and pg_search on the ParadeDB path)
- `make redis-cli ping` → PONG; `CONFIG GET maxmemory` → 104857600
- `docker stats --no-stream` shows limits 512MiB / 128MiB
- `make up-obs` → Jaeger UI loads at http://localhost:16686
```

## d) Verification
```bash
make up && make ps
docker compose exec -T postgres psql -U flux -d flux -c "select extname, extversion from pg_extension;"
docker compose exec -T redis redis-cli CONFIG GET maxmemory
make up-obs && curl -s -o /dev/null -w "%{http_code}\n" http://localhost:16686   # → 200
make down
```

## e) Defend-it
- *Why bind ports to 127.0.0.1?* Dev databases shouldn't be reachable from the LAN.
- *Why allkeys-lru in Redis?* Everything we store has a TTL and can be rebuilt; under memory pressure, evicting the least recently used is safe (D22).
- *Why profiles?* Jaeger is needed only when looking at traces; profiles keep idle memory low.

## f) Commit and report
`feat(infra): compose with core/obs profiles, pinned images and memory limits` · Paste back: verification output + which D9 path you chose.
