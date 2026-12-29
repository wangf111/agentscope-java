import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { callForkMcpAppRpc, readForkMcpAppResource, resolveForkMcpApp } from "./forkMcpApps";
import { mcpAppResourceUri, shouldResolveMcpApp } from "./mcpAppEligibility";
import {
  initializeResult,
  injectMcpAppCsp,
  isJsonRpcMessage,
  parseToolArguments,
  toCallToolResult,
  type JsonRpcMessage,
} from "./forkMcpAppProtocol";

export function ForkMcpAppHost({
  sessionId,
  toolName,
  toolInput,
  toolOutput,
  _meta,
}: {
  sessionId?: string;
  toolName: string;
  toolInput?: unknown;
  toolOutput?: unknown;
  _meta?: McpAppMeta;
}) {
  const iframeRef = useRef<HTMLIFrameElement | null>(null);
  const initializedRef = useRef(false);
  const [html, setHtml] = useState<string | null>(null);
  const [serverName, setServerName] = useState("");
  const [remoteToolName, setRemoteToolName] = useState(toolName);
  const [height, setHeight] = useState(560);
  const [loading, setLoading] = useState(false);
  const [supported, setSupported] = useState(false);
  const [frameSrc, setFrameSrc] = useState<string | undefined>(undefined);

  const appResourceUri = mcpAppResourceUri({ _meta, toolOutput });
  useEffect(() => {
    setHtml(null);
    setSupported(false);
    setLoading(false);
    if (!sessionId || !appResourceUri) return;
    let cancelled = false;
    initializedRef.current = false;
    void (async () => {
      try {
        const resolved = await resolveForkMcpApp(sessionId, toolName);
        if (cancelled || !resolved.supported || !resolved.serverName || !resolved.resourceUri) return;
        setSupported(true);
        setLoading(true);
        const resource = await readForkMcpAppResource(sessionId, resolved.serverName, resolved.resourceUri);
        if (cancelled) return;
        if (!resource?.html) {
          setSupported(false);
          return;
        }
        setServerName(resolved.serverName);
        setRemoteToolName(resolved.remoteToolName || toolName);
        setHtml(injectMcpAppCsp(resource.html, resource.resourceDomains, resource.connectDomains));
      } catch {
        // Optional MCP App: fall back silently to the regular tool output.
        if (!cancelled) {
          setSupported(false);
          setHtml(null);
        }
      } finally {
        if (!cancelled) setLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [sessionId, toolName, appResourceUri]);

  useLayoutEffect(() => {
    if (!sessionId || !html || !serverName) {
      setFrameSrc(undefined);
      return;
    }
    const iframe = iframeRef.current;
    if (!iframe) return;

    const post = (message: unknown) => {
      iframe.contentWindow?.postMessage(message, "*");
    };
    const reply = (id: JsonRpcMessage["id"], result: unknown) => {
      if (id === undefined || id === null) return;
      post({ jsonrpc: "2.0", id, result });
    };
    const fail = (id: JsonRpcMessage["id"], message: string) => {
      if (id === undefined || id === null) return;
      post({ jsonrpc: "2.0", id, error: { code: -32000, message } });
    };
    const sendToolPayload = () => {
      post({
        jsonrpc: "2.0",
        method: "ui/notifications/tool-input",
        params: { arguments: parseToolArguments(toolInput) },
      });
      if (toolOutput !== undefined) {
        post({
          jsonrpc: "2.0",
          method: "ui/notifications/tool-result",
          params: toCallToolResult(toolOutput),
        });
      }
    };
    const onMessage = (event: MessageEvent) => {
      if (event.source !== iframe.contentWindow || !isJsonRpcMessage(event.data)) return;
      const message = event.data;
      const method = message.method;
      if (!method) return;
      if (method === "ui/initialize") {
        reply(message.id, initializeResult(toolName, remoteToolName));
        return;
      }
      if (method === "ui/notifications/initialized") {
        initializedRef.current = true;
        sendToolPayload();
        return;
      }
      if (method === "ui/notifications/size-changed") {
        const params = (message.params || {}) as { height?: number };
        if (typeof params.height === "number" && params.height > 0) {
          setHeight(Math.min(Math.max(params.height, 240), 1200));
        }
        return;
      }
      if (method === "ui/open-link") {
        const url = String(((message.params || {}) as { url?: string }).url || "");
        if (/^https?:\/\//i.test(url)) window.open(url, "_blank", "noopener,noreferrer");
        reply(message.id, {});
        return;
      }
      if (method === "ping") {
        reply(message.id, {});
        return;
      }
      if (method === "tools/call" || method === "tools/list" || method === "resources/read" || method === "resources/list") {
        void callForkMcpAppRpc(sessionId, serverName, method, message.params)
          .then((result) => reply(message.id, result))
          .catch((err) => fail(message.id, err instanceof Error ? err.message : String(err)));
      }
    };

    window.addEventListener("message", onMessage);
    setFrameSrc(html);
    return () => window.removeEventListener("message", onMessage);
  }, [html, remoteToolName, serverName, sessionId, toolInput, toolName, toolOutput]);

  if (!sessionId || !appResourceUri || !supported) return null;
  if (loading) return <div className="mcp-app-status">正在打开表单…</div>;
  if (!html) return null;

  return (
    <div className="mcp-app-host">
      <iframe
        ref={iframeRef}
        title={toolName}
        sandbox="allow-scripts allow-forms allow-popups"
        srcDoc={frameSrc}
        style={{ height }}
      />
    </div>
  );
}

export type McpAppMeta = Record<string, unknown>;

export function toolBlocks(content: unknown): Array<{
  toolName: string;
  toolInput?: unknown;
  toolOutput?: unknown;
  _meta?: McpAppMeta;
}> {
  if (!Array.isArray(content)) return [];
  return content
    .filter((block) => block && typeof block === "object" && block.type === "tool" && block.toolName)
    .map((block) => {
      const toolName = String(block.toolName);
      const uri = shouldResolveMcpApp({ ...block, toolName }) ? mcpAppResourceUri(block) : "";
      return {
        toolName,
        toolInput: block.toolInput,
        toolOutput: block.toolOutput,
        ...(uri ? { _meta: { ui: { resourceUri: uri } } } : {}),
      };
    });
}
