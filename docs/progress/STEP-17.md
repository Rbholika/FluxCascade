# STEP 17: first measured results (HUMAN CHECKPOINT)

> The methodology bugs found and fixed across this step (warm-cache control, RPM→TPM
> pacing, per-turn feasibility, rate_limited category, the dropped M2 ratio, cap-truncation,
> the Gemini thought-signature saga, the DEVNULL gateway logs) are logged with SHAs in
> [`../INCIDENTS.md`](../INCIDENTS.md) §E and §F.

## Built
- **`evals/analyze.py`** — summarizes the published result files into Tables A–E
  (Markdown), every cell with its N, a 95% Wilson interval for rates, a mock/real
  label and excluded counts; a published file wins over any scratch re-run. It
  measures nothing and invents nothing (D8).
- **Real-provider execution path** (`runner.py`) behind the human "run" gate:
  dry-run always printed, runs only with `--go`, budget guard first. RPM+TPM-paced
  client, per-turn/per-task feasibility, rate-limited / truncated / ctx-risk turns
  recorded and excluded (not failures). M7 real cold/warm with a unique per-run
  nonce, a shared-prefix baseline, and an unrelated warm-up that loads the model.
- **`evals/fluxbench/ollama_log.py`** — parses the Ollama (llama.cpp) server log
  into per-request timings (`task.n_tokens`, cached prefix, prompt-eval ms, eval
  ms) and pairs them, in order, with the M7 rows (after the warm-up). It asserts a
  cold request reused ≤32 prefix tokens and a warm request reused the whole prefix,
  and **fails loudly** if the pairing doesn't line up — so a mismatched log can
  never be reported as valid M7 data. Unit-tested on a snippet.

## Results (all synthetic, N=6; see docs/18 + docs/RESULTS-ANALYSIS.md)
Two scorings throughout: **pre-registered** (declared before the run) and **revised
after run** (labeled, with the reason) — see §Scoring below.
- **M2 selection (real Gemini):** per_task RAG F1 **0.467** (pre-registered, N=6) /
  **0.560** (revised, N=5) vs full_catalog **0.167**. **No ratio claimed** — the 95%
  Wilson intervals overlap (full_catalog [0.03, 0.56] vs per_task revised
  [0.12, 0.77]) at N=6, so this is directional only. Prompt tokens **~21×** fewer
  (mean full 32,177 / mean per_task 1,534 over the revised N=5; 25× if the 0-token
  row is kept).
- **M6 completion (real Groq 20B):** **0.17** [0.03, 0.56] (pre-registered, N=6) /
  **0.20** [0.04, 0.62] (revised, N=5 — excludes one cap-truncated row). Selection
  often right (3/6 F1=1.0), but the free 20B model rarely finishes the task.
- **M7 failover tax (real Groq→Ollama):** cold−warm **prompt-eval** cache component
  **1157.3 ms**; whole-request latency Δ 3561.8 (cold) / 2109.5 (warm) ms, labelled
  as confounded; warm-up request total 7016.9 ms (includes ~4.5 s model load)
  excluded. Cold/warm never blended (D27).

## Teach-back (3 choices, ≤3 lines each)
1. **Separate the cache component from the speed component.** The honest M7 number
   is cold−warm *prompt-eval* ms (the KV-prefix rebuild), not total latency, which
   at temp 0.8 is dominated by how many tokens the model happened to generate.
2. **Pair the log to the rows and assert the signal.** The parser doesn't trust
   order alone: it checks each cold row reused ≤32 tokens and each warm row reused
   the whole prefix, and refuses to pair otherwise — the data validates itself.
3. **Count real misses, don't launder them — but don't blame the model for our
   bugs either.** Pre-registered scoring keeps every row; revised-after-run excludes
   only two kinds that were never the model's answer — a transport cut (empty body)
   and a single-turn output that hit our own `max_tokens` cap — each labeled with a
   count. Genuine misses (distractor tools, no tool call) stay counted in both.

## Defend-it
- *Why is M6 so low if the gateway works?* Selection (3/6 F1=1.0) shows the gateway
  picked the right tools; completion is the model's job, and a free 20B model is a
  weak agent. The gateway removes bloat and confusion; it can't add capability.
- *Why trust the M7 cache number at N=6?* The mechanism is deterministic and the log
  shows it directly (cold reuses ≤28 tokens, warm reuses all ~1200–2000); the N=6 is
  the spread across tasks, not evidence of the effect's existence.

## Scoring: pre-registered vs revised after run
All scoring changes below are **post-hoc**. The pre-registered numbers (the scoring
declared before the run) stay in every table; the revised numbers are **added** and
labeled with their reason. `analyze.py` computes both from the files (D8); no LLM
judge is used for any primary metric (D20).

**Revision rules (in `analyze._revised`):**
- **(a) empty/malformed body = excluded pipeline error (counted).** A row with an
  error and `in=0, out=0` got no usable model turn — a transport cut, not a model
  answer. One row: select `per_task post_deploy_note`. M2 per_task → N=5, F1 0.560.
- **(b) single-turn output ≥ provider `max_tokens` = cap-truncated (excluded,
  counted).** The loop flags `truncated_output` only on `finish_reason=length`;
  gpt-oss can exhaust the cap and return another reason, so that detector misses it.
  Read only on single-turn rows, because `output_tokens` is a row-level SUM across
  turns (a 7-turn total legitimately exceeds the per-turn cap). One row: real-free-
  tier `find_pr_for_file` (1 turn, 1024 = Groq cap). M6 → N=5, 0.20 [0.04, 0.62].
- **(c) `answer_contains` formatting-variant equivalence** (config/equivalences.yaml
  `answer_variants`, consumed by `loop._check`). A gold answer string also matches a
  listed formatting variant — same literal fact, different surface form. Every group
  added:
  - `p95` ↔ `95th percentile` (offload_logs latency metric)
  - `INC-42` ↔ `INC 42` ↔ `INC42` (summarize_incident id)
  Formatting only, never a paraphrase or judge (D20). This changes **no** published
  number — the stored rows keep no answer text to re-score — and takes effect on the
  next real run.

**M6 per-task breakdown (real-free-tier, Groq `openai/gpt-oss-20b`; no row errored):**

| task | turns | out tok | tools called | outcome | attribution |
|---|---|---|---|---|---|
| check_commit | 2 | 245 | `git__git_log` | **pass** | — |
| find_pr_for_file | 1 | 1024 | none | fail | **cap/harness** (hit 1024 cap, no `length` flag) — excluded in revised (b) |
| offload_logs | 7 | 2062 | grafana query tools (F1=1.0) | fail | strict `answer_contains "p95"` — equiv (c) added; else correct |
| summarize_incident | 2 | 304 | `grafana__list_incidents` (F1=1.0) | fail | strict `answer_contains "INC-42"` — equiv (c) added; else correct |
| post_deploy_note | 1 | 635 | none | fail | model miss (text-only, no tool call) — kept |
| triage_5xx | 6 | 1528 | distractor tools (`metricly__…`, `datastore__…`) | fail | model selection miss (picked distractors) — kept |

None of the six were **mock-arg strictness**: every tool the model actually called
executed against the mock registry without rejection. The only harness-side factors
were (b) the cap-detector gap and (c) strict literal `answer_contains`; both are now
addressed without touching the pre-registered numbers.

## Gemini follow-up-turn 503 (investigation, commit 3)
All 12 select rows errored: 11 returned `503 "all providers failed: gemini:rejected"`
on the follow-up turn (after the tool result was sent back), 1 was the empty body in
(a). The F1 values are valid **turn-1 selection snapshots** (captured before the
503); no task completed on Gemini. It hits both conditions equally, so the selection
comparison is unbiased, but the Gemini multi-turn/tool-result path was broken.

**a) Was the upstream body captured?** No. The gateway never logs request/upstream
bodies (gateway-go CLAUDE.md), and the bench sent gateway stdout to `DEVNULL`, so
the run kept no upstream error body. Fixed going forward: `GatewayStack` now writes
the gateway's JSON logs per condition to `evals/results/logs/` (gitignored), so a
future failure is debuggable. To see the raw upstream response now, run the repro
script `evals/scripts/gemini_multiturn_repro.py` yourself (it reads `GEMINI_API_KEY`
from your env; Claude never reads `.env`) — it sends a tool-call turn then a
tool-result turn straight to Gemini's OpenAI-compat endpoint and prints both raw
responses.

**b) Hypothesis — thought signatures (verified against the docs, not implemented).**
`gemini-3.5-flash-lite` is a Gemini 3 model, and per
[ai.google.dev/gemini-api/docs/thought-signatures](https://ai.google.dev/gemini-api/docs/thought-signatures)
Gemini 3/4 **require** the `thoughtSignature` from the first `functionCall` to be
echoed back on a follow-up turn: *"you must pass back thought signatures during
function calling, otherwise you will get a validation error (4xx status code)"* and
*"if you omit a thought_signature for the first functionCall part in any step of the
current turn, the request will fail with a 400 error."* Our gateway drops it on the
assistant tool-call message, which matches the observed failure. The OpenAI-compat
page ([ai.google.dev/gemini-api/docs/openai](https://ai.google.dev/gemini-api/docs/openai))
says Gemini 3 *"supports OpenAI compatibility for thought signatures in chat
completion APIs"* but **does not name the OpenAI-format field**. Rather than guess
(CLAUDE.md rule 2), the repro script was run against Gemini and **revealed the exact
field**: the signature rides on each `tool_calls[i].extra_content` as
`{"google":{"thought_signature":"…"}}`, and echoing the assistant tool-call message
verbatim on turn 2 makes the follow-up **succeed (HTTP 200)**.

**Passthrough (implemented).** `canonical.ToolCall` gained an opaque
`Extra json.RawMessage`; the OpenAI transpiler carries `extra_content` verbatim in
both directions — decode response (streamed `tool_calls[].extra_content` →
`ToolCall.Extra`) and encode request (assistant `ToolCall.Extra` →
`tool_calls[].extra_content`) — so a signature survives a deref/search round-trip
and is echoed on the next upstream call. The gateway never parses it (provider-
scoped, opaque). Tests: a golden (`TestThoughtSignaturePassthrough`: signature
survives decode→encode→decode) and the repro as a mock test
(`TestThoughtSignatureEchoedOnFollowup`: mock upstream returns a signature on turn 1,
turn 2's request echoes it to the upstream). **Remaining for the end-to-end re-run:**
the reference agent (`evals/agent`) rebuilds the assistant message from its parsed
`ChatResult` and currently drops `extra_content`; it must preserve and re-send it
for a real Gemini multi-turn run to benefit (follow-up, not in this commit).

**c) 4xx must reach the client as 4xx (fixed).** The root cause of the *`503`* label
was the gateway, not the model: `openaicompat` discarded the upstream body and the
handler collapsed every pre-first-byte failure to `503 all_providers_failed`, even a
4xx. The router already treats a 4xx as not-a-breaker-failure (STEP-13); now the
provider returns a typed `provider.RejectedError{Status, Message}` carrying the
upstream status + reason, and the handlers (`/v1/chat/completions` and `/v1/messages`)
return that real 4xx with the upstream message (`flux_code: upstream_rejected`),
never a blanket 503. So once quotas reset, a re-run will show Gemini's actual 400
text (e.g. the missing-`thought_signature` message) in the result rows instead of
`gemini:rejected`.

## Re-run (d5cf2cf, 2027-01-01) — what it confirmed
`select-full-vs-rag` + `real-free-tier` were re-run after the 4xx fix and the gateway
thought-signature passthrough landed (`real-failover-tax` not re-run; M7 stays at the
first run `195df47`). Published as the latest file per scenario, so `analyze.py` shows
the re-run; the first-run files stay as the first run.

- **4xx fix confirmed in production.** All 12 `select` follow-up turns now return the
  **real Gemini `400`**: *"Function call is missing a thought_signature in functionCall
  parts … Please refer to https://aistudio.google.com/docs/thought-signatures"* —
  not `503 gemini:rejected`. The per-condition gateway log (now kept under
  `evals/results/logs/`, gitignored) recorded `route failed … rejected_status:400`
  (status only, no body). This is the cause, proven end to end.
- **Still 0 completion on Gemini — agent gap, not the gateway.** The gateway carries
  `extra_content` correctly (golden + mock tests), but the reference agent rebuilds
  the assistant message from its parsed `ChatResult` and drops `extra_content`, so the
  signature never reaches the follow-up request. **Next step: carry `extra_content`
  through `evals/agent` (client + loop), then re-run** for a true Gemini multi-turn.
- **Numbers.** M2 central values unchanged (full_catalog F1 0.167 / 1-of-6; per_task
  0.467 / 2-of-6); token reduction ~21× (32,177 / 1,523). No pre-registered/revised
  split this run — no empty-body row and no cap hit (`find_pr_for_file` out=960 < 1024).
  M6 rose to **2/6** [0.10, 0.70] (`check_commit` + `offload_logs`) from 1/6. The extra
  pass is `offload_logs`, whose strict `answer_contains "p95"` missed in the first run,
  so the rise is attributable to the `answer_variants` match (rule (c), p95 ↔ "95th
  percentile") being active this run but not in the 195df47 first run, and/or to
  sampling variance at N=6 — **not distinguishable** from the stored rows (they predate
  the `final_answer` field). No causal claim.

## Agent-side thought-signature fix (2027-01-01, follow-on)
The gateway carried `extra_content` (prior commit) but the reference agent dropped
it when rebuilding the assistant message — so the signature never reached the
follow-up request and Gemini completion stayed 0. Fixed on the agent side:

- **Preserve + re-emit.** `agent/client.py` `ToolCall` now keeps `extra_content` from
  the gateway response; `agent/loop.py` re-emits it verbatim on the replayed
  assistant `tool_call` (helper `_tool_call_wire`, omitting the key when the provider
  sent none). Opaque — never parsed. Only the tool_call-level field (what Gemini
  requires); message-level `extra_content` seen on text replies is not added unless a
  test shows it is needed.
- **Whole-chain proof (mock, $0, no real quota).** The mock upstream gained a
  Gemini-3-like mode `FLUX_MOCK_REQUIRE_SIGNATURE=1`: it attaches an opaque
  `extra_content` to every tool call and **400s a follow-up whose assistant tool_call
  drops it** (`mock.MockThoughtSignature`, message copied from Gemini's real 400). Tests:
  `httpapi/signature_e2e_test.go` drives the real gateway (non-streamed, deref loop) →
  live `openaicompat` provider → live mock through both turns; turn 2 **succeeds** when
  the signature is echoed and surfaces the upstream **400** (not 503) when it is
  dropped. `mock/signature_test.go` pins the mock mode in isolation;
  `tests/test_agent.py` proves the agent echoes it (and omits it when absent).
  The `agent→gateway→mock` e2e with the live Python agent still needs the full stack
  (redis+retrieval for `/readyz`) so it stays skip-gated like the existing one.
- **Auditability.** Every result row now carries `final_answer` and
  `assertion_results` (per-assertion `{assertion, passed}`), synthetic data only — so a
  future run's pass/fail is re-scorable and a variance-vs-equivalence flip (see M6
  above) becomes distinguishable.

## Third run (786ac4b, 2027-01-01) — signature chain end to end
`select-full-vs-rag` re-run after the agent-side `extra_content` fix. Retrieval was an
already-running process; `git diff 68f6705 786ac4b -- retrieval-py/ sql/` is empty, so
retrieval-py is unchanged. From the file (`…_select-full-vs-rag_786ac4b.jsonl`):

- **The chain works end to end.** Zero `thought_signature` 400s; every follow-up turn
  succeeded and **Gemini completed tasks for the first time** (full_catalog 1/6,
  per_task 3/6). The only `errors` value in 12 rows is one `503 … gemini:429`.
- **First full-run M2.** F1 is now over the whole trajectory, not a turn-1 snapshot
  (runs 1–2 died at turn 2) — the three runs are **not** one trend. full_catalog mean
  F1 0.211 / exact 1/6 [0.03, 0.56]; per_task 0.633 / exact 3/6 [0.19, 0.81]. No ratio
  (CIs overlap). M6 (completion) on Gemini: 1/6 and 3/6, same task sets by coincidence.
- **Token reduction, both bases:** 17.7× per task (147,280 / 8,336), 14.3× per turn
  (33,988 / 2,382).
- **The 429 row, reported two ways (A).** `full_catalog/post_deploy_note` hit a 429
  with no backup. Pre-registered: counted as a failure (the client saw a 503, so
  `rate_limited=False`). Revised: excluded as `rate_limited`, reason "429 surfaced as
  503 because the select scenario has no backup" → full_catalog 1/5 [0.04, 0.62].
  **Fix committed:** the gateway now returns 429 + Retry-After (not 503) when every
  attempt was a 429, so the client flags `rate_limited` and a future run self-excludes.
- **Pacing check.** Gateway log records exactly one 429 (no Retry-After / pacer figure
  — the pacer is client-side). The static pacer estimate ignores history; it
  under-estimates per_task multi-turn (offload_logs 7,299 vs 1,416 est) but per_task is
  tiny vs TPM, and it is **not** low for full_catalog (est 43,179 ≥ actual 33,988) — so
  the 429 is burstiness/RPM, not a prompt under-estimate. Follow-up: history-aware est.
- **The model claimed a step it never performed (D20).** `per_task/post_deploy_note`'s
  answer says it *"checked the deploy manifest"*, but it never called
  `filesystem__read_file` (no filesystem call at all) — `tool_called` failed on that.
  It *did* call `slack__slack_post_message`, so a post happened, but `message_posted`
  failed (wrong channel/content vs expected `#deploys`/"canary"); the posted args are
  not recorded in the row. `answer_contains "posted"` passed on the text. World-state
  scoring caught the unperformed manifest check; answer-text grading would not (D20).

## Re-run plan (dry-run only)
The scoring rules (a/b/c) and the 4xx-surfacing fix are already in the code, so a
re-run needs no further changes — revised scoring and the real Gemini 400 will show
up automatically. Dry-run at this sha (`python -m fluxbench.cli run <scn>`, no
`--go`):

- **select-full-vs-rag** (gemini `gemini-3.5-flash-lite`): planned **74 requests**,
  ~1.06M est tokens, 14.8% of RPD (500), RPM 15 / TPM 250000 → ~5.6 req/min,
  wall ~9.0 min. Both conditions feasible (worst turn full_catalog 44,418 tok,
  per_task 2,655 tok). **Caveat: 74 > the default `FLUX_BENCH_MAX_REAL_REQUESTS=60`
  cap, so the budget guard will abort** — export a higher cap (e.g. 80) before the
  run, after confirming the RPD headroom above.
- **real-free-tier** (groq `openai/gpt-oss-20b`, ollama backup): planned **37
  requests**, 70,605 est tokens, 37.0% of RPD (100) and 35.3% of TPD (200000),
  RPM 10 / TPM 8000 → ~3.0 req/min, wall ~12.3 min. Under the 60 cap.

After quotas reset, run each with `--go`; the new rows will carry the revised
scoring and (for select) Gemini's real upstream status/message instead of
`gemini:rejected`.

## Limitations
- **N = 6 tasks.** Every rate has a wide 95% Wilson interval; treat all of these as
  directional, not significant. Intervals for full_catalog vs per_task F1 overlap.
- **Ollama sampling temp 0.8 (not controlled).** Output length varies per call, so
  total-latency deltas (and M6 generations) carry that noise; we isolate the cache
  effect via prompt-eval ms, but a controlled temp 0 run would tighten M7 total Δ.
- **max_tokens caps.** Groq 1024 / Ollama 512 — one M6 task (`find_pr_for_file`) hit
  the 1024 cap on a single turn. Recorded and kept in the pre-registered number;
  excluded in the revised number as `cap_truncated` (rule b), since a cap hit is our
  limit, not a model-competence miss. A controlled re-run would raise the cap first.
- **Dry-run plan formula (now fixed).** The earlier plan counted every failover_tax
  turn against Groq's RPD/TPD/RPM. In reality the chaos 429 is injected at the
  gateway *before* the upstream call, so the forced-failover turns (and the warm-up)
  never reach Groq — only the per-task baseline does. `budget._plan_failover_tax`
  now counts baselines only (6 Groq requests, ~7% TPD) and reports the 13 backup
  turns separately as unlimited. This changed the dry-run, not any measured row.

## Provenance / checks
- **Ollama log** (`2026-12-31_real-failover-tax_195df47.ollama.log`) is the user's
  original capture; an earlier model-retyped copy was replaced because it was
  incomplete (the retype dropped ~62 lines). Names redacted (USER / user@host via
  sed); no timing or token line touched. Re-pairing the original changed no number:
  M7 cache component 1157.3 ms, cold 3561.8 / warm 2109.5 ms, warm-up 7016.9 ms all
  unchanged. The log's own line `llama-server started in 4.53 seconds` is the model
  load inside that warm-up total.
- retrieval-py serving the runs = `195df47` (unchanged since `68f6705`;
  `git diff <session-start sha> 195df47 -- retrieval-py/` empty).
- Three result files moved to `evals/results/published/`; `analyze.py` green;
  `make test` green. Not pushed (Ritwik pushes).
