"""Generate the benchmark query set with the eval LLM (STEP-06 Part C).

Each query is a natural-language user request mapped to 1-2 gold tools (real
tool ids). We show the model a window of the catalog (real tools + some
distractors as decoys) and ask for requests whose gold tools are REAL ids, so
distractors act as hard negatives. Output: evals/data/queries.jsonl.

Only public tool-catalog text is sent to the free tier — never Ritwik's logs,
code or personal data (docs/08 §8.2). gold tools are validated to exist; invalid
rows are dropped and counted.

VERIFY V2 (Gemini REST), confirmed 2026-12-30:
  POST https://generativelanguage.googleapis.com/v1beta/models/{model}:generateContent
  auth header 'x-goog-api-key'; body {"contents":[{"parts":[{"text":...}]}],
  "generationConfig":{"responseMimeType":"application/json"}}; text at
  candidates[0].content.parts[0].text; usageMetadata.cachedContentTokenCount.
  https://aistudio.google.com/api-reference/generate-content/generate-content
NOTE: free-tier model ids rotate (docs/08 §8.2). models.list on 2026-12-30 showed
gemini-2.0-flash retired; config uses the newest stable non-lite Flash model
(gemini-3.8-flash) as the GENERATOR. Bias guard (docs/07 §7.2): M2 (tool-selection
F1) must be scored with a DIFFERENT model (or Groq), never the generator, so the
benchmark does not reward queries a model wrote for itself.

The generator model id + date are recorded in a metadata line (kind="meta") at the
top of queries.jsonl. Readers skip any line without gold_tools. Network/parse
failures are retried once per batch; a second failure on the same batch aborts the
run (429s honour Retry-After and do not count as the hard failure).

Run:  python -m fluxbench.datasets.gen_queries --dry-run   # planned request count, no call
      python -m fluxbench.datasets.gen_queries             # calls the LLM (budget-guarded)
"""
from __future__ import annotations

import argparse
import json
import math
import os
import subprocess
import time
from collections import Counter
from datetime import UTC, datetime
from pathlib import Path
from typing import Literal

import httpx
import yaml
from pydantic import BaseModel, ConfigDict, Field, ValidationError, field_validator

from . import catalog, distractors

CONFIG_PATH = distractors.CONFIG_PATH
QUERIES_PATH = catalog.DATA_DIR / "queries.jsonl"
DISTRACTORS_PATH = distractors.OUT_PATH
REPO_ROOT = catalog.DATA_DIR.parents[1]
GEMINI_URL = "https://generativelanguage.googleapis.com/v1beta/models/{model}:generateContent"

QTYPES = ("paraphrase", "keyword", "multi_step", "hard_negative")


class QueryRow(BaseModel):
    """One benchmark query. gold_tools are qualified real ids (server__name)."""
    model_config = ConfigDict(extra="forbid")
    id: str
    query: str = Field(min_length=3)
    gold_tools: list[str] = Field(min_length=1, max_length=2)
    type: Literal["paraphrase", "keyword", "multi_step", "hard_negative"] = "paraphrase"
    synthetic: bool = True
    human_checked: bool = False
    human_agrees: bool | None = None

    @field_validator("gold_tools")
    @classmethod
    def _non_empty(cls, v: list[str]) -> list[str]:
        if any(not t.strip() for t in v):
            raise ValueError("gold_tools entries must be non-empty")
        return v


# ----- config / budget -----------------------------------------------------

def _qcfg(path: Path | str = CONFIG_PATH) -> dict:
    return yaml.safe_load(Path(path).read_text(encoding="utf-8"))["queries"]


def planned_requests(target: int, batch_size: int) -> int:
    return math.ceil(target / batch_size)


def max_real_requests(qcfg: dict) -> int:
    env = os.environ.get("FLUX_BENCH_MAX_REAL_REQUESTS")
    return int(env) if env else int(qcfg["max_real_requests"])


# ----- secrets (never echoed) ----------------------------------------------

def load_api_key(name: str = "GEMINI_API_KEY") -> str | None:
    """Return the key from the process env, else parse it from the repo .env
    (a dotenv mechanism Ritwik authorized). Never printed or logged."""
    if os.environ.get(name):
        return os.environ[name]
    env = REPO_ROOT / ".env"
    if env.exists():
        for line in env.read_text(encoding="utf-8").splitlines():
            line = line.strip()
            if line.startswith(f"{name}=") and not line.startswith("#"):
                val = line.split("=", 1)[1].strip().strip('"').strip("'")
                return val or None
    return None


# ----- prompt / parsing -----------------------------------------------------

def _catalog_window(reals, dis_tools, start: int, size: int, n_decoys: int):
    """A window of real tools (gold candidates) plus a few distractor decoys."""
    window = reals[start:start + size]
    decoys = dis_tools[(start * n_decoys) % max(1, len(dis_tools)):][:n_decoys] if dis_tools else []
    return window, decoys


def build_prompt(window, decoys, batch: int) -> str:
    def line(tool_id, name, desc):
        return f"- id={tool_id} | {name}: {desc[:160]}"
    real_lines = [line(t.id, t.name, t.description) for t in window]
    decoy_lines = [line(d["qualified_name"], d["name"], d["description"]) for d in decoys]
    return (
        "You write evaluation queries for a tool-retrieval benchmark.\n"
        f"Write exactly {batch} DISTINCT natural-language user requests. Each must be "
        "satisfiable by 1-2 of the REAL tools listed below.\n"
        "Vary the style across these types: paraphrase (reworded intent), keyword "
        "(terse keywords), multi_step (needs two tools), hard_negative (a decoy tool "
        "looks right but the gold tool is a REAL one).\n"
        "Return ONLY a JSON array; each item: "
        '{"query": str, "gold_tools": [real id strings], "type": one of '
        '["paraphrase","keyword","multi_step","hard_negative"]}.\n'
        "gold_tools MUST be ids from the REAL TOOLS list (never a decoy id).\n\n"
        "REAL TOOLS:\n" + "\n".join(real_lines) + "\n\n"
        "DECOYS (never use as gold):\n" + "\n".join(decoy_lines) + "\n"
    )


def _extract_text(resp_json: dict) -> str:
    return resp_json["candidates"][0]["content"]["parts"][0]["text"]


def provider_error_summary(resp: httpx.Response) -> str:
    """A one-line "HTTP <status>: <message>" from the response BODY only — never
    headers, and never the api key (the key is sent in a request header and is
    never echoed in a response body). Lets a caller tell provider overload from a
    genuine request problem. Falsy/unparseable body -> just the status."""
    msg = ""
    try:
        data = resp.json()
        err = data.get("error") if isinstance(data, dict) else None
        if isinstance(err, dict):
            msg = str(err.get("message") or err.get("status") or "")
        elif isinstance(err, str):
            msg = err
    except (ValueError, TypeError):
        msg = ""
    if not msg:
        msg = " ".join((resp.text or "").split())[:200]
    return f"HTTP {resp.status_code}: {msg}" if msg else f"HTTP {resp.status_code}"


def call_gemini(client: httpx.Client, model: str, api_key: str, prompt: str,
                timeout: float = 60.0) -> dict:
    """POST one prompt to Gemini. `timeout` is the per-request read timeout; the
    default (60s) is unchanged for existing callers. A caller that sends long
    prompts under provider load may raise it (gen_tasks uses 180s). NOTE: a
    timed-out request may already have reached the provider and so may still count
    against its daily quota, and it always counts against our runtime budget."""
    url = GEMINI_URL.format(model=model)
    body = {
        "contents": [{"parts": [{"text": prompt}]}],
        "generationConfig": {"responseMimeType": "application/json"},
    }
    # Key travels in a header, not the URL, so it never lands in logs.
    r = client.post(url, headers={"x-goog-api-key": api_key}, json=body, timeout=timeout)
    if r.status_code == 429:
        retry = r.headers.get("retry-after")
        raise RateLimited(float(retry) if retry else None, provider_error_summary(r))
    if r.status_code in (401, 403):
        raise PolicyError(f"auth/policy error {r.status_code}")  # never retried
    r.raise_for_status()
    return r.json()


class RateLimited(Exception):
    def __init__(self, retry_after: float | None, message: str = ""):
        super().__init__(message or "rate limited")
        self.retry_after = retry_after
        self.message = message or f"HTTP 429 (retry-after {retry_after})"


class PolicyError(Exception):
    pass


# ----- main -----------------------------------------------------------------

def _git_sha() -> str:
    try:
        out = subprocess.run(["git", "rev-parse", "--short", "HEAD"], cwd=REPO_ROOT,
                             capture_output=True, text=True, timeout=10, check=False)
        return out.stdout.strip() or "unknown"
    except (OSError, subprocess.SubprocessError):
        return "unknown"


def _fetch_batch(client: httpx.Client, model: str, api_key: str, prompt: str,
                 budget: int, calls: list[int]) -> list:
    """One batch request, retried once on a hard failure, aborting on the second.
    429s honour Retry-After and are not the hard failure (capped to avoid a loop).
    Auth/policy errors (401/403) never retry. `calls` holds the running request
    count so the budget is checked before every HTTP request actually sent."""
    hard_fails = 0
    rl_waits = 0
    while True:
        if calls[0] >= budget:
            raise RuntimeError(f"request budget {budget} reached before target")
        try:
            calls[0] += 1
            resp = call_gemini(client, model, api_key, prompt)
            items = json.loads(_extract_text(resp))
            return items if isinstance(items, list) else []
        except PolicyError:
            raise  # never retried
        except RateLimited as e:
            rl_waits += 1
            if rl_waits > 3:
                raise RuntimeError("too many 429s on one batch; aborting") from e
            time.sleep(e.retry_after or 5.0)
        except (httpx.HTTPError, KeyError, json.JSONDecodeError) as e:
            hard_fails += 1
            if hard_fails >= 2:
                raise RuntimeError(f"batch failed twice ({type(e).__name__}); aborting") from e
            time.sleep(2.0)


def generate(argv_out: Path, model: str, target: int, batch: int,
             reals, dis_tools, api_key: str, budget: int, meta: dict) -> dict:
    real_ids = {t.id for t in reals}
    rows: list[QueryRow] = []
    dropped = 0
    calls = [0]
    n = len(reals)
    with httpx.Client() as client:
        start = 0
        while len(rows) < target:
            window, decoys = _catalog_window(reals, dis_tools, start % n, batch, n_decoys=3)
            prompt = build_prompt(window, decoys, batch)
            items = _fetch_batch(client, model, api_key, prompt, budget, calls)
            for it in items:
                if not isinstance(it, dict):
                    dropped += 1
                    continue
                # gold must be REAL ids only; a decoy id or unknown id drops the row.
                gold = [g for g in it.get("gold_tools", []) if g in real_ids]
                if not gold or len(gold) > 2:
                    dropped += 1
                    continue
                try:
                    rows.append(QueryRow(id=f"q{len(rows)+1:04d}", query=it["query"],
                                         gold_tools=gold[:2], type=it.get("type", "paraphrase")))
                except (ValidationError, KeyError, TypeError):
                    dropped += 1
            start += batch
    rows = rows[:target]
    mix = dict(Counter(r.type for r in rows))
    meta = {**meta, "kind": "meta", "count": len(rows), "type_mix": mix}
    lines = [json.dumps(meta)] + [r.model_dump_json() for r in rows]
    argv_out.write_text("\n".join(lines) + "\n", encoding="utf-8")
    return {"written": len(rows), "dropped": dropped, "calls": calls[0], "mix": mix}


def main(argv: list[str] | None = None) -> int:
    ap = argparse.ArgumentParser(description="Generate the benchmark query set.")
    ap.add_argument("--dry-run", action="store_true", help="print planned request count, do not call")
    ap.add_argument("--config", default=str(CONFIG_PATH))
    ap.add_argument("--out", default=str(QUERIES_PATH))
    args = ap.parse_args(argv)

    qcfg = _qcfg(args.config)
    target, batch = int(qcfg["target"]), int(qcfg["batch_size"])
    model = qcfg["model"]
    planned = planned_requests(target, batch)
    budget = max_real_requests(qcfg)

    if args.dry_run:
        ok = planned <= budget
        print(f"DRY RUN: target={target} queries, batch_size={batch} -> planned LLM requests={planned}")
        print(f"budget (FLUX_BENCH_MAX_REAL_REQUESTS or config)={budget} -> {'OK' if ok else 'EXCEEDS BUDGET (would abort)'}")
        print(f"model={model} (confirm free-tier availability before the real run)")
        return 0 if ok else 1

    if planned > budget:
        print(f"ABORT: planned {planned} > budget {budget}")
        return 1
    api_key = load_api_key("GEMINI_API_KEY")
    if not api_key:
        print("ABORT: GEMINI_API_KEY not visible to the process; set it or add it to .env, then retry.")
        return 1
    reals = catalog.load_real_tools()
    dis_tools = json.loads(DISTRACTORS_PATH.read_text(encoding="utf-8"))["tools"] if DISTRACTORS_PATH.exists() else []
    full_cfg = yaml.safe_load(Path(args.config).read_text(encoding="utf-8"))
    meta = {
        "generator_model": model,
        "generated_at": datetime.now(UTC).strftime("%Y-%m-%d"),
        "git_sha": _git_sha(),
        "seed": int(full_cfg.get("seed", 0)),
        "catalog_real": len(reals),
        "synthetic": True,
        "note": "Synthetic queries from catalog text only. Bias guard (docs/07 "
                "§7.2): M2 must be scored with a different model, never the generator.",
    }
    res = generate(Path(args.out), model, target, batch, reals, dis_tools, api_key, budget, meta)
    mix = ", ".join(f"{k}={v}" for k, v in sorted(res["mix"].items()))
    print(f"wrote {res['written']} queries ({res['dropped']} dropped as invalid gold) "
          f"in {res['calls']} LLM calls -> {args.out}")
    print(f"generator model: {model} ({meta['generated_at']})")
    print(f"type mix: {mix}")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
