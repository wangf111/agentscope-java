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

import { authHeaders, readApiError } from './http';

export interface ForkMcpAppResolve {
  supported: boolean;
  toolName?: string;
  serverName?: string;
  remoteToolName?: string;
  resourceUri?: string;
  mimeType?: string;
}

export interface ForkMcpAppResource {
  serverName: string;
  uri: string;
  mimeType: string;
  html: string;
  resourceDomains?: string[];
  connectDomains?: string[];
}

async function readJson<T>(res: Response, fallback: string): Promise<T> {
  if (!res.ok) throw await readApiError(res, fallback);
  return (await res.json()) as T;
}

export async function resolveForkMcpApp(sessionId: string, toolName: string): Promise<ForkMcpAppResolve> {
  const params = new URLSearchParams({ toolName });
  const res = await fetch(`/api/sessions/${encodeURIComponent(sessionId)}/mcp-apps/resolve?${params}`, {
    headers: authHeaders(),
  });
  return readJson<ForkMcpAppResolve>(res, 'Failed to resolve MCP App');
}

export async function readForkMcpAppResource(
  sessionId: string,
  serverName: string,
  uri: string,
): Promise<ForkMcpAppResource> {
  const params = new URLSearchParams({ serverName, uri });
  const res = await fetch(`/api/sessions/${encodeURIComponent(sessionId)}/mcp-apps/resource?${params}`, {
    headers: authHeaders(),
  });
  return readJson<ForkMcpAppResource>(res, 'Failed to load MCP App');
}

export async function callForkMcpAppRpc(
  sessionId: string,
  serverName: string,
  method: string,
  params?: unknown,
): Promise<unknown> {
  const res = await fetch(`/api/sessions/${encodeURIComponent(sessionId)}/mcp-apps/rpc`, {
    method: 'POST',
    headers: authHeaders(),
    body: JSON.stringify({ serverName, method, params: params ?? {} }),
  });
  return readJson<unknown>(res, 'MCP App request failed');
}
