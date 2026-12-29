# 12 · Security and threat model

| # | Threat | Vector | Mitigation | Test |
|---|---|---|---|---|
| T1 | Tool leakage across roles | a client claims a higher role | role mask only from server config by API key (D25); RBAC predicate in every SQL CTE; gateway intersects tool lists with the role mask again before sending upstream | RBAC property test, M10 = 0 |
| T2 | Ref leakage across sessions | guessing `ref://` IDs | refs are namespaced by session in the key; deref checks the session; IDs are content hashes (no enumeration value) | cross-session deref test |
| T3 | Prompt injection via tool output | a tool result tells the model to call destructive tools | projections are marked as tool data; destructive tools are only in admin masks; the gateway never auto-executes client tools (only `flux_deref`/`search_tools`, which are read-only) | test that a deref result can't add tools |
| T4 | Secret exposure | keys in logs or streamed output | never log bodies or headers; `.env` git-ignored and denied to Claude Code; SSE redaction guard (stretch) | log scan test, redaction tests |
| T5 | Resource exhaustion | huge bodies, deref loops, slow clients | `FLUX_MAX_BODY_BYTES`, max 2 deref hops, per-request timeouts, context cancellation on client disconnect | tests for each limit |
| T6 | Data to third parties | real data sent to free tiers | synthetic-only rule; bench refuses real runs without the `synthetic: true` dataset flag | bench guard test |
| T7 | Supply chain | unpinned images | compose images pinned by version tag (and digest on Day 7); `go.sum`, `requirements.lock` committed | review |
| T8 | Timing attack on API keys | key comparison | `crypto/subtle.ConstantTimeCompare` | unit test exists |

Out of scope for v1: TLS termination (localhost), multi-tenant isolation, OAuth, audit logs. Listed as future work.
