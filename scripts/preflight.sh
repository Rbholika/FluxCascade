#!/usr/bin/env bash
# FluxCascade preflight: run inside WSL2 from the repo folder.  bash preflight.sh
# Read-only: installs nothing, prints no secret values.
set -u
pass=0; warn=0; fail=0
ok()   { echo "  [OK]   $*"; pass=$((pass+1)); }
wn()   { echo "  [WARN] $*"; warn=$((warn+1)); }
bad()  { echo "  [FAIL] $*"; fail=$((fail+1)); }
ver_ge() { [ "$(printf '%s\n%s\n' "$2" "$1" | sort -V | head -1)" = "$2" ]; }

echo "== Toolchain"
if command -v go >/dev/null; then v=$(go version | grep -oE 'go[0-9.]+' | tr -d go)
  ver_ge "$v" 1.23 && ok "Go $v" || bad "Go $v (need >= 1.23)"; else bad "Go not installed"; fi
# Find a working Python: python3.12 (Linux), python (Windows), python3
PY=""
for c in python3.12 python python3; do   # Windows: "python"; skip the Microsoft Store stub that can't run
  if command -v "$c" >/dev/null 2>&1 && "$c" -c 'import sys' >/dev/null 2>&1; then PY=$(command -v "$c"); break; fi
done
if [ -n "$PY" ]; then v=$("$PY" -c 'import sys;print("%d.%d"%sys.version_info[:2])')
  ver_ge "$v" 3.12 && ok "Python $v ($PY)" || bad "Python $v (need >= 3.12: install python3.12 + python3.12-venv, see START-HERE)"
  "$PY" -m venv --help >/dev/null 2>&1 && ok "venv module available for $PY" || bad "venv missing for $PY (sudo apt install python3.12-venv)"
else bad "python3 not installed"; fi
for c in git make curl jq; do command -v $c >/dev/null && ok "$c" || bad "$c missing (sudo apt install $c)"; done

echo "== Docker"
if command -v docker >/dev/null; then
  docker info >/dev/null 2>&1 && ok "Docker daemon reachable" || bad "Docker daemon not reachable (start Docker Desktop, enable WSL integration)"
  docker compose version >/dev/null 2>&1 && ok "$(docker compose version --short 2>/dev/null | sed 's/^/compose /')" || bad "docker compose v2 missing"
else bad "docker CLI not found in WSL"; fi

echo "== Machine"
mem_gb=$(awk '/MemTotal/{printf "%d", $2/1024/1024}' /proc/meminfo)
[ "$mem_gb" -ge 7 ] && ok "WSL RAM ${mem_gb} GB" || wn "WSL RAM ${mem_gb} GB: keep only 'core' compose profile up; use a 1-2B Ollama model"
ok "CPU cores $(nproc)"
disk_gb=$(df -BG --output=avail . | tail -1 | tr -dc 0-9)
[ "$disk_gb" -ge 15 ] && ok "Free disk ${disk_gb} GB" || wn "Free disk ${disk_gb} GB (images + small model need ~10 GB)"
case "$(pwd)" in /mnt/*|/c/*|[A-Za-z]:*) wn "Repo is on the Windows filesystem ($(pwd)); move it under ~/ for fast Docker bind mounts";; *) ok "Repo on WSL filesystem";; esac
if command -v nvidia-smi >/dev/null && nvidia-smi -L >/dev/null 2>&1; then ok "GPU: $(nvidia-smi -L | head -1)"; else wn "No NVIDIA GPU visible: Ollama runs on CPU, stick to the smallest tool-capable model"; fi

echo "== Ollama (Anthropic-format backup provider)"
if curl -fsS -m 3 http://localhost:11434/api/version >/dev/null 2>&1; then
  v=$(curl -fsS -m 3 http://localhost:11434/api/version | grep -oE '[0-9]+\.[0-9]+\.[0-9]+' | head -1)
  ver_ge "$v" 0.14.0 && ok "Ollama $v (Anthropic Messages API supported from 0.14.0)" || bad "Ollama $v (need >= 0.14.0)"
else wn "Ollama not reachable on :11434 (install from ollama.com; needed from Day 4 only. If it runs on Windows, set networkingMode=mirrored in %UserProfile%\\.wslconfig so WSL sees it on localhost)"; fi

echo "== Ports (must be free)"
for p in 5432 6379 8080 8090 9090 16686 4317; do
  (exec 3<>/dev/tcp/127.0.0.1/$p) 2>/dev/null && wn "port $p already in use" || ok "port $p free"
done

echo "== Keys (presence only, values never printed)"
[ -f .env ] && set -a && . ./.env && set +a
for k in GROQ_API_KEY GEMINI_API_KEY; do [ -n "${!k:-}" ] && ok "$k set" || wn "$k not set (add to .env; mocks work without it)"; done
git check-ignore -q .env 2>/dev/null && ok ".env is git-ignored" || wn ".env not git-ignored yet (Step 0 adds it)"

echo; echo "Summary: $pass ok, $warn warn, $fail fail"
[ "$fail" -eq 0 ]