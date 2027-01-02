"""Mock MCP tools for the reference agent (STEP-15).

Deterministic functions over fixtures that stand in for real MCP servers, so the
benchmark loop runs offline, for free, and reproducibly (D7, D19). Write tools
mutate an in-memory world so tasks can assert a final state (D20: ground truth,
not an LLM judge). See registry.py.
"""
from .registry import REGISTRY, World, call_tool, tool_schemas, world_sql_has_rows

__all__ = ["REGISTRY", "World", "call_tool", "tool_schemas", "world_sql_has_rows"]
