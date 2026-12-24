/*
 * Copyright 2024-2026 the original author or authors.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

import { createContext, useContext, useEffect, useLayoutEffect, useRef, useState } from 'react';
import { callForkMcpAppRpc, readForkMcpAppResource, resolveForkMcpApp } from '@/api/forkMcpApps';
import {
  initializeResult,
  injectMcpAppCsp,
  isJsonRpcMessage,
  parseToolArguments,
  toCallToolResult,
  type JsonRpcMessage,
} from './forkMcpAppProtocol';

export const ForkMcpAppSessionContext = createContext<string | undefined>(undefined);

export function ForkMcpAppHost({
  toolName,
  toolInput,
  toolOutput,
}: {
  toolName: string;
  toolInput?: unknown;
  toolOutput?: unknown;
}) {
  const sessionId = useContext(ForkMcpAppSessionContext);
  const iframeRef = useRef<HTMLIFrameElement | null>(null);
  const initializedRef = useRef(false);
  const [html, setHtml] = useState<string | null>(null);
  const [serverName, setServerName] = useState('');
  const [remoteToolName, setRemoteToolName] = useState(toolName);
  const [height, setHeight] = useState(560);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(false);
  const [supported, setSupported] = useState(false);
  const [frameSrc, setFrameSrc] = useState<string | undefined>(undefined);

  useEffect(() => {
    if (!sessionId || !toolName) return;
    let cancelled = false;
    initializedRef.current = false;
    setHtml(null);
    setError('');
    setSupported(false);
    setLoading(false);
    void (async () => {
      try {
        let resolved;
        try {
          resolved = await resolveForkMcpApp(sessionId, toolName);
        } catch {
          return;
        }
        if (cancelled || !resolved.supported || !resolved.serverName || !resolved.resourceUri) return;
        setSupported(true);
        setLoading(true);
        const resource = await readForkMcpAppResource(sessionId, resolved.serverName, resolved.resourceUri);
        if (cancelled) return;
        setServerName(resolved.serverName);
        setRemoteToolName(resolved.remoteToolName || toolName);
        setHtml(injectMcpAppCsp(resource.html, resource.resourceDomains, resource.connectDomains));
      } catch (err) {
        if (!cancelled) setError(err instanceof Error ? err.message : String(err));
      } finally {
        if (!cancelled) setLoading(false);
      }
    })();
    return () => {
      cancelled = true;
    };
  }, [sessionId, toolName]);

  useLayoutEffect(() => {
    if (!sessionId || !html || !serverName) {
      setFrameSrc(undefined);
      return;
    }
    const iframe = iframeRef.current;
    if (!iframe) return;

    const post = (message: unknown) => {
      iframe.contentWindow?.postMessage(message, '*');
    };

    const reply = (id: JsonRpcMessage['id'], result: unknown) => {
      if (id === undefined || id === null) return;
      post({ jsonrpc: '2.0', id, result });
    };

    const fail = (id: JsonRpcMessage['id'], message: string) => {
      if (id === undefined || id === null) return;
      post({ jsonrpc: '2.0', id, error: { code: -32000, message } });
    };

    const sendToolPayload = () => {
      post({
        jsonrpc: '2.0',
        method: 'ui/notifications/tool-input',
        params: { arguments: parseToolArguments(toolInput) },
      });
      if (toolOutput !== undefined) {
        post({
          jsonrpc: '2.0',
          method: 'ui/notifications/tool-result',
          params: toCallToolResult(toolOutput),
        });
      }
    };

    const onMessage = (event: MessageEvent) => {
      if (event.source !== iframe.contentWindow || !isJsonRpcMessage(event.data)) return;
      const message = event.data;
      const method = message.method;
      if (!method) return;

      if (method === 'ui/initialize') {
        reply(message.id, initializeResult(toolName, remoteToolName));
        return;
      }
      if (method === 'ui/notifications/initialized') {
        initializedRef.current = true;
        sendToolPayload();
        return;
      }
      if (method === 'ui/notifications/size-changed') {
        const params = (message.params || {}) as { height?: number };
        if (typeof params.height === 'number' && params.height > 0) {
          setHeight(Math.min(Math.max(params.height, 240), 1200));
        }
        return;
      }
      if (method === 'ui/open-link') {
        const url = String(((message.params || {}) as { url?: string }).url || '');
        if (/^https?:\/\//i.test(url)) window.open(url, '_blank', 'noopener,noreferrer');
        reply(message.id, {});
        return;
      }
      if (method === 'ping') {
        reply(message.id, {});
        return;
      }
      if (method === 'tools/call' || method === 'tools/list' || method === 'resources/read' || method === 'resources/list') {
        void callForkMcpAppRpc(sessionId, serverName, method, message.params)
          .then((result) => reply(message.id, result))
          .catch((err) => fail(message.id, err instanceof Error ? err.message : String(err)));
      }
    };

    window.addEventListener('message', onMessage);
    setFrameSrc(html);
    return () => window.removeEventListener('message', onMessage);
  }, [html, remoteToolName, serverName, sessionId, toolInput, toolName, toolOutput]);

  if (!sessionId) return null;
  if (!supported && !error) return null;
  if (loading) return <p className="text-xs text-muted-foreground">Loading form…</p>;
  if (error) return <p className="text-xs text-red-600">{error}</p>;
  if (!html) return null;

  return (
    <div className="overflow-hidden border-t border-border bg-white">
      <iframe
        ref={iframeRef}
        title={toolName}
        sandbox="allow-scripts allow-forms allow-popups"
        srcDoc={frameSrc}
        className="w-full bg-white"
        style={{ height, border: 0 }}
      />
    </div>
  );
}
