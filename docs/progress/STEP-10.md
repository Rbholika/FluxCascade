# STEP 10: Context compiler — stable prefix and prefix hash

## Built
- **`compiler/canonicaljson.go`** — `Canonicalize(raw)` re-serializes any JSON schema with object keys sorted and no insignificant whitespace, recursing through nested objects/arrays. Numbers are preserved exactly via `json.Number` (re-formatting `1.0`→`1` would itself change bytes and break caching). Strings escaped via the stdlib encoder.
- **`compiler/compile.go`** — `Compile(ctx, req)` returns a cloned, compiled request + `PrefixInfo{Hash, Bytes}`:
  1. tools sorted by name, each schema canonicalized;
  2. the system prompt split into a **static** part and the **volatile** values it contained (config regexps: ISO-8601 timestamps, UUIDs). Volatile values are moved out of the cacheable region — to the system tail (`PlaceSystemSuffix`, default) or onto the latest user turn (`PlaceUserTurn`) — so they still reach the model but never sit inside the cached prefix. Whitespace left by removal is collapsed so the static bytes don't depend on where the value sat;
  3. `Hash = sha256(canonical tools ‖ static system)` in the provider's `tools → system` order; span `compiler.compile` records `flux.prefix_hash`, `flux.prefix_bytes`, `flux.tools`.
- Chat handler runs the compiler after selection, replaces `req` with the compiled copy, and sets `X-Flux-Prefix-Hash` (first 12 hex). History is left untouched (except the optional user-turn dynamic suffix). The input request is never mutated (`Clone`).

## Why ordering matters (VERIFY V9)
Anthropic prompt caching (https://docs.claude.com/en/docs/build-with-claude/prompt-caching): "Cache prefixes are created in the following order: `tools`, `system`, then `messages`", and a hit "requires 100% identical prompt segments" up to the cached block — a tool-definition change invalidates the whole cache. So equal tool sets + system must serialize to equal bytes, or the provider's prefix cache silently misses. The **minimum cacheable length is model-dependent** (e.g. 1,024 tokens for Opus 4.8; other values elsewhere), so it lives in bench config (STEP-15/16), never in this compile logic.

## Verification (trimmed raw output)
```
go test ./internal/compiler → ok (shuffled tools=same hash; key reorder=same; changed
  description=different; volatile system value=same hash & still delivered; user-turn
  placement; 5 turns of one task=1 hash; input not mutated)
Live (mock upstream):
  per_task  turn1=ffd43a5be001  turn2=ffd43a5be001   (identical across turns — frozen set)
  per_turn  A=0514776715b6      B=e89743449e16       (differ: different query → different tools)
make lint clean; make test 38 Go pkgs + pytest 38 passed
```
Acceptance met: two per_task turns share one `X-Flux-Prefix-Hash`; per_turn turns differ when the query changes.

## Deviations / notes
- The literal test "adding a timestamp → same hash" is implemented as the real caching property: the **same template with a changing volatile value** hashes the same (and the value still reaches the model). A prompt with vs without a whole timestamp clause is a different template and *should* differ.
- Volatile detection is pattern-based config (timestamps/UUIDs), not a claim that all volatility is caught; an agent that injects other volatile text would need its pattern added. Documented as the knob it is.

## Teach-back (3 choices, ≤ 3 lines each)
1. **Canonical JSON.** Two semantically equal schemas can serialize differently (key order, spacing); the provider sees bytes, so unequal bytes = cache miss. Canonicalizing makes equal schemas equal bytes.
2. **Move volatile values to the tail.** The cache prefix is literal bytes in `tools → system` order; a timestamp in the middle of system makes everything after it uncacheable. Pulling volatile values to the end maximizes the stable prefix.
3. **Hash as a proxy metric.** The prefix hash lets the bench count cache-eligible turns (M3 prefix-change rate) without a real provider, and lets a human see cache stability in one header.

## Defend-it
- *Why canonical JSON?* Equal schemas that serialize differently silently break caching; canonicalization removes that failure mode.
- *Where do dynamic values go?* After the stable part (system tail or user turn), so only the prompt's tail changes turn to turn.
- *How will you prove it matters?* M3's per-strategy prefix-change rate from the benchmark (STEP-16/17) — per_task should be ~stable, per_turn should churn.

## Numbers produced
None logged to docs/18 (prefix-change rate is an M3 bench output, STEP-16/17). The two live hashes above are a local smoke, not a measured result.
