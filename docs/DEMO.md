# FluxCascade — Demo Scripts

Two self-contained demos. **Both run mock-only, offline, $0 — no API keys.** Everything
here uses the default mock upstreams and synthetic tasks. Commands assume the repo root in
**Git Bash** (Windows) or bash (Linux), Go 1.26+, Python 3.12, Docker (Postgres + Redis
only), GNU Make.

All commands below were **executed in order and their output captured** (2027-01-02, this
machine). The "Output" blocks are the real, trimmed output; wall times are measured command
runtime (the "5-/15-minute" names are presentation length, not runtime).

> **On the numbers you'll see:** `analyze.py` reads `evals/results/published/` in preference
> to your fresh scratch run (D8 provenance — `published/` wins), so the printed tables are
> the stable **published** figures. Your fresh `make bench` proves the pipeline runs
> end-to-end; the published files are what the tables cite.

## Pre-flight checklist
- [ ] **Docker running**, and FluxCascade's ports free: `127.0.0.1:5432` (Postgres),
  `6379` (Redis), later `16686`/`4318` (Jaeger). `docker ps` should not already bind them.
- [ ] **Not** running `make run-gw` / `make run-mock` by hand — the bench starts its own
  gateway + mock upstreams per condition and owns ports `8080`/`9000`.
- [ ] Retrieval service will listen on `127.0.0.1:8090` — leave that port free.
- [ ] **Env needed = none.** No API keys, no `.env`. Everything here is mock/offline, $0.
- [ ] `go version` ≥ 1.26 and `.venv` present (`make venv` if not).

One-time setup (both demos):

```bash
make venv                 # shared .venv (retrieval-py + evals); ~1-2 min first time (skip if .venv exists)
make up                   # Postgres + Redis in Docker (profile core), waits healthy
make migrate              # apply sql/ migrations (idempotent)
make seed                 # load tool catalog + embeddings (fastembed ONNX, CPU)
make run-ret              # retrieval-py on :8090 — LEAVE RUNNING in its own terminal
```

Captured setup output (the load-bearing lines):

```
# make seed
seeded 36 servers, 258 tools (real=129 synthetic=129 core=5)
embedded 258 search_texts in 3.50s
# make run-ret (leave running)
retrieval: model BAAI/bge-small-en-v1.5 loaded, RSS=228.6 MiB
INFO:     Uvicorn running on http://127.0.0.1:8090 (Press CTRL+C to quit)
```

> The bench needs only `make up` + `make run-ret`. `make migrate` is idempotent (re-running
> prints `skip … already applied` / `nothing to apply`).
>
> **Python commands below use `.venv/Scripts/python`** (Windows venv, matches the Makefile).
> On Linux/macOS use `.venv/bin/python`, or your activated venv's `python`.

---

## 5-minute demo — "the claim, measured"

Goal: show tool-RAG working and the deterministic benchmark producing auditable numbers.
**Measured command runtime: ~25 s** (21 s bench + instant analyze/check).

1. **Frame it (say this).** "FluxCascade selects the right tools per task instead of
   sending the whole catalog, offloads big tool outputs, and fails over before the first
   byte. Every number it prints traces to a committed result file — let me show you."

2. **Run the mock benchmark ($0).**
   ```bash
   make bench SCENARIO=strategy-sweep      # full_catalog / per_turn / per_task / core_plus_search
   ```
   *Say:* "Same tasks, four selection strategies, on a mock upstream so it's free and
   deterministic — it writes one result file; the token story shows up when we regenerate
   the tables next." **Output (~21 s):**
   ```
   wrote 24 rows -> …/evals/results/2027-01-02_strategy-sweep_82ffcf2.jsonl
   ```

3. **Regenerate the tables from the files (not hand-typed).**
   ```bash
   .venv/Scripts/python evals/analyze.py --markdown | head -40
   ```
   *Say:* "These tables are regenerated from the published result files — I never type a
   number into the README by hand. Watch the input-token column: full_catalog dwarfs
   per_task." **Output (trimmed):**
   ```
   ### Table A — Retrieval & selection (synthetic benchmark; N per row)
   | mode / condition | recall@5 | MRR | F1 strict | F1 equiv | exact-match [95% Wilson] | N | excl | upstream |
   | hybrid                          | 0.683 | 0.538 | –     | –     | –                 | 150 | – | local  |
   | strategy-sweep:full_catalog     | –     | –     | 1.000 | 1.000 | 1.00 [0.61, 1.00] | 6   | 0 | mock   |
   | strategy-sweep:per_task         | –     | –     | 1.000 | 1.000 | 1.00 [0.61, 1.00] | 6   | 0 | mock   |

   ### Table B — Tokens & cost per task
   | scenario:condition          | input tokens (mean) | … | offloaded bytes (mean) | list price | N | upstream |
   | strategy-sweep:full_catalog | 92465 (mock)        | … | 26995                  | TBD        | 6 | mock     |
   | strategy-sweep:per_task     | 4680 (mock)         | … | 26995                  | TBD        | 6 | mock     |
   ```
   (full_catalog **92 465** vs per_task **4 680** mock input tokens — the selection win.)

4. **Show the integrity guard.**
   ```bash
   .venv/Scripts/python scripts/check_numbers.py
   ```
   *Say:* "This fails the build if any hand-cited number in the README, résumé or audit
   isn't in the measurements log." **Output (last line):**
   ```
   OK: every cited number is in the measurements log.
   ```

5. **Close (say this).** "On a free-tier model the real run shows per_task selecting better
   than full_catalog at a ~14× per-turn token reduction — but at N=6 the intervals overlap,
   so I call it directional and I've pre-registered a 24-task scale-up (D29) to test it
   properly. The whole point is honest measurement."

---

## 15-minute demo — "the system and the discipline"

Everything above, plus the gateway internals, resilience, and the eval pipeline.
**Measured command runtime: ~2.7 min** (retrieval-ablation 130 s dominates; chaos 11 s,
offload 9 s, up-obs ~6 s, the two dry-runs ~4 s).

1. **Architecture (2 min).** Open `docs/ARCHITECTURE.md` (one page) and the README
   architecture diagram. *Say:* "Go gateway on the hot path — selection, context compile,
   offload, router with its own circuit breaker, a canonical↔wire transpiler. Python does
   embeddings + retrieval. flux-bench drives it and scores deterministically."

2. **Tool-RAG + RBAC (3 min).**
   ```bash
   make bench SCENARIO=retrieval-ablation
   .venv/Scripts/python evals/analyze.py --markdown | sed -n '/Table A/,/Table B/p'
   # M10 — unauthorized-tool visibility must be 0, straight from the rows:
   .venv/Scripts/python - <<'PY'
   import glob, json
   f = sorted(glob.glob("evals/results/*retrieval-ablation*.jsonl"))[-1]
   rows = [json.loads(l) for l in open(f, encoding="utf-8")]
   vals = [r["unauthorized_visible"] for r in rows if "unauthorized_visible" in r]
   print(f"{len(rows)} rows, max unauthorized_visible = {max(vals)}")
   PY
   ```
   *Say:* "Four retrieval modes; hybrid BM25 + vector + RRF wins on short tool descriptions
   because IDF matters. And unauthorized-tool visibility is 0 — not shown as a table column,
   but it's the `unauthorized_visible` field on every one of the 750 rows, because the role
   mask is a predicate in every SQL CTE, not a post-filter." **Output (~130 s + instant):**
   ```
   wrote 150 rows -> …/evals/results/2027-01-02_retrieval-ablation_82ffcf2.jsonl  (delegated to retrieval_eval)
   # Table A (trimmed): best mode
   | hybrid | 0.683 | 0.538 | – | – | – | 150 | – | local |
   # M10 check:
   750 rows, max unauthorized_visible = 0
   ```
   (The file holds 750 rows = 150 queries × 5 modes; the `wrote 150 rows` line counts query
   groups.)

3. **Resilience under chaos (3 min).**
   ```bash
   make bench SCENARIO=chaos-429-storm     # with_router vs without_router, forced 429s
   .venv/Scripts/python evals/analyze.py --markdown | sed -n '/Table D/,/failover-tax/p'
   ```
   *Say:* "Chaos forces 429s at the gateway. With the router, completion stays high; without
   it, it collapses. Failover happens only before the first byte, so the client never sees
   garbled output." **Output (~11 s + trimmed Table D):**
   ```
   wrote 12 rows -> …/evals/results/2027-01-02_chaos-429-storm_82ffcf2.jsonl
   | scenario:condition             | completion | 95% Wilson     | N | excl | upstream |
   | chaos-429-storm:with_router    | 1.00       | [0.61, 1.00]   | 6 | 0    | mock     |
   | chaos-429-storm:without_router | 0.00       | [0.00, 0.39]   | 6 | 0    | mock     |
   ```

4. **Offloading + deref (2 min).**
   ```bash
   make bench SCENARIO=offload-on-off
   .venv/Scripts/python evals/analyze.py --markdown | sed -n '/Table B/,/Table C/p'
   ```
   *Say:* "Large tool results are replaced by a content-addressed pointer + projection; the
   model pulls the full value back through a bounded deref loop, max 2 hops." **Output
   (~9 s + trimmed Table B):**
   ```
   wrote 12 rows -> …/evals/results/2027-01-02_offload-on-off_82ffcf2.jsonl
   | offload-on-off:offload_on  | 4680 (mock)  | … | 26995 | TBD | 6 | mock |
   | offload-on-off:offload_off | 12253 (mock) | … | 0     | TBD | 6 | mock |
   ```
   (offload_on: **26 995** bytes offloaded and **4 680** input tokens vs offload_off's **0**
   bytes and **12 253** tokens.)

5. **Observability (2 min).**
   ```bash
   make up-obs                              # start Jaeger (:16686)
   ```
   *Say:* "Every upstream call is an OTel span; a slow turn is decomposable in Jaeger. The
   gateway never logs bodies or keys." **Output (~6 s):**
   ```
   Container fluxcascade-jaeger-1  Healthy
   ```
   Jaeger UI: `http://localhost:16686` (OTLP HTTP on `:4318`).

6. **The eval pipeline + D29 (3 min).**
   ```bash
   make gen-tasks                           # dry-run: the generation plan, no LLM call
   make d29-run                             # dry-run: refuses (no frozen set yet), prints the plan
   ```
   *Say:* "D29 is the pre-registered scale-up. Tasks are generated by a *different* model,
   oracle-checked and reviewed blind to any selection output, with a hard grounding gate
   that rejects fabricated gold (that gate caught a circular oracle — E45). The scored
   runner refuses to run until the 24 tasks are frozen and committed, enforces a runtime
   budget, and the verdict applies exact Wilcoxon + McNemar with Holm. It's all committed
   before any data." **Output (trimmed):**
   ```
   # make gen-tasks
   planned requests = 6   worst-case with retries (x3) = 18
   runtime budget it will use (FLUX_BENCH_MAX_REAL_REQUESTS or default 6) = 6
   generator model: gemini-3.8-flash (!= scored gemini-3.5-flash-lite; B3 bias guard)
   # make d29-run
   FROZEN-SET CHECK: REFUSE — no frozen set at …/evals/tasks/confirmatory — run freeze_tasks
   and commit before scoring (D29: committed before any scored run)
   (nominal plan once frozen: 24 confirmatory + 6 dev tasks x 2 arms x 5 turns)
   ```
   (Generation is on `gemini-3.8-flash` RPD 20; the scored run is on `gemini-3.5-flash-lite`
   RPD 500 — separate per-model limits, never summed.)

7. **Close (say this).** "The incident log (`docs/INCIDENTS.md`) is the project in one file:
   every way a number could have been quietly wrong — a warm cache, a silent truncation, a
   circular oracle — caught before it reached a headline."

---

## If X fails, do Y
- **`make up` hangs on "Waiting"/unhealthy:** Docker Desktop isn't running, or ports 5432/
  6379 are taken (another Postgres/Redis). `docker ps` to find the offender; stop it or
  change the host port in `docker-compose.yml`. Then `make down && make up`.
- **`make seed` / the bench: "connection refused" to Postgres:** `make up` didn't finish —
  wait for `postgres-1 Healthy`, then re-run `make migrate` (idempotent) and `make seed`.
- **Bench / M10 step: "connection refused" to `:8090`:** `make run-ret` isn't up in another
  terminal (or it's still loading the ONNX model — wait for the `Uvicorn running` line).
- **`401` during a bench run:** you started `make run-gw` / `make run-mock` by hand — stop
  them; the bench owns ports 8080/9000 and injects its own role keys.
- **`python: command not found` or `ModuleNotFoundError`:** use the venv interpreter
  explicitly (`.venv/Scripts/python` on Windows, `.venv/bin/python` elsewhere), or activate
  the venv; `make venv` if `.venv` is missing.
- **`sed` range prints nothing:** your `analyze.py` output has no rows for that table yet —
  run the matching `make bench SCENARIO=…` first (the published files ship with the repo, so
  this is rare).
- **`make up-obs`: port 16686/4318 busy:** another Jaeger/OTLP collector is running; stop it
  or drop the `obs` profile for the demo (tracing is optional).
- **`make test` without `-race`:** Go's race build needs a C toolchain; tests still run
  without it, and CI runs the race build.
- **Everything is `$0`:** none of the above touches a paid API; real providers are a
  separate, opt-in `--go` path (see `docs/08-PROVIDERS.md`).

## Demo run log (2027-01-02, this machine)
| Step | Command | Result | Wall |
|---|---|---|---|
| setup | `make up` / `migrate` / `seed` | healthy; 258 tools embedded in 3.50 s | ~10 s (DB already had a volume) |
| setup | `make run-ret` | Uvicorn up on :8090, model loaded | ~15 s to ready |
| 5-min #2 | `make bench SCENARIO=strategy-sweep` | wrote 24 rows | 21 s |
| 5-min #3 | `analyze.py --markdown` | Tables A–C printed | <3 s |
| 5-min #4 | `check_numbers.py` | OK (168 numbers) | <1 s |
| 15-min #2 | `make bench SCENARIO=retrieval-ablation` | 750 rows; max unauthorized_visible = 0 | 130 s |
| 15-min #3 | `make bench SCENARIO=chaos-429-storm` | with_router 1.00 / without 0.00 | 11 s |
| 15-min #4 | `make bench SCENARIO=offload-on-off` | offload_on 4680 tok / 26995 B vs off 12253 / 0 | 9 s |
| 15-min #5 | `make up-obs` | Jaeger healthy | ~6 s |
| 15-min #6 | `make gen-tasks` / `make d29-run` | plan printed / frozen-set REFUSE | ~4 s |

All steps **passed as written** after two doc fixes: Python commands now call
`.venv/Scripts/python` (bare `python` is fragile without an activated venv), and the M10
step now reads the `unauthorized_visible` field from the rows (Table A has no M10 column).
