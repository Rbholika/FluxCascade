"""Result rows, provenance and file writing (STEP-16, docs/07 §7.4, §7.6).

Every row carries git_sha, config_hash, seed, upstream and the synthetic label so
a number can be traced to the exact code and config that produced it (D8). The
dirty-tree guard is the same contract retrieval_eval uses: a committed tree, or
the run is tagged "dirty" in both the rows and the filename so it can never pass
as a published result.
"""
from __future__ import annotations

import datetime as dt
import hashlib
import json
import subprocess
from pathlib import Path

from .agent.loop import TaskRun

RESULTS_DIR = Path(__file__).resolve().parents[1] / "results"
PUBLISHED_DIR = RESULTS_DIR / "published"


def git_sha() -> str:
    try:
        r = subprocess.run(["git", "rev-parse", "--short", "HEAD"], capture_output=True,
                           text=True, timeout=10, check=False)
        return r.stdout.strip() or "unknown"
    except (OSError, subprocess.SubprocessError):
        return "unknown"


def tree_dirty() -> bool:
    """True if tracked files have uncommitted changes. Ignored paths (results/)
    don't count — git status --porcelain already hides them."""
    r = subprocess.run(["git", "status", "--porcelain"], capture_output=True,
                       text=True, timeout=10, check=False)
    return bool(r.stdout.strip())


def config_hash(obj) -> str:
    """sha256 of a canonically-serialized config object (sorted keys), so the same
    resolved scenario config always hashes the same (reproducibility, §7.6)."""
    blob = json.dumps(obj, sort_keys=True, separators=(",", ":")).encode("utf-8")
    return "sha256-" + hashlib.sha256(blob).hexdigest()[:12]


def now_iso() -> str:
    return dt.datetime.now(dt.UTC).isoformat()


def result_row(run: TaskRun, *, scenario: str, cfg_hash: str, seed: int, sha: str,
               ts: str, condition: str = "", dirty: bool = False,
               backup_cache: str | None = None, chaos_injected: bool = False) -> dict:
    """Build a §7.4 result row from a reference-agent TaskRun. Token counts are
    mock tokens when upstream == mock (labeled by the upstream field)."""
    lat = run.latency_ms_per_turn
    row: dict = {
        "ts": ts, "git_sha": sha, "scenario": scenario, "config_hash": cfg_hash,
        "seed": seed, "upstream": run.upstream, "synthetic": True,
        "item_id": run.task_id, "strategy": run.strategy, "condition": condition,
        "turns": run.turns,
        "input_tokens": run.input_tokens, "output_tokens": run.output_tokens,
        "cached_input_tokens": run.cached_input_tokens,
        "temperature": run.temperature,  # sampling temp sent upstream (real runs pin 0)
        "list_price_usd": None,  # TBD until cited prices are pasted (V14)
        "latency_ms": {"p_turn": lat, "retrieval": {}},
        # Per-turn instrumentation aligned 1:1 with latency_ms.p_turn (STEP-21), so a
        # slow turn can be read against that turn's output length / deref / upstream
        # attempts — the row-level token totals are task SUMS and can't be.
        "per_turn": {"output_tokens": run.output_tokens_per_turn,
                     "deref_hops": run.deref_hops_per_turn,
                     "upstream_calls": run.upstream_calls_per_turn,
                     "tool_calls": run.tool_calls_per_turn},  # {name, arguments} per call
        "failover": {"happened": run.failover_happened, "from": None, "to": run.failover_to,
                     "backup_cache": backup_cache,
                     "tax": {"tokens": 0, "ms": 0, "usd": None, "dropped_blocks": 0}},
        "tools_sent": run.tools_sent, "prefix_changes": run.prefix_changes,
        "offloaded_bytes": run.offloaded_bytes, "deref_hops": run.deref_hops,
        "success": run.success, "assertion_failures": run.assertion_failures,
        "final_answer": run.answer,  # the model's final text (auditability; synthetic data only)
        "assertion_results": run.assertion_results,  # per-assertion {assertion, passed}
        "unauthorized_visible": 0,  # enforced in-gateway; measured by M10 in retrieval-ablation
        "rate_limited": run.rate_limited,  # excluded from M2/M6 with a count (§7.2)
        "ctx_risk": run.ctx_risk,  # Ollama prompt left no room for max_tokens: excluded (§7.5)
        "truncated_output": run.truncated_output,  # finish_reason=length: excluded with a count
        "errors": run.errors,
        "f1": run.f1, "f1_equiv": run.f1_equiv,
        "precision": run.precision, "recall": run.recall,
        "tool_calls_made": run.tool_calls_made,
    }
    if chaos_injected:
        # Marks an injected-chaos row so a forced 429 is never mistaken for a genuine
        # provider rate limit when scoring (analyze._rate_limited_excluded, STEP-21).
        row["chaos_injected"] = True
    if dirty:
        row["dirty"] = True
    return row


def write_rows(rows: list[dict], *, scenario: str, sha: str, ts: str, dirty: bool) -> Path:
    """Write rows to results/<date>_<scenario>_<sha>.jsonl (dirty-tagged if dirty)."""
    RESULTS_DIR.mkdir(exist_ok=True)
    suffix = f"{sha}-dirty" if dirty else sha
    out = RESULTS_DIR / f"{ts[:10]}_{scenario}_{suffix}.jsonl"
    out.write_text("\n".join(json.dumps(r) for r in rows) + "\n", encoding="utf-8")
    return out
