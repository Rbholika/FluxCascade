# Incident log & postmortems

Every incident that cost real debugging time, with evidence. This is an interview
artifact: each entry is something that went wrong, how it was caught, and the guardrail
that now prevents a repeat.

**Verification.** Every claim cites a commit SHA, a test, a `docs/18-MEASUREMENTS-LOG.md`
row, or a result/log file in the repo. Items that come from the build session (pair-
programming / mentor chat) and are **not** in git history are marked
`source: build session (not in git history)`; where the repo contradicts a remembered
detail, the repo wins and the discrepancy is noted. No numbers are from memory.

Severities: **security** (an exposure or an authorization/exposure default),
**data-integrity** (a number or dataset could have been wrong), **correctness** (the
gateway would behave wrongly), **dev-experience** (cost time, no shipped-artifact risk).

**This log holds 50 incidents** (A–G below); a separate **Findings** section records a
discovery that was not a bug, and a **Guardrails** section records the checks that caught
problems by design. The counts here match the summary table at the end.

---

## A · Environment & tooling

### A1 — PowerShell ran WSL bash instead of Git Bash
- **Phase/step:** STEP-00 (scaffolding). `source: build session (not in git history)`
- **Symptom:** `make preflight` invoked from PowerShell dispatched `bash` to the WSL distro, not Git Bash, so paths and tool versions were wrong.
- **Impact:** preflight results did not describe the native toolchain the project actually runs on.
- **How detected:** tool paths in the output were `/usr/bin/...` (WSL), not `/mingw64/...`.
- **Root cause:** Windows resolves `bash` to `wsl.exe bash` when WSL is installed.
- **Fix:** run the POSIX scripts from Git Bash explicitly; documented in the dev setup.
- **Prevention:** shell is named in the run docs; Bash-tool work uses Git Bash (MSYS).
- **Lesson:** "On Windows, `bash` is ambiguous — WSL and Git Bash are different machines."

### A2 — Windows Store python stub detected as Python
- **Phase/step:** STEP-00. **Fix commit:** `31cdc2e` (2026-12-30, "preflight finds python on windows").
- **Symptom:** preflight found a `python` that was the Windows Store **stub** (opens the Store, runs nothing).
- **Impact:** preflight would pass while no usable interpreter existed.
- **How detected:** the stub returns success but no version on `--version` in a script.
- **Root cause:** Microsoft's App Execution Alias shadows `python`/`python3` on PATH.
- **Fix (`31cdc2e`):** preflight probes `python3.12`, then `python`, then `python3`, and **skips the Store stub**.
- **Prevention:** preflight is the gate; it is ordered and stub-aware.
- **Lesson:** "A binary that exits 0 isn't proof it works — probe for real output."

### A3 — `make` / `jq` missing on native Windows
- **Phase/step:** STEP-00. `source: build session (not in git history)`
- **Symptom:** `make` and `jq` absent on a clean Windows box.
- **Impact:** no build/test entrypoints; JSON inspection in scripts failed.
- **Fix:** install via `winget` (ezwinports `make`, `jq`) and fix PATH in `~/.bashrc`.
- **Prevention:** documented as a setup prerequisite; preflight checks for them.
- **Lesson:** "The toolchain is part of the repo's contract — write down how to get it."

### A4 — CMD treated `#` comments as arguments
- **Phase/step:** STEP-00. `source: build session (not in git history)`
- **Symptom:** commands pasted with trailing `# comment` failed in CMD, which passed `#...` as args.
- **Fix:** run in Git Bash (where `#` is a comment) or paste without inline comments.
- **Lesson:** "Comment syntax is shell-specific; don't assume POSIX in CMD."

### A5 — API keys appeared in pasted terminal output
- **Phase/step:** STEP-14 era (first real keys). `source: build session (not in git history)`
- **Symptom:** live-provider keys were visible in pasted console output.
- **Impact:** key exposure (no evidence of misuse).
- **Response:** the exposed keys were **revoked and rotated**; `.env` holds `NAME=value` only.
- **Prevention (rule, now standing):** keys are stripped from anything pasted; `.env` is never read, printed or committed; no key value appears in any doc (this file included).
- **Lesson:** "Treat a pasted terminal as public; rotate on any doubt." *(No key values in this doc, by rule.)*
- **Severity:** security.

### A6 — `go.mod` directive forced 1.23 → 1.26 by OTel deps
- **Phase/step:** STEP-04. **ADR:** [D26](06-DECISIONS.md). **Commit:** `974b044` (2026-12-30).
- **Symptom:** `go mod tidy` rewrote the `go` directive to `1.26`; the plan had pinned `1.23`.
- **Root cause:** `otlptracehttp` v1.48 transitively needs `grpc-gateway/v2 v2.34.0` and `golang.org/x/net v0.63.0`, both declaring `go 1.26.0` as minimum — no 1.24/1.25 middle ground.
- **Fix (`974b044`, ratified as D26):** bump the directive to 1.26, keep current OTel; CI selects Go via `go-version-file: gateway-go/go.mod`.
- **Prevention:** decision recorded as an ADR so the bump is explained, not mysterious.
- **Lesson:** "A toolchain version is a transitive dependency too — let one explicit bump absorb it rather than freezing observability."

### A7 — Git pager and bracketed-paste artifacts broke commands
- **Phase/step:** throughout. `source: build session (not in git history)`
- **Symptom:** `git log`/`git diff` opened a pager (`:` prompt) and stalled; bracketed-paste left `[200~` / trailing `~` in commands.
- **Fix:** use `git --no-pager ...`; paste one line at a time.
- **Prevention:** scripted git uses `--no-pager`.
- **Lesson:** "Interactive defaults (pagers, paste mode) are hostile to automation."

### A8 — Ruff EXE001 failed Linux CI over a shebang
- **Phase/step:** STEP-17 → STEP-21. **Commits:** `9f78ed9` (2027-01-01, mis-fix) → `01cc585` (proper fix).
- **Symptom:** `ruff` EXE001 — "shebang present but file is not executable" — failed on Linux CI for Python scripts.
- **Root cause:** Windows does not persist the Unix exec bit, so a script with a `#!` line was non-exec on checkout.
- **Debugging:** the first fix `9f78ed9` marked the repro script executable (`chmod +x`) — which **does not hold** through a Windows working tree.
- **Fix (`01cc585`):** remove the shebangs entirely (`check_numbers.py`; the Gemini repro script) — these are run as `python <file>`, not executed directly.
- **Prevention:** no shebang on library/CLI Python run via the interpreter; rule recorded.
- **Lesson:** "The exec bit is not portable from Windows; don't depend on it — drop the shebang instead."

### A9 — `-race` can't run locally (no cgo/gcc on Windows)
- **Phase/step:** throughout Go work. `source: build session (not in git history)` (documented in CLAUDE.md conventions).
- **Symptom:** `go test -race` fails locally (the race detector needs cgo + a C toolchain, absent here).
- **Fix:** `make test` runs Go **without** `-race` locally; **CI runs the race build on Linux**.
- **Prevention:** the race build is a CI gate, not a local one; noted in the test strategy.
- **Lesson:** "Know which checks your dev box can't run, and move them to CI explicitly."

### A10 — Test counts looked inconsistent (26 vs 76 vs 90/91)
- **Phase/step:** STEP-17 → STEP-21. `source: build session (not in git history)`
- **Symptom:** pytest reported different totals across runs, raising a "did tests disappear?" scare.
- **Root cause:** subset invocations (one package) vs the full `make test`, **and** DB-dependent tests that **skip when infra is down** vs run when `make up` is active.
- **Fix:** always compare against the full `make test`; treat skips as infra-state, not lost tests.
- **Prevention:** the skip reason is explicit; the full suite is the number of record.
- **Lesson:** "A changing test count usually means a changing environment, not vanishing tests."

### A11 — Windows cp1252 console crashed on `→` / `Δ`
- **Phase/step:** surfaced at STEP-16; fixed in the STEP-17 `analyze.py`. **Commit:** `c69b95a` (analyze.py). *(The crash first showed building the benchmark output; the repo fix lives in the STEP-17 analyze commit, not a STEP-16 one — repo wins over the remembered "STEP-16 fix".)*
- **Symptom:** printing the Tables output (which contains en-dashes and `Δ`) crashed on the Windows **cp1252** console with a `UnicodeEncodeError`.
- **Root cause:** Python's default stdout encoding on Windows is cp1252, which can't encode `→`/`Δ`.
- **Fix (`c69b95a`):** keep the human tables ASCII-safe where possible and force UTF-8 stdout — `if hasattr(sys.stdout, "reconfigure"): sys.stdout.reconfigure(encoding="utf-8")` — so it prints and redirects on a cp1252 console (analyze.py:423–426).
- **Prevention:** UTF-8 stdout is set before any table is printed.
- **Lesson:** "On Windows, don't assume UTF-8 stdout — reconfigure it, or keep output ASCII."

## B · Data & eval integrity

### B1 — Tool IDs used `/`
- **Phase/step:** STEP-06. **Commit:** `4f340fa` (2026-12-30, "`__`-qualified tool ids").
- **Symptom:** tool identifiers used `<server>/<tool>`, colliding with path semantics and provider tool-name rules.
- **Fix (`4f340fa`):** IDs are `<server>__<tool>` (double underscore).
- **Prevention:** id format is test-guarded in the catalog loader.
- **Lesson:** "Pick an identifier scheme that survives every downstream format."
- **Severity:** data-integrity.

### B2 — Tool descriptions were paraphrased, not verbatim
- **Phase/step:** STEP-06. **Commits:** `4f340fa`, `fa6de1b` (2026-12-30).
- **Symptom:** early catalog entries paraphrased upstream MCP tool descriptions.
- **Impact:** retrieval would be measured against text the real servers don't emit — an unfaithful benchmark.
- **Fix:** re-extract **verbatim** descriptions; guard with a test; gold descriptions captured in the review sheet (`fa6de1b`).
- **Prevention:** a test asserts stored descriptions match the source.
- **Lesson:** "A benchmark is only honest if its inputs are the real thing, byte for byte."
- **Severity:** data-integrity.

### B3 — Query-generator model was retired
- **Phase/step:** STEP-06 C. **Commits:** `ca37c93` (generate with `gemini-3.8-flash`), `4f340fa` (live Gemini model).
- **Symptom:** the planned generator `gemini-2.0-flash` was no longer served.
- **Fix:** query `models.list`, switch the generator to `gemini-3.8-flash`.
- **Prevention/guardrail:** generator model is distinct from the scored model (`gemini-3.5-flash-lite`) — the **M2 bias guard** ([D20](06-DECISIONS.md)).
- **Lesson:** "Free-tier model names drift; discover them at runtime and keep generator ≠ judge."
- **Severity:** data-integrity.

### B4 — Two GitHub MCP servers had twin tools
- **Phase/step:** STEP-06. **Commit:** `695c105` (2026-12-30, "equivalence groups for GitHub twin tools").
- **Symptom:** near-identical tools from two GitHub servers meant "the right tool" was ambiguous — scoring could mark a correct pick wrong.
- **Fix (`695c105`):** equivalence groups (`config/equivalences.yaml`, 17 groups); scoring credits any member of the gold tool's group.
- **Prevention:** equivalence-aware recall/F1 is the scored metric; counts reported next to raw.
- **Lesson:** "When two tools are interchangeable, the metric must say so, or it punishes correct behaviour."
- **Severity:** data-integrity.

### B5 — FTS baseline was a straw man (AND-only)
- **Phase/step:** STEP-08. **Commit:** `d10d584` (2026-12-30, "fair fts baseline").
- **Symptom:** the lexical baseline used websearch **AND** semantics → recall@5 **0.013** ([docs/18](18-MEASUREMENTS-LOG.md)) — an unfairly weak comparator that would inflate the hybrid win.
- **Fix (`d10d584`):** add `fts_or` (OR over query terms, stopwords removed) → recall@5 **0.527**; keep `fts_and` for the ablation, labelled.
- **Prevention:** four-way ablation (`fts_and`, `fts_or`, `vector`, `hybrid`) all published.
- **Lesson:** "Beat a fair baseline, not a straw man — or the headline number is meaningless."
- **Severity:** data-integrity.

### B6 — Published results pinned to uncommitted code
- **Phase/step:** STEP-08. **Commits:** `6d5b801` (determinism check), `d10d584` (regenerated, 2026-12-30).
- **Symptom:** result files were produced by a dirty working tree, so `git_sha` didn't name the exact code.
- **Fix:** **dirty-tree guard** — the eval refuses to run on a dirty tree unless `--allow-dirty` (which stamps rows/filename `dirty`); results regenerated clean at `d10d584`.
- **Prevention:** a published file's `git_sha` now always names committed, clean code ([docs/18](18-MEASUREMENTS-LOG.md) footnote).
- **Lesson:** "A number without a clean commit behind it is a rumour."
- **Severity:** data-integrity.

### B7 — "bm25 deterministic" wording was wrong
- **Phase/step:** STEP-08. **Commits:** `41aeb51`, `f3da6b6` (2026-12-30).
- **Symptom:** bm25 recall described as fixed, but it varied across re-seeds.
- **Root cause:** ParadeDB re-scores on index rebuild, so `bm25` recall@5 ranged **0.580–0.587** (hybrid **0.683–0.693**).
- **Fix:** state the re-seed range, not a false constant; `fts_and`/`fts_or`/`vector` are stable, bm25/hybrid carry a range ([docs/18](18-MEASUREMENTS-LOG.md) footnote).
- **Lesson:** "Report the range you actually observe; don't round variance to a point."
- **Severity:** data-integrity.

### B8 — Analyze footnote hardcoded numbers and misattributed "ANN tie-breaking"
- **Phase/step:** STEP-08. **Commit:** `d10d584` (2026-12-30, "provenance wording"). Evidence: [docs/18](18-MEASUREMENTS-LOG.md) footnote (tie-breaks are `score DESC, name ASC` / `-rrf, name`).
- **Symptom:** the footnote hardcoded numbers and blamed variance on "ANN tie-breaking".
- **Root cause:** there **is no ANN** — retrieval uses an **exact vector scan** ([D13](06-DECISIONS.md)); the variance is ParadeDB re-scoring (B7), not an index.
- **Fix:** compute footnote numbers from the result files; remove the false ANN claim; document the real tie-break rule.
- **Lesson:** "Don't explain a number with a mechanism you didn't build."
- **Severity:** data-integrity.

### B9 — README/analyze tables cited `-dirty` scratch files
- **Phase/step:** STEP-21. **Commits:** `96d3e3e` (README), `72a7b97` (clean re-run at `96d3e3e`, 2027-01-01).
- **Symptom:** the first README tables drew on dirty/scratch mock result files.
- **Fix:** a clean all-mock re-run, published to `evals/results/published/`; tables refreshed.
- **Prevention:** `analyze.py` overlays `published/` (authoritative); `check_numbers.py` ties README numbers to [docs/18](18-MEASUREMENTS-LOG.md).
- **Lesson:** "The README may only quote published, committed runs."
- **Severity:** data-integrity.

### B10 — `full_catalog` baseline sent only the client's ~10 tools, not the catalog
- **Phase/step:** STEP-15. **Commit:** `c937227` (reference agent; `evals/fluxbench/agent/catalog_tools.py`).
- **Symptom:** the `full_catalog` strategy passes the **client's** tool list straight through, but the reference agent declared only its own handful (~10) of tools — so the "full catalog" baseline sent ~10 schemas, not the 258-tool catalog it is meant to represent.
- **Impact:** the central comparison (RAG vs full catalog) would have been measured against a **fake** full-catalog baseline — understating the token bloat the project targets.
- **How detected:** `tools_sent` on the baseline did not match the catalog size.
- **Fix (`c937227`):** `catalog_tools.full_candidate_tools()` supplies the **full candidate list** the agent sends; `full_catalog` now passes the real catalog through (`loop.py` builds `tools = list(full_candidate_tools())`), while `per_task` shrinks it.
- **Prevention:** the naive baseline's tool count is the catalog's; the contrast is honest.
- **Lesson:** "A baseline has to be the real worst case, or the improvement over it is fiction."
- **Severity:** data-integrity.

## C · Gateway correctness

### C1 — Offload returned 503 when Redis was down
- **Phase/step:** STEP-11. **Commit:** `708dbd2` (2026-12-30, "offload degrades when Redis is down").
- **Symptom:** a Redis outage turned offloading into a hard 503.
- **Fix (`708dbd2`):** degrade gracefully — set `flux.degraded` and continue without offload instead of failing the request.
- **Prevention:** degraded path is test-covered.
- **Lesson:** "An optional optimization must fail soft, not take the request down."
- **Severity:** correctness.

### C2 — Non-stream tool calls were dropped
- **Phase/step:** STEP-12. **Commit:** `84649d4` (canonical transpiler, OpenAI↔Anthropic). Report: `progress/STEP-12.md`.
- **Symptom:** tool calls on a non-streaming response were lost in transpilation.
- **Fix (`84649d4`):** handle tool calls on both the streamed and non-streamed paths; golden round-trips cover it.
- **Prevention:** 8 transpiler golden tests + cross-format acceptance.
- **Lesson:** "Streaming and non-streaming are two code paths; test both for every feature."
- **Severity:** correctness.

### C3 — Default bind & role-mask sign bit
- **Phase/step:** STEP-02 → STEP-04 (DAY-1). **Commit:** `4416a83` (2026-12-30, "bind localhost by default, document role-mask sign").
- **Symptom:** the gateway bound a public interface by default; the `bigint` role mask's sign bit was ambiguous.
- **Fix (`4416a83`):** default bind `127.0.0.1`; usable role bits **0–62** (bit 63 reserved because Postgres `bigint` is signed) — enforced in config validation ([D13](06-DECISIONS.md)).
- **Prevention:** config validation rejects a mask with bit 63 set.
- **Lesson:** "Secure and unambiguous by default; a signed `bigint` is not a `uint64`."
- **Severity:** security.

### C4 — OTLP exporter to "localhost" hit ::1 while Jaeger bound IPv4
- **Phase/step:** STEP-14. **Commit:** `fc40af2` (2026-12-31, "OTLP loopback fix").
- **Symptom:** traces didn't reach Jaeger on Windows.
- **Root cause:** `localhost` resolved to IPv6 `::1`, but Jaeger's OTLP HTTP bound IPv4 `127.0.0.1`.
- **Fix (`fc40af2`):** `loopbackToIPv4` normalizes the endpoint; covered by a test.
- **Prevention:** real runs set `OTEL_EXPORTER_OTLP_ENDPOINT=http://127.0.0.1:4318` explicitly.
- **Lesson:** "`localhost` is not an address — on dual-stack hosts it's a coin toss."
- **Severity:** correctness.

### C5 — Upstream 4xx masked as "503 all_providers_failed"
- **Phase/step:** STEP-17. **Commit:** `2c53068` (2027-01-01, "surface upstream 4xx to client, not 503").
- **Symptom:** a real Gemini `400` surfaced to the client as a blanket `503 all providers failed: gemini:rejected` — cause opaque.
- **Impact:** the actual provider error (a missing `thought_signature`, see F1) was hidden; debugging was blind.
- **Fix (`2c53068`):** a typed `RejectedError` carries the upstream status; a **4xx is returned as that 4xx**, not a 503.
- **Prevention:** regression test on the status mapping.
- **Lesson:** "Never collapse a client error into a server error — you erase the diagnosis."
- **Severity:** correctness.

### C6 — All-429 failure masked as 503
- **Phase/step:** STEP-17. **Commit:** `d2ff746` (2027-01-01, "return 429 (+Retry-After), not 503, when every attempt was a 429").
- **Symptom:** when every attempt hit a rate limit, the client saw a 503, so the eval could not flag `rate_limited` and excluded nothing.
- **Fix (`d2ff746`):** return **429 + Retry-After** when all attempts were 429; the client now flags `rate_limited` and self-excludes the row.
- **Evidence:** [docs/18](18-MEASUREMENTS-LOG.md) M2 third-run note; [RESULTS-ANALYSIS](RESULTS-ANALYSIS.md) §1 "the one error row".
- **Lesson:** "Preserve the status class the client needs to act on."
- **Severity:** correctness.

### C7 — Client crashed on a 200 with empty/malformed body
- **Phase/step:** STEP-16. **Commit:** `126f4c4` (flux-bench harness). Test: `test_chaos_midstream_writes_valid_rows` (evals/tests/test_bench.py). Evidence: [RESULTS-ANALYSIS](RESULTS-ANALYSIS.md) (the excluded `post_deploy_note` `in=0,out=0` row from the later real run).
- **Symptom:** a mid-stream cut produced a 200 with an empty/malformed body; the agent crashed.
- **How detected:** the chaos-midstream test (a cut response) drove the client to failure.
- **Fix (`126f4c4`):** the client tolerates an empty/malformed body and records it as an **error turn** (`empty or malformed body (mid-stream cut?)`, pipeline error, rule a) rather than crashing; excluded in the revised scoring with a reason, kept in pre-registered.
- **Prevention:** `test_chaos_midstream_writes_valid_rows` guards it; transport failures are classified, not fatal.
- **Lesson:** "A 200 is not a promise of a valid body; handle the cut."
- **Severity:** correctness.

## D · Local model & resources

### D1 — Ollama default context 131072 → 18 GB RAM, 90% CPU
- **Phase/step:** STEP-14 live smoke. **Commit:** `fc40af2` (2026-12-31, live-smoke PASS). Some ops `source: build session (not in git history)`.
- **Symptom:** Ollama loaded `llama3.2:3b` with a **131072** default context → ~18 GB RAM, ~90% CPU.
- **Root cause:** Ollama's default `num_ctx`; `setx` does not reach an already-running process, and `ollama run` auto-starts a server **without** the env.
- **Debugging/fix:** export `OLLAMA_CONTEXT_LENGTH` in `~/.bashrc`, `taskkill` the stray server, start `ollama serve` **with** the env; verified **ctx 4096, ~2.9 GB, ~80% GPU (26/29 layers), VRAM ~3.8 GB**.
- **Prevention:** the backup model's context is pinned low for the laptop; resource facts recorded in [COST-ANALYSIS](COST-ANALYSIS.md) / [09-RESOURCE-BUDGET](09-RESOURCE-BUDGET.md).
- **Lesson:** "`setx` is not process env, and `ollama run` spawns its own server — set the env where the server actually starts."
- **Severity:** dev-experience (resource).

### D2 — Ollama `--context-shift` could silently truncate
- **Phase/step:** STEP-17. **Commits:** `a566c9a` / `576a70a` (2027-01-01, "ctx guard").
- **Symptom:** with context shifting on, a long prompt could be silently truncated, corrupting an M7 measurement.
- **Fix:** per-turn **feasibility** check + a runtime `ctx_risk` guard; a row at risk is flagged, not silently measured.
- **Prevention:** feasibility is checked before every turn; `ctx_risk` is an explicit exclusion class.
- **Lesson:** "Silent truncation is the worst failure — make the model refuse loudly instead."
- **Severity:** data-integrity.

### D3 — A stale retrieval process held :8090
- **Phase/step:** STEP-17. `source: build session (not in git history)`; provenance check in git: `68f6705` (empty retrieval diff).
- **Symptom:** `make run-ret` exited 2 (port in use); a typed `<that PID>` placeholder was run literally.
- **Fix:** `netstat` + `taskkill` the stale PID; confirmed the runs were served by **unchanged** retrieval code (`git diff 68f6705 <run-sha> -- retrieval-py/` is empty).
- **Prevention:** provenance note records the retrieval diff is empty, so a stale-but-identical process doesn't invalidate the run.
- **Lesson:** "A port-in-use error can hide a stale server — check what's actually serving, then prove it's the right code."
- **Severity:** dev-experience.

## E · Benchmark methodology

### E1 — Live smoke: failover hit Ollama's warm prompt cache (36 ms vs 732 ms)
- **Phase/step:** STEP-14 → [D27](06-DECISIONS.md). **Commit:** `fc40af2` (2026-12-31).
- **Symptom:** a forced Groq→Ollama failover measured **36 ms** prompt-eval because the preceding call shared the prefix (`f_sim 1.000`, 1094/1095 cached) vs **732 ms** cold.
- **Impact:** a naive failover-tax number would **understate** the real cost (a true failover usually lands cold).
- **Fix (D27):** failover scenarios **control the backup's cache state** — measure **cold** and **warm** separately, `backup_cache: cold|warm` in the config, **never blended**.
- **Evidence:** [docs/18](18-MEASUREMENTS-LOG.md) M7 rows; [RESULTS-ANALYSIS](RESULTS-ANALYSIS.md) §3.
- **Lesson:** "A cache you didn't control is a confound you didn't measure."
- **Severity:** data-integrity.

### E2 — Pacer sized requests from the client body, not the upstream prompt
- **Phase/step:** STEP-17. **Commits:** `917b3df`, `a566c9a` (2027-01-01).
- **Symptom:** the rate pacer estimated ~43k tokens from the **client** body (the full candidate list) rather than the **upstream** prompt the gateway actually sends.
- **Fix:** estimate the upstream prompt and `correct_last` with the **real** `usage` (input **and** output tokens) returned per turn.
- **Lesson:** "Pace on what you send upstream, then reconcile with the usage you get back."
- **Severity:** data-integrity.

### E3 — Cold M7 run would have measured model load (4–5.5 s)
- **Phase/step:** STEP-17. **Commits:** `a566c9a`, `576a70a` (model-loaded guard).
- **Symptom:** a "cold" failover turn would include Ollama's one-time **model load** (the log reads `llama-server started in 4.53 seconds`).
- **Fix:** a throwaway **warm-up call** (measured once, `warmup_ms` 7016.9 ms, excluded) absorbs model load; a per-run **nonce** makes each cold run genuinely cold; the baseline shares the same prefix.
- **Evidence:** [docs/18](18-MEASUREMENTS-LOG.md) M7 row.
- **Lesson:** "Separate one-time startup cost from per-request cost, or every cold number is inflated."
- **Severity:** data-integrity.

### E4 — Warm-up shared task 0's prefix
- **Phase/step:** STEP-17. **Commit:** `ae6e925` (2027-01-01, "M7 warm-up uses an unrelated query, shares no task prefix").
- **Symptom:** the warm-up reused task 0's prefix — it would **warm** a run meant to be cold.
- **Fix (`ae6e925`):** the warm-up is an **unrelated** query that shares no task prefix.
- **Prevention:** the Ollama-log parser asserts a cold request reused ≤32 prefix tokens (fails loudly otherwise).
- **Lesson:** "A warm-up must not touch the thing you're about to measure cold."
- **Severity:** data-integrity.

### E5 — Nonce position vs the compiler's volatile tail
- **Phase/step:** STEP-17. **Commit:** `576a70a` (2027-01-01, "verify nonce/max_tokens on the wire"). Evidence: the `.ollama.log`.
- **Symptom:** the per-run nonce had to sit where it actually changes the cached prefix, not in the compiler's volatile tail / tool schemas.
- **Fix:** a capture test verifies the nonce's position on the wire; the Ollama log confirms cold reused ≤28 tokens, warm reused all-but-one.
- **Lesson:** "Where you put the unique bytes decides whether the cache sees a new prompt."
- **Severity:** data-integrity.

### E6 — `max_tokens` not sent; reasoning could run to the cap
- **Phase/step:** STEP-17. **Commits:** `a566c9a`, `576a70a`.
- **Symptom:** without an explicit `max_tokens`, gpt-oss reasoning could consume the whole budget.
- **Fix:** per-provider `max_tokens` (Groq 1024, Ollama 512), verified on the wire.
- **Lesson:** "Bound generation explicitly per provider, or output length becomes an uncontrolled variable."
- **Severity:** data-integrity.

### E7 — Cold/warm total-latency Δ confounded by output length (temp 0.8)
- **Phase/step:** STEP-17. Evidence: [docs/18](18-MEASUREMENTS-LOG.md) M7 rows; [RESULTS-ANALYSIS](RESULTS-ANALYSIS.md) §3.
- **Symptom:** whole-request Δ (3561.8 cold / 2109.5 warm ms) mixes prompt-eval with generation length at sampling temp 0.8.
- **Fix:** report the **prompt-eval** cache component (cold−warm = **1157.3 ms**) as the clean number; keep total-latency Δ separate and labelled ([D27](06-DECISIONS.md)).
- **Lesson:** "Isolate the component you can defend; label the one you can't."
- **Severity:** data-integrity.

### E8 — The Ollama log was retyped by the model and lost ~62 lines
- **Phase/step:** STEP-17. **Commit:** `e1a4114` (2027-01-01, "use user's original Ollama log for M7; numbers unchanged").
- **Symptom:** a model-retyped copy of the server log dropped ~62 lines.
- **Fix (`e1a4114`):** replace it with the user's **original** capture, names redacted (`USER` / `user@host`); **no timing or token line changed**.
- **Prevention:** evidence files are the original capture, not a transcription.
- **Lesson:** "Never let a model retype your evidence — diff the original in."
- **Severity:** data-integrity.

### E9 — Dry-run plan over-counted Groq requests for failover_tax
- **Phase/step:** STEP-17. **Commit:** `f242d1e` (`_plan_failover_tax`). Evidence: `progress/DAY-5.md`.
- **Symptom:** the request-budget dry-run counted Groq calls for the failover-tax scenario, where **chaos 429s never reach Groq**.
- **Fix (`f242d1e`):** `_plan_failover_tax` counts baselines only for `failover_tax`.
- **Lesson:** "A budget estimate must model the actual call graph, chaos included."
- **Severity:** dev-experience.

### E10 — Cap-truncation detector gap
- **Phase/step:** STEP-17. **Commit:** `003eaf0` (2027-01-01, "pre-registered vs revised scoring").
- **Symptom:** `find_pr_for_file` emitted exactly **1024** output tokens (the Groq cap) with **no** `finish_reason=length`, so the truncation detector missed it and scored a cap artifact as a model miss.
- **Fix (`003eaf0`):** revised rule (b) — output == `max_tokens` without `finish_reason=length` is treated as `cap_truncated` and excluded (with a reason); reported both pre-registered and revised.
- **Evidence:** [docs/18](18-MEASUREMENTS-LOG.md) M6 first-run rows.
- **Lesson:** "Don't trust one truncation signal; a cap hit can arrive without the flag."
- **Severity:** data-integrity.

### E11 — Strict `answer_contains` failed correct answers
- **Phase/step:** STEP-17. **Commit:** `003eaf0` (2027-01-01).
- **Symptom:** correct answers failed a literal substring check (`offload_logs` on "p95", `summarize_incident` on "INC-42").
- **Fix:** a **formatting-variant** equivalence list (rule c, e.g. p95 ↔ "95th percentile"), post-hoc and **labelled**; it is D20-safe (no LLM judge) and affects future runs only — both pre-registered and revised numbers reported.
- **Lesson:** "A brittle string match is a measurement bug; widen it deterministically, not with a judge."
- **Severity:** data-integrity.

### E12 — M6 1/6→2/6 rise misattributed to "temp variance"
- **Phase/step:** STEP-17. **Commit:** `786ac4b` (2027-01-01, "correct the M6-rise attribution").
- **Symptom:** the re-run's M6 rise was first blamed on temperature variance, but rule (c) was **active** that run and not the first.
- **Fix (`786ac4b`):** state the two causes are **not distinguishable** from the stored rows (they predate `final_answer`); no causal claim. Future rows record `final_answer` + per-assertion results.
- **Lesson:** "If the stored data can't separate two explanations, say so — don't pick the flattering one."
- **Severity:** data-integrity.

### E13 — `rate_limited` exclusion dropped chaos-429 treatment rows
- **Phase/step:** STEP-21. **Commits:** `bfebe9c` (fix), `2e210d9` (re-run, 2027-01-01).
- **Symptom:** the real-upstream `rate_limited` exclusion also dropped **injected-chaos** 429s, where the 429 **is** the treatment — `without_router` fell to N=4.
- **Fix (`bfebe9c`):** exclude only genuine real-upstream limits (`not (upstream==mock or chaos_injected)`); re-ran chaos-429-storm clean, published → `without_router` back to **N=6**. Test: `test_analyze_split_keeps_injected_chaos_429_but_drops_real_rate_limit`.
- **Lesson:** "An exclusion rule must know the difference between a confound and the treatment."
- **Severity:** data-integrity.

### E14 — "Hallucinated Slack post" overstated
- **Phase/step:** STEP-17 → STEP-21. **Commits:** `1d21fdb` (reword), `78924ed` (record tool-call args, 2027-01-01).
- **Symptom:** the D20 finding said the model faked a Slack post; in fact the **post happened** (wrong channel/content) — the unsupported claim was the **manifest read** (no `filesystem__read_file` call).
- **Fix (`1d21fdb`):** reword to "claimed a manifest check it never performed"; (`78924ed`) record per-call **tool-call arguments** per turn so the posted message is auditable next run.
- **Evidence:** [RESULTS-ANALYSIS](RESULTS-ANALYSIS.md) §1 "The model claimed a step it never performed".
- **Lesson:** "State exactly which assertion failed; 'hallucination' is too blunt when a side-effect really occurred."
- **Severity:** data-integrity.

### E15 — Per-turn latency explained wrongly as output length
- **Phase/step:** STEP-21. **Commits:** `b7cda0b` (instrumentation), `a9e0a6c` (hedged note, 2027-01-01).
- **Symptom:** a ~500 ms per-turn p50 gap was first pinned on output length (17 extra tokens/turn — which cannot explain it).
- **Fix:** state it is **not** explained by gateway overhead or prompt size, is partly the turn mix, and the remainder is **unexplained at row granularity**; add per-turn output/deref/upstream-call instrumentation + tracing for the next run.
- **Lesson:** "If the data doesn't support the explanation, hedge and instrument — don't ship the guess."
- **Severity:** data-integrity.

### E16 — chars/4 estimator over-counted Gemini tokens by ~28%
- **Phase/step:** STEP-21 (Phase 2e). **Commit:** `9f81d76` (2027-01-01). Evidence: [docs/18](18-MEASUREMENTS-LOG.md) cache-probe section.
- **Symptom:** a ~160,000-char prompt estimated at ~40,000 tokens (chars/4) actually tokenized to **31,178** on Gemini — a ~28% over-count.
- **Fix:** documented; chars/4 is stated as a **pacing/feasibility margin, not a token count**.
- **Lesson:** "A char-based estimate is a safety margin, never a billed figure — and it runs high."
- **Severity:** data-integrity.

## F · Provider protocol

### F1 — Gemini follow-up turns failed (the thought-signature saga)
- **Phase/step:** STEP-17. **Commits:** `2c53068` (4xx surfaced) → `d5cf2cf` (gateway passthrough) → `176e97d`/`786ac4b` (agent echo). Repro: `evals/scripts/gemini_multiturn_repro.py`.
- **Symptom:** every Gemini follow-up turn (turn 2, after a tool result) failed.
- **Debugging chain (each step a commit):**
  1. First run (`195df47`): opaque `503 gemini:rejected` on 11 rows.
  2. `2c53068`: surface the real 4xx → the actual error appears: **`400 "Function call is missing a thought_signature in functionCall parts"`**.
  3. Repro script isolates it to `tool_calls[].extra_content` carrying the signature.
  4. `d5cf2cf`: gateway carries the `thought_signature` through tool calls (golden + mock tests). Re-run still 0 completion — the agent dropped it.
  5. `176e97d`/`786ac4b`: the **reference agent** now echoes `extra_content` on the follow-up request.
- **Result (before → after, result files):**
  - `2026-12-31_select-full-vs-rag_195df47.jsonl` — 503-masked, 0 completion.
  - `2027-01-01_select-full-vs-rag_d5cf2cf.jsonl` — real 400 on all 12 rows, 0 completion.
  - `2027-01-01_select-full-vs-rag_786ac4b.jsonl` — **zero 400s; Gemini completes tasks** (full_catalog 1/6, per_task 3/6).
- **Prevention:** golden + mock tests on the signature passthrough; a both-wire capture test.
- **Lesson:** "A vendor's stateful quirk (an opaque signature that must round-trip) needs to survive every hop — gateway **and** client — or multi-turn silently dies."
- **Severity:** correctness.

## G · Docs & process

### G1 — Uncommitted rename made the tree dirty and blocked the run gate
- **Phase/step:** STEP-17 era. `source: build session (not in git history)`.
- **Symptom:** an uncommitted author/reviewer rename left the tree dirty, which the dirty-tree guard (B6) blocks before a real `--go` run.
- **Fix:** commit the rename separately, then run.
- **Prevention:** the dirty-tree guard is doing its job; keep unrelated edits out of a run.
- **Lesson:** "The integrity guard will stop you for the right reason — commit housekeeping first."
- **Severity:** dev-experience.

### G2 — README Quickstart was wrong
- **Phase/step:** STEP-21. **Commit:** `8bc919b` (2027-01-01, "fix Quickstart").
- **Symptom:** the Quickstart told readers to start the gateway and mock by hand, which **collides with the bench harness** (it starts its own per condition → 401); it also listed retrieval on port 8000, not **8090**.
- **Fix (`8bc919b`):** separate the "run the gateway manually" path from "run the benchmark"; for `make bench` only infra (`make up`) + retrieval (`make run-ret`, :8090) are manual; each command verified against the Makefile.
- **Lesson:** "A Quickstart that contradicts the harness trains readers to hit 401 — verify every command against the build files."
- **Severity:** dev-experience.

## Findings (discovery, not a bug)

These were learned, not broken — a property of a provider or the system that changed what
we measure or claim.

### Gemini implicit prompt caching
- **Phase/step:** STEP-21 (Phase 2e). **Commit:** `61523f7` (2027-01-01). Evidence: [docs/18](18-MEASUREMENTS-LOG.md) cache-probe.
- **Finding:** a repeated ~31k-token prompt reported `usage.prompt_tokens_details.cached_tokens = 29132` of 31178 on the second identical call (none on the first) — **implicit** caching over Gemini's OpenAI-compat endpoint, nothing configured.
- **Action (`61523f7`):** map `prompt_tokens_details.cached_tokens` → `cached_input_tokens` end to end (V7 usage object); test `TestDecodeStreamCachedTokens`. See also [F1] for the related Gemini protocol quirk.
- **Still pending:** the probe was non-streaming/direct; a gateway (streaming) run must confirm the streaming usage chunk carries the field before any cached bench number is cited.
- **Lesson:** "Measure what the provider actually reports before claiming a cache benefit — and confirm it on the path you really use."

## Guardrails that caught problems (working as designed)

Not incidents — the checks that are *supposed* to stop a bad run, and did.

- **Dirty-tree guard blocks `--go` on uncommitted code.** The eval refuses a real run on a dirty tree unless `--allow-dirty` (which stamps rows/filename `dirty`). It blocked a run over an uncommitted rename ([G1]) and underpins every published `git_sha` ([B6]). Commit `6d5b801`/`d10d584`.
- **Budget guard aborts an over-budget plan.** The request-budget dry-run flagged **planned 74 > the default cap 60** (`FLUX_BENCH_MAX_REAL_REQUESTS=60`) for `select-full-vs-rag`, forcing an explicit decision before spending free-tier requests (`progress/STEP-16.md`, `progress/STEP-17.md`; `evals/fluxbench/budget.py`).
- **Push deny rule keeps pushing human.** Auto-mode denies `git push`; commits stay local until the user pushes and confirms CI. By design (settings; CLAUDE.md). `source: build session (not in git history)`. *(Was G3.)* Lesson: "Keep the irreversible, outward-facing step human."
- **`check_numbers.py` in CI ties the README to the measurements log.** Every number in the README results block must appear in [docs/18](18-MEASUREMENTS-LOG.md) or the lint fails (`make lint`, commit `01cc585`). It is why B9-style drift can't reach `main` unnoticed.
- **`ollama_log.py` pairing assertions.** The M7 parser pairs the Ollama server log to the rows **in order** and asserts a cold request reused ≤32 prefix tokens and a warm request reused the whole prefix — it **fails loudly** otherwise, so a mislabeled cold/warm pair ([E1], [E4], [E5]) can't silently produce a number.

---

## Summary

| ID | Symptom (one line) | Category | Severity | Fixed in |
|---|---|---|---|---|
| A1 | PowerShell ran WSL bash not Git Bash | env | dev-experience | build session |
| A2 | Windows Store python stub seen as Python | env | dev-experience | `31cdc2e` |
| A3 | make/jq missing on native Windows | env | dev-experience | build session |
| A4 | CMD treated `#` as an argument | env | dev-experience | build session |
| A5 | API keys in pasted terminal output | security | security | keys rotated (build session) |
| A6 | go.mod forced 1.23→1.26 by OTel deps | env | dev-experience | `974b044` (D26) |
| A7 | git pager + bracketed-paste broke commands | env | dev-experience | build session |
| A8 | Ruff EXE001 over a shebang on Linux CI | env | dev-experience | `01cc585` (after `9f78ed9`) |
| A9 | `-race` can't run locally (no cgo) | env | dev-experience | CI runs race (build session) |
| A10 | test counts looked inconsistent | env | dev-experience | build session |
| A11 | cp1252 console crashed on `→`/`Δ` | env | dev-experience | `c69b95a` |
| B1 | tool IDs used `/` | data | data-integrity | `4f340fa` |
| B2 | tool descriptions paraphrased | data | data-integrity | `4f340fa`/`fa6de1b` |
| B3 | query-generator model retired | data | data-integrity | `ca37c93`/`4f340fa` |
| B4 | GitHub twin tools ambiguous | data | data-integrity | `695c105` |
| B5 | FTS baseline was AND-only (straw man) | data | data-integrity | `d10d584` |
| B6 | results pinned to uncommitted code | data | data-integrity | `6d5b801`/`d10d584` |
| B7 | "bm25 deterministic" wording wrong | data | data-integrity | `41aeb51`/`f3da6b6` |
| B8 | footnote hardcoded + false "ANN" claim | data | data-integrity | `d10d584` |
| B9 | README tables cited dirty scratch files | data | data-integrity | `72a7b97` |
| B10 | full_catalog baseline sent ~10 tools not catalog | data | data-integrity | `c937227` |
| C1 | offload 503 when Redis down | gateway | correctness | `708dbd2` |
| C2 | non-stream tool calls dropped | gateway | correctness | `84649d4` |
| C3 | public bind default + role-mask sign | gateway | security | `4416a83` |
| C4 | OTLP hit ::1 while Jaeger bound IPv4 | gateway | correctness | `fc40af2` |
| C5 | upstream 4xx masked as 503 | gateway | correctness | `2c53068` |
| C6 | all-429 masked as 503 | gateway | correctness | `d2ff746` |
| C7 | crash on 200 with empty body | gateway | correctness | `126f4c4` |
| D1 | Ollama ctx 131072 → 18 GB RAM | resource | dev-experience | `fc40af2` + build session |
| D2 | Ollama context-shift silent truncation | resource | data-integrity | `a566c9a`/`576a70a` |
| D3 | stale retrieval process held :8090 | resource | dev-experience | build session (`68f6705` proof) |
| E1 | failover hit Ollama's warm cache | method | data-integrity | `fc40af2` (D27) |
| E2 | pacer sized from client body | method | data-integrity | `917b3df`/`a566c9a` |
| E3 | cold M7 would include model load | method | data-integrity | `a566c9a`/`576a70a` |
| E4 | warm-up shared task 0's prefix | method | data-integrity | `ae6e925` |
| E5 | nonce vs compiler volatile tail | method | data-integrity | `576a70a` |
| E6 | max_tokens not sent | method | data-integrity | `a566c9a`/`576a70a` |
| E7 | cold/warm Δ confounded by output len | method | data-integrity | docs/18 M7 (D27) |
| E8 | Ollama log retyped, lost ~62 lines | method | data-integrity | `e1a4114` |
| E9 | dry-run over-counted Groq for failover | method | dev-experience | `f242d1e` |
| E10 | cap-truncation detector gap | method | data-integrity | `003eaf0` |
| E11 | strict answer_contains failed correct | method | data-integrity | `003eaf0` |
| E12 | M6 rise misattributed to temp variance | method | data-integrity | `786ac4b` |
| E13 | rate_limited dropped chaos-429 treatment | method | data-integrity | `bfebe9c`/`2e210d9` |
| E14 | "hallucinated Slack post" overstated | method | data-integrity | `1d21fdb`/`78924ed` |
| E15 | per-turn latency blamed on output len | method | data-integrity | `b7cda0b`/`a9e0a6c` |
| E16 | chars/4 over-counted tokens ~28% | method | data-integrity | `9f81d76` |
| F1 | Gemini follow-up died (thought_signature) | protocol | correctness | `2c53068`→`d5cf2cf`→`176e97d`/`786ac4b` |
| G1 | uncommitted rename blocked the run gate | process | dev-experience | build session |
| G2 | README Quickstart wrong (401 / port 8000) | process | dev-experience | `8bc919b` |

*(Gemini implicit caching — a finding, not a bug — and the push-deny rule — a guardrail — are in the Findings and Guardrails sections above, not counted among the 50 incidents.)*

**Reading of the log.** The largest category is **benchmark methodology (E)** — almost every entry is a way a number could have been quietly wrong (a warm cache, a silent truncation, a straw-man baseline, a retyped log), caught before it reached a headline. That is the intended story: the measurement discipline ([D8](06-DECISIONS.md), [D20](06-DECISIONS.md), [D27](06-DECISIONS.md), the dirty-tree guard, `check_numbers.py`) did its job. The correctness (C/F) incidents share one lesson — **never collapse a specific signal** (a 4xx, a 429, a provider's stateful quirk) into a generic one, or you erase the diagnosis.
