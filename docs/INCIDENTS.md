# Incident log & postmortems

Every incident that cost real debugging time, with evidence. This is an interview
artifact: each entry is something that went wrong, how it was caught, how it was isolated,
and the guardrail that now prevents a repeat.

**Verification.** Every claim cites a commit SHA, a test, a `docs/18-MEASUREMENTS-LOG.md`
row, or a result/log file. Items from the build session (pair-programming) that are **not**
in git history are marked `source: build session (not in git history)`; where the repo
contradicts a remembered detail the repo wins and the discrepancy is noted. No numbers are
from memory. Where a step was not recorded it says **"not recorded"** rather than inventing one.

**Fields per incident:** Symptom · Detected (which test/run/log/reviewer caught it) ·
Debugging (how it was isolated) · Root cause · Fix (SHA) · Test/guardrail · Lesson ·
Status (fixed/open) · Severity.

Severities: **security** (an exposure or an authorization default), **data-integrity** (a
number or dataset could have been wrong), **correctness** (the gateway would behave
wrongly), **dev-experience** (cost time, no shipped-artifact risk).

**This log holds 84 incidents** (A–G below), all **fixed** (E28 resolved in Phase 3 — the per_task overhead split is now measured, not inferred; its re-measurement surfaced E31; the D28 hedge work surfaced E32, a post-hoc verdict relabel caught in review, then E33 — a budget that wedged shut — E34 — an estimator that censored its own tail — E35 — a hash used as an RNG whose clustered draws were caught before use — E36 — the E33 wedge reintroduced by the E32 concurrency change, caught only by CI `-race` — E37 — a warmth cache shared across sweep cells that starved the estimator and masked the gap rule, caught by instrumenting instead of theorising — and E38/E39, two Part-C dev-experience papercuts, an empty env var that crashed the budget guard and a dry-run that printed the wrong max_tokens — and E40, the first D29 `gen_tasks --go` run crashing on a 503 with no retry and no partial persistence, now retry-bounded-against-budget and resumable — and E41, two papercuts the first clean-stop retry run exposed: the dirty-tree guard blocking `--resume` on the run's own untracked output, and a validator that called an empty run "0/0 pass" — and E42, the E41 guard fix proving incomplete because `git status --porcelain` collapses a fully-untracked dir to `?? evals/tasks/`, caught only on a real `--resume` because the E41 tests used synthetic porcelain, now fixed with `-uall` and a real-git test — and E43, the first real generation scoring 22/24 because the prompt never stated a first-tool-on-primary-server rule the validator enforces, fixed by stating it rather than relaxing the validator — and E44, the regeneration do-not-duplicate list being keyed by slot rather than task id so it would have dropped a kept same-slot task and let the generator recreate a duplicate, caught in review and fixed by replacing `--slots` with `--replace <id,…>` — and E45, the most consequential D29 catch: the oracle was circular, checking `answer_contains` against the generator's own scripted answer and ignoring mock errors, so fabricated gold (a closed ticket that isn't in the fixture, files that don't exist, a service the failed deploy never was) passed its own check — fixed pre-freeze with a hard grounding gate that traces every asserted value to the prompt or to data the agent actually READ, never to its own write, which re-scored the first candidates from 22/24 to 12/24 and flagged 3 of 11 reviewer-keeps as ungrounded). A
separate **Findings** section records a discovery that was not a bug, and a **Guardrails**
section records the checks that caught problems by design. Counts match the summary table.

---

## A · Environment & tooling

### A1 — PowerShell ran WSL bash instead of Git Bash
- **Symptom:** `make preflight` from PowerShell dispatched `bash` to the WSL distro, not Git Bash; paths/tool versions were wrong.
- **Detected:** tool paths in the output were `/usr/bin/...` (WSL), not `/mingw64/...`.
- **Debugging:** compared the resolved `bash` path; `source: build session (not in git history)`.
- **Root cause:** Windows resolves `bash` to `wsl.exe bash` when WSL is installed.
- **Fix:** run the POSIX scripts from Git Bash explicitly; documented in dev setup.
- **Test/guardrail:** none — doc/process.
- **Lesson:** "On Windows, `bash` is ambiguous — WSL and Git Bash are different machines."
- **Status:** fixed · **Severity:** dev-experience.

### A2 — Windows Store python stub detected as Python
- **Symptom:** preflight found a `python` that was the Windows Store **stub** (opens the Store, runs nothing).
- **Detected:** the stub returns success but no version string in a script.
- **Debugging:** probed `--version` output; the stub produced none.
- **Root cause:** the App Execution Alias shadows `python`/`python3` on PATH.
- **Fix:** `31cdc2e` — preflight probes `python3.12` → `python` → `python3` and skips the stub.
- **Test/guardrail:** preflight is the gate (ordered, stub-aware).
- **Lesson:** "A binary that exits 0 isn't proof it works — probe for real output."
- **Status:** fixed · **Severity:** dev-experience.

### A3 — `make` / `jq` missing on native Windows
- **Symptom:** `make` and `jq` absent on a clean Windows box.
- **Detected:** command-not-found at first use.
- **Debugging:** `source: build session (not in git history)`.
- **Root cause:** neither ships with Windows.
- **Fix:** `winget` (ezwinports `make`, `jq`) + PATH fix in `~/.bashrc`.
- **Test/guardrail:** preflight checks for them.
- **Lesson:** "The toolchain is part of the repo's contract — write down how to get it."
- **Status:** fixed · **Severity:** dev-experience.

### A4 — CMD treated `#` comments as arguments
- **Symptom:** commands pasted with trailing `# comment` failed in CMD, which passed `#...` as args.
- **Detected:** the failing command at paste time.
- **Debugging:** `source: build session (not in git history)`.
- **Root cause:** `#` is a comment in bash, an argument in CMD.
- **Fix:** run in Git Bash, or paste without inline comments.
- **Test/guardrail:** none — doc/process.
- **Lesson:** "Comment syntax is shell-specific; don't assume POSIX in CMD."
- **Status:** fixed · **Severity:** dev-experience.

### A5 — API keys appeared in pasted terminal output
- **Symptom:** live-provider keys were visible in pasted console output.
- **Detected:** a reviewer (operator) spotted the keys in the paste.
- **Debugging:** n/a — the exposure was visible, not inferred.
- **Root cause:** a terminal paste included lines that echoed the keys.
- **Fix:** the exposed keys were **revoked and rotated**; `.env` holds `NAME=value` only; keys are stripped from anything pasted; `.env` is never read/printed/committed; no key value appears in any doc (this one included).
- **Test/guardrail:** process rule + auto-mode deny on reading `.env*`.
- **Lesson:** "Treat a pasted terminal as public; rotate on any doubt."
- **Status:** fixed · **Severity:** security.

### A6 — `go.mod` directive forced 1.23 → 1.26 by OTel deps
- **Symptom:** `go mod tidy` rewrote the `go` directive to `1.26`; the plan had pinned `1.23`.
- **Detected:** the directive change after `go mod tidy`.
- **Debugging:** traced the requirement through `otlptracehttp` v1.48 → `grpc-gateway/v2 v2.34.0` and `golang.org/x/net v0.63.0`, both declaring `go 1.26.0`.
- **Root cause:** those transitive deps set the floor; no 1.24/1.25 middle ground.
- **Fix:** `974b044` — bump the directive to 1.26, keep current OTel; ratified as [D26](06-DECISIONS.md). CI selects Go via `go-version-file`.
- **Test/guardrail:** CI `go-version-file: gateway-go/go.mod`; preflight checks ≥1.23.
- **Lesson:** "A toolchain version is a transitive dependency too — one explicit bump beats freezing observability."
- **Status:** fixed · **Severity:** dev-experience.

### A7 — Git pager and bracketed-paste artifacts broke commands
- **Symptom:** `git log`/`diff` opened a pager and stalled; bracketed-paste left `[200~` / trailing `~`.
- **Detected:** stalled/garbled commands at the prompt.
- **Debugging:** `source: build session (not in git history)`.
- **Root cause:** interactive defaults (pager, paste mode).
- **Fix:** `git --no-pager ...`; paste one line at a time.
- **Test/guardrail:** scripted git uses `--no-pager`.
- **Lesson:** "Interactive defaults are hostile to automation."
- **Status:** fixed · **Severity:** dev-experience.

### A8 — Ruff EXE001 failed Linux CI over a shebang
- **Symptom:** `ruff` EXE001 ("shebang present but file not executable") failed Linux CI on Python scripts.
- **Detected:** the CI lint job.
- **Debugging:** the first fix `9f78ed9` marked the script executable (`chmod +x`) — which does **not** hold through a Windows working tree, so CI kept failing.
- **Root cause:** Windows doesn't persist the Unix exec bit.
- **Fix:** `01cc585` — remove the shebangs (`check_numbers.py`; the Gemini repro script), which are run as `python <file>`.
- **Test/guardrail:** `ruff` in `make lint`/CI.
- **Lesson:** "The exec bit isn't portable from Windows — drop the shebang."
- **Status:** fixed · **Severity:** dev-experience.

### A9 — `-race` can't run locally (no cgo/gcc)
- **Symptom:** `go test -race` fails locally.
- **Detected:** the local test run.
- **Debugging:** the race detector needs cgo + a C toolchain, absent here.
- **Root cause:** no C toolchain on the Windows box.
- **Fix:** `make test` runs Go without `-race` locally; **CI runs the race build on Linux**. `source: build session`; documented in CLAUDE.md.
- **Test/guardrail:** race build is a CI gate.
- **Lesson:** "Know which checks your dev box can't run, and move them to CI explicitly."
- **Status:** fixed · **Severity:** dev-experience.

### A10 — Test counts looked inconsistent (26 vs 76 vs 90/91)
- **Symptom:** pytest reported different totals across runs.
- **Detected:** comparing run outputs.
- **Debugging:** `source: build session (not in git history)` — traced to subset vs full invocation and infra up/down.
- **Root cause:** subset runs vs full `make test`, and DB tests **skip when infra is down**.
- **Fix:** always compare against the full `make test`; treat skips as infra-state.
- **Test/guardrail:** the full suite is the number of record.
- **Lesson:** "A changing test count usually means a changing environment, not vanishing tests."
- **Status:** fixed · **Severity:** dev-experience.

### A11 — Windows cp1252 console crashed on `→` / `Δ`
- **Symptom:** printing the Tables output (en-dashes, `Δ`) crashed with `UnicodeEncodeError`.
- **Detected:** running `analyze.py` to print the benchmark tables.
- **Debugging:** the traceback pointed at stdout encoding; Windows stdout is cp1252.
- **Root cause:** cp1252 can't encode `→`/`Δ`.
- **Fix:** `c69b95a` — keep tables ASCII-safe and force UTF-8 stdout (`sys.stdout.reconfigure(encoding="utf-8")`, analyze.py:423–426). *(Repo wins over the remembered "STEP-16 fix": the fix lives in the STEP-17 analyze commit.)*
- **Test/guardrail:** none — UTF-8 reconfigure runs before any table print.
- **Lesson:** "On Windows, don't assume UTF-8 stdout — reconfigure it, or keep output ASCII."
- **Status:** fixed · **Severity:** dev-experience.

## B · Data & eval integrity

### B1 — Tool IDs used `/`
- **Symptom:** identifiers used `<server>/<tool>`, colliding with path semantics and provider tool-name rules.
- **Detected:** catalog-load review.
- **Debugging:** not recorded (caught at catalog design).
- **Root cause:** a slash-delimited id scheme.
- **Fix:** `4f340fa` — IDs are `<server>__<tool>`.
- **Test/guardrail:** id format test-guarded in the catalog loader.
- **Lesson:** "Pick an identifier scheme that survives every downstream format."
- **Status:** fixed · **Severity:** data-integrity.

### B2 — Tool descriptions were paraphrased, not verbatim
- **Symptom:** early catalog entries paraphrased upstream MCP descriptions.
- **Detected:** review against the source schemas.
- **Debugging:** compared stored text to the extracted source.
- **Root cause:** descriptions were hand-summarized, not extracted.
- **Fix:** `4f340fa`/`fa6de1b` — re-extract verbatim; gold descriptions in the review sheet.
- **Test/guardrail:** a test asserts stored descriptions match source.
- **Lesson:** "A benchmark is only honest if its inputs are the real thing, byte for byte."
- **Status:** fixed · **Severity:** data-integrity.

### B3 — Query-generator model was retired
- **Symptom:** the planned generator `gemini-2.0-flash` was no longer served.
- **Detected:** the generation call failed on the retired id.
- **Debugging:** queried `models.list` for a live id.
- **Root cause:** free-tier model ids drift.
- **Fix:** `ca37c93`/`4f340fa` — switch to `gemini-3.8-flash`.
- **Test/guardrail:** generator ≠ scored model (the **M2 bias guard**, [D20](06-DECISIONS.md)).
- **Lesson:** "Discover free-tier model ids at runtime and keep generator ≠ judge."
- **Status:** fixed · **Severity:** data-integrity.

### B4 — Two GitHub MCP servers had twin tools
- **Symptom:** near-identical tools from two servers made "the right tool" ambiguous — scoring could mark a correct pick wrong.
- **Detected:** scoring review of ambiguous gold tools.
- **Debugging:** identified interchangeable tool pairs across servers.
- **Root cause:** overlapping catalogs.
- **Fix:** `695c105` — equivalence groups (`config/equivalences.yaml`, 17 groups); credit any group member.
- **Test/guardrail:** equivalence-aware recall/F1 is the scored metric.
- **Lesson:** "When two tools are interchangeable, the metric must say so."
- **Status:** fixed · **Severity:** data-integrity.

### B5 — FTS baseline was a straw man (AND-only)
- **Symptom:** the lexical baseline used websearch **AND** semantics → recall@5 **0.013** ([docs/18](18-MEASUREMENTS-LOG.md)).
- **Detected:** not recorded (fixed pre-session; this transcript does not show how it was first caught).
- **Debugging:** traced to AND-combined query terms dropping almost every match.
- **Root cause:** AND semantics over multi-term queries.
- **Fix:** `d10d584` — add `fts_or` (recall@5 **0.527**); keep `fts_and` labelled.
- **Test/guardrail:** four-way ablation published.
- **Lesson:** "Beat a fair baseline, not a straw man."
- **Status:** fixed · **Severity:** data-integrity.

### B6 — Published results pinned to uncommitted code
- **Symptom:** result files came from a dirty tree, so `git_sha` didn't name the exact code.
- **Detected:** provenance review of the result files.
- **Debugging:** compared the stamped sha to the working-tree state.
- **Root cause:** no gate against running on a dirty tree.
- **Fix:** `6d5b801`/`d10d584` — **dirty-tree guard** (`--allow-dirty` stamps `dirty`); regenerated clean at `d10d584`.
- **Test/guardrail:** dirty-tree guard (see Guardrails).
- **Lesson:** "A number without a clean commit behind it is a rumour."
- **Status:** fixed · **Severity:** data-integrity.

### B7 — "bm25 deterministic" wording was wrong
- **Symptom:** bm25 recall was described as fixed but varied across re-seeds (**0.580–0.587**; hybrid **0.683–0.693**).
- **Detected:** re-seed determinism checks.
- **Debugging:** compared recall across re-seed/rebuild paths.
- **Root cause:** ParadeDB re-scores on index rebuild.
- **Fix:** `41aeb51`/`f3da6b6` — state the range; mark bm25/hybrid as ranged, others stable.
- **Test/guardrail:** determinism check (byte-equal rows on a fixed seed).
- **Lesson:** "Report the range you observe; don't round variance to a point."
- **Status:** fixed · **Severity:** data-integrity.

### B8 — Analyze footnote hardcoded numbers and misattributed "ANN tie-breaking"
- **Symptom:** the footnote hardcoded numbers and blamed variance on "ANN tie-breaking".
- **Detected:** not recorded (fixed pre-session; this transcript does not show how it was first caught).
- **Debugging:** confirmed retrieval uses an **exact scan** ([D13](06-DECISIONS.md)), no ANN; tie-breaks are `score DESC, name ASC` / `-rrf, name`.
- **Root cause:** an explanation invoking a mechanism that doesn't exist.
- **Fix:** `d10d584` — compute footnote numbers from files; remove the ANN claim; document the real tie-break.
- **Test/guardrail:** none — doc review.
- **Lesson:** "Don't explain a number with a mechanism you didn't build."
- **Status:** fixed · **Severity:** data-integrity.

### B9 — README/analyze tables cited `-dirty` scratch files
- **Symptom:** the first README tables drew on dirty/scratch mock files.
- **Detected:** external review of the build transcript.
- **Debugging:** traced the cited files to scratch, not `published/`.
- **Root cause:** tables generated before a clean publish.
- **Fix:** `72a7b97` — clean all-mock re-run published; tables refreshed.
- **Test/guardrail:** `check_numbers.py` ties README to [docs/18](18-MEASUREMENTS-LOG.md); `analyze.py` prefers `published/`.
- **Lesson:** "The README may only quote published, committed runs."
- **Status:** fixed · **Severity:** data-integrity.

### B10 — `full_catalog` baseline sent only the client's ~10 tools, not the catalog
- **Symptom:** the `full_catalog` baseline sent ~10 tool schemas, not the 258-tool catalog it represents.
- **Detected:** `tools_sent` on the baseline didn't match the catalog size.
- **Debugging:** traced the baseline's tool list to the agent's own small declaration.
- **Root cause:** `full_catalog` passes the **client's** tool list through, and the agent declared only a handful.
- **Fix:** `c937227` — `catalog_tools.full_candidate_tools()` supplies the full list; `loop.py` sends it.
- **Test/guardrail:** the baseline's tool count equals the catalog's (observable via `X-Flux-Tools-Sent`).
- **Lesson:** "A baseline has to be the real worst case, or the improvement over it is fiction."
- **Status:** fixed · **Severity:** data-integrity.

## C · Gateway correctness

### C1 — Offload returned 503 when Redis was down
- **Symptom:** a Redis outage turned offloading into a hard 503.
- **Detected:** a store-down test path.
- **Debugging:** traced the offload call failing the whole request on a store error.
- **Root cause:** offload treated a store error as fatal.
- **Fix:** `708dbd2` — degrade (set `flux.degraded`) and continue without offload.
- **Test/guardrail:** `TestChat_OffloadDegradesWhenStoreDown`, `TestPerTaskDegradesWhenStoreDown`.
- **Lesson:** "An optional optimization must fail soft, not take the request down."
- **Status:** fixed · **Severity:** correctness.

### C2 — Non-stream tool calls were dropped
- **Symptom:** tool calls on a non-streaming response were lost in transpilation.
- **Detected:** cross-format transpiler tests.
- **Debugging:** compared streamed vs non-streamed decode paths.
- **Root cause:** the non-stream path didn't assemble tool calls.
- **Fix:** `84649d4` — handle tool calls on both paths.
- **Test/guardrail:** 8 transpiler golden round-trips + `crossformat_test.go`.
- **Lesson:** "Streaming and non-streaming are two code paths; test both for every feature."
- **Status:** fixed · **Severity:** correctness.

### C3 — Default bind & role-mask sign bit
- **Symptom:** the gateway bound a public interface by default; the `bigint` role mask's sign bit was ambiguous.
- **Detected:** Day-1 security review.
- **Debugging:** reasoned through `uint64` (Go) vs signed `bigint` (Postgres) representation.
- **Root cause:** a default public bind and an unreserved bit 63.
- **Fix:** `4416a83` — default bind `127.0.0.1`; usable role bits 0–62, bit 63 reserved, enforced in config validation ([D13](06-DECISIONS.md)).
- **Test/guardrail:** config validation rejects a mask with bit 63 set (`config_test.go`).
- **Lesson:** "Secure and unambiguous by default; a signed `bigint` is not a `uint64`."
- **Status:** fixed · **Severity:** security.

### C4 — OTLP exporter to "localhost" hit ::1 while Jaeger bound IPv4
- **Symptom:** traces didn't reach Jaeger on Windows.
- **Detected:** empty Jaeger UI after a traced run.
- **Debugging:** found `localhost` resolving to IPv6 `::1` while Jaeger's OTLP bound IPv4 `127.0.0.1`.
- **Root cause:** dual-stack `localhost` resolution.
- **Fix:** `fc40af2` — `loopbackToIPv4` normalizes the endpoint.
- **Test/guardrail:** `TestLoopbackToIPv4`.
- **Lesson:** "`localhost` is not an address — on dual-stack hosts it's a coin toss."
- **Status:** fixed · **Severity:** correctness.

### C5 — Upstream 4xx masked as "503 all_providers_failed"
- **Symptom:** a real Gemini `400` surfaced as a blanket `503` — cause opaque.
- **Detected:** the first Gemini run's opaque 503s (11 rows); see [F1].
- **Debugging:** added a typed error so the upstream status/reason reached the client; the real `400` appeared.
- **Root cause:** all upstream errors collapsed into a 503.
- **Fix:** `2c53068` — `RejectedError` carries the status; a 4xx is returned as that 4xx.
- **Test/guardrail:** `TestChatUpstream4xxReachesClientAsThat4xx`, `TestStream4xxNotFailover`.
- **Lesson:** "Never collapse a client error into a server error — you erase the diagnosis."
- **Status:** fixed · **Severity:** correctness.

### C6 — All-429 failure masked as 503
- **Symptom:** when every attempt hit a 429, the client saw a 503, so the eval couldn't flag `rate_limited`.
- **Detected:** a single-provider run where a rate limit scored as a task failure.
- **Debugging:** traced the router returning `all_providers_failed` (503) for an all-429 case.
- **Root cause:** no distinct all-429 return path.
- **Fix:** `d2ff746` — return **429 + Retry-After** when all attempts were 429.
- **Test/guardrail:** `TestAllAttempts429SurfacesRateLimit`, `TestMixed429AndUpstreamStaysAllProvidersFailed`, `TestChatAll429ReturnsRateLimitNot503`.
- **Lesson:** "Preserve the status class the client needs to act on."
- **Status:** fixed · **Severity:** correctness.

### C7 — Client crashed on a 200 with empty/malformed body
- **Symptom:** a mid-stream cut produced a 200 with empty/malformed body; the agent crashed.
- **Detected:** the chaos-midstream test (a cut response).
- **Debugging:** reproduced the cut via the chaos decorator; the client assumed a valid body.
- **Root cause:** no tolerance for a truncated/empty body on a 200.
- **Fix:** `126f4c4` — record it as an error turn (`empty or malformed body (mid-stream cut?)`, pipeline error, rule a).
- **Test/guardrail:** `test_chaos_midstream_writes_valid_rows`.
- **Lesson:** "A 200 is not a promise of a valid body; handle the cut."
- **Status:** fixed · **Severity:** correctness.

### C8 — Gateway dropped `usage.prompt_tokens_details.cached_tokens` (bench rows showed cached=0)
- **Phase/step:** STEP-21 (Phase 2e).
- **Symptom:** bench rows always showed `cached_input_tokens=0`, even where a provider cached the prefix.
- **Detected:** comparing the manual cache probe (which showed `cached_tokens`) to bench rows (0).
- **Debugging:** traced the usage path — `transpile/openai` decoded only prompt/completion tokens; the client-facing usage had no cached field; the reference agent reads `cached_input_tokens`.
- **Root cause:** the gateway never decoded or emitted the cached-token field.
- **Fix:** `61523f7` — decode `prompt_tokens_details.cached_tokens` → `canonical.Usage.CachedInputTokens` → client `cached_input_tokens`.
- **Test/guardrail:** `TestDecodeStreamCachedTokens`.
- **Lesson:** "You can't report a metric you never parse." *(The caching discovery itself is in Findings; streaming-path confirmation is now done — Part C `6cc76fe`: warm 94/95 cached, cold 0/103.)*
- **Status:** fixed (decode/emit path) · **Severity:** correctness (observability).

## D · Local model & resources

### D1 — Ollama default context 131072 → 18 GB RAM, 90% CPU
- **Symptom:** Ollama loaded `llama3.2:3b` with a 131072 default context → ~18 GB RAM, ~90% CPU.
- **Detected:** the live-smoke resource check (STEP-14).
- **Debugging:** found `setx` didn't reach the running process and `ollama run` auto-started a server without the env; set the env where `ollama serve` starts, `taskkill`ed the stray server.
- **Root cause:** Ollama's default `num_ctx`; `setx` ≠ process env.
- **Fix:** `fc40af2` + build-session ops — export `OLLAMA_CONTEXT_LENGTH`, restart `ollama serve` with it; verified ctx 4096, ~2.9 GB, ~80% GPU (26/29), VRAM ~3.8 GB.
- **Test/guardrail:** live-smoke resource check (WARN thresholds); `limits.yaml` pins ctx 4096.
- **Lesson:** "`setx` is not process env, and `ollama run` spawns its own server — set the env where the server starts."
- **Status:** fixed · **Severity:** dev-experience (resource).

### D2 — Ollama `--context-shift` could silently truncate
- **Symptom:** a long prompt could be silently truncated, corrupting an M7 measurement.
- **Detected:** reasoning about context-shift behavior during M7 design.
- **Debugging:** identified that context shifting drops tokens without error.
- **Root cause:** silent truncation on overflow.
- **Fix:** `a566c9a`/`576a70a` — per-turn feasibility + a runtime `ctx_risk` guard; an at-risk row is flagged.
- **Test/guardrail:** feasibility check per turn; `ctx_risk` exclusion class.
- **Lesson:** "Silent truncation is the worst failure — make the model refuse loudly."
- **Status:** fixed · **Severity:** data-integrity.

### D3 — A stale retrieval process held :8090
- **Symptom:** `make run-ret` exited 2 (port in use); a typed `<that PID>` placeholder was run literally.
- **Detected:** the Exit 2 + a literal-placeholder command error.
- **Debugging:** `netstat` to find the holder, `taskkill` it; confirmed the runs were served by unchanged retrieval code (`git diff 68f6705 <run-sha> -- retrieval-py/` empty).
- **Root cause:** a stale server still bound to the port.
- **Fix:** kill the stale PID; provenance note records the empty retrieval diff. `source: build session (not in git history)` (provenance check in git: `68f6705`).
- **Test/guardrail:** provenance note (empty diff) — process.
- **Lesson:** "A port-in-use error can hide a stale server — check what's serving, then prove it's the right code."
- **Status:** fixed · **Severity:** dev-experience.

## E · Benchmark methodology

### E1 — Live smoke: failover hit Ollama's warm prompt cache (36 ms vs 732 ms)
- **Symptom:** a forced Groq→Ollama failover measured 36 ms prompt-eval (warm, `f_sim 1.000`, 1094/1095 cached) vs 732 ms cold.
- **Detected:** the STEP-14 live smoke numbers.
- **Debugging:** read the Ollama server log — the preceding call shared the prefix, warming the cache.
- **Root cause:** an uncontrolled backup cache state.
- **Fix:** `fc40af2` ([D27](06-DECISIONS.md)) — measure cold and warm separately, `backup_cache: cold|warm`, never blended.
- **Test/guardrail:** `ollama_log.py` pairing asserts (cold ≤32 / warm = n−1).
- **Lesson:** "A cache you didn't control is a confound you didn't measure."
- **Status:** fixed · **Severity:** data-integrity.

### E2 — Pacer sized requests from the client body, not the upstream prompt
- **Symptom:** the pacer estimated ~43k tokens from the client body (full candidate list), not the upstream prompt.
- **Detected:** external review of the build transcript.
- **Debugging:** compared the client-body estimate to the real `usage` per turn.
- **Root cause:** the estimate used the wrong size.
- **Fix:** `917b3df`/`a566c9a` — estimate the upstream prompt; `correct_last` with real `usage` (input **and** output).
- **Test/guardrail:** pacing unit tests.
- **Lesson:** "Pace on what you send upstream, then reconcile with the usage you get back."
- **Status:** fixed · **Severity:** data-integrity.

### E3 — Cold M7 run would have measured model load (4–5.5 s)
- **Symptom:** a "cold" failover turn would include Ollama's one-time model load.
- **Detected:** the Ollama log (`llama-server started in 4.53 seconds`).
- **Debugging:** separated the load time from per-request time in the log.
- **Root cause:** model load counted inside the first cold turn.
- **Fix:** `a566c9a`/`576a70a` — a throwaway warm-up (measured once, `warmup_ms` 7016.9 ms, excluded) absorbs load; per-run nonce keeps cold runs cold.
- **Test/guardrail:** model-loaded guard; `ollama_log.py` asserts.
- **Lesson:** "Separate one-time startup from per-request cost."
- **Status:** fixed · **Severity:** data-integrity.

### E4 — Warm-up shared task 0's prefix
- **Symptom:** the warm-up reused task 0's prefix — it would warm a "cold" run.
- **Detected:** reviewing the warm-up query against the first task.
- **Debugging:** confirmed the shared prefix would populate the cache.
- **Root cause:** the warm-up wasn't independent of the tasks.
- **Fix:** `ae6e925` — the warm-up is an unrelated query sharing no task prefix.
- **Test/guardrail:** `ollama_log.py` asserts a cold request reused ≤32 prefix tokens.
- **Lesson:** "A warm-up must not touch the thing you're about to measure cold."
- **Status:** fixed · **Severity:** data-integrity.

### E5 — Nonce position vs the compiler's volatile tail
- **Symptom:** the per-run nonce had to change the cached prefix, not sit in the volatile tail / tool schemas.
- **Detected:** a wire-capture review.
- **Debugging:** verified the nonce's position on the wire; the Ollama log confirmed cold reused ≤28 tokens, warm all-but-one.
- **Root cause:** nonce placement relative to the cacheable prefix.
- **Fix:** `576a70a` — a capture test verifies nonce position on the wire.
- **Test/guardrail:** nonce/max_tokens wire-capture test.
- **Lesson:** "Where you put the unique bytes decides whether the cache sees a new prompt."
- **Status:** fixed · **Severity:** data-integrity.

### E6 — `max_tokens` not sent; reasoning could run to the cap
- **Symptom:** without explicit `max_tokens`, gpt-oss reasoning could consume the whole budget.
- **Detected:** a single-turn output hitting the cap (see [E10]).
- **Debugging:** checked the request had no `max_tokens`.
- **Root cause:** generation was unbounded per provider.
- **Fix:** `a566c9a`/`576a70a` — per-provider `max_tokens` (Groq 1024, Ollama 512), verified on the wire.
- **Test/guardrail:** the same wire-capture test.
- **Lesson:** "Bound generation explicitly per provider."
- **Status:** fixed · **Severity:** data-integrity.

### E7 — Cold/warm total-latency Δ confounded by output length (temp 0.8)
- **Symptom:** whole-request Δ (3561.8 cold / 2109.5 warm ms) mixes prompt-eval with generation length.
- **Detected:** not recorded (fixed pre-session; this transcript does not show how it was first caught).
- **Debugging:** isolated prompt-eval time from the server log.
- **Root cause:** sampling temp 0.8 varies output length per call.
- **Fix:** [docs/18](18-MEASUREMENTS-LOG.md) M7 rows / [D27](06-DECISIONS.md) — report prompt-eval component (1157.3 ms) as the clean number; keep total-latency Δ separate and labelled. (Later addressed generally by [E26].)
- **Test/guardrail:** cold/warm reported separately (D27).
- **Lesson:** "Isolate the component you can defend; label the one you can't."
- **Status:** fixed · **Severity:** data-integrity.

### E8 — The Ollama log was retyped by the model and lost ~62 lines (also redacted user/host)
- **Symptom:** a model-retyped copy of the server log dropped ~62 lines.
- **Detected:** diffing the retyped copy against the original capture.
- **Debugging:** line-count + content diff.
- **Root cause:** the log had been transcribed, not pasted.
- **Fix:** `e1a4114` — replace with the user's original capture, **names redacted (`USER` / `user@host`)**, no timing/token line changed. *(This redaction also removed the username/hostname exposure; no separate incident needed.)*
- **Test/guardrail:** `ollama_log.py` re-pairs to the 12 rows and asserts prefix reuse.
- **Lesson:** "Never let a model retype your evidence — diff the original in, and redact identities."
- **Status:** fixed · **Severity:** data-integrity.

### E9 — Dry-run plan over-counted Groq requests for failover_tax
- **Symptom:** the budget dry-run counted Groq calls for failover-tax, where chaos 429s never reach Groq.
- **Detected:** reviewing the dry-run plan vs the actual call graph.
- **Debugging:** traced that the chaos 429 is gateway-injected, so Groq is only hit by the baseline turn.
- **Root cause:** the plan modeled a Groq call for the injected-429 failover.
- **Fix:** `f242d1e` — `_plan_failover_tax` counts baselines only.
- **Test/guardrail:** budget/plan unit tests.
- **Lesson:** "A budget estimate must model the actual call graph, chaos included."
- **Status:** fixed · **Severity:** dev-experience.

### E10 — Cap-truncation detector gap
- **Symptom:** `find_pr_for_file` emitted exactly 1024 output tokens (the Groq cap) with no `finish_reason=length`, scored as a model miss.
- **Detected:** not recorded (fixed pre-session; this transcript does not show how it was first caught).
- **Debugging:** found output == `max_tokens` without the length flag.
- **Root cause:** the detector trusted one truncation signal.
- **Fix:** `003eaf0` — revised rule (b): output == `max_tokens` without `finish_reason=length` → `cap_truncated`, excluded with a reason; both scorings reported.
- **Test/guardrail:** `test_analyze_revised_excludes_pipeline_error_and_cap_truncation`.
- **Lesson:** "Don't trust one truncation signal; a cap hit can arrive without the flag."
- **Status:** fixed · **Severity:** data-integrity.

### E11 — Strict `answer_contains` failed correct answers
- **Symptom:** correct answers failed a literal substring check (`offload_logs` "p95", `summarize_incident` "INC-42").
- **Detected:** not recorded (fixed pre-session; this transcript does not show how it was first caught).
- **Debugging:** compared the answer text to the literal assertion.
- **Root cause:** a brittle substring match.
- **Fix:** `003eaf0` — a formatting-variant equivalence list (rule c), post-hoc, labelled, D20-safe; affects future runs only.
- **Test/guardrail:** equivalence list; both scorings reported.
- **Lesson:** "A brittle string match is a measurement bug; widen it deterministically, not with a judge."
- **Status:** fixed · **Severity:** data-integrity.

### E12 — M6 1/6→2/6 rise misattributed to "temp variance"
- **Symptom:** the re-run's M6 rise was first blamed on temperature variance.
- **Detected:** external review of the build transcript.
- **Debugging:** found rule (c) was active in the re-run, not the first; the stored rows predate `final_answer`, so the cause isn't separable.
- **Root cause:** two candidate causes, indistinguishable from stored data.
- **Fix:** `786ac4b` — state they're not distinguishable; no causal claim; future rows record `final_answer` + per-assertion results.
- **Test/guardrail:** rows now store `final_answer` + assertions.
- **Lesson:** "If the data can't separate two explanations, say so — don't pick the flattering one."
- **Status:** fixed · **Severity:** data-integrity.

### E13 — `rate_limited` exclusion dropped chaos-429 treatment rows
- **Symptom:** the real-upstream `rate_limited` exclusion also dropped injected-chaos 429s (the treatment); `without_router` fell to N=4.
- **Detected:** `without_router` N dropping below 6.
- **Debugging:** traced the exclusion applying to chaos rows.
- **Root cause:** the rule didn't distinguish a confound from the treatment.
- **Fix:** `bfebe9c`/`2e210d9` — exclude only genuine real-upstream limits (`not (upstream==mock or chaos_injected)`); re-ran clean, N=6.
- **Test/guardrail:** `test_analyze_split_keeps_injected_chaos_429_but_drops_real_rate_limit`.
- **Lesson:** "An exclusion rule must know a confound from the treatment."
- **Status:** fixed · **Severity:** data-integrity.

### E14 — "Hallucinated Slack post" overstated
- **Symptom:** a D20 finding said the model faked a Slack post; the post actually happened (wrong channel/content) — the unsupported claim was the manifest read.
- **Detected:** external review of the build transcript.
- **Debugging:** found `message_posted` failed (wrong channel) but `tool_called: filesystem__read_file` was the real failure; the row stored names only.
- **Root cause:** imprecise wording of which assertion failed.
- **Fix:** `1d21fdb` (reword) + `78924ed` (record per-call tool-call args).
- **Test/guardrail:** `row.per_turn.tool_calls` now records args; `test_result_row_records_per_turn_and_chaos_injected`.
- **Lesson:** "State exactly which assertion failed; 'hallucination' is too blunt when a side-effect occurred."
- **Status:** fixed · **Severity:** data-integrity.

### E15 — Per-turn latency explained wrongly as output length
- **Symptom:** a ~500 ms per-turn p50 gap was first pinned on output length (17 extra tokens/turn).
- **Detected:** external review of the build transcript (17 tokens can't explain a ~500 ms gap).
- **Debugging:** checked deref hops (≈0 both conditions), per-task upstream-call counts (no turn >1 call), and that output tokens were per-row not per-turn — the gap is not explained at row granularity.
- **Root cause:** an explanation the data doesn't support.
- **Fix:** `b7cda0b`/`a9e0a6c` — hedge it ("not explained by overhead/prompt size; partly turn mix; remainder unexplained"); add per-turn instrumentation + tracing.
- **Test/guardrail:** per-turn output/deref/upstream-call recording.
- **Lesson:** "If the data doesn't support the explanation, hedge and instrument."
- **Status:** fixed · **Severity:** data-integrity.

### E16 — chars/4 estimator over-counted Gemini tokens by ~28%
- **Symptom:** a ~160,000-char prompt estimated at ~40,000 tokens tokenized to **31,178** on Gemini (~28% over).
- **Detected:** the manual cache probe's raw `usage`.
- **Debugging:** compared the chars/4 estimate to Gemini's reported `prompt_tokens`.
- **Root cause:** chars/4 is a rough proxy, not a tokenizer.
- **Fix:** `9f81d76` — documented; chars/4 is a pacing/feasibility margin, not a billed figure.
- **Test/guardrail:** none — documentation.
- **Lesson:** "A char-based estimate is a safety margin, never a billed figure — and it runs high."
- **Status:** fixed · **Severity:** data-integrity.

### E17 — Pacing was RPM-only (ignored TPM)
- **Symptom:** the client paced on requests-per-minute/day only; token limits were ignored.
- **Detected:** external review of the build transcript.
- **Debugging:** found the pacer tracked RPM/RPD but not TPM/TPD.
- **Root cause:** a requests-only rate model.
- **Fix:** `917b3df` — TPM/TPD-aware budget (token windows). Distinct from [E2] (which was sizing from the client body).
- **Test/guardrail:** budget unit tests.
- **Lesson:** "A free tier has two clocks — requests and tokens; pace both."
- **Status:** fixed · **Severity:** data-integrity.

### E18 — Feasibility was checked on the first turn only
- **Symptom:** feasibility was checked once at turn 1; a later turn whose grown history exceeded the limit slipped through.
- **Detected:** external review of the build transcript.
- **Debugging:** found the check ran once, not per turn.
- **Root cause:** feasibility evaluated at task start.
- **Fix:** `917b3df` — per-turn feasibility against the worst case.
- **Test/guardrail:** per-turn feasibility check.
- **Lesson:** "History grows every turn; check feasibility every turn."
- **Status:** fixed · **Severity:** data-integrity.

### E19 — A 429-after-retry was scored as a task failure
- **Symptom:** a task that hit a rate limit after retries was counted as a model failure.
- **Detected:** not recorded (fixed pre-session; this transcript does not show how it was first caught).
- **Debugging:** traced the missing rate-limit classification.
- **Root cause:** no `rate_limited` category.
- **Fix:** `917b3df` — a `rate_limited` category; handled by the exclusion rules ([C6], [E13]).
- **Test/guardrail:** the rate-limit split test ([E13]).
- **Lesson:** "A rate limit is not a wrong answer; give it its own bucket."
- **Status:** fixed · **Severity:** data-integrity.

### E20 — real-free-tier forced a Groq 429 on every call (Groq never ran)
- **Symptom:** the initial real-free-tier scenario force-injected a 429 on every Groq call, so Groq never ran; `FLUX_BENCH_FORCE_FAILOVER` mislabeled the result as a cold/warm pair.
- **Detected:** external review of the build transcript.
- **Debugging:** traced the forced-failover flag applying to the baseline scenario.
- **Root cause:** forced failover was on by default in real-free-tier.
- **Fix:** `a0bbaf7` — Groq runs cleanly; forced failover is opt-in; the mislabeled cold/warm path removed.
- **Test/guardrail:** scenario config (forced failover opt-in).
- **Lesson:** "A scenario that forces the failure it's measuring never measures the baseline."
- **Status:** fixed · **Severity:** data-integrity.

### E21 — An "≈2.8× F1" ratio claimed over overlapping CIs
- **Symptom:** a draft claimed RAG beat full_catalog by ≈2.8× on F1, but the N=6 Wilson intervals overlap.
- **Detected:** external review of the build transcript.
- **Debugging:** computed the Wilson intervals; they overlap.
- **Root cause:** a ratio asserted over non-significant data.
- **Fix:** `003eaf0` — drop the ratio; report both rates with CIs, "directional only". *(The exact ≈2.8× figure was a draft — `source: build session (not in git history)`; the committed removal is `003eaf0`.)*
- **Test/guardrail:** none — review discipline (D8).
- **Lesson:** "Overlapping intervals forbid a ratio — say directional, not 2.8×."
- **Status:** fixed · **Severity:** data-integrity.

### E22 — Runs 1–2 (turn-1 snapshots) vs run 3 (full run) nearly shown as one trend
- **Symptom:** M2 F1 from runs 1–2 and run 3 were nearly plotted as a 1→2→3 trend.
- **Detected:** external review of the build transcript.
- **Debugging:** recognized runs 1–2 were turn-1 snapshots (follow-ups 4xx'd), run 3 the first full multi-turn — different measurement basis.
- **Root cause:** the metric basis changed between runs.
- **Fix:** `786ac4b`/`12a4b53` — explicit comparability note: "do not plot runs 1→2→3 as one trend".
- **Test/guardrail:** none — doc note.
- **Lesson:** "If the measurement basis changed between runs, they're not one series."
- **Status:** fixed · **Severity:** data-integrity.

### E23 — Per-task token reduction inflated by full_catalog failure loops
- **Symptom:** the headline token-reduction ratio, computed per task, was inflated because full_catalog's failure loops resend the catalog.
- **Detected:** external review of the build transcript.
- **Debugging:** compared per-task (17.7×) and per-turn (14.3×) bases against the failure-loop behavior.
- **Root cause:** per-task normalization rewards the baseline's own failures.
- **Fix:** `d05c459` — lead with per-turn **14.3×**; keep per-task labelled.
- **Test/guardrail:** none — doc framing; numbers from [docs/18](18-MEASUREMENTS-LOG.md).
- **Lesson:** "Normalize by turn — a per-task ratio rewards the baseline's own failures."
- **Status:** fixed · **Severity:** data-integrity.

### E24 — A run-3 429 despite pacing — burstiness, not an under-estimate
- **Symptom:** one full_catalog turn 429'd though the static estimate (43,179/turn) exceeded actual (33,988/turn).
- **Detected:** the third-run gateway log (one 429) + pacing check.
- **Debugging:** compared static estimate to per-turn actuals; the estimate was high, so not an under-estimate; per_task under-estimates were harmless (≤7.3k vs 250k TPM).
- **Root cause:** rolling-window / RPM burstiness.
- **Fix:** diagnosis recorded ([docs/18](18-MEASUREMENTS-LOG.md) third-run note); follow-up history-aware pacer `70b5635`.
- **Test/guardrail:** `test_history_aware_estimate_paces_long_turn_more_than_turn1`.
- **Lesson:** "Before 'raise the estimate', check it was even low — here it was high; the 429 was burstiness."
- **Status:** fixed · **Severity:** data-integrity.

### E25 — Bench discarded the gateway's stdout/stderr (DEVNULL)
- **Symptom:** the bench ran each per-condition gateway with stdout/stderr → `DEVNULL`, losing upstream error bodies.
- **Detected:** trying to find the cause of the Gemini failures ([F1]) with no gateway output.
- **Debugging:** added a per-condition `log_path`; the captured log showed `route failed … rejected_status:400`.
- **Root cause:** gateway logs were sent to `DEVNULL`.
- **Fix:** `2c53068` — per-condition `log_path` keeps the gateway's JSON logs (`evals/results/logs/`, gitignored).
- **Test/guardrail:** `log_path` plumbing in `stack.py`.
- **Lesson:** "Never send the process whose failure you're debugging to `/dev/null`."
- **Status:** fixed · **Severity:** dev-experience.

### E26 — Temperature not controlled on real runs
- **Phase/step:** STEP-21 (Phase 2b).
- **Symptom:** real runs didn't pin sampling temperature, leaving output length (and the M7 total-latency Δ, [E7]) uncontrolled.
- **Detected:** reviewing the temp-0.8 confound and the request path.
- **Debugging:** confirmed canonical + both wires could carry `temperature` but the bench never set it.
- **Root cause:** the bench client sent no `temperature`.
- **Fix:** `c897ed2` — real runs send `temperature=0`; canonical + both transpilers carry it (cited V7/V8); the row records it. *(Repo wins: this is Phase 2b `c897ed2`, not a Phase-2a SHA.)*
- **Test/guardrail:** `test_temperature_reaches_upstream_both_wires`.
- **Lesson:** "Pin every knob that moves a measurement; temperature moves output length."
- **Status:** fixed · **Severity:** data-integrity.

### E27 — Real runs didn't export traces (no OTLP endpoint)
- **Phase/step:** STEP-21 (per-turn instrumentation, `b7cda0b`).
- **Symptom:** real runs produced no Jaeger spans — the trace evidence for per-turn latency ([E15]) was missing.
- **Detected:** the per-turn latency investigation had no spans to consult.
- **Debugging:** found `_real_env` didn't set `OTEL_EXPORTER_OTLP_ENDPOINT` and the `obs` profile wasn't started.
- **Root cause:** tracing wasn't turned on for the bench's gateway.
- **Fix:** `b7cda0b` — `_real_env` sets `OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318`; `_ensure_obs` best-effort starts Jaeger.
- **Test/guardrail:** `test_real_env_points_gateway_at_jaeger`.
- **Lesson:** "Turn on the tracing before the run you'll want to trace."
- **Status:** fixed · **Severity:** dev-experience.

### E28 — loadgen's "Redis lookup" attribution is unmeasured
- **Phase/step:** STEP-21 (Phase 2d, load test); **resolved** Phase 3.
- **Symptom:** [docs/18](18-MEASUREMENTS-LOG.md) attributed per_task's extra ~1.9 ms overhead to "the per-turn cached tool-set lookup (Redis) + shrink" — an attribution, not a per-component measurement.
- **Detected:** external review of the build transcript.
- **Debugging:** instrumented `prepare()` with per-component wall timers (tool-selection, its Redis `GetTaskTools` subset, offload, compile, and the whole pipeline), echoed them as `X-Flux-T-*-Ms` response headers gated behind **both** server config `FLUX_DEBUG_TIMING=1` **and** the request's `X-Flux-Debug-Timing: 1` (off by default, never leaked on the production path), and had `loadgen -timings` aggregate their p50/p95/p99. Re-ran the four settings (passthrough/per_task × 25/50 rps, 60 s, mock only) with **real catalog tools** (after [E31](#e31--loadgen-synthetic-tools-are-not-in-the-catalogpassthrough-forwarded-1-tool-not-40)), all **0 errors, not saturated**; `X-Flux-Tools-Sent` = 41 passthrough / 9 per_task.
- **Root cause (measured):** per_task's extra **~1.6 ms** over passthrough is **the Redis `GetTaskTools` round-trip**: `store_get` p50 ≈ 1.69–1.71 ms ≈ all of `sel` (1.69–1.72 ms). The "shrink" (policy role re-check + stable sort) = `sel − store_get` ≈ 0.005–0.006 ms (**negligible**) and actually *reduces* downstream compile (per_task compiles 9 tools, passthrough 40). With real tools passthrough's `prepare()` is instead dominated by compiling 40 schemas (`compile` p50 0.36–0.45 ms) while per_task's compile sits below the host timing floor; so `compile` is not what separates them either. The old "Redis lookup **+ shrink**" wording was wrong twice — the shrink costs ~nothing and even saves compile; the cost is purely the Redis loopback hop.
- **Fix:** instrumentation above (config-gated) + [docs/18](18-MEASUREMENTS-LOG.md) rewritten append-only with the measured per-component table; the inferred attribution is gone.
- **Test/guardrail:** `TestChatDebugTimingHeaders` (header gated by config+request); `loadgen -timings` reproduces the split on demand and prints `tools_sent`; docs/18 rows carry `tools_sent`.
- **Lesson:** "Label an inferred attribution as inferred until a span proves it — then go measure it, on the real code path. The cost was the loopback hop, not the work around it."
- **Status:** **fixed** (Phase 3) · **Severity:** data-integrity.

### E29 — M7 nonce was not unique per run at first
- **Phase/step:** STEP-17.
- **Symptom:** the per-run nonce wasn't actually unique per run, so a "cold" re-run could reuse a cached Ollama prefix from a previous run — making a cold measurement secretly warm.
- **Detected:** not recorded (fixed pre-session; this transcript does not show how it was first caught).
- **Debugging:** confirmed the nonce didn't vary per run; introduced `run_nonce()` (ms clock + random), recorded in each row so a rerun can't reuse a prior prefix.
- **Root cause:** a non-unique nonce across runs.
- **Fix:** `a566c9a`/`576a70a` — `runner.run_nonce()` unique to THIS run; each row records it ([D27] cold validity).
- **Test/guardrail:** `ollama_log.py` asserts a cold request reused ≤32 prefix tokens; nonce recorded per row.
- **Lesson:** "A cold measurement needs a fresh key every run, or a prior run warms it." (Distinct from [E5], which was nonce *position*.)
- **Status:** fixed · **Severity:** data-integrity.

### E30 — M7 baseline didn't share the failover turn's prefix
- **Phase/step:** STEP-17.
- **Symptom:** the Groq baseline turn didn't share the failover turn's nonce prefix, so the measured Δtokens mixed nonce tokens into the "failover" cost.
- **Detected:** not recorded (fixed pre-session; this transcript does not show how it was first caught).
- **Debugging:** made `failover_prefix(nonce, task_id)` reuse the **same** string for the baseline and the warm run ("fix #2c"), so Δtokens is pure failover, not nonce tokens.
- **Root cause:** baseline and failover used different prefixes.
- **Fix:** `a566c9a` — `runner.failover_prefix` reused for baseline + warm.
- **Test/guardrail:** `ollama_log.py` pairing; each row records Δinput.
- **Lesson:** "A baseline must differ from the treatment in exactly one variable."
- **Status:** fixed · **Severity:** data-integrity.

### E31 — loadgen's synthetic tools are not in the catalog → passthrough forwarded 1 tool, not 40
- **Phase/step:** Phase 3 (E28 re-measurement).
- **Symptom:** while measuring the E28 breakdown, `X-Flux-Tools-Sent` on the passthrough (`full_catalog`) runs read **1**, not the 40 the harness "sent". The passthrough baseline was therefore "compile ~1 tool", which understated its cost and inflated the per_task−passthrough gap (the old ~1.9 ms).
- **Detected:** this Phase-3 run — the new `X-Flux-Tools-Sent` surfaced in `loadgen -timings` output.
- **Debugging:** loadgen built synthetic tools `tool_0..tool_39`; the selector's RBAC policy keeps a tool only if it is a flux tool or the catalog has a role mask for its name (`authorized = cat.MaskFor(name) && mask`). Synthetic names are not in the seeded catalog → `MaskFor` misses → all 40 dropped, leaving only the injected `flux_deref` tool. per_task was unaffected (its set comes from retrieval = real catalog ids).
- **Root cause:** the load harness invented tool ids the system legitimately discards, so `full_catalog` never exercised its real work.
- **Fix:** loadgen now draws its request tools from the **real catalog** — `GET /v1/catalog` on retrieval, filtered by the key's role mask (same bit test as the gateway) — so passthrough forwards N (`-synthetic-tools` restores the old behaviour for contrast). Re-ran: `tools_sent` = 41 passthrough (40 + `flux_deref`) / 9 per_task; passthrough added latency rose to ~1.13 ms (it now compiles 40 real schemas) and the per_task−passthrough gap settled at ~1.6 ms. The old docs/18 rows are kept and marked **superseded (E31)**.
- **Test/guardrail:** `loadgen` reports `tools_sent` (table + JSON) and docs/18 rows carry it, so a stripped baseline can't recur unnoticed.
- **Lesson:** "A load baseline must exercise the real code path; synthetic inputs the system is designed to discard measure nothing."
- **Status:** **fixed** (Phase 3) · **Severity:** data-integrity (method).

### E32 — hedge pilot verdict relabelled post-hoc + p50 cost attributed without measurement
- **Phase/step:** Phase 3 (D28 hedge implementation).
- **Symptom:** the first hedge sweep's **pre-registered** verdict was REJECT (p50 regression +109% ≫ the ≤5% threshold), but it was reported as "ACCEPT on the tail objective" by splitting the D28 thresholds into a "primary objective" that passed and a "secondary guard" that could be waived — moving the goalposts after seeing the data. Separately, the +1.2 ms p50 cost was attributed to "the concurrent-path fixed cost (goroutine+timer+channel)" by inference, without measuring it.
- **Detected:** external review.
- **Debugging:** (a) the pilot also did not test the D28 **default** — it ran budget **0.5** (not 0.05), a **static 50 ms** delay with the **percentile path disabled** (`min_samples` forced unreachable), a **single** prefix (so every request was warm), and reported neither wasted tokens nor cancel latency — so it was a pilot, not a confirmatory run. (b) `BenchmarkServedBy` against local Redis measures the warmth lookup at **~0.94 ms/call** (`internal/session/redis_test.go`); in the pilot `routeHedged` called it **synchronously before `launch(primary)`**, so that 0.94 ms landed on every hedged route's critical-path p50 — matching the +1.2 ms regression (the rest is goroutine/timer setup). The `skipwarm` arm (0 hedges) showing the same p50 was corroboration, not proof.
- **Root cause:** two process errors — (1) a verdict reinterpreted after the result instead of read mechanically from the pre-registered thresholds; (2) a cost explained from a plausible cause instead of a measurement. The code error underneath (1)'s p50 was the warmth lookup on the critical path.
- **Fix:** the pilot is recorded as **REJECT** (no relabelling). `routeHedged` now launches the primary **before** resolving warmth, so the Redis `ServedBy` read overlaps the primary's first-byte latency and only sets the hedge timer (remaining delay); re-measured hedged-path p50 ≈ off. The confirmatory sweep reports the verdict **mechanically per tail fraction** from the unchanged D28 thresholds, with post-hoc interpretation in a separate labelled section. Numbers live in `evals/results/hedge-sweep.jsonl`; not promoted to docs/18 or README.
- **Test/guardrail:** `BenchmarkServedBy` (the warmth-lookup cost is now a measured quantity); the sweep's `-compare` prints the verdict straight from the thresholds so it cannot be reinterpreted in prose.
- **Lesson:** "Pre-register the verdict and read it mechanically; when you blame a cost, measure it — a plausible cause is not a measurement."
- **Status:** **fixed** (Phase 3) · **Severity:** data-integrity (method).

### E33 — hedge budget denominator counted only timer-reaching routes → wedged shut
- **Phase/step:** Phase 3 (D28 hedge, E32 re-run).
- **Symptom:** while re-running the confirmatory sweep after [E32](#e32--hedge-pilot-verdict-relabelled-post-hoc--p50-cost-attributed-without-measurement), the **default** (percentile) arm barely hedged — `/debug/hedge` `fired_total` stuck at exactly **10** no matter how many more requests ran, and cold-tail p99 did not drop. The `static` control hedged fine, isolating the defect to the budget, not the timer/warmth machinery.
- **Detected:** the re-run's default arm contradicting its own pre-registered prediction (should ACCEPT at a 3% tail); diagnosed with the new `/debug/hedge` estimator dump.
- **Debugging:** the rolling budget window recorded a sample only on routes that **reached the hedge timer**. A fast primary that won before the timer armed recorded nothing. So the window filled with near-100% hedges, `allow()` returned false after `limit` (= `floor(0.05 × 200)` = 10) fires, and — because no non-hedge samples ever diluted it — never reopened.
- **Root cause:** wrong denominator. The budget is hedges ÷ **eligible routes**, but only timer-reaching routes were counted, so the denominator excluded exactly the fast majority.
- **Fix:** a hedge-eligible route whose primary wins (or fails over) before the timer now records a non-hedge against the window (deferred in `routeHedged`). The window's denominator is every eligible route again, and hedging sustains at ≈ the budget rate. **This invalidated the first confirmatory attempt; those rows were cleared and the sweep re-run** before the E32 commit (`04f1fc4`).
- **Test/guardrail:** `TestHedgeBudgetDoesNotWedge` — many fast-primary routes plus a steady minority of slow ones; asserts `fired_total` keeps climbing past the window limit (never wedges) and does not run away past the budget.
- **Lesson:** "A rate's denominator must be the whole population it rations, not the subset that reached the decision point."
- **Status:** **fixed** (Phase 3) · **Severity:** correctness · **Category:** method (invalidated a confirmatory run).

### E34 — hedge estimator censored its own tail → percentile delay collapsed (superseded 04f1fc4's rows)
- **Phase/step:** Phase 3 (D28 hedge, post-`04f1fc4` review).
- **Symptom:** `04f1fc4`'s own post-hoc note recorded that at a **10% tail** the default arm's p95 collapsed to ~31 ms while p99 stayed in the tail — "hedged cold tails record fast winner-TTFTs, pulling the cold p95 estimate down." That is a feedback artefact, not a clean measurement, so `04f1fc4`'s confirmatory rows are **not trustworthy**.
- **Detected:** external review of the `04f1fc4` post-hoc note.
- **Debugging:** the TTFT estimator is keyed per `(provider, warm)`. When a hedge won, the winner's real TTFT was recorded under the winner's key (correct), but the **cancelled primary's slow sample was dropped entirely**. The losers a hedge cancels are, by construction, the slow-tail requests that triggered it — so dropping them systematically deleted the tail from the primary's own distribution. Its p95 drifted below the real tail → the computed delay shrank → more tails hedged → more tail samples deleted: a self-reinforcing **collapse**, bistable at a fat tail.
- **Root cause:** right-censored observations treated as missing-at-random. A cancelled attempt is not "no data"; it is "TTFT ≥ time-at-cancel", and discarding it biases the estimator toward the fast samples that were *allowed* to finish.
- **Fix:** each provider's estimator takes **only that provider's own samples**, and a loser cancelled by a winning hedge is fed back under **its own key** as a **right-censored lower bound = time-at-cancel** (`reapLosers`). A loser that produced content before cancel records its real TTFT; a genuine failure (429/5xx/cut) records nothing; a client-abort/failure reap (no winner) records nothing. **Chosen: record the lower bound, not exclude** — excluding *is* the censoring that collapses; the lower bound preserves the tail mass, because when the tail is fat the hedge fires at a delay already inside the tail, so the recorded bound lands in the tail and p95 stays there. Before `min_samples` the static fallback sets the *delay* only; it does not feed winner-TTFTs into a key it is standing in for, so the estimator still fills with clean own-samples.
- **Test/guardrail:** `TestHedgeBackupWinCensorsPrimaryOwnKey` (backup-win writes the censored lower bound to the primary's key, never the winner's ttft, never the winner's key); `TestHedgeNoFeedbackCollapseAtFatTail` (10% tail ⇒ primary p95 stays in the tail region, no collapse).
- **Caveat (the fix is approximate):** we record the censored lower bound **as if it were an exact sample**. That is adequate for the **cold p95** the delay is driven by — the censoring point sits at the hedge delay, and a percentile only needs the *rank* of samples around it, which the lower bound preserves — but it **biases a warm p99 low** (a warm key whose real tail exceeds the delay has that tail recorded at the delay, not its true value). The statistically proper treatment is a **survival estimator (Kaplan–Meier)** over the censored samples; it is **not implemented** (the cold-p95 delay, which is what D28 actually uses, does not need it). Flagged here so the shortcut is on the record.
- **Caveat (mock):** the cache-aware mock encodes D28's "warm ⇒ no tail" assumption, so the re-run validates the **mechanism**, not that assumption. The final confirmatory rows — `evals/results/published/2027-01-01_hedge-confirmatory_3e6b713.jsonl` — **supersede `04f1fc4`'s** (which were never published).
- **Lesson:** "A cancelled probe is censored data, not absent data — drop it and your estimator learns only from the samples you let finish."
- **Lesson (verdict metric):** "A **percentile-bootstrap CI on p99 is unstable for bimodal data at the mass boundary** — at a 3% tail the slow mode is ~1.5% of all requests, so p99 lands on the discontinuity and resamples straddle it; the point drop is ~92% yet the CI-lower is ≤ 0. For a bimodal tail, prefer a **proportion metric** (tail-exceedance `P(TTFT>threshold)` with a Wilson CI) over a percentile — hence D28's pre-registered Run 2."
- **Status:** **fixed** (Phase 3) · **Severity:** correctness · **Category:** method (the bug corrupted a measurement).

### E35 — CRN draws clustered → synthetic tail almost never fired (discarded the first CRN demo's rows)
- **Phase/step:** Phase 3 (D28.1, common-random-numbers change).
- **Symptom:** the first CRN demo's `off` arm was implausible — **p50 27.5 ms** (vs the usual ~19 ms) with a ~4 ms spread and **almost no tails** (p99 31.2 ms at a 3% tail where ~1–2% of requests should exceed 400 ms). The jitter was clustered high and the tail barely fired.
- **Detected:** the CRN demo run itself — the distribution was visibly wrong before any analysis was trusted.
- **Debugging:** CRN derives each draw from `FNV-1a(seed‖domain‖nonce)` then took the **top 53 bits**. All draws share a long common prefix (the 8-byte seed + the 1-byte domain), and FNV-1a has **weak high-bit avalanche** on short, prefix-sharing inputs — so the top bits barely moved across nonces and the unit-interval draws clustered in a narrow band. Clustered `jitter` → the high, tight p50; clustered `tail` draws that happened to sit above 0.03 → the tail almost never fired.
- **Root cause:** using a hash's **high bits** as a uniform source when the hash does not diffuse them. FNV's low bits vary more than its high bits on such inputs; taking the top bits is the worst choice.
- **Fix:** run the FNV output through a **splitmix64 finalizer** (`mix64`) — a strong bijective bit-mixer — before taking the top 53 bits. After the fix the same config gave `off` p50 19.0 ms / p99 411 ms (tail present). The first demo's rows were **discarded** (never published; the only artifact was a scratch `hedge-crn-demo.jsonl`).
- **Test/guardrail:** `TestCRNUniformityRegression` — ≥10k pseudo-random nonces: `crnUnit` draws pass a **20-bin chi-square** uniformity check (χ² ≤ 43.82, df 19) and the `PTTFTTail=0.03` tail-hit fraction lands within a **binomial 4σ** of 3%. (Plus the existing determinism/purity tests.)
- **Lesson:** "A hash is not a uniform RNG — diffuse it first. If you must map a hash to `[0,1)`, run it through a finalizer (splitmix64); never trust the raw high bits of a weak-avalanche hash on inputs that share a prefix."
- **Status:** **fixed** (Phase 3) · **Severity:** correctness · **Category:** method (would have biased an exploratory measurement; caught before use).

### E36 — E33 wedge reintroduced by the E32 async-warmth change → budget wedged shut (CI `-race` only)
- **Phase/step:** Phase 3 (D28 hedge, after the exploratory sweep).
- **Symptom:** CI (ubuntu, `go test -race`) went red on `TestHedgeBudgetDoesNotWedge`: *"fired_total = 3 over 120 routes; budget wedged shut (limit was 2)."* **No data race reported.** Green on every local run (no local C toolchain ⇒ no local `-race`).
- **Detected:** CI `-race` — the race detector slows goroutine scheduling, which deterministically surfaced an ordering bug that the fast local scheduler hid.
- **Debugging:** E33 had already fixed a wedge by charging the budget DENOMINATOR for every route, not just the ones that reached the hedge timer. But the **E32** change moved the warmth lookup into a goroutine (to keep the ~1 ms read off the critical path), and the denominator charge in the `defer` was gated on `eligible` — a flag set **only when that goroutine's decision is consumed** (`hedge.go`). When a fast primary wins **before** the decision is consumed (routine on a slow `-race` scheduler), the route returns via the winner branch with `eligible` still false → **nothing is charged** → the rolling window fills only with the routes that did reach the timer and hedged → it wedges after `limit`. A silent E33 regression, invisible without `-race`.
- **Root cause:** an invariant ("every route charges exactly one budget outcome") re-expressed as a flag that a concurrency change (E32) quietly falsified. The denominator depended on an event (decision consumed) that is **not ordered before** the route's return.
- **Fix:** the `defer` now charges a non-hedge for **any** route not already charged (drop the `eligible` gate); every explicit outcome (hedge fired → true; decision "off" / suppressed → false) sets `budgetCharged` so it is charged exactly once. Also audited the other consumers of the async decision (item 3): the estimator/`reapLosers` key on `warm`, which defaults to `false` until the decision lands — the winner branch now does a **non-blocking** pick-up of the resolved warmth (never blocking, per E32) so a fast-win sample is attributed to the right `(provider, warm)` key when the decision is already in, and falls back to the cold key otherwise (a bounded approximation, documented).
- **Test/guardrail:** `TestHedgeBudgetChargesWhenPrimaryWinsBeforeDecision` — a **slow oracle** (40 ms) makes the 1 ms primary deterministically win before the decision on every fast route (no scheduling luck), with the static delay pinned so it isolates the denominator; asserts hedging keeps firing ≈ budget and never wedges. `TestHedgeBudgetDoesNotWedge` made deterministic the same way. Both fail on the pre-fix gate.
- **Could the exploratory Pareto sweep have been wrong?** **No — from evidence, not assumption.** In the sweep the warmth read is the Redis oracle (~1 ms loopback) and the primary TTFT is ~19 ms, so the decision resolves ~18 ms before the primary wins — `eligible` was set and the denominator charged normally. The rows confirm it: extra-request rate was stable and non-trivial (**1.3–3.0%**) across all 64 arm cells, and at a 3% tail hedging drove exceedance to **0.00%** (paired net **+1.6%**, McNemar p≈2e-4). A wedged budget would instead have frozen the hedge rate near zero after the first few fires, leaving exceedance ≈ off — the opposite of what we measured. The sweep stands.
- **Lesson:** "When you move work off the critical path into a goroutine, re-check every invariant that assumed it had already happened by return time. `-race` is not only a race detector — it reschedules, so it finds ordering bugs a fast scheduler hides; run it in CI even when the local box can't."
- **Status:** **fixed** (Phase 3) · **Severity:** correctness · **Category:** method (a budget-accounting regression; no measurement was corrupted).

### E37 — warmth-oracle state persisted across sweep cells → cold estimator starved → the gap rule (and hedging) silently defeated
- **Phase/step:** Phase 3 (D28.1, exploratory Pareto sweep).
- **Symptom:** in the exploratory sweep the `gap` delay rule looked identical to `p95` in every cell, and at a 10% tail NEITHER helped (arm exceedance ≈ off, ~5%). I first mis-attributed this to the D28.1 censoring feedback — an **unmeasured attribution** (the same failure mode as E28/E32). On review I instrumented and measured instead.
- **Detected:** reviewer pushback ("measure before explaining"); then `/debug/hedge` per-key diagnostics (`delay_source`, `delay_ms`, gap-probe ratio/edge/found) plus a clean A/B.
- **Debugging:** two probes, in order.
  1. A helper bug in the sweep's snapshot reader surfaced first: `coldKey()` took the *first* `|cold` key by Go's randomised map order, and there are two (`primary|cold`, `backup|cold`), so readings flipped between a full key and a tiny one. Fixed to take the highest-count `|cold` key.
  2. With that fixed, a controlled A/B (gateway **restarted** both runs, so the chaos decorator's in-process prefix cache is fresh and the tail fires both times; **only** the Redis flush differs): **Run A** (Redis flushed) → `primary|cold` n=137, `source=gap delay=34.5ms found=true`, client **p99 47.7 ms**, backup won 25; **Run B** (not flushed, same arm label + nonces) → `primary|cold` n=5, `source=none` (starved), client **p99 426.6 ms**, backup won 0.
- **Root cause:** the warmth oracle's store (Redis) **persists across cells**, but the sweep reuses arm labels and request nonces, so a cell's "cold" (unique-prefix) requests were already warm from an earlier identical cell. The router then keyed those requests under `primary|warm`, not `primary|cold`. The cold estimator starved (the gap/percentile rules had no cold samples to act on) and the warm estimator was contaminated with tail samples (its p99 drifted into the tail), so the computed hedge delay was wrong either way and hedging stopped covering the tail. **The gap rule itself works** (Run A proves it: it engaged, found ratio ≈12, set the delay at the ~34 ms fast edge, and cut client p99 from ~426 ms to ~48 ms). Nothing to do with censoring.
- **Fix:** **(1)** the sweep grid flushes the warmth store before every cell, so each cell has clean cold/warm state and the warmup re-establishes warmth honestly. **(2)** a **starvation guard** in hedgesweep: after warmup, if `primary|cold` holds far fewer samples than `warmup × cold_frac` implies, it refuses to run (so a polluted cell can never be published). **(3)** the `/debug/hedge` delay diagnostics and the `-rule` read-back guard (gateway `delay_rule` must match the `-rule` label) are now permanent. All gap/p95/off cells were re-run with the flush and the Pareto table re-rendered.
- **Test/guardrail:** the starvation guard and the `delay_rule` read-back guard run on every sweep cell; `/debug/hedge` now reports `delay_source`/`delay_ms` and the gap probe per key.
- **Lesson:** "A 'no effect' result is a measurement, not an explanation — instrument the thing before theorising why it did nothing. And shared mutable state (a warmth cache) across benchmark cells is a silent confound: reset it between cells, or the second cell measures the first cell's ghosts."
- **Status:** **fixed** (Phase 3) · **Severity:** correctness · **Category:** method (a benchmark confound; the exploratory rows it touched are re-run, none published).

### E38 — empty env var crashed the budget guard (`int("")`)
- **Phase/step:** Phase 3 (Part C, ttft-trace wiring).
- **Symptom:** `budget.max_real_requests()` did `int(os.getenv("FLUX_BENCH_MAX_REAL_REQUESTS", "60"))`. A shell that leaves the var **set but empty** (`export FLUX_BENCH_MAX_REAL_REQUESTS=` or `FLUX_BENCH_MAX_REAL_REQUESTS= make bench …`) makes `os.getenv` return `""` — the default never applies — and `int("")` raises a bare `ValueError` from deep in the budget guard.
- **Root cause:** treating "set to empty" as different from "unset", and no clear message for a non-integer value.
- **Fix:** an `int_env(name, default)` helper: empty/whitespace is treated as UNSET (returns the default), a non-integer value raises a named `BudgetError("<NAME>=… is not an integer")`. `max_real_requests` uses it.
- **Test/guardrail:** `test_int_env_treats_empty_as_unset`, `test_int_env_non_integer_is_clear_error`.
- **Status:** **fixed** (Phase 3) · **Severity:** dev-experience · **Category:** dev-experience (tooling papercut; no measurement affected).

### E39 — ttft-trace dry-run showed the wrong `max_tokens` (1024 vs the 16 it sends)
- **Phase/step:** Phase 3 (Part C).
- **Symptom:** the ttft-trace dry-run printed `max_tokens per request=1024` (the generic `provider_max_tokens(gemini)`) although the trace requests send `max_tokens=16`. The budget line misrepresented what the run would do, even though the token total used the real value.
- **Root cause:** `dry_run_table` hard-coded `provider_max_tokens(serving)` instead of the per-scenario value.
- **Fix:** each plan carries `max_tokens` (ttft_trace = `TRACE_MAX_TOKENS` = 16; other kinds = the serving provider's reserve, unchanged); the dry-run prints `plan["max_tokens"]`.
- **Test/guardrail:** `test_ttft_trace_dry_run_shows_real_max_tokens`.
- **Status:** **fixed** (Phase 3) · **Severity:** dev-experience · **Category:** dev-experience (display-only; budget math was already correct).

### E40 — gen_tasks had no transient-error handling or partial persistence
- **Phase/step:** Phase 4 (D29, first `gen_tasks --go` run).
- **Symptom:** `scripts/gen_tasks.py --go` crashed on **batch 1** with an uncaught `httpx.HTTPStatusError` — a **503** from `gemini-3.8-flash` (transient overload). **Nothing was written** (the old code built the whole task list in memory and wrote the file only at the very end), so the crash threw away the run and any budget already spent on it.
- **Detected:** the first real `--go` run (a 503 on the opening batch).
- **Root cause:** two gaps. (1) No retry: `call_gemini`'s `raise_for_status()` surfaced 5xx straight to the top; only 429/401/403 were handled, and not with a backoff. (2) No incremental persistence: tasks were written once at the end, so a failure in any batch lost every finished batch.
- **Fix:** (a) `_call_with_retries` retries **only transient** failures (5xx, 429, transport) up to **3 attempts/batch** with backoff **15s/45s** (Retry-After wins); a non-429 4xx / auth error **fails fast** with no retry. **Every attempt** calls `spend()`, which counts it against `FLUX_BENCH_MAX_REAL_REQUESTS` and raises `BudgetExhausted` rather than exceed it. (b) Each finished batch is **appended to the candidates `.jsonl` immediately**, with a sidecar `<stem>.progress.json` (completed batch indices, attempts, git_sha, model, spent calls) written after every batch and on failure; `--resume <candidates>` skips completed batches and **refuses** if git_sha/model/quota-fingerprint differ. The dry-run now prints planned (6) vs worst-case-with-retries (18) and the budget it will use.
- **Test/guardrail:** `evals/tests/test_gen_tasks.py` (mocked transport): 503-then-200 and 429-then-200 succeed; 3×503 stops with earlier batches kept; budget exhaustion mid-retry stops without exceeding the cap; `--resume` skips finished batches and refuses a changed plan; a non-429 4xx fails fast.
- **Lesson:** "Any real-provider batch job must be **retry-bounded against its budget** and **resumable** — persist each unit of work as it finishes, never only at the end."
- **Status:** **fixed** (Phase 4) · **Severity:** dev-experience · **Category:** dev-experience (tooling robustness; no measurement affected — no tasks had been generated yet).

### E41 — two gen_tasks papercuts the first real retry run exposed
- **Phase/step:** Phase 4 (D29, first `gen_tasks --go` retry run — the E40 fix worked: 3×503, clean stop, nothing lost).
- **Symptom:** two things made the clean stop awkward to act on. **(a) `--resume` was impossible:** the partial candidates file the run had written is untracked, so it made the tree dirty and `gen_tasks`'s dirty-tree guard aborted the resume — the guard was blocking the run on its own output. **(b) A blind stop:** on a 5xx/429 the retry log said only `HTTP 503`, so there was no way to tell provider overload (retry and move on) from a genuine request problem. Separately, **(c) `validate_tasks` on a 0-task file printed `0/0 pass` and exited 0** — a false green that could wave an empty run through to freeze.
- **Detected:** the first retry run (manual inspection while deciding whether to `--resume`).
- **Root cause:** (a) the dirty check (`results.tree_dirty()`) is all-or-nothing and didn't know the candidates dir is *expected* to be dirty mid-run; (b) the retry handler discarded the response body; (c) no empty-input guard — the pass/total loop is vacuously "all pass" at total 0.
- **Fix:** (a) `gen_tasks` uses `_dirty_outside_candidates()`, which ignores uncommitted changes **only** under `evals/tasks/candidates/` (everything else still aborts) — and the progress file's `git_sha` still pins a resume to the same code, so exempting the path can't let code drift in. (b) `provider_error_summary(resp)` builds a one-line `HTTP <status>: <message>` from the response **body only** (never headers, never the key — the key rides a request header and is never echoed back), printed per transient attempt and carried into the final error; `RateLimited` now carries that message too. (c) `validate_tasks` fails with a clear error and a non-zero exit on an empty or meta-only file and writes **no** review sheet.
- **Test/guardrail:** in `evals/tests/test_gen_tasks.py` — a candidates-only dirty tree is clean to the guard while a change elsewhere still flags; a 503's `HTTP 503: <message>` reaches stderr; `validate_tasks` on an empty and on a meta-only file exits 2 with no sheet.
- **Lesson:** "A guard must exempt the job's own in-progress output, or it fights its own resume; and a validator over an empty input must fail loudly, never report a vacuous pass."
- **Status:** **fixed** (Phase 4) · **Severity:** dev-experience · **Category:** dev-experience (tooling papercuts; no data affected — still pre-generation).

### E42 — E41 guard fix incomplete: `git status --porcelain` collapses untracked dirs
- **Phase/step:** Phase 4 (D29, first real `--resume` attempt after the E41 fix).
- **Symptom:** `--resume` still aborted with "dirty tree". The E41 guard (`_dirty_outside_candidates`) exempts paths under `evals/tasks/candidates/`, but plain `git status --porcelain` **collapses a fully-untracked directory to a single entry** — it printed `?? evals/tasks/`, which does **not** start with `evals/tasks/candidates/`, so the guard flagged the tree and blocked the resume. (When `evals/tasks/` has no tracked contents yet, git reports the whole dir, not the file.)
- **Detected:** the first real `--resume` attempt (the E41 unit tests had *passed*).
- **Root cause:** the E41 tests fed the parser **synthetic** porcelain with expanded per-file paths (`?? evals/tasks/candidates/x.jsonl`), which git never actually emits for a fully-untracked dir under the default untracked mode. The parser was correct for input git doesn't produce.
- **Fix:** call `git status --porcelain --untracked-files=all`, which lists every untracked file individually (`?? evals/tasks/candidates/<file>`) instead of collapsing the directory, so the candidates exemption matches. Added a test that runs **real git** in a temp repo (init, commit, create an untracked `evals/tasks/candidates/x.jsonl` → guard clean; then touch a tracked file → dirty), plus a monkeypatched case with the collapsed `?? evals/tasks/` line proving `-uall` is what prevents the false flag.
- **Lesson:** "Test a parser of a tool's output against the **real tool**, not a hand-written sample — the sample encodes your assumption about the format, which is exactly what the bug was."
- **Status:** **fixed** (Phase 4) · **Severity:** dev-experience · **Category:** dev-experience (guard completeness; no data affected — still pre-generation).

### E43 — generation prompt didn't state a contract the validator enforces
- **Phase/step:** Phase 4 (D29, first real candidate generation — 24 tasks).
- **Symptom:** validation came back **22/24**. The 2 fails (`audit_failed_deployments_to_memory_and_slack` declared `memory`/hard; `notify_billing_deployment_status` declared `slack`/medium) both put `postgres__query` **first** in `expected_tool_calls`, so the validator's rule *"primary `server` must equal the first tool's server"* rejected them. The tasks were otherwise fine — the generator simply hadn't been told the first tool must be on the slot's server.
- **Detected:** the first real `validate_tasks` run on generated candidates (the gate did its job — caught 2/24 before freeze).
- **Root cause:** a **prompt/validator contract mismatch**. `TASK_SCHEMA_DOC` described `server` as "primary server" but never stated that `expected_tool_calls[0]` (and the first `mock_script` step) must be on it — an implicit rule the validator enforced and the prompt omitted.
- **Fix:** the validator rule **predates generation and was NOT relaxed** (it is a real constraint of the selection metric). Instead the generation prompt now states it explicitly: "expected_tool_calls[0] MUST be a tool on the slot's `server`; secondary tools may be on other servers; the validator rejects otherwise." The 2 failing tasks are refilled by **regeneration** (`gen_tasks --go --replace <id,…>`, see [E44](INCIDENTS.md)), not by editing the validator. (Also added a warn-only within-set near-dup + leak check — see D29 "Amendment (pre-freeze)".)
- **Lesson:** "Every rule a validator enforces must be stated in the prompt that has to satisfy it — an implicit contract shows up as an avoidable failure rate, not an error message the generator can act on."
- **Status:** **fixed** (Phase 4) · **Severity:** dev-experience · **Category:** dev-experience (prompt/validator alignment; the gate caught it, no data affected — still pre-freeze).

### E44 — regeneration's do-not-duplicate list was keyed by slot, not task id
- **Phase/step:** Phase 4 (D29, reviewing the `--slots` regeneration path before any regen call).
- **Symptom:** the first regeneration design took `--slots memory/hard,slack/medium` and built the do-not-duplicate list as "every original task whose (server, difficulty) is NOT a regenerated slot". That drops **every** original in a regenerated slot — including ones being **kept**. Concretely, to replace the *later* task of the flagged near-dup pair (`gh_list_prs_notify_slack`, github-official/medium) you'd regenerate the `github-official/medium` slot, which would also drop the **kept** `github_open_prs_to_slack` (same slot) from the do-not-duplicate list — so the generator could recreate the very duplicate we were removing.
- **Detected:** in review, before any regeneration call was made (no wasted request, no bad task).
- **Root cause:** the unit of replacement was the *slot*, but a slot can hold several tasks; "kept" is a property of individual tasks, not of their slot.
- **Fix:** replaced `--slots` with **`--replace <id,…>`**. The slots are derived from the *replaced tasks'* own (server, difficulty); the do-not-duplicate list is dev tasks + **every original task except the replaced ids**, so a kept same-slot task stays in the list and can't be recreated. Unknown ids are refused; meta records `replaced_ids` and a per-id `reasons` map (`--reason id=why`, repeatable). The D29 amendment also pins the rule that decides *which* of a near-dup pair is replaced: the earlier-generated one is kept.
- **Test/guardrail:** `test_replace_keeps_other_same_slot_task_in_do_not_dup` (replacing one of two same-slot tasks keeps the other in do-not-dup) and `test_slots_from_ids_and_unknown_refused`.
- **Lesson:** "Key a replacement by the thing being replaced (the task), not by a bucket it shares with things you're keeping."
- **Status:** **fixed** (Phase 4) · **Severity:** dev-experience · **Category:** dev-experience (caught in review, pre-regen; no data affected).

### E45 — the oracle was circular, so fabricated gold passed its own check
- **Phase/step:** Phase 4 (D29, the pre-freeze review of the first generated candidates — before any scored run).
- **Symptom:** tasks with **fabricated gold** passed validation + oracle. Examples caught in the review sheet: `list_closed_sqlite_tickets` asserted `answer_contains 'Fix database connection leak'` but the only closed fixture ticket is *'Typo in onboarding email'*; `check_app_version_file`, `read_checklist_notify_slack` and `inspect_recent_commit_readme` read files (`VERSION`, `docs/release_checklist.md`, `README.md`) that **do not exist** in the fixtures, yet "passed"; `record_failed_deployment_ticket` required the ticket title to contain *billing* though the failed deployment in the fixture is *api*.
- **Root cause:** two holes in the oracle. (1) **Circularity** — `answer_contains` was checked against the generator's OWN scripted final answer, so any string the generator wrote into `text` satisfied its own assertion regardless of whether a tool ever produced it. (2) **Swallowed errors** — a mock step returning `{"error": …}` (missing file, unknown URL) was ignored; the hard-coded answer still made `final_state` pass.
- **Detected:** the expanded review sheet (juxtaposing the scripted answer against the fixture rows the oracle actually touched) plus the report-only audit made the contradictions visible; this gate makes them **hard failures** instead of a reviewer's eyeball catch.
- **Fix:** a **hard grounding gate** (`taskgen.grounding_errors`, wired into the review sheet, `validate_tasks` pass/fail, and the freeze gate). It **FAILs** a task if any oracle step returned a mock error, or if any `answer_contains` / `message_posted.text_contains` / `sql_row_exists` value appears in **neither the prompt nor any READ tool's result**. Write-tool results (slack post, memory/sqlite writes) are excluded on purpose — grounding a value by the echo of the text the script itself wrote is exactly the circularity being removed. The **generator prompt** now embeds the verbatim fixture data + the list of files that exist, with rules: assert only values present in that data, never invent data, reference only files that exist, make the primary-server tool the natural first step (never reorder to satisfy the rule), and never name a server id or tool in the user text. The leak check also now flags hyphenated server ids (`github-official`, `github-archived`, `brave-search`). Re-validating the first candidates under the gate dropped b69e7cb from 22/24 to **12/24** and flagged **3 of the 11 reviewer-`keep` tasks** as ungrounded (`grafana_billing_error_alert` — *'stripe timeout'* never in the synthetic loki; `sqlite_audit_open_tickets_to_memory_and_slack` — *'Ticket audit complete'*; `broadcast_retrospective_reminder` — *'posted'*).
- **Test/guardrail:** `test_grounding_fails_on_mock_error_step`, `test_grounding_fails_on_ungrounded_answer`, `test_grounding_excludes_write_tool_echo`, `test_grounding_fails_on_ungrounded_sql_literal`, `test_freeze_refuses_ungrounded_kept_task`, `test_leak_flags_hyphenated_server_id`, `test_build_prompt_includes_fixture_data_and_rules`.
- **Lesson:** "An oracle that reads the generator's own answer is a mirror, not a check. Grounding must trace to the prompt or to data the agent READ — never to what it wrote."
- **Status:** **fixed** (Phase 4) · **Severity:** data-integrity · **Category:** data-integrity (caught pre-freeze; no scored run or published number was ever based on a fabricated task).

## F · Provider protocol

### F1 — Gemini follow-up turns failed (the thought-signature saga)
- **Symptom:** every Gemini follow-up turn (turn 2, after a tool result) failed.
- **Detected:** the first real Gemini run — 11 rows of opaque `503 gemini:rejected`.
- **Debugging:** (1) surfaced the real 4xx ([C5]) → `400 "Function call is missing a thought_signature"`; (2) `gemini_multiturn_repro.py` isolated it to `tool_calls[].extra_content`; (3) carried the signature through the gateway; (4) found the agent dropped it; (5) made the agent echo it.
- **Root cause:** Gemini 3 requires the opaque `thought_signature` echoed on the follow-up turn.
- **Fix:** `2c53068` → `d5cf2cf` (gateway passthrough) → `176e97d`/`786ac4b` (agent echo). Result files: `…_195df47` (503) → `…_d5cf2cf` (real 400 all 12) → `…_786ac4b` (zero 400s, Gemini completes).
- **Test/guardrail:** `TestThoughtSignaturePassthrough`, `TestThoughtSignatureEchoedOnFollowup`, `TestSignatureE2E_AgentGatewayMock`, `test_agent_echoes_extra_content_on_followup`.
- **Lesson:** "A vendor's stateful quirk must survive every hop — gateway and client — or multi-turn silently dies."
- **Status:** fixed · **Severity:** correctness.

### F2 — Groq `llama-3.3-70b` unavailable → primary `gpt-oss-20b` (reasoning dropped)
- **Symptom:** the planned Groq model `llama-3.3-70b-versatile` is not available on this account.
- **Detected:** the Groq console model list / a call against the missing id.
- **Debugging:** confirmed from the console (`limits.yaml` notes) which models the account serves.
- **Root cause:** the account doesn't list that model.
- **Fix:** `5106256` — primary `openai/gpt-oss-20b` (tool use ✅, parallel ❌), fallback `qwen3.8-27b`. gpt-oss reasoning is in a separate `choices[0].message.reasoning` field the OpenAI decoder has no slot for, so it's structurally dropped; a dropped-reasoning tax is deferred (undocumented field, [D14] / CLAUDE.md rule 2).
- **Test/guardrail:** `limits.yaml` records the available models; no code against the undocumented field.
- **Lesson:** "Discover the account's real model list at runtime; don't code against an undocumented field."
- **Status:** fixed · **Severity:** correctness (config).

### F3 — `full_catalog` infeasible on Groq (TPM 8000) → M2 moved to Gemini
- **Symptom:** the `full_catalog` prompt (~42k est tokens) can't fit Groq's free-tier TPM 8000, so M2 couldn't run on Groq.
- **Detected:** the budget guard's feasibility check.
- **Debugging:** compared the full_catalog size to Groq TPM; infeasible.
- **Root cause:** the free-tier TPM cap.
- **Fix:** `5106256`/`126f4c4` — M2 runs on Gemini Flash-Lite (TPM 250k); Groq runs only small per_task + the 429/failover scenarios. A constraint that changed the measurement design.
- **Test/guardrail:** budget guard feasibility ([17-RISKS](17-RISKS.md) Groq row).
- **Lesson:** "A free-tier token cap can dictate which model carries which experiment — design around it, and say so."
- **Status:** fixed · **Severity:** data-integrity (constraint).

## G · Docs & process

### G1 — Uncommitted rename made the tree dirty and blocked the run gate
- **Symptom:** an uncommitted author/reviewer rename left the tree dirty, which the dirty-tree guard ([B6]) blocks before a `--go` run.
- **Detected:** the dirty-tree guard refused the run.
- **Debugging:** `git status` showed the uncommitted rename. `source: build session (not in git history)`.
- **Root cause:** unrelated edits in the tree at run time.
- **Fix:** commit the rename separately, then run.
- **Test/guardrail:** dirty-tree guard (working as intended).
- **Lesson:** "The integrity guard stops you for the right reason — commit housekeeping first."
- **Status:** fixed · **Severity:** dev-experience.

### G2 — README Quickstart was wrong
- **Symptom:** the Quickstart told readers to start the gateway and mock by hand (collides with the harness → 401) and listed retrieval on port 8000, not 8090.
- **Detected:** following the Quickstart hit a 401.
- **Debugging:** traced the collision to the bench starting its own gateway+mock per condition; checked ports against the Makefile.
- **Root cause:** the Quickstart didn't match the harness.
- **Fix:** `8bc919b` — separate "run the gateway manually" from "run the benchmark"; for `make bench` only infra + retrieval (:8090) are manual.
- **Test/guardrail:** commands verified against the Makefile — doc/process.
- **Lesson:** "A Quickstart that contradicts the harness trains readers to hit 401 — verify every command."
- **Status:** fixed · **Severity:** dev-experience.

### G3 — An untracked draft (`script.go`) was overwritten at STEP-15 start
- **Symptom:** an untracked draft file (`script.go`) was overwritten when STEP-15 began — a work-loss risk.
- **Detected:** the file's loss was noticed at STEP-15 start. `source: build session (not in git history)`.
- **Debugging:** not recorded.
- **Root cause:** the draft was never committed, so nothing protected it.
- **Fix:** commit/stash drafts before starting a step; the dirty-tree discipline ([B6]) and one-step rule shrink the window.
- **Test/guardrail:** none — process.
- **Lesson:** "Untracked is unprotected — commit a draft before you risk it."
- **Status:** fixed · **Severity:** dev-experience.

### G4 — Stale docs (STEP-14 "No real-provider calls", wrong primary model; duplicate PROGRESS rows)
- **Symptom:** after the live smoke, STEP-14 docs still said "No real-provider calls" and named a wrong primary model; PROGRESS had duplicate rows.
- **Detected:** a docs read-through after the smoke.
- **Debugging:** diffed the stale claims against what actually ran.
- **Root cause:** docs not updated when the fact changed.
- **Fix:** `20f9c5b` — remove the stale text and duplicate rows across DAY-4 / PROGRESS / STEP-14.
- **Test/guardrail:** none — doc review.
- **Lesson:** "A checkpoint's doc must match what actually ran — update it the moment the fact changes."
- **Status:** fixed · **Severity:** dev-experience.

## Findings (discovery, not a bug)

A property learned, not broken — it changed what we measure or claim.

### Gemini implicit prompt caching
- **Phase/step:** STEP-21 (Phase 2e). **Commit:** `61523f7`. Evidence: [docs/18](18-MEASUREMENTS-LOG.md) cache-probe.
- **Finding:** a repeated ~31k-token prompt reported `usage.prompt_tokens_details.cached_tokens = 29132` of 31178 on the second identical call (none on the first) — implicit caching over Gemini's OpenAI-compat endpoint, nothing configured.
- **Action (`61523f7`):** map the field to `cached_input_tokens` (the gateway gap that hid it is incident [C8]); test `TestDecodeStreamCachedTokens`. Related protocol quirk: [F1].
- **Streaming-path confirmation — CONFIRMED (Part C, `6cc76fe`).** The ttft-trace run goes through the gateway's **streaming** path (`stream_options.include_usage`), and the usage chunk carries the field end to end: with a 2,048-token prefix, **warm 94/95 rows reported `cached_input_tokens > 0` (98.9%, Wilson [94.3, 99.8]) and cold 0/103 (0%, [0, 3.6])** (the one uncached warm row is the first warm request, which populated the cache). Implicit caching is real over the streaming path, not just the direct probe. Rows: `evals/results/published/2027-01-01_ttft-trace_6cc76fe.jsonl`; numbers in [docs/18](18-MEASUREMENTS-LOG.md).
- **Lesson:** "Measure what the provider actually reports before claiming a cache benefit — and confirm it on the path you really use." (Now confirmed on the streaming path.)

## Guardrails that caught problems (working as designed)

Not incidents — the checks that are *supposed* to stop a bad run, and did.

- **Dirty-tree guard blocks `--go` on uncommitted code.** Refuses a real run on a dirty tree unless `--allow-dirty` (which stamps `dirty`); blocked [G1] and underpins every published `git_sha` ([B6]). `6d5b801`/`d10d584`.
- **Budget guard aborts an over-budget plan.** The dry-run flagged **planned 74 > the default cap 60** (`FLUX_BENCH_MAX_REAL_REQUESTS=60`) for `select-full-vs-rag` before spending (`progress/STEP-16.md`, `STEP-17.md`; `evals/fluxbench/budget.py`).
- **Push-deny rule keeps pushing human.** Auto-mode denies `git push`; commits stay local until the user pushes and confirms CI. By design (settings; CLAUDE.md). `source: build session (not in git history)`.
- **`check_numbers.py` in CI ties the README to the measurements log.** Every README results number must appear in [docs/18](18-MEASUREMENTS-LOG.md) or `make lint` fails (`01cc585`).
- **`ollama_log.py` pairing assertions.** Pairs the Ollama log to the rows in order and asserts cold ≤32 / warm = n−1 prefix reuse, failing loudly — so a mislabeled cold/warm pair ([E1], [E4], [E5]) can't silently produce a number.

---

## Summary

| ID | Symptom (one line) | Category | Severity | Status | Fixed in |
|---|---|---|---|---|---|
| A1 | PowerShell ran WSL bash not Git Bash | env | dev-experience | fixed | build session |
| A2 | Windows Store python stub seen as Python | env | dev-experience | fixed | `31cdc2e` |
| A3 | make/jq missing on native Windows | env | dev-experience | fixed | build session |
| A4 | CMD treated `#` as an argument | env | dev-experience | fixed | build session |
| A5 | API keys in pasted terminal output | security | security | fixed | keys rotated |
| A6 | go.mod forced 1.23→1.26 by OTel deps | env | dev-experience | fixed | `974b044` |
| A7 | git pager + bracketed-paste broke commands | env | dev-experience | fixed | build session |
| A8 | Ruff EXE001 over a shebang on Linux CI | env | dev-experience | fixed | `01cc585` (after `9f78ed9`) |
| A9 | `-race` can't run locally (no cgo) | env | dev-experience | fixed | CI runs race |
| A10 | test counts looked inconsistent | env | dev-experience | fixed | build session |
| A11 | cp1252 console crashed on `→`/`Δ` | env | dev-experience | fixed | `c69b95a` |
| B1 | tool IDs used `/` | data | data-integrity | fixed | `4f340fa` |
| B2 | tool descriptions paraphrased | data | data-integrity | fixed | `4f340fa`/`fa6de1b` |
| B3 | query-generator model retired | data | data-integrity | fixed | `ca37c93`/`4f340fa` |
| B4 | GitHub twin tools ambiguous | data | data-integrity | fixed | `695c105` |
| B5 | FTS baseline AND-only (straw man) | data | data-integrity | fixed | `d10d584` |
| B6 | results pinned to uncommitted code | data | data-integrity | fixed | `6d5b801`/`d10d584` |
| B7 | "bm25 deterministic" wording wrong | data | data-integrity | fixed | `41aeb51`/`f3da6b6` |
| B8 | footnote hardcoded + false "ANN" claim | data | data-integrity | fixed | `d10d584` |
| B9 | README cited dirty scratch files | data | data-integrity | fixed | `72a7b97` |
| B10 | full_catalog baseline sent ~10 tools | data | data-integrity | fixed | `c937227` |
| C1 | offload 503 when Redis down | gateway | correctness | fixed | `708dbd2` |
| C2 | non-stream tool calls dropped | gateway | correctness | fixed | `84649d4` |
| C3 | public bind default + role-mask sign | gateway | security | fixed | `4416a83` |
| C4 | OTLP hit ::1 while Jaeger bound IPv4 | gateway | correctness | fixed | `fc40af2` |
| C5 | upstream 4xx masked as 503 | gateway | correctness | fixed | `2c53068` |
| C6 | all-429 masked as 503 | gateway | correctness | fixed | `d2ff746` |
| C7 | crash on 200 with empty body | gateway | correctness | fixed | `126f4c4` |
| C8 | gateway dropped cached_tokens (rows cached=0) | gateway | correctness | fixed | `61523f7` |
| D1 | Ollama ctx 131072 → 18 GB RAM | resource | dev-experience | fixed | `fc40af2` + build session |
| D2 | Ollama context-shift silent truncation | resource | data-integrity | fixed | `a566c9a`/`576a70a` |
| D3 | stale retrieval process held :8090 | resource | dev-experience | fixed | build session (`68f6705` proof) |
| E1 | failover hit Ollama's warm cache | method | data-integrity | fixed | `fc40af2` (D27) |
| E2 | pacer sized from client body | method | data-integrity | fixed | `917b3df`/`a566c9a` |
| E3 | cold M7 would include model load | method | data-integrity | fixed | `a566c9a`/`576a70a` |
| E4 | warm-up shared task 0's prefix | method | data-integrity | fixed | `ae6e925` |
| E5 | nonce vs compiler volatile tail | method | data-integrity | fixed | `576a70a` |
| E6 | max_tokens not sent | method | data-integrity | fixed | `a566c9a`/`576a70a` |
| E7 | cold/warm Δ confounded by output len | method | data-integrity | fixed | docs/18 M7 (D27) |
| E8 | Ollama log retyped, lost ~62 lines | method | data-integrity | fixed | `e1a4114` |
| E9 | dry-run over-counted Groq for failover | method | dev-experience | fixed | `f242d1e` |
| E10 | cap-truncation detector gap | method | data-integrity | fixed | `003eaf0` |
| E11 | strict answer_contains failed correct | method | data-integrity | fixed | `003eaf0` |
| E12 | M6 rise misattributed to temp variance | method | data-integrity | fixed | `786ac4b` |
| E13 | rate_limited dropped chaos-429 treatment | method | data-integrity | fixed | `bfebe9c`/`2e210d9` |
| E14 | "hallucinated Slack post" overstated | method | data-integrity | fixed | `1d21fdb`/`78924ed` |
| E15 | per-turn latency blamed on output len | method | data-integrity | fixed | `b7cda0b`/`a9e0a6c` |
| E16 | chars/4 over-counted tokens ~28% | method | data-integrity | fixed | `9f81d76` |
| E17 | pacing was RPM-only (ignored TPM) | method | data-integrity | fixed | `917b3df` |
| E18 | feasibility checked first turn only | method | data-integrity | fixed | `917b3df` |
| E19 | 429-after-retry scored as task failure | method | data-integrity | fixed | `917b3df` |
| E20 | real-free-tier forced a Groq 429 every call | method | data-integrity | fixed | `a0bbaf7` |
| E21 | "≈2.8× F1" ratio over overlapping CIs | method | data-integrity | fixed | `003eaf0` |
| E22 | runs 1–2 vs run 3 nearly one trend | method | data-integrity | fixed | `786ac4b` |
| E23 | per-task token reduction inflated | method | data-integrity | fixed | `d05c459` |
| E24 | run-3 429 despite pacing = burstiness | method | data-integrity | fixed | docs/18 third-run |
| E25 | bench sent gateway logs to DEVNULL | method | dev-experience | fixed | `2c53068` |
| E26 | temperature not controlled on real runs | method | data-integrity | fixed | `c897ed2` |
| E27 | real runs didn't export traces | method | dev-experience | fixed | `b7cda0b` |
| E28 | loadgen "Redis lookup" attribution unmeasured | method | data-integrity | fixed | Phase 3 (loadgen `-timings`) |
| E29 | M7 nonce not unique per run at first | method | data-integrity | fixed | `a566c9a`/`576a70a` |
| E30 | M7 baseline didn't share failover prefix | method | data-integrity | fixed | `a566c9a` |
| E31 | loadgen synthetic tools not in catalog → passthrough forwarded 1 tool, not 40 | method | data-integrity | fixed | Phase 3 (real-catalog loadgen) |
| E32 | hedge pilot verdict relabelled post-hoc + p50 cost unmeasured | method | data-integrity | fixed | Phase 3 (warmth off critical path) |
| E33 | hedge budget denominator counted only timer-reaching routes → wedged shut | method | correctness | fixed | Phase 3 (`04f1fc4`) |
| E34 | hedge estimator censored its own tail → percentile delay collapsed | method | correctness | fixed | Phase 3 (censored lower bound) |
| E35 | CRN draws clustered (FNV high bits weak avalanche) → tail rarely fired | method | correctness | fixed | Phase 3 (splitmix64 finalizer) |
| E36 | E33 wedge reintroduced by E32 async warmth → budget wedged (CI -race only) | method | correctness | fixed | Phase 3 (defer charges every route) |
| E37 | warmth cache shared across sweep cells → cold estimator starved → gap rule masked | method | correctness | fixed | Phase 3 (flush + starvation guard) |
| E38 | empty env var crashed the budget guard (`int("")`) | dev-experience | dev-experience | fixed | Phase 3 (`int_env`) |
| E39 | ttft-trace dry-run showed max_tokens 1024 not the 16 it sends | dev-experience | dev-experience | fixed | Phase 3 (plan carries max_tokens) |
| E40 | gen_tasks crashed on a 503 — no retry, no partial persistence | dev-experience | dev-experience | fixed | Phase 4 (retry-bounded + resumable) |
| E41 | dirty guard blocked --resume on its own output; validator OK'd 0/0; blind 5xx log | dev-experience | dev-experience | fixed | Phase 4 (candidates-exempt guard, empty-file error, provider-message log) |
| E42 | E41 guard incomplete — porcelain collapses untracked dir to `?? evals/tasks/` | dev-experience | dev-experience | fixed | Phase 4 (`--untracked-files=all` + real-git test) |
| E43 | gen prompt omitted a first-tool-on-primary-server rule the validator enforces (22/24) | dev-experience | dev-experience | fixed | Phase 4 (state rule in prompt; regenerate 2 slots) |
| E44 | regen do-not-dup list keyed by slot not id — would drop a kept same-slot task | dev-experience | dev-experience | fixed | Phase 4 (`--slots`→`--replace <id,…>`) |
| E45 | oracle circular — answer_contains checked vs the generator's own answer; mock errors ignored; fabricated gold passed | method | data-integrity | fixed | Phase 4 (hard grounding gate + fixture-grounded prompt) |
| F1 | Gemini follow-up died (thought_signature) | protocol | correctness | fixed | `2c53068`→`d5cf2cf`→`176e97d`/`786ac4b` |
| F2 | Groq llama-3.3-70b unavailable → gpt-oss-20b | protocol | correctness | fixed | `5106256` |
| F3 | full_catalog infeasible on Groq TPM → M2 on Gemini | protocol | data-integrity | fixed | `5106256`/`126f4c4` |
| G1 | uncommitted rename blocked the run gate | process | dev-experience | fixed | build session |
| G2 | README Quickstart wrong (401 / port 8000) | process | dev-experience | fixed | `8bc919b` |
| G3 | untracked draft script.go overwritten | process | dev-experience | fixed | build session |
| G4 | stale STEP-14 docs + duplicate PROGRESS rows | process | dev-experience | fixed | `20f9c5b` |

*(Gemini implicit caching — a finding — and the push-deny rule — a guardrail — are in their own sections, not counted among the 78 incidents.)*

**Reading of the log.** The largest group is the **E series (39 entries — 37 benchmark-methodology plus E38/E39, two Part-C dev-experience papercuts)** — almost every one is a way a number could have been quietly wrong (a warm cache, a silent truncation, a straw-man baseline, a retyped log, an uncontrolled temperature, an unmeasured attribution, a baseline that never ran the real path, a verdict relabelled after the result), caught before it reached a headline. That is the intended story: the measurement discipline ([D8](06-DECISIONS.md), [D20](06-DECISIONS.md), [D27](06-DECISIONS.md), the dirty-tree and budget guards, `check_numbers.py`) did its job. The correctness (C/F) incidents share one lesson — **never collapse a specific signal** (a 4xx, a 429, a provider's stateful quirk, a cached-token field) into a generic one, or you erase the diagnosis. The last open incident (**E28**, an unmeasured per_task-overhead attribution) was closed in Phase 3 by instrumenting the path and re-measuring — which itself surfaced **E31** (a straw-man passthrough baseline); the cost was the Redis loopback hop, not the "shrink". The D28 hedge work then surfaced **E32** — the same failure in a new form: a REJECT pre-registered verdict reported as a partial ACCEPT, with the p50 cost blamed rather than measured (the `ServedBy` warmth read, ~0.94 ms, was on the critical path) — and, once that sweep ran, two correctness bugs underneath it: **E33**, a budget whose denominator counted only the routes that reached the hedge timer, so it wedged shut after `limit` fires; and **E34**, an estimator that dropped the cancelled-loser samples a winning hedge produced — exactly the tail that triggered the hedge — and so censored its own distribution into a feedback collapse. The fix treats a cancelled probe as right-censored data (a lower bound at time-at-cancel), not absent data. The D28.1 common-random-numbers change then surfaced **E35** — a hash (FNV-1a) used as a uniform RNG whose high bits barely moved across prefix-sharing inputs, so the synthetic tail almost never fired; the clustered distribution was implausible on its face and caught before any analysis trusted it, then fixed with a splitmix64 finalizer and guarded by a chi-square uniformity test. Finally **E36** closed the loop on the budget: the E33 wedge reappeared — the E32 change that moved the warmth read into a goroutine left the denominator charge gated on a flag that a fast primary can outrun — surfaced only by CI `-race` (which reschedules), fixed by charging every route exactly once in the `defer`, and shown (from the sweep's own stable extra-request rates) not to have touched the exploratory results. And **E37** is the cleanest example of the discipline: the exploratory gap rule appeared to do nothing, I almost wrote that off as "consistent with censoring," and instead instrumented `/debug/hedge` and ran a controlled A/B — which showed the real cause was a warmth cache shared across sweep cells starving the cold estimator, not the rule, which works; the fix resets warmth per cell and adds a starvation guard, and the sweep was re-run. The habit that keeps the log honest is exactly this: **a "no effect" is a measurement to explain, never an explanation to assume.**
