# STEP 02: Gateway skeleton: config, slog, health, auth → role mask
**Day 1 · 60 min · depends on: STEP-00**

## a) Goal and why it matters
A production-shaped HTTP server: validated config, structured logs, graceful shutdown, health endpoints, and server-side authorization (D25). Interview angle: "Where does the role come from?" → from server config keyed by API key, never from the client.

## b) Files
`gateway-go/internal/config/config.go` (+ `_test.go`), `gateway-go/internal/httpapi/{server.go,middleware.go,health.go}` (+ tests), `gateway-go/cmd/gateway/main.go`, `Makefile` (run-gw).

## c) CODING-AGENT PROMPT
```
Implement STEP 02 of FluxCascade. Read CLAUDE.md, docs/03-LLD.md §3.1, docs/05-API-SPEC.md §5.1 (auth, ops endpoints, errors), docs/12-SECURITY.md T1/T5/T8.

Requirements (standard library only; net/http with Go 1.22+ method routing):
1. internal/config: load FLUX_* env vars into a Config struct once; defaults in code; validate (fail fast with a clear message). Fields now: ListenAddr (:8080), APIKeys (FLUX_API_KEYS="key:mask,key2:mask"), MaxBodyBytes, ShutdownTimeout, Debug. Never log key values; log only the count of keys.
2. internal/httpapi middleware chain: request ID (generate if absent, return X-Request-Id), recover (panic → 500 JSON, logged), body size limit (413 flux_code body_too_large), auth.
   Auth: accept "Authorization: Bearer <key>" or "x-api-key: <key>"; compare with crypto/subtle.ConstantTimeCompare against every configured key (don't short-circuit by length); put the role mask in the request context via a typed key. Unknown → 401 flux_code unauthorized. Any client header that tries to set a role is ignored.
3. Endpoints: GET /healthz (no auth) → {"status":"ok"}; GET /readyz (no auth) → 200 now, dependency checks come in later steps (leave a clearly named hook).
4. slog JSON handler; every log line has request_id; never log bodies or auth headers.
5. Graceful shutdown on SIGINT/SIGTERM with ShutdownTimeout.
6. Tests (table-driven, -race): config parsing incl. bad formats; auth (valid bearer, valid x-api-key, wrong key, missing, spoofed role header ignored); body limit; panic recovery; healthz.
7. Makefile run-gw: `cd gateway-go && go run ./cmd/gateway`.

Acceptance criteria: make test green; curl checks below behave as listed.
```

## d) Verification
```bash
make test
FLUX_API_KEYS="devkey:1,adminkey:4" make run-gw &
sleep 1
curl -s localhost:8080/healthz                                                    # {"status":"ok"}
curl -s -o /dev/null -w "%{http_code}\n" -H "Authorization: Bearer nope" localhost:8080/v1/chat/completions   # 401
kill %1
```

## e) Defend-it
- *Why constant-time comparison?* It prevents timing attacks that reveal a key byte by byte (T8).
- *Why put the role mask in context instead of a global?* It's request-scoped data, testable, and it flows to every layer without hidden coupling.
- *Why fail fast on config?* A misconfigured gateway should refuse to start, not serve wrong behavior.

## f) Commit and report
`feat(gateway): config, structured logging, health and API-key auth` · Paste back: test output + curl results.
