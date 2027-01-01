"""Scenario definitions, loaded and resolved from config/scenarios.yaml (STEP-16).

A Scenario is a list of conditions; each condition fully resolves to the gateway
env + provider set + chaos string the runner needs, so the runner carries no
scenario-specific logic. resolved_config() is what we hash into every row.
"""
from __future__ import annotations

from dataclasses import dataclass, field
from pathlib import Path

import yaml

CONFIG_PATH = Path(__file__).resolve().parents[1] / "config" / "scenarios.yaml"
TASKS_DIR = Path(__file__).resolve().parents[1] / "data" / "tasks"


@dataclass
class Condition:
    name: str
    strategy: str
    env: dict = field(default_factory=dict)       # gateway FLUX_* for this condition
    providers: str = "single"                      # key into defaults.providers
    chaos: str = ""                                # FLUX_CHAOS string


@dataclass
class Scenario:
    name: str
    kind: str                                      # agent | retrieval | failover_tax | meta | real
    upstream: str
    metrics: list[str]
    conditions: list[Condition] = field(default_factory=list)
    seed: int = 42
    repeats: int = 1
    tasks_glob: str = "*"
    includes: list[str] = field(default_factory=list)
    # failover_tax / real extras
    strategy: str = "per_task"
    providers: str = "failover"
    chaos: str = ""
    backup_cache: list[str] = field(default_factory=list)
    provider: str = ""
    model: str = ""
    backup: str = ""          # real failover target provider (e.g. ollama), from limits.yaml
    # ttft_trace extras (Part C): a fixed count of synthetic prompts, a fraction
    # with a unique (cold) prefix, the rest with one shared (warm) prefix. The prefix
    # is sized to clear the provider's implicit-cache minimum so "warm" can actually
    # be cache-warm (knob; see docs/08 VERIFY V15).
    requests: int = 200
    cold_frac: float = 0.5
    prefix_tokens: int = 2048
    raw: dict = field(default_factory=dict)


def _load_doc(path: Path | str = CONFIG_PATH) -> dict:
    return yaml.safe_load(Path(path).read_text(encoding="utf-8"))


def provider_sets(path: Path | str = CONFIG_PATH) -> dict:
    return _load_doc(path)["defaults"]["providers"]


def base_env(path: Path | str = CONFIG_PATH) -> dict:
    return dict(_load_doc(path)["defaults"].get("base_env", {}))


def load(name: str, path: Path | str = CONFIG_PATH) -> Scenario:
    doc = _load_doc(path)
    defaults = doc["defaults"]
    scn = doc["scenarios"].get(name)
    if scn is None:
        raise KeyError(f"unknown scenario {name!r}; known: {list(doc['scenarios'])}")
    conds = [Condition(name=c["name"], strategy=c.get("strategy", "per_task"),
                       env=dict(c.get("env", {})), providers=c.get("providers", "single"),
                       chaos=c.get("chaos", ""))
             for c in scn.get("conditions", [])]
    return Scenario(
        name=name, kind=scn["kind"], upstream=scn.get("upstream", "mock"),
        metrics=list(scn.get("metrics", [])), conditions=conds,
        seed=int(scn.get("seed", defaults["seed"])),
        repeats=int(scn.get("repeats", defaults["repeats"])),
        tasks_glob=scn.get("tasks", defaults["tasks"]),
        includes=list(scn.get("includes", [])),
        strategy=scn.get("strategy", "per_task"), providers=scn.get("providers", "failover"),
        chaos=scn.get("chaos", ""), backup_cache=list(scn.get("backup_cache", [])),
        provider=scn.get("provider", ""), model=scn.get("model", ""),
        backup=scn.get("backup", ""),
        requests=int(scn.get("requests", 200)), cold_frac=float(scn.get("cold_frac", 0.5)),
        prefix_tokens=int(scn.get("prefix_tokens", 2048)),
        raw=scn,
    )


def list_names(path: Path | str = CONFIG_PATH) -> list[str]:
    return list(_load_doc(path)["scenarios"])


def task_paths(scn: Scenario) -> list[Path]:
    return sorted(TASKS_DIR.glob(f"{scn.tasks_glob}.json"))


def resolved_config(scn: Scenario) -> dict:
    """The exact, hashable config that produced a run (reproducibility, §7.6)."""
    return {"scenario": scn.name, "kind": scn.kind, "upstream": scn.upstream,
            "seed": scn.seed, "repeats": scn.repeats, "tasks_glob": scn.tasks_glob,
            "conditions": [vars(c) for c in scn.conditions],
            "strategy": scn.strategy, "providers": scn.providers, "chaos": scn.chaos,
            "backup_cache": scn.backup_cache, "provider": scn.provider, "model": scn.model,
            "requests": scn.requests, "cold_frac": scn.cold_frac, "prefix_tokens": scn.prefix_tokens}
