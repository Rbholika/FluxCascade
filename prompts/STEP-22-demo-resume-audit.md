# STEP 22: Demo rehearsal, resume bullets, final integrity audit
**Day 7 · 60 min · depends on: STEP-21**

## a) Goal and why it matters
Turn the project into interview assets you can defend, with zero over-claiming (D8). Interview angle: everything you say must survive "show me".

## b) Files
`docs/14-RESUME-TRACEABILITY.md` (filled), `docs/16-DEMO-SCRIPT.md` (adjusted), `scripts/demo.sh`, `docs/AUDIT.md` (new).

## c) CODING-AGENT PROMPT
```
Implement STEP 22 of FluxCascade. Read CLAUDE.md, docs/14-RESUME-TRACEABILITY.md, docs/16-DEMO-SCRIPT.md, docs/18-MEASUREMENTS-LOG.md, README.md.

Requirements:
1. scripts/demo.sh: runs the demo flow from docs/16 on mocks (seeded, offline), pausing between steps (press Enter), printing the relevant headers and agent summaries; it must finish in under 3 minutes.
2. Fill docs/14: for each bullet template B1-B8, either fill the brackets ONLY with values from docs/18 (and link the result file, commit and a trace ID), or mark it "dropped: not measured / didn't hold". Keep the "synthetic N-task benchmark" label. Then propose the final 3-4 bullets for my resume (≤ 2 lines each) and the one-line project description.
3. docs/AUDIT.md: a checklist run with evidence: every README number in the log (check_numbers passes); no "cache preserved across providers" wording anywhere (grep); "BM25" appears only if D9 was accepted (grep); no secrets in git history (scan with a simple regex over `git log -p`; report hits without printing them); all ADR statuses final (no Proposed left, or explained); tests green; fresh-clone quickstart passed (from STEP-21).
4. Update docs/15-INTERVIEW-PREP.md answers with my actual numbers where marked.

Acceptance criteria: demo.sh runs end to end; AUDIT.md all checked or explained; final bullets each trace to evidence.
```

## d) Verification
```bash
bash scripts/demo.sh
grep -rniE "cache (is )?preserv" README.md docs/ || echo "ok: no cache-preservation claim"
cat docs/AUDIT.md
```

## e) Defend-it
- *Walk me through bullet 1.* Open the result file, the commit and the trace: that's why the traceability matrix exists.
- *What didn't work?* Name a dropped bullet or a hypothesis that failed, and what you learned.
- *What would you build next?* From 17-RISKS future work, ordered by expected impact.

## f) Commit and report
`docs: demo script, traced resume bullets and integrity audit` · Paste back: final bullets + AUDIT.md for a last review.
