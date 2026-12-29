# STEP 10: Context compiler: stable prefix and prefix hash
**Day 3 · 60 min · depends on: STEP-09 · VERIFY: V9**

## a) Goal and why it matters
Make cache-eligible prefixes byte-identical across turns (D1, D15). Interview angle: "What breaks prompt caching?" → any byte change in the prefix (tool order, schema key order, a timestamp in the system prompt).

## b) Files
`gateway-go/internal/compiler/{compile.go,canonicaljson.go}` (+ tests), wiring into the chat path, `X-Flux-Prefix-Hash` header.

## c) CODING-AGENT PROMPT
```
Implement STEP 10 of FluxCascade. Read CLAUDE.md, docs/03-LLD.md §3.8, docs/06-DECISIONS.md D1, D15. Read V9 (Anthropic prompt caching: prefix order and minimum cacheable size) and cite it in a comment explaining why ordering matters; don't hard-code a minimum size in logic, only in bench config.

Requirements:
1. canonicaljson: re-serialize any JSON schema with sorted keys and no insignificant whitespace (handle nested objects/arrays; numbers preserved as written via json.Number).
2. Compile(req) → compiled req + PrefixInfo{Hash, Bytes}: tools sorted by name with canonical schemas; system split into static and dynamic parts (dynamic = anything matching configured volatile patterns, e.g., ISO timestamps, UUIDs; moved to the end of the system or into the latest user turn, per config); history unchanged.
   Hash = sha256 over the serialized tools + static system. Record flux.prefix_hash and flux.prefix_bytes on the compiler.compile span; set X-Flux-Prefix-Hash (12 hex chars).
3. Never put request IDs, timestamps or retrieval scores into tools or system.
4. Tests: shuffled tool order → same hash; schema key reorder → same hash; adding a timestamp to the system → same hash (moved out) and the timestamp still reaches the model; a changed tool description → different hash; benchmark-style test over 5 simulated turns of one task → one distinct hash.

Acceptance criteria: tests green; two curl turns in the same task show the same X-Flux-Prefix-Hash; per_turn strategy turns usually show different hashes.
```

## d) Verification
```bash
make test
# run two turns as in STEP-09 for per_task and per_turn; compare X-Flux-Prefix-Hash
```

## e) Defend-it
- *Why canonical JSON?* Two semantically equal schemas can serialize differently (key order), which silently breaks caching.
- *Where do dynamic values go?* After the stable part, so only the tail of the prompt changes.
- *How will you prove it matters?* M3's prefix-change rate per strategy, from the benchmark.

## f) Commit and report
`feat(gateway): stable-prefix context compiler with prefix hashing` · Paste back: test output + the two hashes per strategy.
