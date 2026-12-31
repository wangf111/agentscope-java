"""Sandbox tool channel: discover and call the current session's authorized tools."""

from __future__ import annotations

import json
import os
import urllib.error
import urllib.request
from typing import Any, Dict, List, Optional


def list_tools() -> List[Dict[str, Any]]:
    payload = _request("GET", "/api/sandbox/tools")
    if isinstance(payload, dict):
        tools = payload.get("tools")
        if isinstance(tools, list):
            return tools
    return []


def get_tool(tool_name: str, tools: Optional[List[Dict[str, Any]]] = None) -> Dict[str, Any]:
    catalog = tools if tools is not None else list_tools()
    for item in catalog:
        name = str(item.get("name") or "")
        remote = str(item.get("remoteName") or "")
        if tool_name in (name, remote):
            return item
    raise RuntimeError(f"当前会话找不到工具：{tool_name}")


def call_tool(tool_name: str, arguments: Optional[Dict[str, Any]] = None) -> Any:
    return _request(
        "POST",
        "/api/sandbox/tools/call",
        {"tool_name": tool_name, "arguments": arguments or {}},
    )


def _request(method: str, path: str, body: Optional[Dict[str, Any]] = None) -> Any:
    proxy = os.environ.get("AGENTSCOPE_TOOL_PROXY_URL", "").rstrip("/")
    token = os.environ.get("AGENTSCOPE_TOOL_TOKEN", "")
    if not proxy or not token:
        raise RuntimeError("沙箱未配置工具调用通道")
    data = None
    headers = {"X-Agentscope-Sandbox-Token": token}
    if body is not None:
        data = json.dumps(body, ensure_ascii=False).encode("utf-8")
        headers["Content-Type"] = "application/json; charset=utf-8"
    request = urllib.request.Request(proxy + path, data=data, method=method, headers=headers)
    try:
        with urllib.request.urlopen(request, timeout=120) as response:
            text = response.read().decode("utf-8")
    except urllib.error.HTTPError as ex:
        detail = ex.read().decode("utf-8", errors="replace")
        raise RuntimeError(f"工具调用失败 HTTP {ex.code}: {detail}") from ex
    if not text:
        return {}
    try:
        return json.loads(text)
    except json.JSONDecodeError:
        return {"text": text}
