# STEP 02: Gateway skeleton — config, slog, health, auth → role mask

## Built
- `internal/config`: `Load()` parses FLUX_* once, defaults in code, fails fast on bad input. Fields: `ListenAddr` (:8080), `APIKeys` (`FLUX_API_KEYS="key:mask,..."` → `[]APIKey{Key, Mask uint64}`), `MaxBodyBytes` (1 MiB), `ShutdownTimeout` (10s), `Debug`. Key values never logged; parse errors reference entries by position, not text.
- `internal/httpapi`: middleware chain requestID → accessLog → recover → bodyLimit → auth → mux (Go 1.22 method routing). slog JSON access log with `request_id`, status, duration — never bodies/headers.
  - Auth: `Authorization: Bearer <key>` or `x-api-key: <key>`; `crypto/subtle.ConstantTimeCompare` against every key, no length/first-match short-circuit; role mask put in request context via a typed key. Unknown/missing → 401 `unauthorized`. No client role header is ever read.
  - `GET /healthz` (no auth) → `{"status":"ok"}`; `GET /readyz` (no auth) → 200 now, with a named `AddReadyCheck` hook for Redis/retrieval in later steps.
  - Body over limit → 413 `body_too_large`; panic → 500 `internal_error` (logged).
- `cmd/gateway/main.go`: wiring + graceful shutdown on SIGINT/SIGTERM bounded by `ShutdownTimeout`; logs key **count** only.
- Makefile `run-gw` runs the gateway natively.

## VERIFY checked
- None external — standard library `net/http` only (no provider/API fields touched this step).

## Verification (trimmed raw output)
- `go vet ./...` clean; `go test ./...` → config + httpapi `ok`.
- Live (`FLUX_API_KEYS="devkey:1,adminkey:4"`):
  - `GET /healthz` → `{"status":"ok"}`, `X-Request-Id` set.
  - bad bearer → `/v1/chat/completions` → **401**; valid bearer → **404** (route lands in a later step).
  - missing key → `{"error":{...,"flux_code":"unauthorized"}}`.
  - startup log: `"api_keys":2` (no key values); per-request logs carry `request_id`.
- `make lint test` green.

## Deviations / notes
- `/v1/*` endpoints don't exist yet, so a valid key there is 404 by design (auth passes, mux has no route).
- Role-mask type is `uint64` (D13: ≤64 roles as a bitmask).
- `MaxBodyBytes` default 1 MiB; configurable via `FLUX_MAX_BODY_BYTES` for large histories later.

## Teach-back (3 choices, ≤ 3 lines each)
1. **Role mask from context, keyed by API key (D25).** Auth resolves the mask server-side and stashes it in request context via an unexported key; downstream layers read it through `RoleMaskFrom`, so authorization data never comes from the caller and flows without globals.
2. **Constant-time, non-short-circuiting key match (T8).** We `ConstantTimeCompare` against every configured key and never break early or branch on length, so response timing leaks neither which key matched nor how many bytes agreed.
3. **Fail-fast validated config.** `Load()` validates and returns a clear, secret-free error; `main` exits non-zero rather than booting a misconfigured gateway that would serve wrong behavior.

## Defend-it (answered with what we built)
- *Why constant-time comparison?* `matchKey` uses `crypto/subtle.ConstantTimeCompare` over all keys; a timing attacker can't recover a key byte-by-byte (T8), and the no-early-exit loop hides which/how-many keys were tried.
- *Why role mask in context, not a global?* It's request-scoped, so it's trivially testable (the echo test reads it back) and flows to every handler without hidden shared state or coupling.
- *Why fail fast on config?* `Load` returns an error on empty listen addr, non-positive body limit, or malformed keys, and `main` exits 1 — a bad gateway refuses to start instead of silently misbehaving.

## Numbers produced
None.
