# FluxCascade Makefile — one entry point for Go + Python, people and CI.
# Works from Git Bash on Windows and from bash on Linux/CI.
#
# OS detection: GNU Make sets $(OS)=Windows_NT on Windows. We branch on it to
# pick the venv layout (Scripts/ vs bin/), the default Python command, and
# whether to run the Go race detector (-race needs a C compiler; we only assume
# one on Linux/CI, not on a stock Windows laptop).
#
# Recipes are POSIX-sh compatible; we do not override SHELL, so Make uses the
# sh it finds in PATH under Git Bash, and /bin/sh on Linux.

ifeq ($(OS),Windows_NT)
    PYTHON ?= python
    VENV_BIN := .venv/Scripts
    GORACE :=
else
    PYTHON ?= python3
    VENV_BIN := .venv/bin
    GORACE := -race
endif

# Always drive venv tools through the venv's interpreter so lint/test use the
# pinned .venv copies of ruff/pytest, never a global install.
VENV_PY := $(VENV_BIN)/python

.DEFAULT_GOAL := help

.PHONY: help preflight venv up up-obs down ps psql redis-cli migrate seed \
        run-gw run-ret run-mock test test-int bench loadgen smoke-real lint fmt \
        gen-tasks validate-tasks audit-tasks freeze-tasks d29-run d29-verdict study-guide

help: ## List available targets
	@echo "FluxCascade targets:"
	@echo "  preflight  environment checks (scripts/preflight.sh)"
	@echo "  venv       create ./.venv + editable installs + dev tools"
	@echo "  test       go test + pytest (both Python packages)"
	@echo "  lint       go vet + ruff check"
	@echo "  fmt        gofmt + ruff format"
	@echo "  up/up-obs/down/migrate/seed/run-*/bench/...  (wired in later steps)"

preflight: ## Read-only environment checks
	bash scripts/preflight.sh

venv: ## Create the shared .venv and install both packages + dev tools
	$(PYTHON) -m venv .venv
	$(VENV_PY) -m pip install --upgrade pip
	$(VENV_PY) -m pip install -e retrieval-py -e evals -r requirements-dev.txt

D29_PY := PYTHONPATH=evals PYTHONUTF8=1 $(VENV_PY)   # task-set scripts; force UTF-8 stdout (cp1252 consoles)

gen-tasks: ## D29: plan the candidate-task generation (dry-run); ARGS=--go to generate
	$(D29_PY) -m scripts.gen_tasks $(ARGS)

validate-tasks: ## D29: validate + oracle-replay a candidates file; writes a review sheet. FILE=<candidates.jsonl>
	$(D29_PY) -m scripts.validate_tasks $(FILE)

audit-tasks: ## D29: pre-freeze audit (report-only); writes review_audit.md. FILES="<a.jsonl> <b.jsonl>"
	$(D29_PY) -m scripts.audit_tasks $(FILES)

freeze-tasks: ## D29: freeze reviewed keepers into the confirmatory set. FILE=<candidates.jsonl> REVIEW=<reviewed.csv>
	$(D29_PY) -m scripts.freeze_tasks $(FILE) $(REVIEW)

d29-run: ## D29: scored-run plan (dry-run; ARGS=--go to execute — Ritwik, frozen+committed+budget-guarded)
	$(D29_PY) -m scripts.d29_run $(ARGS)

d29-verdict: ## D29: pre-registered verdict table for a result file. FILE=<results.jsonl>
	$(D29_PY) -m scripts.d29_verdict $(FILE)

study-guide: ## Build docs/FluxCascade-Study-Guide.pdf (curated docs -> HTML -> headless Edge/Chrome PDF; needs markdown+pypdf in the venv and internet for mermaid.js)
	$(VENV_PY) scripts/build_study_guide.py $(ARGS)

lint: ## Static checks: gofmt + go vet + ruff + README number-check (from the venv)
	cd gateway-go && test -z "$$(gofmt -l .)" || { echo "gofmt: these files need formatting (run 'make fmt'):"; gofmt -l .; exit 1; }
	cd gateway-go && go vet ./...
	$(VENV_PY) -m ruff check retrieval-py evals scripts
	$(VENV_PY) scripts/check_numbers.py

fmt: ## Format Go and Python
	cd gateway-go && gofmt -w .
	$(VENV_PY) -m ruff format retrieval-py evals

test: ## Go tests + pytest; green even with zero tests collected
	cd gateway-go && go test $(GORACE) ./...
	# pytest exits 5 when it collects no tests; treat that as success for now
	# (see https://docs.pytest.org/en/stable/reference/exit-codes.html).
	$(VENV_PY) -m pytest retrieval-py evals || [ $$? -eq 5 ]

# --- Targets wired in later steps (stubs keep the interface stable) ---------

# --- Infra (Docker Compose, infra only — D21) ------------------------------
# --wait blocks until healthchecked services report healthy.

up: ## Start core infra (postgres + redis) and wait for healthy
	docker compose --profile core up -d --wait

up-obs: ## Start core infra + Jaeger (traces)
	docker compose --profile core --profile obs up -d --wait

down: ## Stop all infra (core + obs)
	docker compose --profile core --profile obs down

ps: ## Show compose services and live resource usage
	docker compose ps
	docker stats --no-stream

# Convenience shells. Pass extra args via ARGS, e.g.
#   make psql ARGS='-c "select extname from pg_extension"'
#   make redis-cli ARGS='config get maxmemory'
psql: ## Open psql in the postgres container (ARGS=...)
	docker compose exec postgres psql -U flux -d flux $(ARGS)

redis-cli: ## Run redis-cli in the redis container (ARGS=...)
	docker compose exec redis redis-cli $(ARGS)

migrate: ## Apply sql/ migrations (idempotent)
	bash scripts/migrate.sh

seed: ## load tools + embeddings (STEP-07)
	$(VENV_PY) -m retrieval.seed

run-gw: ## Run the gateway natively (STEP-02)
	cd gateway-go && go run ./cmd/gateway

run-mock: ## Run the mock upstreams natively (:8081 OpenAI, :8082 Anthropic)
	cd gateway-go && go run ./cmd/mockupstream

run-ret: ## run retrieval service natively (STEP-07)
	$(VENV_PY) -m uvicorn retrieval.app:app --host 127.0.0.1 --port 8090

test-int: ## integration tests needing live infra (make up): Redis store, etc.
	cd gateway-go && go test $(GORACE) -tags=integration ./...

smoke-real: ## real-provider smoke: Groq, Ollama + forced failover (STEP-14; needs FLUX_SMOKE_REAL=1)
	bash scripts/smoke_real.sh

bench: ## flux-bench: make bench SCENARIO=all-mock (needs infra+retrieval up)
	$(VENV_PY) -m fluxbench.cli run $(SCENARIO) $(BENCH_ARGS)

loadgen: ## gateway overhead vs mock-direct (needs run-mock + run-gw + run-ret; draws real catalog tools). For -timings start the gateway with FLUX_DEBUG_TIMING=1. ARGS='-rps 25 -dur 60s -strategy passthrough'
	cd gateway-go && go run ./cmd/loadgen $(ARGS)
