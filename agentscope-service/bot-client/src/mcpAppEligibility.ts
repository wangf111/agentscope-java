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
