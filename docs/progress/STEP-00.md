# STEP 00: Repo scaffold, Makefile, CI, preflight

## Built
- Go module `github.com/Rbholika/FluxCascade/gateway-go` (go 1.23); `cmd/gateway/main.go` prints `fluxcascade gateway <version>` (version via `-ldflags`, default `dev`).
- Shared `./.venv` for `retrieval-py` (pkg `retrieval`) and `evals` (pkg `fluxbench`), editable-installed; `requirements-dev.txt` = pytest + ruff. No torch/sentence-transformers/CUDA.
- OS-detecting `Makefile`: Windows → `python` + `.venv/Scripts`, no `-race`; Linux/CI → `python3` + `.venv/bin`, `-race`. lint/test use venv ruff/pytest via `python -m`. Later targets stubbed.
- CI (`.github/workflows/ci.yml`): push/PR on ubuntu-latest, setup-go `go-version-file`, setup-python 3.12, `make venv lint test`.
- `.editorconfig`, `.gitattributes` (`eol=lf`), MIT `LICENSE`.

## Verification (trimmed raw output)
- `make preflight` → `Summary: 21 ok, 4 warn, 0 fail`.
- `make lint` → `All checks passed!`; `go vet` clean.
- `make test` → `cmd/gateway [no test files]`; pytest `no tests ran` (exit 5 tolerated).
- `go run ./cmd/gateway` → `fluxcascade gateway dev`.
- `du -sh .venv` → `261M`; torch/sentence check → `no torch: good`.
- `git status` → only new source files; no `.venv`/caches.

## Deviations / notes
- Module path uses `FluxCascade` capitalization (matches the GitHub repo name), per Ritwik.
- LICENSE copyright holder edited by Ritwik to "Ritwik".

## Teach-back (3 choices, <= 3 lines each)
1. **OS detection in one Makefile.** `$(OS)=Windows_NT` picks venv layout, python command and the race flag, so local Windows and Linux CI run the same targets with the right behavior.
2. **venv tools via `$(VENV_PY) -m ruff/pytest`.** Guarantees lint/test use the pinned `.venv` copies (what CI reproduces), avoiding PATH/`.exe` ambiguity on Windows.
3. **`pytest … || [ $? -eq 5 ]`.** pytest exits 5 on zero tests; tolerating only code 5 keeps the harness green from day one while real failures still fail.

## Defend-it (answered with what we built)
- *Why one Makefile for Go and Python?* One entry point for people and CI; the README commands are literally the CI commands (`make venv lint test`).
- *Why a shared venv?* Both Python parts are small; one 261 MB env halves disk/install vs two (laptop budget, D21).
- *Why CI from day one?* It catches "works on my machine" and makes the repo credible; `go-version-file` keeps the toolchain version single-sourced in `go.mod`.

## Numbers produced
None (no benchmark numbers in this step).
