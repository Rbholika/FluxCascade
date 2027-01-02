# FluxCascade — Demo Scripts

Two self-contained demos. **Both run mock-only, offline, $0 — no API keys.** Everything
here uses the default mock upstreams and synthetic tasks. Commands assume the repo root in
**Git Bash** (Windows) or bash (Linux), Go 1.26+, Python 3.12, Docker (Postgres + Redis
only), GNU Make.

One-time setup (both demos):

```bash
make venv                 # shared .venv (retrieval-py + evals); ~1-2 min first time
make up                   # Postgres + Redis in Docker (profile core), waits healthy
make migrate              # apply sql/ migrations (idempotent)
make seed                 # load tool catalog + embeddings (fastembed ONNX, CPU)
make run-ret              # retrieval-py on :8090 — LEAVE RUNNING in its own terminal
```

> The benchmark starts its **own** gateway + mock upstreams per condition. Do **not** run
> `make run-gw` / `make run-mock` for a bench run — they collide on the ports and the
> agent's role key hits the wrong gateway (a 401). `make bench` needs only `make up` +
> `make run-ret`.

---

## 5-minute demo — "the claim, measured"

Goal: show tool-RAG working and the deterministic benchmark producing auditable numbers.

1. **Frame it (say this).** "FluxCascade selects the right tools per task instead of
   sending the whole catalog, offloads big tool outputs, and fails over before the first
   byte. Every number it prints traces to a committed result file — let me show you."

2. **Run the mock benchmark ($0).**
   ```bash
   make bench SCENARIO=strategy-sweep      # full_catalog / per_turn / per_task / core_plus_search
   ```
   *Say:* "Same tasks, four selection strategies, on a mock upstream so it's free and
   deterministic. Watch the input-token column." *Expected:* one result file under
   `evals/results/`, with `full_catalog` input tokens far larger than `per_task`
   (mock-token counts, labelled `(mock)`).

3. **Regenerate the tables from the files (not hand-typed).**
   ```bash
   python evals/analyze.py --markdown | head -40
   ```
   *Say:* "These tables are regenerated from the published result files — I never type a
   number into the README by hand." *Expected:* Table A (retrieval + selection F1) and
   Table B (tokens) print; per_task input tokens are a fraction of full_catalog.

4. **Show the integrity guard.**
   ```bash
   python scripts/check_numbers.py
   ```
   *Say:* "This fails the build if any hand-cited number in the README, résumé or audit
   isn't in the measurements log." *Expected:* `OK: every cited number is in the
   measurements log.`

5. **Close (say this).** "On a free-tier model the real run shows per_task selecting better
   than full_catalog at a ~14× per-turn token reduction — but at N=6 the intervals overlap,
   so I call it directional and I've pre-registered a 24-task scale-up (D29) to test it
   properly. The whole point is honest measurement."

---

## 15-minute demo — "the system and the discipline"

Everything above, plus the gateway internals, resilience, and the eval pipeline.

1. **Architecture (2 min).** Open `docs/ARCHITECTURE.md` (one page) and the README
   architecture diagram. *Say:* "Go gateway on the hot path — selection, context compile,
   offload, router with its own circuit breaker, a canonical↔wire transpiler. Python does
   embeddings + retrieval. flux-bench drives it and scores deterministically."

2. **Tool-RAG + RBAC (3 min).**
   ```bash
   make bench SCENARIO=retrieval-ablation
   python evals/analyze.py --markdown | sed -n '/Table A/,/Table B/p'
   ```
   *Say:* "Four retrieval modes; hybrid BM25 + vector + RRF wins on short tool
   descriptions because IDF matters. And unauthorized-tool visibility is 0 — the role mask
   is a predicate in every SQL CTE, not a post-filter." *Expected:* hybrid recall@5 is the
   best row; the M10 column is 0.

3. **Resilience under chaos (3 min).**
   ```bash
   make bench SCENARIO=chaos-429-storm     # with_router vs without_router, forced 429s
   python evals/analyze.py --markdown | sed -n '/Table D/,/failover-tax/p'
   ```
   *Say:* "Chaos forces 429s at the gateway. With the router, completion stays high; without
   it, it collapses. Failover happens only before the first byte, so the client never sees
   garbled output." *Expected:* `with_router` completion ≈ 1.00, `without_router` ≈ 0.00.

4. **Offloading + deref (2 min).**
   ```bash
   make bench SCENARIO=offload-on-off
   ```
   *Say:* "Large tool results are replaced by a content-addressed pointer + projection; the
   model pulls the full value back through a bounded deref loop, max 2 hops." *Expected:*
   `offload_on` shows non-zero offloaded bytes and smaller input tokens than `offload_off`.

5. **Observability (2 min).**
   ```bash
   make up-obs                              # start Jaeger (:16686)
   ```
   *Say:* "Every upstream call is an OTel span; a slow turn is decomposable in Jaeger. The
   gateway never logs bodies or keys." *Expected:* Jaeger UI at `http://localhost:16686`.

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
   before any data." *Expected:* `gen-tasks` prints a 24-task plan; `d29-run` prints the
   frozen-set refusal and the nominal plan vs the D29 budget.

7. **Close (say this).** "The incident log (`docs/INCIDENTS.md`) is the project in one file:
   every way a number could have been quietly wrong — a warm cache, a silent truncation, a
   circular oracle — caught before it reached a headline."

---

## Troubleshooting
- **401 during a bench run:** you started `make run-gw`/`make run-mock` by hand — stop them;
  the bench owns those ports.
- **Retrieval connection refused:** `make run-ret` isn't up, or `make up`/`make migrate`/
  `make seed` wasn't run.
- **`make test` without `-race`:** Go's race build needs a C toolchain; tests still run
  without it, and CI runs the race build.
- **Everything is `$0`:** none of the above touches a paid API; real providers are a
  separate, opt-in `--go` path (see `docs/08-PROVIDERS.md`).
