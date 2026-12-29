# FluxCascade build kit: start here

This folder is the starting state of your repo. It holds every design doc, decision record, diagram and Claude Code prompt you need. There is no application code yet; Claude Code writes it, one step at a time.

## Setup (once, about 15 minutes)
1. In WSL: `cd ~ && unzip /mnt/c/Users/<you>/Downloads/fluxcascade-kit.zip`. This creates `~/fluxcascade/` with `CLAUDE.md` at its root. Then `cd ~/fluxcascade`.
   Keep the repo on the WSL filesystem (`~/`), not under `/mnt/c`. (If `unzip` is missing: `sudo apt install unzip`.)
2. `bash scripts/preflight.sh` and fix any `[FAIL]`.
3. `cp .env.example .env` and add your Groq and Gemini keys (mocks work without them; real keys are needed from Day 4).
4. `git init && git add -A && git commit -m "chore: import FluxCascade design kit"`
5. Create the public GitHub repo `fluxcascade` and push.

## Read first (about 30 minutes)
`docs/ARCHITECTURE.md`, then `docs/06-DECISIONS.md` and `docs/13-PLAN.md`.

## Build loop (every step)
1. Open `prompts/STEP-NN-*.md`. Read sections (a) Goal, (b) Files and (e) Defend-it first. This is the learning part, so don't skip it.
2. Paste section **(c) CODING-AGENT PROMPT** into Claude Code (opened at the repo root).
3. Run section **(d) Verification** yourself and compare with the expected output.
4. Commit with the message in section **(f)**.
5. Paste the verification output (or errors) to your mentor chat before moving on.
6. If the step produced a number, add a row to `docs/18-MEASUREMENTS-LOG.md`.

## Order
`prompts/INDEX.md` lists all steps with day, time box and dependencies. Never skip ahead: each step's acceptance criteria assume the previous ones passed.

## Open decisions (in `docs/06-DECISIONS.md`)
- **D9 (Postgres 18 via the ParadeDB image, for real BM25)** is *Proposed*. Confirm it, or choose the fallback (Postgres 16 + pgvector with `ts_rank_cd`), before STEP-01. STEP-01 covers both paths.
- **D24 (history-stateless gateway; Redis holds session metadata, refs and task tool sets, not the transcript)** refines your original "canonical session state in Redis". Confirm it before STEP-09.

## Golden rules
- Every number on your resume comes from `evals/results/` and appears in `docs/14-RESUME-TRACEABILITY.md`.
- Unverified external APIs: check the doc first (`docs/08-PROVIDERS.md`, VERIFY list).
- $0: free tiers plus local only. Synthetic data only to free tiers.
- Run `make down` at the end of every session.
