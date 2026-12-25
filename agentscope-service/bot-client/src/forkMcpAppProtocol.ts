export const FORK_MCP_APP_PROTOCOL = "2025-11-21";

export interface JsonRpcMessage {
  jsonrpc?: string;
  id?: string | number | null;
  method?: string;
  params?: unknown;
  result?: unknown;
  error?: { code?: number; message?: string };
}

export function parseJsonValue(value: unknown): unknown {
  if (typeof value !== "string") return value;
  const trimmed = value.trim();
  if (!trimmed) return value;
  try {
    return JSON.parse(trimmed);
  } catch {
    return value;
  }
}

export function parseToolArguments(input: unknown): Record<string, unknown> {
  const parsed = parseJsonValue(input);
  if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) {
    return parsed as Record<string, unknown>;
  }
  return {};
}

export function toCallToolResult(output: unknown): Record<string, unknown> {
  const parsed = parseJsonValue(output);
  const text = typeof output === "string" ? output : JSON.stringify(parsed ?? "");
  const result: Record<string, unknown> = {
    content: [{ type: "text", text }],
  };
  if (parsed && typeof parsed === "object") {
    result.structuredContent = parsed;
  }
  return result;
}

export function initializeResult(toolName: string, remoteToolName: string): Record<string, unknown> {
  return {
    protocolVersion: FORK_MCP_APP_PROTOCOL,
    hostInfo: { name: "agentscope-bot-client", version: "1.0.0" },
    hostCapabilities: {
      openLinks: {},
      serverTools: {},
      serverResources: {},
      logging: {},
    },
    hostContext: {
      theme: "light",
      displayMode: "inline",
      availableDisplayModes: ["inline"],
      locale: typeof navigator === "undefined" ? "zh-CN" : navigator.language,
      platform: "web",
      toolInfo: {
        id: toolName,
        tool: { name: remoteToolName || toolName, inputSchema: { type: "object" } },
      },
    },
  };
}

export function injectMcpAppCsp(
  html: string,
  resourceDomains: string[] = [],
  connectDomains: string[] = [],
): string {
  const resources = unique(["https://esm.sh", ...resourceDomains]);
  const connects = unique(["https://esm.sh", ...connectDomains]);
  const csp = [
    "default-src 'none'",
    `script-src 'unsafe-inline' 'unsafe-eval' blob: ${resources.join(" ")}`,
    `style-src 'unsafe-inline' ${resources.join(" ")}`,
    `img-src data: blob: ${resources.join(" ")}`,
    `font-src data: ${resources.join(" ")}`,
    `connect-src ${connects.join(" ")}`,
    "frame-src 'none'",
  ].join("; ");
  const tag = `<meta http-equiv="Content-Security-Policy" content="${csp}">`;
  if (/<head[^>]*>/i.test(html)) {
    return html.replace(/<head[^>]*>/i, (match) => `${match}${tag}`);
  }
  return `${tag}${html}`;
}

export function isJsonRpcMessage(value: unknown): value is JsonRpcMessage {
  return !!value && typeof value === "object" && ("method" in value || "id" in value || "result" in value);
}

function unique(values: string[]): string[] {
  return [...new Set(values.map((value) => value.trim()).filter(Boolean))];
}
