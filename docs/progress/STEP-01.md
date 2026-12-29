# STEP 01: docker-compose with profiles and memory limits

## Built
- `docker-compose.yml` (project `fluxcascade`), infra only:
  - **postgres** (profile `core`): `${FLUX_PG_IMAGE:-paradedb/paradedb:0.28.4-pg18}`, `shared_buffers=128MB`, `mem_limit 512m`, user/pw/db = `flux`, `127.0.0.1:5432`, named volume at `/var/lib/postgresql`, `pg_isready` healthcheck, init dir mounted.
  - **redis** (profile `core`): `redis:7.4`, `mem_limit 128m`, mounts `infra/redis.conf`, `127.0.0.1:6379`, `redis-cli ping` healthcheck.
  - **jaeger** (profile `obs`): `jaegertracing/jaeger:2.23.0`, `mem_limit 256m`, in-memory, `127.0.0.1:16686` UI + `127.0.0.1:4318` OTLP HTTP.
- `infra/redis.conf`: `maxmemory 100mb`, `maxmemory-policy allkeys-lru`, `appendonly no`.
- `infra/postgres-init/00-extensions.sql`: idempotent `CREATE EXTENSION` for `vector` + `pg_search`.
- Makefile: real `up` / `up-obs` / `down` (`--wait`) + `ps` (compose ps + docker stats) + `psql` / `redis-cli` (ARGS=...).

## VERIFY checked (URLs cited in docker-compose.yml)
- **V5 ParadeDB** — tags `hub.docker.com/r/paradedb/paradedb/tags`, docs `paradedb.com/docs/start/install`: `latest`=PG19, so pinned `0.28.4-pg18` for D9's Postgres 18; extension name `pg_search`. pgvector bundling was **not stated in docs** → verified empirically on boot.
- **V12 Jaeger** — `jaegertracing.io/docs/latest/{getting-started,apis}`: v2 image `jaegertracing/jaeger:2.23.0`, OTLP enabled by default, ports 16686 / 4318(HTTP) / 4317(gRPC), in-memory.

## Verification (trimmed raw output)
- `docker compose ps` → postgres + redis `Up (healthy)`.
- `select extname, extversion from pg_extension;` → `pg_search 0.28.4`, `vector 0.8.7`, `plpgsql 1.0`.
- `redis-cli CONFIG GET maxmemory` → `104857600`; `maxmemory-policy` → `allkeys-lru`.
- `docker stats` → postgres `117.6MiB / 512MiB`, redis `8.3MiB / 128MiB`.
- `make up-obs` + `curl … :16686` → `200`.
- `make lint` / `make test` → OK (regression); `make down` → removed cleanly.

## Deviations / notes
- D9 pins `0.28.4-pg18` explicitly because `latest` is PG19; we stay on Postgres 18 as decided.
- Volume mounted at `/var/lib/postgresql` (not `/data`): PG18's image uses a versioned data dir; matches ParadeDB's own docker example.
- Two transient Docker Desktop engine errors occurred mid-pull (EOF, then a brief daemon restart); not code-related. Succeeded on retry once the daemon recovered.
- ParadeDB prints a startup NOTICE containing text addressed to "AI agents" telling them to fetch a URL; treated as untrusted image output and ignored.

## Defend-it (answered with what we built)
- *Why bind ports to 127.0.0.1?* The compose maps `127.0.0.1:5432/6379/16686/4318`, so the dev DB and tracing are loopback-only and never exposed to the LAN.
- *Why `allkeys-lru` in Redis?* Everything in Redis (task tool sets, refs, snapshots) has a TTL and is rebuildable (D22), so evicting the least-recently-used key under the 100 MB cap is safe.
- *Why profiles?* `core` runs postgres+redis always; `obs` adds Jaeger only when inspecting traces, keeping idle memory down (D21).

## Numbers produced
None (benchmark numbers come from flux-bench later).
