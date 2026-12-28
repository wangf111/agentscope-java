// Decide whether a tool block may have an MCP App UI before calling mcp-apps/resolve.
// Built-in tools have no MCP server prefix and must not probe the resolve endpoint.
// Prefixed MCP tools use "server__tool". Unprefixed names that are not built-ins are still probed,
// so a real MCP App that is exposed without a prefix continues to render.

const BUILTIN_TOOLS = new Set([
  "delegate_to_bot",
  "list_available_bots",
  "check_delegations",
  "cancel_delegation",
  "user_memory_search",
  "ask_user_question",
  "read_file",
  "write_file",
  "edit_file",
  "list_files",
  "glob_files",
  "grep_files",
  "bash",
  "execute",
  "memory_search",
  "memory_get",
  "memory_save",
  "session_search",
  "session_list",
  "session_history",
  "task_output",
  "task_cancel",
  "task_list",
  "wait_async_results",
  "agent_send",
  "agent_list",
  "agent_spawn",
  "web_search",
  "web_fetch",
  "load_skill_through_path",
]);

export function shouldResolveMcpApp(toolName: string | undefined | null): boolean {
  const name = String(toolName || "").trim();
  if (!name) return false;
  const sep = name.indexOf("__");
  if (sep > 0 && sep < name.length - 2) return true;
  if (BUILTIN_TOOLS.has(name)) return false;
  return true;
}

export function isUnmatchedMcpAppError(message: string | undefined | null): boolean {
  const text = String(message || "").toLowerCase();
  return text.includes("404") || text.includes("page not found") || text.includes("not found");
}
