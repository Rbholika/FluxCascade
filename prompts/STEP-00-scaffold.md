# STEP 00: Repo scaffold, Makefile, CI, preflight
**Day 1 · 45 min · depends on: kit unzipped at repo root**

## a) Goal and why it matters
A predictable layout and one-command workflows (`make …`) so every later step and every reviewer runs the same commands. Interview angle: "How do you make a polyglot repo easy to work in?" → one Makefile entry point, pinned toolchains, CI that runs the same `make test`.

## b) Files
`Makefile`, `gateway-go/go.mod`, `gateway-go/cmd/gateway/main.go` (prints version, exits), `retrieval-py/pyproject.toml`, `retrieval-py/retrieval/__init__.py`, `evals/pyproject.toml`, `evals/fluxbench/__init__.py`, `requirements-dev.txt` (root), `.github/workflows/ci.yml`, `.editorconfig`, `LICENSE` (ask me which; suggest MIT), update `.gitignore` if needed.

## c) CODING-AGENT PROMPT
```
Implement STEP 00 of FluxCascade (read CLAUDE.md and docs/13-PLAN.md first).

Requirements:
1. Go module at gateway-go/ named github.com/<ASK ME FOR MY GITHUB USERNAME>/fluxcascade/gateway-go, go 1.23. cmd/gateway/main.go prints "fluxcascade gateway <version>" (version via -ldflags, default "dev") and exits 0.
2. One shared Python virtualenv at ./.venv for retrieval-py and evals (keeps disk use low). retrieval-py/pyproject.toml: fastapi, uvicorn, fastembed, psycopg[binary], pydantic, httpx. evals/pyproject.toml: httpx, pydantic, pyyaml. requirements-dev.txt: pytest, ruff. Do NOT add torch, sentence-transformers or any CUDA package.
3. Makefile targets (use .PHONY; each later target prints "not yet: defined in STEP-NN" until implemented):
   preflight (bash scripts/preflight.sh), venv (create .venv + editable installs of both packages + dev reqs),
   up, up-obs, down (STEP-01), migrate, seed (STEP-05/07), run-gw, run-ret, run-mock (STEP-02/07/03),
   test (go test -race ./... in gateway-go AND pytest in retrieval-py and evals; must pass with zero tests),
   test-int, bench, smoke-real (later steps), lint (go vet + ruff), fmt.
4. .github/workflows/ci.yml: on push/PR, set up Go 1.23 and Python 3.12, run `make venv lint test`. No services, no secrets.
5. .editorconfig (tabs for Go/Makefile, 4 spaces Python, LF).
6. Do not create any other application code.

Acceptance criteria:
- `make preflight` runs (warnings allowed, no FAIL on a correct machine)
- `make venv && make lint && make test` succeed on a fresh clone
- `go run ./gateway-go/cmd/gateway` prints the version line
- `git status` shows no .venv, no caches
```

## d) Verification
```bash
make preflight
make venv && make lint && make test
(cd gateway-go && go run ./cmd/gateway)     # → fluxcascade gateway dev
du -sh .venv                                # expect a few hundred MB, no torch
.venv/bin/pip list | grep -i -E "torch|sentence" || echo "no torch: good"
```

## e) Defend-it
- *Why one Makefile for Go and Python?* One entry point for people and CI; the commands in the README are the commands CI runs.
- *Why a shared venv?* Both Python components are small; one environment halves disk use and install time (laptop budget, D21).
- *Why CI from day one?* It catches "works on my machine" and makes the repo credible to reviewers.

## f) Commit and report
`chore: scaffold monorepo, Makefile, CI and preflight` · Paste back: output of the verification block (templates/STEP-REPORT.md).
