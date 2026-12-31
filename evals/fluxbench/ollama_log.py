"""Parse an Ollama (llama.cpp server) verbose log into per-request timings and pair
them, in order, with the real-failover-tax result rows (STEP-17, M7).

We only read numbers llama.cpp itself prints — nothing is invented (D8). Per
`/v1/messages` request, from its `slot ... | task N |` block, we take:
  * n_tokens     - "new prompt, ... task.n_tokens = N" (prompt length the server saw)
  * cached       - the FIRST "cached n_tokens = C" after that line. That first value
                   is the KV prefix genuinely reused from an earlier prompt; the
                   later "cached n_tokens = ..." lines are just the running count as
                   the server processes the prompt in 512-token batches.
  * prompt_eval_ms / prompt_eval_tokens - "prompt eval time = MS ms / T tokens"
  * eval_ms / eval_tokens               - "eval time = MS ms / T tokens"

The first request in a failover-tax run is the throwaway warm-up (loads the model);
the next 12 are the measured rows (6 tasks x {cold, warm}) in file order. pairing
asserts the cold/warm cache signal the log must show, and fails loudly otherwise so
a mis-aligned log can never be reported as valid M7 data.
"""
from __future__ import annotations

import re
from dataclasses import dataclass
from pathlib import Path

_NEW = re.compile(r"new prompt,.*?task\.n_tokens\s*=\s*(\d+)")
_CACHED = re.compile(r"cached n_tokens\s*=\s*(\d+)")
_PEVAL = re.compile(r"prompt eval time\s*=\s*([\d.]+)\s*ms\s*/\s*(\d+)\s*tokens")
_EVAL = re.compile(r"(?<!prompt )eval time\s*=\s*([\d.]+)\s*ms\s*/\s*(\d+)\s*tokens")

COLD_CACHE_MAX = 32  # a cold prompt reuses only the few shared BOS/template tokens


@dataclass
class Request:
    n_tokens: int
    cached: int | None = None
    prompt_eval_ms: float | None = None
    prompt_eval_tokens: int | None = None
    eval_ms: float | None = None
    eval_tokens: int | None = None


def parse(text: str) -> list[Request]:
    """Every `/v1/messages` request in the log, in order. A request starts at its
    'new prompt' line and runs until the next one (or EOF)."""
    reqs: list[Request] = []
    cur: Request | None = None
    for line in text.splitlines():
        m = _NEW.search(line)
        if m:
            cur = Request(n_tokens=int(m.group(1)))
            reqs.append(cur)
            continue
        if cur is None:
            continue
        if cur.cached is None:
            c = _CACHED.search(line)
            if c:
                cur.cached = int(c.group(1))
        if "prompt eval time" in line:
            pm = _PEVAL.search(line)
            if pm:
                cur.prompt_eval_ms, cur.prompt_eval_tokens = float(pm.group(1)), int(pm.group(2))
        elif "eval time" in line:
            em = _EVAL.search(line)
            if em:
                cur.eval_ms, cur.eval_tokens = float(em.group(1)), int(em.group(2))
    return reqs


def parse_file(path: str | Path) -> list[Request]:
    return parse(Path(path).read_text(encoding="utf-8", errors="replace"))


def pair_with_rows(reqs: list[Request], rows: list[dict]) -> list[tuple[dict, Request]]:
    """Pair the measured requests (all but the first warm-up) with the result rows in
    order, and assert the cold/warm cache signal. Raises if the counts don't line up
    or the signal is wrong, so a bad pairing is never silently reported (D8)."""
    if not reqs:
        raise ValueError("ollama log has no /v1/messages requests")
    measured = reqs[1:]  # drop the throwaway warm-up (first request loads the model)
    if len(measured) != len(rows):
        raise ValueError(
            f"ollama log has {len(measured)} measured requests (after warm-up) "
            f"but {len(rows)} result rows — refusing to pair")
    pairs: list[tuple[dict, Request]] = []
    for i, (row, req) in enumerate(zip(rows, measured, strict=True)):
        state = row.get("failover", {}).get("backup_cache")
        if req.cached is None:
            raise ValueError(f"row {i} ({row.get('item_id')}): no 'cached n_tokens' in its log block")
        if state == "cold" and req.cached > COLD_CACHE_MAX:
            raise AssertionError(
                f"row {i} ({row.get('item_id')}) is cold but cached={req.cached} > {COLD_CACHE_MAX}: "
                f"the backup had already seen this prefix — cold reading is invalid")
        if state == "warm" and req.cached < req.n_tokens - 1:
            raise AssertionError(
                f"row {i} ({row.get('item_id')}) is warm but cached={req.cached} < "
                f"n_tokens-1={req.n_tokens - 1}: the prefix was not reused — warm reading is invalid")
        pairs.append((row, req))
    return pairs
