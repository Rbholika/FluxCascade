# Security Policy

FluxCascade is a portfolio / reference project, not a hardened production service
(see the "production gaps" section of the README). Please treat it accordingly.

## Reporting a vulnerability

Please report suspected vulnerabilities **privately**, not in a public issue.

- Use GitHub's **private vulnerability reporting** for this repository
  (the repository's *Security → Report a vulnerability* tab), or
- open a regular issue that contains **only** a request for a private contact
  channel — with no exploit details — and wait to be contacted.

Please include, as far as you can: the affected component (gateway, retrieval
service, evals, or an infrastructure container), a description, reproduction steps,
and the impact you foresee. Do not include secrets, real credentials, or any
third-party personal data in a report.

You can expect an acknowledgement within a reasonable time for a personal project.
There is no bug-bounty program.

## Scope notes

- Secrets never live in the repo; configuration uses `.env.example`. A report that
  a real key is committed is in scope and appreciated.
- The hosted free-tier integrations (Groq, Gemini, Ollama) receive **synthetic data
  only**. Reports of any path that could send real or user data to a third party are
  in scope.
- Infrastructure (PostgreSQL/ParadeDB, Redis, Jaeger) runs as separate unmodified
  containers; vulnerabilities in those upstreams should be reported to their
  respective projects, though a note here about an unsafe default in our compose
  configuration is welcome.

## Supported versions

Only the `main` branch is supported. There are no long-term support releases.
