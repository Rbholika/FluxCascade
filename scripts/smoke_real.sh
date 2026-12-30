#!/usr/bin/env bash
# smoke_real.sh — STEP-14 real-provider smoke test (docs/08, D17).
#
# Makes a SMALL, SYNTHETIC request to each real provider THROUGH the gateway,
# plus one forced Groq -> Ollama failover (chaos on Groq). It never sends real
# data, and it refuses to run unless FLUX_SMOKE_REAL=1 so it can't fire by
# accident. It prints each response's X-Flux-* headers and a one-line resource
# check (model + GPU split + VRAM used) — no keys, no other system details.
#
# It does NOT start anything. Bring the stack up first (real-provider run):
#   make up                 # redis
#   make run-ret            # retrieval (tool selection needs it)
#   export GROQ_API_KEY=...  # your key, in this shell only — never committed
#   ollama serve &           # or the Windows tray app; pull the model first:
#   ollama pull "$FLUX_BACKUP_MODEL"
# Then start THREE gateways (one per scenario), each a one-liner:
#   # 1) Groq primary:
#   FLUX_LISTEN_ADDR=:8080 FLUX_PROVIDERS="name=groq,wire=openai,url=https://api.groq.com/openai,model=$FLUX_PRIMARY_MODEL,key=GROQ_API_KEY;name=ollama,wire=anthropic,url=http://localhost:11434,model=$FLUX_BACKUP_MODEL" make run-gw
#   # 2) Ollama primary:
#   FLUX_LISTEN_ADDR=:8081 FLUX_PROVIDERS="name=ollama,wire=anthropic,url=http://localhost:11434,model=$FLUX_BACKUP_MODEL" make run-gw
#   # 3) Groq -> Ollama forced failover (Groq always 429s):
#   FLUX_LISTEN_ADDR=:8082 FLUX_CHAOS="groq:p429=1,retry_after_s=1" FLUX_PROVIDERS="name=groq,wire=openai,url=https://api.groq.com/openai,model=$FLUX_PRIMARY_MODEL,key=GROQ_API_KEY;name=ollama,wire=anthropic,url=http://localhost:11434,model=$FLUX_BACKUP_MODEL" make run-gw
set -euo pipefail

if [[ "${FLUX_SMOKE_REAL:-}" != "1" ]]; then
  echo "refusing to run: set FLUX_SMOKE_REAL=1 to make real-provider calls" >&2
  exit 2
fi

GW_GROQ="${FLUX_GW_GROQ:-http://localhost:8080}"
GW_OLLAMA="${FLUX_GW_OLLAMA:-http://localhost:8081}"
GW_FAILOVER="${FLUX_GW_FAILOVER:-http://localhost:8082}"
CLIENT_KEY="${FLUX_CLIENT_KEY:-devkey}"
BACKUP_MODEL="${FLUX_BACKUP_MODEL:-llama3.2:3b}"

# Synthetic prompt only — nothing real ever leaves the laptop for Groq/Gemini.
PROMPT='{"model":"flux","messages":[{"role":"user","content":"Reply with the single word: pong."}],"max_tokens":16,"stream":true}'

# Dry run: show the request count BEFORE any real call is made.
echo "=== DRY RUN ==="
echo "This will make 3 real upstream requests (1 Groq, 1 Ollama, 1 forced failover)."
echo "  1) POST ${GW_GROQ}/v1/chat/completions      -> expect X-Flux-Provider: groq"
echo "  2) POST ${GW_OLLAMA}/v1/chat/completions    -> expect X-Flux-Provider: ollama"
echo "  3) POST ${GW_FAILOVER}/v1/chat/completions  -> expect X-Flux-Provider: ollama, X-Flux-Failover: 1"
echo "Prompt (synthetic): ${PROMPT}"
echo

hit() { # name url
  local name="$1" url="$2" hdrs
  echo "=== ${name} :: ${url} ==="
  hdrs="$(curl -sS -D - -o /dev/null \
    -H "Authorization: Bearer ${CLIENT_KEY}" \
    -H "Content-Type: application/json" \
    --data-binary "${PROMPT}" \
    "${url}/v1/chat/completions" || true)"
  # Print only the X-Flux-* headers and the status line (no bodies, no secrets).
  echo "${hdrs}" | grep -iE '^HTTP/|^X-Flux-' || echo "(no response headers — is the gateway at ${url} up?)"
  echo
}

hit "Groq (primary)"        "${GW_GROQ}"
hit "Ollama (primary)"      "${GW_OLLAMA}"
hit "Failover Groq->Ollama" "${GW_FAILOVER}"

# One-line resource check (model + GPU/CPU split + VRAM used) with a verdict:
#   FAIL  context > 4096  OR  GPU share < 75%
#   WARN  75% <= GPU share < 100%   (expected on the 4 GB laptop: ~80%)
#   OK    GPU share == 100% and context <= 4096
echo "=== resource check ==="
echo "backup model: ${BACKUP_MODEL}"
if command -v ollama >/dev/null 2>&1; then
  PS="$(ollama ps 2>/dev/null || true)"
  echo "${PS}"
  LINE="$(echo "${PS}" | grep -iF "${BACKUP_MODEL}" | head -1 || true)"
  if [[ -z "${LINE}" ]]; then
    echo "resource check: UNKNOWN (model not shown by 'ollama ps' — is it loaded?)"
  else
    # GPU share: "NN%/MM% CPU/GPU" -> MM; "NN% GPU" -> NN; "NN% CPU" only -> 0.
    gpu=""
    if [[ "${LINE}" =~ [0-9]+%/([0-9]+)%[[:space:]]+CPU/GPU ]]; then gpu="${BASH_REMATCH[1]}"
    elif [[ "${LINE}" =~ ([0-9]+)%[[:space:]]+GPU ]]; then gpu="${BASH_REMATCH[1]}"
    elif [[ "${LINE}" =~ [0-9]+%[[:space:]]+CPU ]]; then gpu="0"; fi
    # Context: a standalone 3-6 digit integer (CONTEXT column; not the GB size).
    ctx="$(echo "${LINE}" | grep -oE '(^|[[:space:]])[0-9]{3,6}([[:space:]]|$)' | tr -d ' ' | tail -1 || true)"
    verdict="OK"
    [[ -n "${gpu}" && "${gpu}" -lt 100 ]] && verdict="WARN"
    [[ -n "${gpu}" && "${gpu}" -lt 75 ]] && verdict="FAIL(GPU<75%)"
    [[ -n "${ctx}" && "${ctx}" -gt 4096 ]] && verdict="FAIL(context>${ctx})"
    echo "resource check: ${verdict}  (GPU share: ${gpu:-?}%, context: ${ctx:-?})"
  fi
else
  echo "(ollama CLI not found; skipping 'ollama ps' — resource check UNKNOWN)"
fi
if command -v nvidia-smi >/dev/null 2>&1; then
  echo -n "VRAM used (MiB): "
  nvidia-smi --query-gpu=memory.used --format=csv,noheader || true
else
  echo "(nvidia-smi not found; skipping VRAM check)"
fi
