"""Unit tests for the Ollama-log parser (STEP-17, M7)."""
from __future__ import annotations

import pytest
from fluxbench import ollama_log

# A trimmed two-request snippet in the llama.cpp server format: a warm-up, then one
# measured COLD request (reuses only 28 tokens of the prefix).
SNIPPET = """\
slot launch_slot_: id  0 | task 0 | processing task, is_child = 0
slot   operator(): id  0 | task 0 | new prompt, n_ctx_slot = 4096, n_keep = 4, task.n_tokens = 1284
slot   operator(): id  0 | task 0 | cached n_tokens = 0, memory_seq_rm [0, end)
slot   operator(): id  0 | task 0 | cached n_tokens = 512, memory_seq_rm [512, end)
slot print_timing: id  0 | task 0 | prompt eval time =     758.75 ms /  1284 tokens (    0.59 ms per token)
slot print_timing: id  0 | task 0 |        eval time =     839.22 ms /    40 tokens (   21.52 ms per token)
[GIN] 2027/01/01 - 03:46:07 | 200 |    6.9395464s |       127.0.0.1 | POST     "/v1/messages"
slot launch_slot_: id  0 | task 43 | processing task, is_child = 0
slot   operator(): id  0 | task 43 | new prompt, n_ctx_slot = 4096, n_keep = 4, task.n_tokens = 1212
slot   operator(): id  0 | task 43 | cached n_tokens = 28, memory_seq_rm [28, end)
slot   operator(): id  0 | task 43 | cached n_tokens = 540, memory_seq_rm [540, end)
slot print_timing: id  0 | task 43 | prompt eval time =    1172.45 ms /  1197 tokens (    0.98 ms per token)
slot print_timing: id  0 | task 43 |        eval time =     733.13 ms /    26 tokens (   29.33 ms per token)
[GIN] 2027/01/01 - 03:46:17 | 200 |    2.0633426s |       127.0.0.1 | POST     "/v1/messages"
"""


def test_parse_extracts_per_request_fields():
    reqs = ollama_log.parse(SNIPPET)
    assert len(reqs) == 2
    warmup, cold = reqs
    assert warmup.n_tokens == 1284
    assert warmup.cached == 0                 # FIRST cached value, not the running fill (512)
    assert warmup.prompt_eval_ms == pytest.approx(758.75)
    assert warmup.eval_ms == pytest.approx(839.22) and warmup.eval_tokens == 40
    assert cold.n_tokens == 1212
    assert cold.cached == 28                   # FIRST cached value (28), not 540
    assert cold.prompt_eval_ms == pytest.approx(1172.45)
    assert cold.prompt_eval_tokens == 1197


def test_prompt_eval_not_confused_with_eval():
    # "prompt eval time" and "eval time" differ; the parser must not cross them.
    req = ollama_log.parse(SNIPPET)[0]
    assert req.prompt_eval_ms != req.eval_ms


def test_pair_asserts_cold_cache():
    reqs = ollama_log.parse(SNIPPET)  # [warmup, cold]
    rows = [{"item_id": "t1", "failover": {"backup_cache": "cold"}}]
    (row, req), = ollama_log.pair_with_rows(reqs, rows)
    assert req.cached == 28 and row["item_id"] == "t1"


def test_pair_rejects_cold_with_warm_cache():
    # A "cold" row whose log block shows the whole prefix cached is invalid.
    warm_as_cold = SNIPPET.replace("task.n_tokens = 1212", "task.n_tokens = 1212") \
        .replace("cached n_tokens = 28,", "cached n_tokens = 1211,")
    reqs = ollama_log.parse(warm_as_cold)
    rows = [{"item_id": "t1", "failover": {"backup_cache": "cold"}}]
    with pytest.raises(AssertionError):
        ollama_log.pair_with_rows(reqs, rows)


def test_pair_rejects_count_mismatch():
    reqs = ollama_log.parse(SNIPPET)  # 1 measured request after warm-up
    rows = [{"item_id": "a", "failover": {"backup_cache": "cold"}},
            {"item_id": "b", "failover": {"backup_cache": "warm"}}]
    with pytest.raises(ValueError):
        ollama_log.pair_with_rows(reqs, rows)
