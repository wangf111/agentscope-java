// Decide whether a tool block has an MCP App UI before calling mcp-apps/resolve.
// Only explicit MCP App metadata enables the request. Tool names and tool output text
// are never used to guess whether a tool has an App.

function object(value: unknown): Record<string, unknown> | null {
  return value && typeof value === "object" && !Array.isArray(value)
    ? (value as Record<string, unknown>)
    : null;
}

export function mcpAppResourceUri(tool: unknown): string {
  const block = object(tool);
  if (!block) return "";
  const structuredOutput = object(block.toolOutput);
  const candidates = [block._meta, block.meta, structuredOutput?._meta, structuredOutput?.meta];
  for (const candidate of candidates) {
    const meta = object(candidate);
    if (!meta) continue;
    const ui = object(meta.ui);
    const preferred = typeof ui?.resourceUri === "string" ? ui.resourceUri.trim() : "";
    const legacy = typeof meta["ui/resourceUri"] === "string" ? meta["ui/resourceUri"].trim() : "";
    const uri = preferred || legacy;
    if (!uri.startsWith("ui://")) continue;
    const visibility = ui?.visibility;
    if (typeof visibility === "string" && !visibility.toLowerCase().includes("app")) continue;
    if (Array.isArray(visibility) && !visibility.some((v) => String(v).toLowerCase() === "app")) continue;
    return uri;
  }
  return "";
}

export function shouldResolveMcpApp(tool: unknown): boolean {
  const block = object(tool);
  return Boolean(block && typeof block.toolName === "string" && block.toolName.trim() && mcpAppResourceUri(block));
}

export function catalogMcpAppUri(catalog: any, toolName: string): string {
  const name = String(toolName || "");
  if (!name.trim() || !Array.isArray(catalog?.servers)) return "";
  const servers = catalog.servers.filter((s: any) => s && typeof s.serverName === "string");
  let selected = servers;
  let remote = name;
  const sep = name.indexOf("__");
  if (sep > 0 && sep < name.length - 2) {
    const prefix = name.substring(0, sep);
    const server = servers.find((s: any) => s.serverName === prefix);
    if (server) {
      selected = [server];
      remote = name.substring(sep + 2);
    }
  }
  for (const server of selected) {
    for (const tool of Array.isArray(server.tools) ? server.tools : []) {
      if (!tool || typeof tool.name !== "string") continue;
      if (tool.name === remote || tool.name === name) {
        return mcpAppResourceUri({ toolName: tool.name, _meta: tool._meta || tool.meta });
      }
    }
  }
  return "";
}

export function enrichMessagesWithMcpApps(messages: any[], catalog: any): any[] {
  if (!catalog) return messages;
  return (messages || []).map((msg) => {
    if (!Array.isArray(msg?.content)) return msg;
    let changed = false;
    const content = msg.content.map((block: any) => {
      if (block?.type !== "tool" || !block.toolName || mcpAppResourceUri(block)) return block;
      const uri = catalogMcpAppUri(catalog, block.toolName);
      if (!uri) return block;
      changed = true;
      return { ...block, _meta: { ui: { resourceUri: uri } } };
    });
    return changed ? { ...msg, content } : msg;
  });
}
