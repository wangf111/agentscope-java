import { createStreamTranslator, eventsToMessages, isRunning } from "./javaChat";
import { loadAllSessionEvents } from "./sessionEvents";

const TOKEN_KEY = "bot_plaza_token";

export function getToken(): string {
  return localStorage.getItem(TOKEN_KEY) || "";
}

export function setToken(token: string): void {
  localStorage.setItem(TOKEN_KEY, token);
}

export function clearToken(): void {
  localStorage.removeItem(TOKEN_KEY);
}

function readErrorMessage(text: string): string {
  if (!text) return "";
  try {
    const data = JSON.parse(text);
    if (typeof data?.detail === "string") return data.detail;
    if (Array.isArray(data?.detail) && data.detail[0]?.msg) return String(data.detail[0].msg);
    if (typeof data?.error === "string" && data.error !== "not found") return data.error;
  } catch {
    return text;
  }
  return text;
}

function rewriteApiPath(path: string): string {
  if (path.startsWith("/bot-plaza/connectors/templates")) {
    return path.replace("/bot-plaza/connectors/templates", "/api/connectors/templates");
  }
  if (path.startsWith("/bot-plaza/connectors/submissions")) {
    return path.replace("/bot-plaza/connectors/submissions", "/api/connectors/submissions");
  }
  if (path.startsWith("/bot-plaza/global-connectors")) {
    return path.replace("/bot-plaza/global-connectors", "/api/global-connectors");
  }
  const botConnector = path.match(/^\/bot-plaza\/bots\/([^/]+)\/connectors(.*)$/);
  if (botConnector) return `/api/agents/${botConnector[1]}/connectors${botConnector[2]}`;
  const botPolicy = path.match(/^\/bot-plaza\/bots\/([^/]+)\/connector-policy(.*)$/);
  if (botPolicy) return `/api/agents/${botPolicy[1]}/connector-policy${botPolicy[2]}`;
  if (path.startsWith("/bot-plaza/channels")) return path.replace("/bot-plaza/channels", "/api/channels");
  const botChannels = path.match(/^\/bot-plaza\/bots\/([^/]+)\/channels(.*)$/);
  if (botChannels) return `/api/agents/${botChannels[1]}/bindings${botChannels[2]}`;
  if (path.startsWith("/bot-plaza/")) return `/api/plaza/${path.slice("/bot-plaza/".length)}`;
  if (path.startsWith("/schedule")) return path.replace("/schedule", "/api/plaza/schedules");
  return path;
}

async function request<T>(path: string, options: RequestInit = {}): Promise<T> {
  const headers = new Headers(options.headers);
  const token = getToken();
  if (token) headers.set("Authorization", `Bearer ${token}`);
  const rewritten = rewriteApiPath(path);
  if (rewritten.startsWith("/api/")) {
    headers.set("x-agentscope-tenant", "default");
    headers.set("x-agentscope-namespace", "default");
  }
  if (options.body && !headers.has("Content-Type") && !(options.body instanceof FormData)) {
    headers.set("Content-Type", "application/json");
  }
  const response = await fetch(rewritten, { ...options, headers });
  if (!response.ok) {
    const text = await response.text();
    throw new Error(readErrorMessage(text) || `HTTP ${response.status}`);
  }
  if (response.status === 204) return undefined as T;
  return (await response.json()) as T;
}

export const api = {
  authConfig: () => request<{ allowLocalRegister: boolean; ssoEnabled: boolean }>("/api/plaza/auth/config"),
  listEnterpriseUsers: () => request<{ items: any[] }>("/bot-plaza/admin/enterprise-roles"),
  updateEnterpriseUserRoles: (userId: string, roles: string[]) =>
    request<{ user_id: string; enterprise_roles: string[]; is_platform_admin?: boolean }>(
      `/bot-plaza/admin/enterprise-roles/${encodeURIComponent(userId)}`,
      { method: "PUT", body: JSON.stringify({ roles }) },
    ),
  login: async (username: string, password: string) => {
    const login = await request<any>("/api/auth/login", {
      method: "POST",
      body: JSON.stringify({ username, password }),
    });
    setToken(login.token);
    const me = await request<any>("/api/plaza/me");
    return { ...me, token: login.token, id: login.userId || me.id, username: login.username || me.username };
  },
  completeSso: (ticket: string) =>
    request<any>("/api/plaza/auth/sso/complete", {
      method: "POST",
      body: JSON.stringify({ ticket }),
    }),
  register: (username: string, password: string, display_name: string) =>
    request<any>("/api/plaza/auth/register", {
      method: "POST",
      body: JSON.stringify({ username, password, display_name }),
    }),
  me: () => request<any>("/api/plaza/me"),
  home: () => request<any>("/bot-plaza/home"),
  readInbox: (kind: string, ref_id: string) =>
    request(`/bot-plaza/inbox/${kind}/${ref_id}/read`, { method: "POST" }),
  unreadInbox: (kind: string, ref_id: string) =>
    request(`/bot-plaza/inbox/${kind}/${ref_id}/unread`, { method: "POST" }),
  updateSidebar: (body: Record<string, unknown>) =>
    request("/bot-plaza/sidebar", { method: "POST", body: JSON.stringify(body) }),
  listings: (q = "") => request<any>(`/bot-plaza/listings?q=${encodeURIComponent(q)}`),
  subscribe: (id: string) =>
    request(`/bot-plaza/listings/${id}/subscribe`, { method: "POST" }),
  unsubscribe: (id: string) =>
    request(`/bot-plaza/listings/${id}/unsubscribe`, { method: "POST" }),
  rate: (id: string, score: number, comment = "") =>
    request(`/bot-plaza/listings/${id}/rating`, {
      method: "POST",
      body: JSON.stringify({ score, comment }),
    }),
  createListing: (agent_id: string, name: string, summary: string) =>
    request("/bot-plaza/listings", {
      method: "POST",
      body: JSON.stringify({ agent_id, name, summary }),
    }),
  reviews: () => request<any>("/bot-plaza/reviews"),
  review: (id: string, decision: string) =>
    request(`/bot-plaza/listings/${id}/review`, {
      method: "POST",
      body: JSON.stringify({ decision }),
    }),
  bot: (agentId: string) => request<any>(`/bot-plaza/bots/${agentId}`),
  uploadBotFile: async (agentId: string, file: File) => {
    const body = new FormData();
    body.append("file", file);
    return request<{ name: string; path: string; size: number }>(
      `/bot-plaza/bots/${encodeURIComponent(agentId)}/files`,
      { method: "POST", body },
    );
  },
  artifacts: (agentId: string) => request<any>(`/bot-plaza/bots/${agentId}/artifacts`),
  artifactUrl: (agentId: string, path: string) =>
    `/api/plaza/bots/${agentId}/artifacts/content?path=${encodeURIComponent(path)}`,
  touchBotInbox: (agentId: string) =>
    request(`/bot-plaza/bots/${agentId}/inbox`, { method: "POST" }),
  updateBot: (agentId: string, body: Record<string, string>) =>
    request(`/bot-plaza/bots/${agentId}`, {
      method: "PATCH",
      body: JSON.stringify(body),
    }),
  templates: () => request<any>("/bot-plaza/templates"),
  createBot: (name: string, avatarUrl?: string) =>
    request<any>("/bot-plaza/bots", {
      method: "POST",
      body: JSON.stringify(avatarUrl ? { name, avatar_url: avatarUrl } : { name }),
    }),
  deleteBot: (agentId: string) =>
    request(`/bot-plaza/bots/${agentId}`, { method: "DELETE" }),
  createFolder: (name = "新建分组") =>
    request<any>("/bot-plaza/folders", {
      method: "POST",
      body: JSON.stringify({ name }),
    }),
  renameFolder: (folderId: string, name: string) =>
    request(`/bot-plaza/folders/${folderId}`, {
      method: "PATCH",
      body: JSON.stringify({ name }),
    }),
  deleteFolder: (folderId: string) =>
    request(`/bot-plaza/folders/${folderId}`, { method: "DELETE" }),
  reorderFolder: (folderId: string, direction: "up" | "down") =>
    request(`/bot-plaza/folders/${folderId}/reorder`, {
      method: "POST",
      body: JSON.stringify({ direction }),
    }),
  moveFolderItem: (item_type: string, item_id: string, folder_id: string | null) =>
    request("/bot-plaza/folders/move", {
      method: "POST",
      body: JSON.stringify({ item_type, item_id, folder_id }),
    }),
  addFolderItem: (folderId: string, item_type: string, item_id: string) =>
    request(`/bot-plaza/folders/${folderId}/items`, {
      method: "POST",
      body: JSON.stringify({ item_type, item_id }),
    }),
  createGroup: (body: Record<string, unknown>) =>
    request<any>("/bot-plaza/groups", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  renameGroup: (id: string, name: string) =>
    request<any>(`/bot-plaza/groups/${id}`, {
      method: "PATCH",
      body: JSON.stringify({ name }),
    }),
  deleteGroup: (id: string) =>
    request(`/bot-plaza/groups/${id}`, { method: "DELETE" }),
  group: (id: string) => request<any>(`/bot-plaza/groups/${id}`),
  addGroupMembers: (id: string, member_bot_ids: string[]) =>
    request<any>(`/bot-plaza/groups/${id}/members`, {
      method: "POST",
      body: JSON.stringify({ member_bot_ids }),
    }),
  stopGroup: (id: string) =>
    request<any>(`/bot-plaza/groups/${id}/stop`, { method: "POST" }),
  summarizeGroup: (id: string) =>
    request<any>(`/bot-plaza/groups/${id}/summary`, { method: "POST" }),
  getGroupProcess: (id: string, roundId: string) =>
    request<any>(`/bot-plaza/groups/${id}/rounds/${encodeURIComponent(roundId)}/process`),
  groupStreamUrl: (id: string) =>
    `/api/plaza/groups/${encodeURIComponent(id)}/stream?token=${encodeURIComponent(getToken())}`,
  handoffs: (agentId = "") =>
    request<any>(`/bot-plaza/handoffs${agentId ? `?agent_id=${encodeURIComponent(agentId)}` : ""}`),
  sendGroup: (id: string, content: string, mention_bot_ids: string[] = []) =>
    request<any>(`/bot-plaza/groups/${id}/messages`, {
      method: "POST",
      body: JSON.stringify({ content, mention_bot_ids }),
    }),
  createThread: (bot_a: string, bot_b: string, content: string) =>
    request<any>("/bot-plaza/threads", {
      method: "POST",
      body: JSON.stringify({ bot_a, bot_b, content }),
    }),
  thread: (id: string) => request<any>(`/bot-plaza/threads/${id}`),
  deleteThread: (id: string) =>
    request(`/bot-plaza/threads/${id}`, { method: "DELETE" }),
  setPrimary: (agent_id: string) =>
    request("/bot-plaza/primary", {
      method: "POST",
      body: JSON.stringify({ agent_id }),
    }),
  preference: (agentId: string, content: string) =>
    request(`/bot-plaza/bots/${agentId}/preference`, {
      method: "POST",
      body: JSON.stringify({ content }),
    }),
  botDelegations: (agentId: string, options?: { includeEvents?: boolean }) =>
    request<any>(
      `/bot-plaza/bots/${encodeURIComponent(agentId)}/delegations${options?.includeEvents ? "?include_events=1" : ""}`,
    ),
  cancelDelegation: (delegationId: string) =>
    request<any>(`/bot-plaza/delegations/${encodeURIComponent(delegationId)}/cancel`, { method: "POST", body: "{}" }),
  resumeDelegation: (delegationId: string) =>
    request<any>(`/bot-plaza/delegations/${encodeURIComponent(delegationId)}/resume`, { method: "POST", body: "{}" }),
  messages: async (sessionId: string, _agentId: string) => {
    const events = await loadAllSessionEvents(sessionId, (path) => request<any>(path));
    let lastSeq = 0;
    for (const ev of events) {
      const seq = Number(ev?.seq);
      if (Number.isFinite(seq) && seq > lastSeq) lastSeq = seq;
    }
    return { messages: eventsToMessages(events), is_running: isRunning(events), last_seq: lastSeq };
  },
  confirmTool: (
    agentId: string,
    sessionId: string,
    body: { tool_use_id: string; allow: boolean; denyMessage?: string },
  ) =>
    request<any>(
      `/bot-plaza/chats/${encodeURIComponent(agentId)}/tool-confirmation${sessionId ? `?session_id=${encodeURIComponent(sessionId)}` : ""}`,
      {
        method: "POST",
        body: JSON.stringify(body),
      },
    ),
  compressSession: (sessionId: string, _agentId: string) =>
    request<{ ok: boolean; command: "compress"; compress: any }>(
      `/api/v1/sessions/${encodeURIComponent(sessionId)}/compress`,
      { method: "POST" },
    ),
  interrupt: (sessionId: string, _agentId: string) =>
    request<any>(`/api/v1/sessions/${encodeURIComponent(sessionId)}/abort`, { method: "POST" }),
  streamEvents: async function* (
    sessionId: string,
    _agentId: string,
    signal?: AbortSignal,
    afterSeq = 0,
  ): AsyncGenerator<any> {
    const headers = new Headers();
    const token = getToken();
    if (token) headers.set("Authorization", `Bearer ${token}`);
    headers.set("x-agentscope-tenant", "default");
    headers.set("x-agentscope-namespace", "default");
    const safeAfter = Number.isFinite(afterSeq) && afterSeq > 0 ? Math.floor(afterSeq) : 0;
    const query = safeAfter > 0 ? `?after=${safeAfter}` : "";
    const response = await fetch(
      `/api/v1/sessions/${encodeURIComponent(sessionId)}/events/stream${query}`,
      { headers, signal },
    );
    if (!response.ok || !response.body) {
      const text = await response.text();
      throw new Error(readErrorMessage(text) || `HTTP ${response.status}`);
    }
    // 每个会话流独立维护翻译器，避免跨 Bot 切换或重连污染状态。
    const translator = createStreamTranslator();
    const reader = response.body.getReader();
    const decoder = new TextDecoder();
    let buffer = "";
    try {
      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        buffer += decoder.decode(value, { stream: true });
        const lines = buffer.split("\n");
        buffer = lines.pop() || "";
        for (const line of lines) {
          if (!line.startsWith("data: ")) continue;
          const json = line.slice(6).trim();
          if (!json) continue;
          const raw = JSON.parse(json);
          const event = raw.event || raw;
          const seq = Number(event?.seq);
          for (const item of translator.translate(event)) {
            yield Number.isFinite(seq) && seq > 0 ? { ...item, _seq: seq } : item;
          }
        }
      }
    } finally {
      reader.releaseLock();
    }
  },
  chat: async (agentId: string, sessionId: string, text: string): Promise<{ ok: boolean; quotaWarning?: string }> => {
    const listed = await request<any>("/api/v1/chats?tenant=default&namespace=default");
    const chats = listed.items || [];
    let chat = chats.find((item: any) => item.sessionId === sessionId || item.id === sessionId);
    if (!chat) {
      const created = await request<any>("/api/v1/chats", {
        method: "POST",
        body: JSON.stringify({ tenant: "default", namespace: "default", agentId, title: agentId }),
      });
      chat = created.chat;
    }
    await request<any>(`/api/v1/chats/${encodeURIComponent(chat.id)}/turns?tenant=default&namespace=default`, {
      method: "POST",
      body: JSON.stringify({ message: text }),
    });
    return { ok: true };
  },
  schedules: (agentId = "") =>
    request<any>(`/schedule/${agentId ? `?agent_id=${encodeURIComponent(agentId)}` : ""}`),
  createSchedule: (body: Record<string, unknown>) =>
    request("/schedule/", { method: "POST", body: JSON.stringify(body) }),
  patchSchedule: (id: string, body: Record<string, unknown>) =>
    request(`/schedule/${id}`, { method: "PATCH", body: JSON.stringify(body) }),
  deleteSchedule: (id: string) =>
    request(`/schedule/${id}`, { method: "DELETE" }),
  previewSchedule: (cron_expression: string, timezone = "Asia/Shanghai") =>
    request<any>("/schedule/preview", {
      method: "POST",
      body: JSON.stringify({ cron_expression, timezone }),
    }),
  triggerSchedule: (id: string, body: Record<string, unknown> = {}) =>
    request<any>(`/schedule/${id}/trigger`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
  scheduleRuns: (id: string) => request<any>(`/schedule/${id}/runs`),
  scheduleDeliveryTargets: (id: string) =>
    request<any>(`/api/plaza/automations/${encodeURIComponent(id)}/delivery-targets`),
  putScheduleDeliveryTargets: (id: string, targetIds: string[]) =>
    request<any>(`/api/plaza/automations/${encodeURIComponent(id)}/delivery-targets`, {
      method: "PUT",
      body: JSON.stringify({ targetIds }),
    }),
  scheduleDeliveryLogs: (id: string) =>
    request<any>(`/api/plaza/automations/${encodeURIComponent(id)}/delivery-logs`),
  deliverScheduleBriefing: (id: string, body: Record<string, unknown> = {}) =>
    request<any>(`/api/plaza/automations/${encodeURIComponent(id)}/deliver-briefing`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
  plazaChannels: async () => {
    const data = await request<any>("/bot-plaza/channels");
    const raw = Array.isArray(data) ? data : data?.channels || data?.items || [];
    const channels = await Promise.all(
      raw.map(async (ch: any) => {
        const channelId = ch.channel_id || ch.channelId;
        let detail = ch;
        if (channelId && !ch.properties) {
          try {
            detail = await request<any>(`/bot-plaza/channels/${encodeURIComponent(channelId)}`);
          } catch {
            detail = ch;
          }
        }
        return {
          ...detail,
          channel_id: detail.channel_id || detail.channelId || channelId,
          default_agent_id: detail.default_agent_id || detail.defaultAgentId || "",
          last_error: detail.last_error || detail.lastError || "",
          dm_scope: detail.dm_scope || detail.dmScope || "PER_PEER",
          properties: detail.properties || {},
        };
      }),
    );
    return { channels, items: channels };
  },
  getPlazaChannel: (channelId: string) =>
    request<any>(`/bot-plaza/channels/${encodeURIComponent(channelId)}`),
  createPlazaChannel: (body: Record<string, unknown>) =>
    request<any>("/bot-plaza/channels", {
      method: "POST",
      body: JSON.stringify({ type: "dingtalk", ...body }),
    }),
  patchPlazaChannel: (channelId: string, body: Record<string, unknown>) =>
    request<any>(`/bot-plaza/channels/${encodeURIComponent(channelId)}`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),
  deletePlazaChannel: (channelId: string) =>
    request<any>(`/bot-plaza/channels/${encodeURIComponent(channelId)}`, {
      method: "DELETE",
    }),
  dingtalkGroupTargets: (scope = "") =>
    request<any>(`/api/plaza/dingtalk-group-targets${scope ? `?scope=${encodeURIComponent(scope)}` : ""}`),
  createDingtalkGroupTarget: (body: Record<string, unknown>) =>
    request<any>("/api/plaza/dingtalk-group-targets", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  updateDingtalkGroupTarget: (id: string, body: Record<string, unknown>) =>
    request<any>(`/api/plaza/dingtalk-group-targets/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),
  deleteDingtalkGroupTarget: (id: string) =>
    request<any>(`/api/plaza/dingtalk-group-targets/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),
  testDingtalkGroupTarget: (id: string, message = "") =>
    request<any>(`/api/plaza/dingtalk-group-targets/${encodeURIComponent(id)}/test`, {
      method: "POST",
      body: JSON.stringify(message ? { message } : {}),
    }),
  connectorTemplates: (includeUnpublished = false) =>
    request<any>(`/bot-plaza/connectors/templates${includeUnpublished ? "?includeUnpublished=true" : ""}`),
  createConnectorTemplate: (body: Record<string, unknown>) =>
    request<any>("/bot-plaza/connectors/templates", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  updateConnectorTemplate: (templateId: string, body: Record<string, unknown>) =>
    request<any>(`/bot-plaza/connectors/templates/${encodeURIComponent(templateId)}`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),
  deleteConnectorTemplate: (templateId: string) =>
    request<any>(`/bot-plaza/connectors/templates/${encodeURIComponent(templateId)}`, {
      method: "DELETE",
    }),
  createConnectorSubmission: (body: Record<string, unknown>) =>
    request<any>("/bot-plaza/connectors/submissions", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  myConnectorSubmissions: () =>
    request<any>("/bot-plaza/connectors/submissions/mine"),
  updateConnectorSubmission: (submissionId: string, body: Record<string, unknown>) =>
    request<any>(`/bot-plaza/connectors/submissions/${encodeURIComponent(submissionId)}`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),
  connectorSubmissions: (status = "pending") =>
    request<any>(`/bot-plaza/connectors/submissions?status=${encodeURIComponent(status)}`),
  approveConnectorSubmission: (submissionId: string, reviewNote = "") =>
    request<any>(`/bot-plaza/connectors/submissions/${encodeURIComponent(submissionId)}/approve`, {
      method: "POST",
      body: JSON.stringify({ reviewNote }),
    }),
  rejectConnectorSubmission: (submissionId: string, reviewNote: string) =>
    request<any>(`/bot-plaza/connectors/submissions/${encodeURIComponent(submissionId)}/reject`, {
      method: "POST",
      body: JSON.stringify({ reviewNote }),
    }),
  botConnectors: (agentId: string) =>
    request<any>(`/bot-plaza/bots/${agentId}/connectors`),
  createBotConnector: (agentId: string, body: Record<string, unknown>) =>
    request<any>(`/bot-plaza/bots/${agentId}/connectors`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
  patchBotConnector: (agentId: string, bindingId: string, body: Record<string, unknown>) =>
    request<any>(`/bot-plaza/bots/${agentId}/connectors/${encodeURIComponent(bindingId)}`, {
      method: "PATCH",
      body: JSON.stringify(body),
    }),
  deleteBotConnector: (agentId: string, bindingId: string) =>
    request<any>(`/bot-plaza/bots/${agentId}/connectors/${encodeURIComponent(bindingId)}`, {
      method: "DELETE",
    }),
  globalConnectors: (scope: "all" | "org" | "personal" = "all") =>
    request<any>(`/bot-plaza/global-connectors?scope=${encodeURIComponent(scope)}`),
  createGlobalConnector: (body: Record<string, unknown>) =>
    request<any>("/bot-plaza/global-connectors", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  patchGlobalConnector: (connectorId: string, body: Record<string, unknown>) =>
    request<any>(`/bot-plaza/global-connectors/${encodeURIComponent(connectorId)}`, {
      method: "PATCH",
      body: JSON.stringify(body),
    }),
  deleteGlobalConnector: (connectorId: string) =>
    request<any>(`/bot-plaza/global-connectors/${encodeURIComponent(connectorId)}`, {
      method: "DELETE",
    }),
  testGlobalConnector: (connectorId: string) =>
    request<any>(`/bot-plaza/global-connectors/${encodeURIComponent(connectorId)}/test`, {
      method: "POST",
      body: JSON.stringify({}),
    }),
  botConnectorPolicy: (agentId: string) =>
    request<any>(`/bot-plaza/bots/${encodeURIComponent(agentId)}/connector-policy`),
  updateBotConnectorPolicy: (
    agentId: string,
    body: { mode: "inherit_all" | "allowlist"; allowedConnectorIds: string[] },
  ) =>
    request<any>(`/bot-plaza/bots/${encodeURIComponent(agentId)}/connector-policy`, {
      method: "PUT",
      body: JSON.stringify(body),
    }),
  botMcp: async (agentId: string) => {
    const data = await request<any>(`/api/v1/agents/${encodeURIComponent(agentId)}/definition`);
    const definition = data.definition || data;
    return { mcp_servers: definition.mcpServers || [], tools: definition.tools || [] };
  },
  saveBotMcp: async (agentId: string, mcp_servers: unknown[]) => {
    const data = await request<any>(`/api/v1/agents/${encodeURIComponent(agentId)}/definition`);
    const definition = { ...(data.definition || data), mcpServers: mcp_servers };
    return request<any>(`/api/v1/agents/${encodeURIComponent(agentId)}/definition`, {
      method: "PATCH",
      body: JSON.stringify(definition),
    });
  },
  botChannels: (agentId: string) =>
    request<any>(`/bot-plaza/bots/${agentId}/channels`),
  createBotChannel: (agentId: string, body: Record<string, unknown> = {}) =>
    request<any>(`/bot-plaza/bots/${agentId}/channels`, {
      method: "POST",
      body: JSON.stringify({ type: "dingtalk", ...body }),
    }),
  deleteBotChannel: (agentId: string, channelId: string) =>
    request(`/bot-plaza/bots/${agentId}/channels/${encodeURIComponent(channelId)}`, {
      method: "DELETE",
    }),
  credentials: async () => ({
    credentials: [{ id: "java-default", data: { type: "openai_credential", model: "deepseek-v4-flash" } }],
  }),
  createCredential: async (_data: Record<string, unknown>) => ({ id: "java-default" }),
  portalListings: (q = "", category = "") => {
    const qs = new URLSearchParams();
    if (q) qs.set("q", q);
    if (category) qs.set("category", category);
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return request<any>(`/bot-plaza/portal/listings${suffix}`);
  },
  portalSubmissions: (status = "") =>
    request<any>(`/bot-plaza/portal/submissions${status ? `?status=${encodeURIComponent(status)}` : ""}`),
  portalPreviewExport: (body: Record<string, unknown>) =>
    request<any>("/bot-plaza/portal/preview-export", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  portalCreateSubmission: (body: Record<string, unknown>) =>
    request<any>("/bot-plaza/portal/submissions", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  portalDirectPublish: (body: Record<string, unknown>) =>
    request<any>("/bot-plaza/portal/listings/direct", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  portalReviewSubmission: (submissionId: string, body: Record<string, unknown>) =>
    request<any>(`/bot-plaza/portal/submissions/${encodeURIComponent(submissionId)}/review`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
  portalImport: (body: Record<string, unknown>) =>
    request<any>("/bot-plaza/portal/import", {
      method: "POST",
      body: JSON.stringify(body),
    }),
  portalPatchListing: (listingId: string, body: Record<string, unknown>) =>
    request<any>(`/bot-plaza/portal/listings/${encodeURIComponent(listingId)}`, {
      method: "PATCH",
      body: JSON.stringify(body),
    }),
  userMemory: () =>
    request<any>("/bot-plaza/user-memory"),
  updateUserMemoryProfile: (patch: Record<string, unknown>) =>
    request<any>("/bot-plaza/user-memory/profile", {
      method: "PUT",
      body: JSON.stringify(patch),
    }),
  createUserProject: (payload: { name: string; summary: string; enabled?: boolean }) =>
    request<any>("/bot-plaza/user-memory/projects", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  updateUserProject: (projectId: string, patch: { name?: string; summary?: string; enabled?: boolean }) =>
    request<any>(`/bot-plaza/user-memory/projects/${encodeURIComponent(projectId)}`, {
      method: "PATCH",
      body: JSON.stringify(patch),
    }),
  deleteUserProject: (projectId: string) =>
    request<any>(`/bot-plaza/user-memory/projects/${encodeURIComponent(projectId)}`, {
      method: "DELETE",
    }),
  listUserMemorySuggestions: (status = "pending") =>
    request<any>(`/bot-plaza/user-memory/suggestions?status=${encodeURIComponent(status)}`),
  createUserMemorySuggestion: (payload: Record<string, unknown>) =>
    request<any>("/bot-plaza/user-memory/suggestions", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  acceptUserMemorySuggestion: (suggestionId: string) =>
    request<any>(`/bot-plaza/user-memory/suggestions/${encodeURIComponent(suggestionId)}/accept`, {
      method: "POST",
    }),
  dismissUserMemorySuggestion: (suggestionId: string) =>
    request<any>(`/bot-plaza/user-memory/suggestions/${encodeURIComponent(suggestionId)}/dismiss`, {
      method: "POST",
    }),
  listUserMemoryFacts: (category = "", q = "") => {
    const qs = new URLSearchParams();
    if (category) qs.set("category", category);
    if (q) qs.set("q", q);
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return request<any>(`/bot-plaza/user-memory/facts${suffix}`);
  },
  upsertUserMemoryFact: (payload: {
    category: "profile" | "behavior" | "project";
    fact: string;
    source?: "auto" | "manual";
    replaces_id?: string;
    session_id?: string;
    agent_id?: string;
  }) =>
    request<any>("/bot-plaza/user-memory/facts", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  updateUserMemoryFact: (factId: string, patch: { category?: string; fact?: string }) =>
    request<any>(`/bot-plaza/user-memory/facts/${encodeURIComponent(factId)}`, {
      method: "PATCH",
      body: JSON.stringify(patch),
    }),
  deleteUserMemoryFact: (factId: string) =>
    request<any>(`/bot-plaza/user-memory/facts/${encodeURIComponent(factId)}`, {
      method: "DELETE",
    }),
  undoUserMemoryFact: (factId: string) =>
    request<any>(`/bot-plaza/user-memory/facts/${encodeURIComponent(factId)}/undo`, {
      method: "POST",
    }),
  getUserMemoryRecentNotices: (sessionId = "", agentId = "") => {
    const qs = new URLSearchParams();
    if (sessionId) qs.set("session_id", sessionId);
    if (agentId) qs.set("agent_id", agentId);
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return request<any>(`/bot-plaza/user-memory/recent-notices${suffix}`);
  },
  dismissUserMemoryNotices: (payload: { fact_ids?: string[]; suggestion_ids?: string[] }) =>
    request<any>("/bot-plaza/user-memory/notices/dismiss", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  listUserBotMemories: () =>
    request<any>("/bot-plaza/user-memory/bot-memories"),
  botMemory: (agentId: string) =>
    request<any>(`/bot-plaza/bots/${encodeURIComponent(agentId)}/memory`),
  toggleBotMemory: (agentId: string, enabled: boolean) =>
    request<any>(`/bot-plaza/bots/${encodeURIComponent(agentId)}/memory/toggle`, {
      method: "PUT",
      body: JSON.stringify({ enabled }),
    }),
  putBotMemoryItem: (agentId: string, path: string, content: string) =>
    request<any>(`/bot-plaza/bots/${encodeURIComponent(agentId)}/memory/items`, {
      method: "PUT",
      body: JSON.stringify({ path, content }),
    }),
  deleteBotMemoryItem: (agentId: string, path: string) =>
    request<any>(`/bot-plaza/bots/${encodeURIComponent(agentId)}/memory/items?path=${encodeURIComponent(path)}`, {
      method: "DELETE",
    }),
  botMemoryVersions: (agentId: string, path: string) =>
    request<any>(`/bot-plaza/bots/${encodeURIComponent(agentId)}/memory/versions?path=${encodeURIComponent(path)}`),
  rollbackBotMemoryItem: (agentId: string, path: string, version: number) =>
    request<any>(`/bot-plaza/bots/${encodeURIComponent(agentId)}/memory/rollback`, {
      method: "POST",
      body: JSON.stringify({ path, version }),
    }),
  botEvolutionProposals: (agentId: string, status = "") =>
    request<any>(`/bot-plaza/bots/${encodeURIComponent(agentId)}/evolution/proposals${status ? `?status=${encodeURIComponent(status)}` : ""}`),
  createBotEvolutionProposal: (agentId: string, body: Record<string, unknown>) =>
    request<any>(`/bot-plaza/bots/${encodeURIComponent(agentId)}/evolution/proposals`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
  reviewBotEvolutionProposal: (agentId: string, proposalId: string, body: Record<string, unknown>) =>
    request<any>(`/bot-plaza/bots/${encodeURIComponent(agentId)}/evolution/proposals/${encodeURIComponent(proposalId)}/review`, {
      method: "POST",
      body: JSON.stringify(body),
    }),
  botEvolutionVersions: (agentId: string) =>
    request<any>(`/bot-plaza/bots/${encodeURIComponent(agentId)}/evolution/versions`),
  rollbackBotEvolutionVersion: (agentId: string, target_version: number, reason = "") =>
    request<any>(`/bot-plaza/bots/${encodeURIComponent(agentId)}/evolution/rollback`, {
      method: "POST",
      body: JSON.stringify({ target_version, reason }),
    }),
  tokenUsageSummary: (params: { range?: string; from?: string; to?: string; filterUserId?: string; filterAgentId?: string } = {}) => {
    const qs = new URLSearchParams();
    if (params.range) qs.set("range", params.range);
    if (params.from) qs.set("from", params.from);
    if (params.to) qs.set("to", params.to);
    if (params.filterUserId) qs.set("filterUserId", params.filterUserId);
    if (params.filterAgentId) qs.set("filterAgentId", params.filterAgentId);
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return request<any>(`/bot-plaza/usage/summary${suffix}`);
  },
  // Model Parameter Configuration
  listPlatformModels: (includeDisabled = false) =>
    request<{ items: any[] }>(`/bot-plaza/models/platform${includeDisabled ? "?includeDisabled=1" : ""}`),
  createPlatformModel: (payload: Record<string, unknown>) =>
    request<any>("/bot-plaza/models/platform", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  updatePlatformModel: (id: string, payload: Record<string, unknown>) =>
    request<any>(`/bot-plaza/models/platform/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(payload),
    }),
  deletePlatformModel: (id: string) =>
    request<{ deleted: boolean; id: string }>(`/bot-plaza/models/platform/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),
  listPersonalModels: () =>
    request<{ items: any[] }>("/bot-plaza/models/personal"),
  createPersonalModel: (payload: Record<string, unknown>) =>
    request<any>("/bot-plaza/models/personal", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  updatePersonalModel: (id: string, payload: Record<string, unknown>) =>
    request<any>(`/bot-plaza/models/personal/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(payload),
    }),
  deletePersonalModel: (id: string) =>
    request<{ deleted: boolean; id: string }>(`/bot-plaza/models/personal/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),
  getBotModelConfig: (agentId: string) =>
    request<any>(`/bot-plaza/models/bots/${encodeURIComponent(agentId)}`),
  putBotModelConfig: (agentId: string, payload: Record<string, unknown>) =>
    request<any>(`/bot-plaza/models/bots/${encodeURIComponent(agentId)}`, {
      method: "PUT",
      body: JSON.stringify(payload),
    }),
  getConversationModelPref: (sessionId: string, agentId: string) =>
    request<any>(
      `/bot-plaza/models/conversations/${encodeURIComponent(sessionId)}?agentId=${encodeURIComponent(agentId)}`,
    ),
  putConversationModelPref: (sessionId: string, payload: Record<string, unknown>) =>
    request<any>(`/bot-plaza/models/conversations/${encodeURIComponent(sessionId)}`, {
      method: "PUT",
      body: JSON.stringify(payload),
    }),
  deleteConversationModelPref: (sessionId: string) =>
    request<{ reset: boolean; sessionId: string }>(
      `/bot-plaza/models/conversations/${encodeURIComponent(sessionId)}`,
      { method: "DELETE" },
    ),
  listQuotaRules: () =>
    request<{ items: any[]; total: number }>("/bot-plaza/quota/rules"),
  createQuotaRule: (payload: Record<string, unknown>) =>
    request<any>("/bot-plaza/quota/rules", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  updateQuotaRule: (id: string, payload: Record<string, unknown>) =>
    request<any>(`/bot-plaza/quota/rules/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(payload),
    }),
  deleteQuotaRule: (id: string) =>
    request<{ deleted: boolean; id: string }>(`/bot-plaza/quota/rules/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),
  getQuotaStatus: (agentId?: string) => {
    const qs = agentId ? `?agentId=${encodeURIComponent(agentId)}` : "";
    return request<any>(`/bot-plaza/quota/status${qs}`);
  },
  listAuditLogs: (params?: {
    limit?: number;
    offset?: number;
    from?: string;
    to?: string;
    actor?: string;
    action?: string;
    targetType?: string;
    targetId?: string;
    status?: string;
  }) => {
    const qs = new URLSearchParams();
    if (params?.limit) qs.set("limit", String(params.limit));
    if (params?.offset !== undefined && params.offset > 0) qs.set("offset", String(params.offset));
    if (params?.from) qs.set("from", params.from);
    if (params?.to) qs.set("to", params.to);
    if (params?.actor) qs.set("actor", params.actor);
    if (params?.action) qs.set("action", params.action);
    if (params?.targetType) qs.set("targetType", params.targetType);
    if (params?.targetId) qs.set("targetId", params.targetId);
    if (params?.status) qs.set("status", params.status);
    const suffix = qs.toString() ? `?${qs.toString()}` : "";
    return request<any>(`/bot-plaza/audit/logs${suffix}`);
  },
  // Enterprise Bot Templates
  listBotTemplates: (scope = "") => {
    const qs = scope ? `?scope=${encodeURIComponent(scope)}` : "";
    return request<any>(`/bot-plaza/bot-templates${qs}`);
  },
  createBotTemplate: (payload: Record<string, unknown>) =>
    request<any>("/bot-plaza/bot-templates", { method: "POST", body: JSON.stringify(payload) }),
  updateBotTemplate: (id: string, payload: Record<string, unknown>) =>
    request<any>(`/bot-plaza/bot-templates/${encodeURIComponent(id)}`, { method: "PUT", body: JSON.stringify(payload) }),
  patchBotTemplateStatus: (id: string, status: "active" | "disabled") =>
    request<any>(`/bot-plaza/bot-templates/${encodeURIComponent(id)}/status`, { method: "PATCH", body: JSON.stringify({ status }) }),
  deleteBotTemplate: (id: string) =>
    request<any>(`/bot-plaza/bot-templates/${encodeURIComponent(id)}`, { method: "DELETE" }),
  createBotFromTemplate: (id: string, payload: Record<string, unknown>) =>
    request<any>(`/bot-plaza/bot-templates/${encodeURIComponent(id)}/create-bot`, { method: "POST", body: JSON.stringify(payload) }),
  getLibraryMeta: (agentId: string) =>
    request<any>("/bot-plaza/bots/" + encodeURIComponent(agentId) + "/library"),
  setLibraryStar: (agentId: string, path: string, starred: boolean) =>
    request<any>("/bot-plaza/bots/" + encodeURIComponent(agentId) + "/library/star", {
      method: "PUT",
      body: JSON.stringify({ path, starred }),
    }),
  setLibraryRemoved: (agentId: string, path: string, removed: boolean) =>
    request<any>("/bot-plaza/bots/" + encodeURIComponent(agentId) + "/library/remove", {
      method: "PUT",
      body: JSON.stringify({ path, removed }),
    }),
  listReferences: (agentId: string) =>
    request<any>("/bot-plaza/bots/" + encodeURIComponent(agentId) + "/references"),
  addReferenceLink: (agentId: string, payload: { title?: string; url: string }) =>
    request<any>("/bot-plaza/bots/" + encodeURIComponent(agentId) + "/references/links", {
      method: "POST",
      body: JSON.stringify(payload),
    }),
  deleteReferenceLink: (agentId: string, linkId: string) =>
    request<any>("/bot-plaza/bots/" + encodeURIComponent(agentId) + "/references/links/" + encodeURIComponent(linkId), {
      method: "DELETE",
    }),
  uploadReferenceFile: async (agentId: string, file: File) => {
    const body = new FormData();
    body.append("file", file);
    return request<any>("/bot-plaza/bots/" + encodeURIComponent(agentId) + "/references/files", {
      method: "POST",
      body,
    });
  },
  deleteReferenceFile: (agentId: string, path: string) =>
    request<any>("/bot-plaza/bots/" + encodeURIComponent(agentId) + "/references/files?path=" + encodeURIComponent(path), {
      method: "DELETE",
    }),
  // Shared Knowledge Bases
  listSharedKbs: (scope = "") => {
    const qs = scope ? `?scope=${encodeURIComponent(scope)}` : "";
    return request<any>(`/bot-plaza/shared-kb${qs}`);
  },
  createSharedKb: (payload: Record<string, unknown>) =>
    request<any>("/bot-plaza/shared-kb", { method: "POST", body: JSON.stringify(payload) }),
  updateSharedKb: (id: string, payload: Record<string, unknown>) =>
    request<any>(`/bot-plaza/shared-kb/${encodeURIComponent(id)}`, { method: "PUT", body: JSON.stringify(payload) }),
  deleteSharedKb: (id: string) =>
    request<any>(`/bot-plaza/shared-kb/${encodeURIComponent(id)}`, { method: "DELETE" }),
  listSharedKbDocuments: (kbId: string) =>
    request<any>(`/bot-plaza/shared-kb/${encodeURIComponent(kbId)}/documents`),
  uploadSharedKbDocument: (kbId: string, payload: { fileName: string; contentBase64?: string; content?: string }) =>
    request<any>(`/bot-plaza/shared-kb/${encodeURIComponent(kbId)}/documents`, { method: "POST", body: JSON.stringify(payload) }),
  deleteSharedKbDocument: (kbId: string, docId: string) =>
    request<any>(`/bot-plaza/shared-kb/${encodeURIComponent(kbId)}/documents/${encodeURIComponent(docId)}`, { method: "DELETE" }),
  listBotSharedKbs: (agentId: string) =>
    request<any>(`/bot-plaza/bots/${encodeURIComponent(agentId)}/shared-kb`),
  bindBotSharedKb: (agentId: string, kbId: string) =>
    request<any>(`/bot-plaza/bots/${encodeURIComponent(agentId)}/shared-kb`, { method: "POST", body: JSON.stringify({ kbId }) }),
  unbindBotSharedKb: (agentId: string, kbId: string) =>
    request<any>(`/bot-plaza/bots/${encodeURIComponent(agentId)}/shared-kb/${encodeURIComponent(kbId)}`, { method: "DELETE" }),
};


export type ToolApprovalMode = "auto_review" | "run_all";

export interface ToolApprovalRule {
  ruleId: string;
  scope: "enterprise" | "personal";
  ownerUserId?: string;
  effect: "ask" | "never";
  rawText: string;
  parsedTools: string[];
  parsedConditions: Record<string, string>;
  parseStatus: "active" | "invalid";
  parseError?: string;
}

export interface ToolApprovalCatalogEntry {
  toolName: string;
  displayName: string;
  category: string;
  defaultApproval: "never_ask" | "always_ask" | "auto_review";
  hardBoundary: boolean;
  requiredRole: string;
  impactScope: string;
}

export interface ToolApprovalSettingsData {
  mode: ToolApprovalMode;
  isAdmin: boolean;
  enterpriseRules: ToolApprovalRule[];
  personalAskRules: ToolApprovalRule[];
  personalNeverRules: ToolApprovalRule[];
  hardBoundaries: string[];
  toolCatalog: ToolApprovalCatalogEntry[];
}

export function getToolApprovalSettings(): Promise<ToolApprovalSettingsData> {
  return request<ToolApprovalSettingsData>("/bot-plaza/tool-approval/settings");
}

export function updateToolApprovalMode(mode: ToolApprovalMode): Promise<{ ok: boolean; mode: ToolApprovalMode }> {
  return request<{ ok: boolean; mode: ToolApprovalMode }>("/bot-plaza/tool-approval/mode", {
    method: "PUT",
    body: JSON.stringify({ mode }),
  });
}

export function createToolApprovalRule(body: {
  scope: "personal" | "enterprise";
  effect: "ask" | "never";
  rawText: string;
  parsedTools?: string[];
  parsedConditions?: Record<string, string>;
}): Promise<ToolApprovalRule> {
  return request<ToolApprovalRule>("/bot-plaza/tool-approval/rules", {
    method: "POST",
    body: JSON.stringify(body),
  });
}

export function updateToolApprovalRule(
  ruleId: string,
  body: {
    scope: "personal" | "enterprise";
    effect: "ask" | "never";
    rawText: string;
    parsedTools?: string[];
    parsedConditions?: Record<string, string>;
  },
): Promise<ToolApprovalRule> {
  return request<ToolApprovalRule>(`/bot-plaza/tool-approval/rules/${encodeURIComponent(ruleId)}`, {
    method: "PUT",
    body: JSON.stringify(body),
  });
}

export function deleteToolApprovalRule(ruleId: string): Promise<{ ok: boolean; ruleId: string }> {
  return request<{ ok: boolean; ruleId: string }>(`/bot-plaza/tool-approval/rules/${encodeURIComponent(ruleId)}`, {
    method: "DELETE",
  });
}


export interface CredentialFormFieldDef {
  name: string;
  label: string;
  required: boolean;
  input: "password" | "text";
  maxLength?: number;
}

export interface CredentialFormAutoContinuation {
  tested: boolean;
  ok: boolean;
  testStatus: string;
  testMessage: string;
  toolCount: number;
}

export interface CredentialFormBlock {
  formId: string;
  title: string;
  targetType: string;
  targetName: string;
  targetId?: string;
  scope: "personal" | "enterprise" | string;
  operation: "create" | "replace" | string;
  purpose?: string;
  fields: CredentialFormFieldDef[];
  status: "pending" | "saved" | "cancelled" | "expired" | "failed" | string;
  credentialRef?: string;
  expiresAt?: string;
  autoContinuation?: CredentialFormAutoContinuation | null;
}

export function listCredentialForms(agentId?: string): Promise<{ items: CredentialFormBlock[] }> {
  const q = agentId ? `?agentId=${encodeURIComponent(agentId)}` : "";
  return request<{ items: CredentialFormBlock[] }>(`/bot-plaza/credential-forms${q}`);
}

export function openCredentialForm(formId: string): Promise<CredentialFormBlock & { formToken: string }> {
  return request<CredentialFormBlock & { formToken: string }>(`/bot-plaza/credential-forms/${encodeURIComponent(formId)}/open`, {
    method: "POST",
    body: JSON.stringify({}),
  });
}

export function submitCredentialForm(
  formId: string,
  formToken: string,
  values: Record<string, string>,
): Promise<{
  ok: boolean;
  status: string;
  formId: string;
  credentialRef: string;
  targetId?: string;
  targetName?: string;
  autoContinuation?: CredentialFormAutoContinuation | null;
}> {
  return request(`/bot-plaza/credential-forms/${encodeURIComponent(formId)}/submit`, {
    method: "POST",
    headers: { "X-Credential-Form-Token": formToken },
    body: JSON.stringify({ values }),
  });
}

export function cancelCredentialForm(formId: string): Promise<{ ok: boolean; status: string; formId: string }> {
  return request(`/bot-plaza/credential-forms/${encodeURIComponent(formId)}/cancel`, {
    method: "POST",
    body: JSON.stringify({}),
  });
}
