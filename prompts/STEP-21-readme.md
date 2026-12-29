# STEP 21: README with measured tables, diagrams, screenshots
**Day 7 · 90 min · depends on: STEP-17**

## a) Goal and why it matters
The README is the resume link reviewers open. Interview angle: the README is your opening statement: problem, design, measured results, honest limitations.

## b) Files
`README.md` (from `docs/templates/README.template.md`), `docs/img/*.png` (architecture export, Jaeger screenshots), optional `gateway-go/Dockerfile`, `retrieval-py/Dockerfile` (demo only), `LICENSE`.

## c) CODING-AGENT PROMPT
```
Implement STEP 21 of FluxCascade. Read CLAUDE.md, docs/templates/README.template.md, docs/02-HLD.md, docs/06-DECISIONS.md, docs/18-MEASUREMENTS-LOG.md, docs/RESULTS-ANALYSIS.md, docs/14-RESUME-TRACEABILITY.md.

Requirements:
1. README.md from the template: one-paragraph pitch; the two problems; architecture (Mermaid from docs/02 §2.2, plus an exported PNG if I provide one); features; Quickstart that works on a fresh clone with mocks only (verify by running the exact commands); results tables pasted from `python evals/analyze.py --markdown` WITHOUT edits; design highlights linking to ADRs (D1, D2, D9, D11, D13, D20, D24); limitations; future work; repo layout; license.
2. Every number in the README must appear in docs/18-MEASUREMENTS-LOG.md. Write a small script scripts/check_numbers.py that extracts numbers from README result sections and fails if one is missing from the log; run it.
3. Remind me to add two Jaeger screenshots (normal turn, failover turn) to docs/img/; reference them.
4. Optional (only if time): minimal Dockerfiles for gateway and retrieval for people who don't want native installs; not used in development.
5. Pin compose images by digest now (T7) and note it in the README.

Acceptance criteria: quickstart verified on a clean clone (git clone to /tmp, run commands); check_numbers passes; links resolve.
```

## d) Verification
```bash
rm -rf /tmp/fc && git clone . /tmp/fc && cd /tmp/fc && make venv up migrate seed test && make bench SCENARIO=all-mock; cd -
.venv/bin/python scripts/check_numbers.py
```

## e) Defend-it
- *Why paste tables unedited?* So the README can be regenerated and audited; hand edits are where over-claiming creeps in.
- *What are your limitations?* Say them before the interviewer does: synthetic benchmark, free-tier models, mock tokens, no cache preservation.
- *How would someone reproduce your results?* Quickstart + result files + commit SHAs.

## f) Commit and report
`docs: README with measured results and architecture` · Paste back: the README link + check_numbers output.
