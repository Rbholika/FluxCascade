"""Reference agent: a minimal tool-using loop that drives FluxCascade over HTTP
(D19). The same client runs every condition, so the only variable between a
baseline and a treatment is the gateway's strategy — "same agent, same tasks,
one variable."
"""
from .client import ChatResult, GatewayClient
from .loop import Task, TaskRun, load_task, run_task

__all__ = ["ChatResult", "GatewayClient", "Task", "TaskRun", "load_task", "run_task"]
