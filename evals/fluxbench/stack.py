"""Start/stop the gateway and mock as subprocesses for a mock bench run (STEP-16).

Chaos and offload live in gateway config, not a request header, so each scenario
condition needs its own gateway process; the runner uses this to bring one up
with the condition's env, run the agent, and tear it down. Infra (postgres +
redis) and the retrieval service are prerequisites, exactly as retrieval_eval
assumes — the bench does not manage those. Binaries are built once (go build) so
restarts are ~instant instead of a `go run` recompile each time.
"""
from __future__ import annotations

import contextlib
import os
import subprocess
import time
from pathlib import Path
from typing import Self

import httpx

GATEWAY_GO = Path(__file__).resolve().parents[2] / "gateway-go"
_BIN = Path(os.getenv("FLUX_BENCH_BIN_DIR",
                      str(Path(os.getenv("TEMP", "/tmp")) / "fluxbench-bin")))
_EXE = ".exe" if os.name == "nt" else ""

# Bench API keys -> role masks (developer=0, sre=1, admin=2, analyst=3 bits).
API_KEYS = "sk-developer:1,sk-sre:2,sk-admin:4,sk-analyst:8,sk-all:15"


def build_binaries() -> tuple[Path, Path]:
    """Build gateway + mockupstream once; return their paths."""
    _BIN.mkdir(parents=True, exist_ok=True)
    gw, mock = _BIN / f"gateway{_EXE}", _BIN / f"mockupstream{_EXE}"
    for out, pkg in ((gw, "./cmd/gateway"), (mock, "./cmd/mockupstream")):
        r = subprocess.run(["go", "build", "-o", str(out), pkg], check=False, cwd=GATEWAY_GO,
                           capture_output=True, text=True)
        if r.returncode != 0:
            raise RuntimeError(f"go build {pkg} failed:\n{r.stderr}")
    return gw, mock


def _wait(url: str, timeout: float = 20.0) -> bool:
    end = time.time() + timeout
    while time.time() < end:
        with contextlib.suppress(httpx.HTTPError, OSError):
            if httpx.get(url, timeout=1.0).status_code == 200:
                return True
        time.sleep(0.3)
    return False


class MockServer:
    """The mock upstream (OpenAI :8081 + Anthropic :8082) with a script dir."""

    def __init__(self, script_dir: Path, capture_dir: Path | None = None):
        self.script_dir = script_dir
        self.capture_dir = capture_dir  # test aid: dump forwarded bodies
        self.proc: subprocess.Popen | None = None

    def __enter__(self) -> Self:
        _, mock = build_binaries()
        env = {**os.environ, "FLUX_MOCK_SCRIPT_DIR": str(self.script_dir)}
        if self.capture_dir is not None:
            env["FLUX_MOCK_CAPTURE_DIR"] = str(self.capture_dir)
        self.proc = subprocess.Popen([str(mock)], env=env,
                                     stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        # The mock has no /healthz; a TCP connect to :8081 proving it listens.
        end = time.time() + 15
        while time.time() < end:
            with contextlib.suppress(OSError):
                httpx.get("http://127.0.0.1:8081/", timeout=1.0)
                break
            time.sleep(0.3)
        return self

    def __exit__(self, *exc) -> None:
        if self.proc:
            self.proc.terminate()
            with contextlib.suppress(subprocess.TimeoutExpired):
                self.proc.wait(timeout=5)


class GatewayStack:
    """A gateway process for one scenario condition (env = base + condition).

    When `log_path` is given, the gateway's JSON logs (stdout+stderr) are kept
    there instead of discarded, so an upstream failure in a real run is debuggable
    afterwards (per-condition). The gateway never logs request bodies or keys
    (gateway-go CLAUDE.md), so the file is safe to keep; the dir is gitignored.
    """

    def __init__(self, env: dict, base_url: str = "http://127.0.0.1:8080",
                 log_path: Path | str | None = None):
        self.env = env
        self.base_url = base_url
        self.log_path = Path(log_path) if log_path else None
        self.proc: subprocess.Popen | None = None
        self._log = None

    def __enter__(self) -> Self:
        gw, _ = build_binaries()
        env = {**os.environ, "FLUX_API_KEYS": API_KEYS, **self.env}
        if self.log_path is not None:
            self.log_path.parent.mkdir(parents=True, exist_ok=True)
            self._log = self.log_path.open("w", encoding="utf-8")
            out = err = self._log
        else:
            out = err = subprocess.DEVNULL
        self.proc = subprocess.Popen([str(gw)], env=env, stdout=out, stderr=err)
        if not _wait(f"{self.base_url}/readyz", timeout=25.0):
            self.__exit__(None, None, None)
            raise RuntimeError("gateway did not become ready (infra/retrieval up? ports free?)")
        return self

    def __exit__(self, *exc) -> None:
        if self.proc:
            self.proc.terminate()
            with contextlib.suppress(subprocess.TimeoutExpired):
                self.proc.wait(timeout=5)
            self.proc = None
        if self._log:
            self._log.close()
            self._log = None
