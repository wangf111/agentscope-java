import { getToken } from "./api";

async function readJson<T>(res: Response, fallback: string): Promise<T> {
  if (!res.ok) {
    const text = await res.text();
    throw new Error(text || fallback);
  }
  return (await res.json()) as T;
}

function headers(json = false): Headers {
  const next = new Headers();
  const token = getToken();
  if (token) next.set("Authorization", `Bearer ${token}`);
  if (json) next.set("Content-Type", "application/json");
  return next;
}

export type ForkMcpAppResolution = {
  supported: boolean;
  toolName?: string;
  serverName?: string;
  remoteToolName?: string;
  resourceUri?: string;
};

export async function loadForkMcpAppCatalog(sessionId: string): Promise<any | null> {
  try {
    const res = await fetch(`/api/sessions/${encodeURIComponent(sessionId)}/mcp-apps/catalog`, {
      headers: headers(),
    });
    if (!res.ok) return null;
    return await res.json();
  } catch {
    return null;
  }
}

export async function resolveForkMcpApp(sessionId: string, toolName: string): Promise<ForkMcpAppResolution> {
  const params = new URLSearchParams({ toolName });
  try {
    const res = await fetch(`/api/sessions/${encodeURIComponent(sessionId)}/mcp-apps/resolve?${params}`, {
      headers: headers(),
    });
    if (!res.ok) return { supported: false, toolName };
    const data = await readJson<ForkMcpAppResolution>(res, "Failed to resolve MCP App");
    return data && typeof data === "object" ? data : { supported: false, toolName };
  } catch {
    return { supported: false, toolName };
  }
}

export async function readForkMcpAppResource(sessionId: string, serverName: string, uri: string) {
  const params = new URLSearchParams({ serverName, uri });
  const res = await fetch(`/api/sessions/${encodeURIComponent(sessionId)}/mcp-apps/resource?${params}`, {
    headers: headers(),
  });
  return readJson<{ html: string; resourceDomains?: string[]; connectDomains?: string[] }>(
    res,
    "Failed to load MCP App",
  );
}

export async function callForkMcpAppRpc(
  sessionId: string,
  serverName: string,
  method: string,
  params?: unknown,
) {
  const res = await fetch(`/api/sessions/${encodeURIComponent(sessionId)}/mcp-apps/rpc`, {
    method: "POST",
    headers: headers(true),
    body: JSON.stringify({ serverName, method, params: params ?? {} }),
  });
  return readJson<unknown>(res, "MCP App request failed");
}
