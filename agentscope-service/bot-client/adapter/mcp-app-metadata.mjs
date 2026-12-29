import { resolveGatewayBase } from "./control-plane-base.mjs";
import { createHash } from "node:crypto";

// MCP App metadata lives on the MCP server's tool definition (_meta.ui.resourceUri or
// _meta["ui/resourceUri"]), not in the text output of a tool call.

function object(value) {
  if (typeof value === "string") {
    try {
      value = JSON.parse(value);
    } catch {
      return null;
    }
  }
  return value && typeof value === "object" && !Array.isArray(value) ? value : null;
}

export function mcpAppResourceUri(metaValue) {
  const meta = object(metaValue);
  if (!meta) return "";
  const ui = object(meta.ui);
  const preferred = typeof ui?.resourceUri === "string" ? ui.resourceUri.trim() : "";
  const legacy = typeof meta["ui/resourceUri"] === "string" ? meta["ui/resourceUri"].trim() : "";
  const uri = preferred || legacy;
  if (!uri.startsWith("ui://")) return "";
  const visibility = ui?.visibility;
  if (typeof visibility === "string" && !visibility.toLowerCase().includes("app")) return "";
  if (Array.isArray(visibility) && !visibility.some((v) => String(v).toLowerCase() === "app")) return "";
  return uri;
}

export function eventMcpAppMeta(event) {
  for (const source of [event, object(event?.payload), object(event?.metadata), object(event?.frameworkMeta)]) {
    if (!source) continue;
    for (const candidate of [source._meta, source.meta]) {
      const uri = mcpAppResourceUri(candidate);
      if (uri) return { ui: { resourceUri: uri } };
    }
  }
  return null;
}

// Same matching rules as the data plane's ForkMcpAppService.resolve.
export function catalogMcpAppUri(catalog, toolName) {
  const name = String(toolName || "");
  if (!name.trim() || !Array.isArray(catalog?.servers)) return "";
  const servers = catalog.servers.filter((s) => s && typeof s.serverName === "string");
  let selected = servers;
  let remote = name;
  const sep = name.indexOf("__");
  if (sep > 0 && sep < name.length - 2) {
    const prefix = name.substring(0, sep);
    const server = servers.find((s) => s.serverName === prefix);
    if (server) {
      selected = [server];
      remote = name.substring(sep + 2);
    }
  }
  for (const server of selected) {
    for (const tool of Array.isArray(server.tools) ? server.tools : []) {
      if (!tool || typeof tool.name !== "string") continue;
      if (tool.name === remote || tool.name === name) {
        return mcpAppResourceUri(tool._meta || tool.meta);
      }
    }
  }
  return "";
}

export function createMcpAppMetadataEnricher({
  fetchImpl = (...args) => fetch(...args),
  baseUrl = () => resolveGatewayBase(),
  now = () => Date.now(),
  ttlMs = 30000,
  failureTtlMs = 5000,
  timeoutMs = 3000,
  maxEntries = 500,
} = {}) {
  const cache = new Map();

  function load(runtimeSessionId, token) {
    const digest = createHash("sha256").update(String(token || "")).digest("hex");
    const key = JSON.stringify([runtimeSessionId, digest]);
    const hit = cache.get(key);
    if (hit && hit.expires > now()) return hit.promise;

    const entry = { expires: now() + timeoutMs, promise: null };
    entry.promise = (async () => {
      try {
        const res = await fetchImpl(
          baseUrl() + "/api/sessions/" + encodeURIComponent(runtimeSessionId) + "/mcp-apps/catalog",
          {
            method: "GET",
            headers: { Authorization: "Bearer " + token, Accept: "application/json" },
            signal: AbortSignal.timeout(timeoutMs),
          },
        );
        if (!res.ok) {
          await res.arrayBuffer().catch(() => undefined);
          throw new Error("MCP App metadata unavailable");
        }
        const data = await res.json();
        if (!data || !Array.isArray(data.servers)) throw new Error("Invalid MCP App metadata");
        entry.expires = now() + (data.partial ? failureTtlMs : ttlMs);
        return data;
      } catch {
        entry.expires = now() + failureTtlMs;
        return null;
      }
    })();
    cache.delete(key);
    cache.set(key, entry);
    while (cache.size > maxEntries) cache.delete(cache.keys().next().value);
    return entry.promise;
  }

  return async function enrich(messages, token, getRuntimeSessionId) {
    try {
      const tools = [];
      for (const message of Array.isArray(messages) ? messages : []) {
        if (!message || message.role === "user" || message.name === "user") continue;
        for (const block of Array.isArray(message.content) ? message.content : []) {
          if (block?.type === "tool" && block.toolName && !mcpAppResourceUri(block._meta)) {
            tools.push(block);
          }
        }
      }
      if (tools.length === 0) return messages;
      const runtimeSessionId = await getRuntimeSessionId();
      if (!runtimeSessionId) return messages;
      const catalog = await load(runtimeSessionId, token);
      if (!catalog) return messages;
      for (const tool of tools) {
        const uri = catalogMcpAppUri(catalog, tool.toolName);
        if (uri) tool._meta = { ui: { resourceUri: uri } };
      }
    } catch {
      // MCP Apps are optional; keep the underlying conversation available.
    }
    return messages;
  };
}
