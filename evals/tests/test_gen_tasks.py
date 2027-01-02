"""Robustness tests for scripts/gen_tasks.py generation (no real calls).

A mocked httpx transport returns a scripted sequence of HTTP statuses so we can
exercise: transient retry (503/429 then 200), retry exhaustion (3x503) keeping
earlier batches, budget exhaustion mid-retry, --resume skipping finished batches,
and fail-fast on a non-429 4xx. Sleep is stubbed so tests are instant.
"""
from __future__ import annotations

import json
import shutil
import subprocess
from pathlib import Path

import httpx
import pytest
import scripts.gen_tasks as gt
import scripts.validate_tasks as vt
from fluxbench import taskgen


class _FakeProc:
    def __init__(self, stdout: str):
        self.stdout = stdout

DEV = taskgen.load_dev_tasks()
MODEL = gt.DEFAULT_MODEL
OK_BODY = {"candidates": [{"content": {"parts": [{"text": "[]"}]}}]}


def scripted_client(statuses: list[int]) -> httpx.Client:
    seq = iter(statuses)

    def handler(_request: httpx.Request) -> httpx.Response:
        code = next(seq)
        if code == 200:
            return httpx.Response(200, json=OK_BODY)
        headers = {"retry-after": "1"} if code == 429 else {}
        return httpx.Response(code, json={"error": "boom"}, headers=headers)

    return httpx.Client(transport=httpx.MockTransport(handler))


def _gen(out, statuses, budget, *, resume=False):
    with scripted_client(statuses) as client:
        return gt.generate(out, MODEL, DEV, budget, client=client,
                           sleep=lambda *_a, **_k: None, api_key="test", resume=resume)


def _progress(out):
    return json.loads(gt._progress_path(out).read_text(encoding="utf-8"))


def test_503_then_200_succeeds(tmp_path):
    out = tmp_path / "cand.jsonl"
    # batch 1: 503 then 200; batches 2-6: 200 each  => 7 calls, all 6 complete
    res = _gen(out, [503, 200, 200, 200, 200, 200, 200], budget=20)
    assert res["completed"] == [0, 1, 2, 3, 4, 5]
    assert res["calls"] == 7
    assert _progress(out)["completed_batches"] == [0, 1, 2, 3, 4, 5]


def test_429_then_200_succeeds(tmp_path):
    out = tmp_path / "cand.jsonl"
    res = _gen(out, [429, 200, 200, 200, 200, 200, 200], budget=20)
    assert res["completed"] == [0, 1, 2, 3, 4, 5] and res["calls"] == 7


def test_three_503_stops_with_earlier_batches_kept(tmp_path):
    out = tmp_path / "cand.jsonl"
    # batch 1 ok; batch 2 fails 3x503
    with pytest.raises(gt.BatchFailed, match="after 3 attempts"):
        _gen(out, [200, 503, 503, 503], budget=20)
    prog = _progress(out)
    assert prog["completed_batches"] == [0]   # batch 1 persisted
    assert prog["calls"] == 4                  # 1 (ok) + 3 (failed retries)


def test_budget_exhaustion_mid_retry_stops_cleanly(tmp_path):
    out = tmp_path / "cand.jsonl"
    # budget 2: batch 1 burns 2 attempts on 503, the 3rd attempt hits the cap
    with pytest.raises(gt.BudgetExhausted, match="budget 2"):
        _gen(out, [503, 503, 503], budget=2)
    prog = _progress(out)
    assert prog["completed_batches"] == []     # nothing finished
    assert prog["calls"] == 2                   # never exceeded the budget


def test_resume_skips_completed_batches(tmp_path):
    out = tmp_path / "cand.jsonl"
    # run A: batches 1-2 ok, batch 3 fails 3x503
    with pytest.raises(gt.BatchFailed):
        _gen(out, [200, 200, 503, 503, 503], budget=20)
    assert _progress(out)["completed_batches"] == [0, 1]
    calls_a = _progress(out)["calls"]
    # run B: resume; only batches 3-6 should be called (4 x 200)
    res = _gen(out, [200, 200, 200, 200], budget=20, resume=True)
    assert res["completed"] == [0, 1, 2, 3, 4, 5]
    assert res["calls"] == calls_a + 4          # running total carried across the resume


def test_resume_refuses_when_model_differs(tmp_path):
    out = tmp_path / "cand.jsonl"
    with pytest.raises(gt.BatchFailed):
        _gen(out, [200, 503, 503, 503], budget=20)   # completes batch 0, then fails
    with scripted_client([200, 200, 200, 200, 200]) as client, \
            pytest.raises(gt.BatchFailed, match="resume refused"):
        gt.generate(out, "some-other-model", DEV, 20, client=client,
                    sleep=lambda *_a, **_k: None, api_key="test", resume=True)


def test_non_429_4xx_fails_fast(tmp_path):
    out = tmp_path / "cand.jsonl"
    with pytest.raises(gt.BatchFailed, match="non-429 4xx"):
        _gen(out, [400], budget=20)
    assert _progress(out)["calls"] == 1          # one attempt, no retry
    assert _progress(out)["completed_batches"] == []


# --- E41 (1): dirty-tree check ignores ONLY the candidates dir -----------------

def test_dirty_check_ignores_candidates_dir(monkeypatch):
    porcelain = ("?? evals/tasks/candidates/2027-01-02_abc.jsonl\n"
                 " M evals/tasks/candidates/2027-01-02_abc.progress.json\n")
    monkeypatch.setattr(gt.subprocess, "run", lambda *a, **k: _FakeProc(porcelain))
    assert gt._dirty_outside_candidates() is False      # a resume is not blocked by its own output


def test_dirty_check_flags_changes_elsewhere(monkeypatch):
    porcelain = " M evals/scripts/gen_tasks.py\n?? evals/tasks/candidates/x.jsonl\n"
    monkeypatch.setattr(gt.subprocess, "run", lambda *a, **k: _FakeProc(porcelain))
    assert gt._dirty_outside_candidates() is True       # code changes still abort


def test_dirty_check_clean_tree(monkeypatch):
    monkeypatch.setattr(gt.subprocess, "run", lambda *a, **k: _FakeProc(""))
    assert gt._dirty_outside_candidates() is False


# --- E42: plain --porcelain collapses an untracked dir; -uall is what saves us --

def test_dirty_check_collapsed_untracked_dir_would_flag(monkeypatch):
    # Plain `git status --porcelain` emits ONE collapsed entry for a fully-untracked
    # evals/tasks/ tree: `?? evals/tasks/`. It does NOT start with the candidates
    # prefix, so the guard wrongly flags the tree — the E42 bug. The real call uses
    # --untracked-files=all, which lists each file under candidates/ individually.
    monkeypatch.setattr(gt.subprocess, "run", lambda *a, **k: _FakeProc("?? evals/tasks/\n"))
    assert gt._dirty_outside_candidates() is True


@pytest.mark.skipif(shutil.which("git") is None, reason="git not on PATH")
def test_dirty_check_against_real_git(tmp_path, monkeypatch):
    repo = tmp_path / "repo"
    (repo / "evals" / "tasks" / "candidates").mkdir(parents=True)
    tracked = repo / "keep.txt"
    tracked.write_text("hi\n", encoding="utf-8")

    def git(*args):
        subprocess.run(["git", *args], cwd=repo, check=True, capture_output=True, text=True)

    git("init", "-q")
    git("config", "user.email", "t@example.com")
    git("config", "user.name", "t")
    git("add", "keep.txt")
    git("commit", "-q", "-m", "init")
    # Fully-untracked candidates dir: plain --porcelain would collapse it to
    # `?? evals/tasks/`; -uall (the real call) expands it to the file below.
    (repo / "evals" / "tasks" / "candidates" / "x.jsonl").write_text("{}\n", encoding="utf-8")
    monkeypatch.chdir(repo)
    assert gt._dirty_outside_candidates() is False    # candidates-only -> clean, resume allowed

    tracked.write_text("changed\n", encoding="utf-8")
    assert gt._dirty_outside_candidates() is True     # a tracked change still aborts


# --- E41 (3): the provider's status + message is surfaced on a transient error -

def test_transient_error_message_is_printed(tmp_path, capsys):
    out = tmp_path / "cand.jsonl"
    _gen(out, [503, 200, 200, 200, 200, 200, 200], budget=20)
    err = capsys.readouterr().err
    assert "HTTP 503: boom" in err                       # status + body message, no headers/key


# --- E41 (2): validate_tasks on an empty / meta-only file fails loudly ---------

def test_validate_empty_file_fails_no_sheet(tmp_path):
    p = tmp_path / "empty.jsonl"
    p.write_text("", encoding="utf-8")
    assert vt.main([str(p)]) == 2
    assert not p.with_suffix(".review.md").exists()
    assert not p.with_suffix(".review.csv").exists()


def test_validate_meta_only_file_fails_no_sheet(tmp_path):
    p = tmp_path / "meta.jsonl"
    p.write_text(json.dumps({"kind": "meta", "note": "x"}) + "\n", encoding="utf-8")
    assert vt.main([str(p)]) == 2
    assert not p.with_suffix(".review.md").exists()


# --- regeneration by task id (--replace) --------------------------------------

def _orig_file(tmp_path) -> Path:
    # Two tasks in the SAME slot (github-official/medium) + one in another slot.
    rows = [
        {"kind": "meta", "note": "orig"},
        {"id": "a", "server": "github-official", "difficulty": "medium"},
        {"id": "b", "server": "github-official", "difficulty": "medium"},
        {"id": "c", "server": "memory", "difficulty": "hard"},
    ]
    p = tmp_path / "orig.jsonl"
    p.write_text("\n".join(json.dumps(r) for r in rows) + "\n", encoding="utf-8")
    return p


def test_slots_from_ids_and_unknown_refused(tmp_path):
    orig = gt._load_candidate_tasks(_orig_file(tmp_path))
    assert gt._slots_from_ids(orig, ["a"]) == [("github-official", "medium")]
    with pytest.raises(gt.BatchFailed, match="not in the original"):
        gt._slots_from_ids(orig, ["zzz"])


def test_replace_keeps_other_same_slot_task_in_do_not_dup(tmp_path, capsys, monkeypatch):
    monkeypatch.delenv("FLUX_BENCH_MAX_REAL_REQUESTS", raising=False)
    orig = _orig_file(tmp_path)
    rc = gt.main(["--replace", "a", "--from", str(orig), "--reason", "a=near-dup of b"])
    out = capsys.readouterr().out
    assert rc == 0
    assert "planned LLM requests = 1" in out
    assert "replace a  (github-official/medium)  reason: near-dup of b" in out
    # b (same slot) and c are KEPT in the do-not-duplicate list, not regenerated
    assert "kept in do-not-duplicate: 2 task(s)" in out


def test_parse_reasons_per_id_and_default():
    assert gt._parse_reasons(["a=dup", "fallback"], ["a", "b"]) == {"a": "dup", "b": "fallback"}


def test_build_prompt_states_first_tool_server_rule():
    p = gt.build_prompt([("memory", "hard")], DEV, gt._catalog_ids())
    assert "expected_tool_calls[0]" in p and "primary server" in p


def test_build_prompt_includes_fixture_data_and_rules():
    p = gt.build_prompt([("sqlite", "easy")], DEV, gt._catalog_ids())
    assert "FIXTURE DATA" in p
    assert "API returns 500 on /orders" in p          # a real seeded sqlite ticket row
    assert "auth/token.go" in p                        # a file that exists (verbatim)
    assert "NEVER invent data" in p                    # the generation rule
    assert "never reorder tools artificially" in p     # the primary-server rule


def _regen_file(tmp_path) -> Path:
    rows = [{"kind": "meta", "regeneration_of": ["orig.jsonl"]},
            {"id": "r1", "server": "slack", "difficulty": "medium"}]
    p = tmp_path / "regen.jsonl"
    p.write_text("\n".join(json.dumps(r) for r in rows) + "\n", encoding="utf-8")
    return p


def test_replace_across_two_files_counts_distinct_slots(tmp_path, capsys, monkeypatch):
    monkeypatch.delenv("FLUX_BENCH_MAX_REAL_REQUESTS", raising=False)
    orig = _orig_file(tmp_path)        # a,b = github-official/medium ; c = memory/hard
    regen = _regen_file(tmp_path)      # r1 = slack/medium
    rc = gt.main(["--replace", "a,b,c,r1", "--from", str(orig), "--from", str(regen)])
    out = capsys.readouterr().out
    assert rc == 0
    assert "from 2 file(s)" in out                       # --from repeatable, both sources
    assert "slots (distinct server/difficulty): 3" in out  # {gh/med, memory/hard, slack/med}
    assert "planned LLM requests = 1" in out             # 4 tasks <= one batch of 4
    assert "kept in do-not-duplicate: 0 task(s)" in out  # all four replaced


def _regen_file_with_replaced(tmp_path) -> Path:
    # A regeneration that ALREADY replaced original id "a": meta records it, and r1
    # fills a/b's slot. Re-replacing "a" now would double-regenerate the slot.
    rows = [{"kind": "meta", "regeneration_of": ["orig.jsonl"],
             "replaced_ids": ["a"], "reasons": {"a": "near-dup"}},
            {"id": "r1", "server": "github-official", "difficulty": "medium"}]
    p = tmp_path / "regen2.jsonl"
    p.write_text("\n".join(json.dumps(r) for r in rows) + "\n", encoding="utf-8")
    return p


def test_superseded_ids_reads_regen_meta(tmp_path):
    regen = _regen_file_with_replaced(tmp_path)
    assert gt._superseded_ids([regen]) == {"a": regen.name}
    assert gt._superseded_ids([_orig_file(tmp_path)]) == {}   # an original records none


def test_replace_refuses_id_already_superseded_by_regen(tmp_path, capsys):
    orig = _orig_file(tmp_path)                 # a,b = gh/medium ; c = memory/hard
    regen = _regen_file_with_replaced(tmp_path)  # already replaced "a" with r1
    rc = gt.main(["--replace", "a", "--from", str(orig), "--from", str(regen)])
    out = capsys.readouterr().out
    assert rc == 1
    assert "ABORT" in out and "already superseded" in out
    assert "regen2.jsonl" in out                # names the covering regen file
    assert "replace THAT task" in out           # tells the user to replace the regen task


def test_replace_allows_the_regen_task_itself(tmp_path, capsys, monkeypatch):
    # Replacing r1 (the regeneration's OWN task) is fine — it is not superseded.
    monkeypatch.delenv("FLUX_BENCH_MAX_REAL_REQUESTS", raising=False)
    orig = _orig_file(tmp_path)
    regen = _regen_file_with_replaced(tmp_path)
    rc = gt.main(["--replace", "r1", "--from", str(orig), "--from", str(regen)])
    out = capsys.readouterr().out
    assert rc == 0
    assert "ABORT" not in out
    assert "planned LLM requests = 1" in out
    # Exact-quota line present; "a" is excluded as superseded-by-regen.
    assert "superseded-by-regen task(s) excluded" in out


def test_regeneration_writes_separate_file_with_meta(tmp_path):
    out = tmp_path / "regen.jsonl"
    slots = [("memory", "hard"), ("slack", "medium")]
    meta_extra = {"regeneration_of": "orig.jsonl", "replaced_ids": ["x", "y"],
                  "reasons": {"x": "failed", "y": "failed"},
                  "regenerated_slots": ["memory/hard", "slack/medium"], "kept_from_original": 22}
    with scripted_client([200]) as client:       # exactly one batch -> one request
        res = gt.generate(out, MODEL, DEV, 20, bs=gt.batches(slots),
                          fingerprint=gt._quota_fingerprint(slots), meta_extra=meta_extra,
                          client=client, sleep=lambda *_a, **_k: None, api_key="test")
    assert res["batches"] == 1 and res["calls"] == 1
    meta = json.loads(out.read_text(encoding="utf-8").splitlines()[0])
    assert meta["regeneration_of"] == "orig.jsonl"
    assert meta["replaced_ids"] == ["x", "y"]
    assert meta["kept_from_original"] == 22
