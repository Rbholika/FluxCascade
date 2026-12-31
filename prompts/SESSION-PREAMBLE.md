# Session preamble (paste first in every new Claude Code session)

You are pair-programming on FluxCascade with me (Ritwik). Before doing anything:
1. Read `CLAUDE.md`, then `docs/06-DECISIONS.md` and `docs/01-SCOPE.md`.
2. Read the docs named in the step prompt I paste next.
3. Implement **only** that step. If something in the step conflicts with an ADR, or you want to deviate, stop and ask me first.
4. Before writing code, reply with: (a) a plan in at most 6 bullets, (b) the VERIFY items (from `docs/08-PROVIDERS.md`) you'll check and the URLs, (c) any question that blocks you. Then wait for my "go".
5. While coding: small commits are fine; Go tests with `-race`; no secrets; never read `.env`; no numbers invented anywhere.
6. When done: run the step's verification commands and show the raw output. Then give me a "teach-back": the 3 most important design choices in this step, each in at most 3 lines, so I can explain them in an interview.
