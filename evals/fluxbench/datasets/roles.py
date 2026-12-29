"""RBAC role-mask assignment from the YAML rule table (D13).

Policy is data: a tool's role_mask comes from its name (verb/sensitivity) and
server domain, by the rules in evals/config/role_rules.yaml. Used for both real
tools (at seed time) and distractors, so masks are consistent across the catalog.
"""
from __future__ import annotations

from dataclasses import dataclass
from pathlib import Path

import yaml

# evals/fluxbench/datasets/roles.py -> parents[2] == evals/
DEFAULT_RULES_PATH = Path(__file__).resolve().parents[2] / "config" / "role_rules.yaml"


@dataclass(frozen=True)
class RoleRules:
    role_bits: dict[str, int]
    admin_sees_all: bool
    verb_rules: list[dict]
    default_roles: list[str]
    analyst_data_servers: frozenset[str]
    analyst_read_verbs: tuple[str, ...]

    @property
    def admin_bit(self) -> int:
        return self.role_bits["admin"]

    @property
    def analyst_bit(self) -> int:
        return self.role_bits["analyst"]


def load_rules(path: Path | str = DEFAULT_RULES_PATH) -> RoleRules:
    data = yaml.safe_load(Path(path).read_text(encoding="utf-8"))
    analyst = data.get("analyst", {})
    return RoleRules(
        role_bits=data["roles"],
        admin_sees_all=bool(data.get("admin_sees_all", True)),
        verb_rules=data["verb_rules"],
        default_roles=data["default_roles"],
        analyst_data_servers=frozenset(analyst.get("data_servers", [])),
        analyst_read_verbs=tuple(analyst.get("read_verbs", [])),
    )


def role_mask(tool_name: str, server_id: str, rules: RoleRules) -> int:
    """Return the bigint role mask for a tool. Always non-zero (admin sees all),
    which also satisfies the DB CHECK (role_mask <> 0)."""
    lname = tool_name.lower()
    mask = 0
    if rules.admin_sees_all:
        mask |= 1 << rules.admin_bit

    # First matching verb rule wins; otherwise the default.
    chosen: list[str] | None = None
    for rule in rules.verb_rules:
        if any(tok in lname for tok in rule["match_any"]):
            chosen = rule["roles"]
            break
    if chosen is None:
        chosen = rules.default_roles
    for role in chosen:
        mask |= 1 << rules.role_bits[role]

    # Analyst only sees read/query tools on data/observability/search servers.
    if server_id in rules.analyst_data_servers and any(
        tok in lname for tok in rules.analyst_read_verbs
    ):
        mask |= 1 << rules.analyst_bit

    return mask
