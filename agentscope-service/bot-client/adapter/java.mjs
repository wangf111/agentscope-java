const JAVA_BASE = process.env.JAVA_BASE || "http://localhost:28080";
const JAVA_CONTROL_BASE = process.env.JAVA_CONTROL_BASE || "http://localhost:8081";
const JAVA_DATA_BASE = process.env.JAVA_DATA_BASE || "http://localhost:18082";
const INTERNAL_TOKEN = process.env.BUILDER_INTERNAL_TOKEN || "compose-local-internal-token-at-least-32chars";
const TENANT = process.env.JAVA_TENANT || "default";
const NAMESPACE = process.env.JAVA_NAMESPACE || "default";

export function resolveControlBase() {
  return (
    process.env.PLAZA_CONTROL_BASE ||
    process.env.JAVA_CONTROL_BASE ||
    process.env.JAVA_BASE ||
    JAVA_BASE
  ).replace(/\/+$/, "");
}

function realActorHeaders(realActorUserId) {
  const actor = String(realActorUserId || "").trim();
  if (!actor) return {};
  const headers = { "X-Builder-Real-Actor": actor };
  const internalToken = process.env.BUILDER_INTERNAL_TOKEN || INTERNAL_TOKEN;
  if (internalToken) {
    headers["X-Builder-Internal-Token"] = internalToken;
  }
  return headers;
}

export function javaConfig() {
  return { JAVA_BASE: process.env.JAVA_BASE || JAVA_BASE, CONTROL_BASE: resolveControlBase(), TENANT, NAMESPACE };
}

export async function javaFetch(pathname, { method = "GET", token, body, headers = {}, raw = false, scope = true, baseUrl = "" } = {}) {
  const requestHeaders = { ...headers };
  if (token) requestHeaders.Authorization = `Bearer ${token}`;
  if (scope) {
    if (!requestHeaders["x-agentscope-tenant"]) requestHeaders["x-agentscope-tenant"] = TENANT;
    if (!requestHeaders["x-agentscope-namespace"]) requestHeaders["x-agentscope-namespace"] = NAMESPACE;
  }
  let payload = body;
  if (body !== undefined && typeof body === "object" && !(body instanceof Uint8Array) && !Buffer.isBuffer(body)) {
    requestHeaders["Content-Type"] = requestHeaders["Content-Type"] || "application/json";
    payload = JSON.stringify(body);
  }
  const targetBase = (baseUrl || process.env.JAVA_BASE || JAVA_BASE).replace(/\/+$/, "");
  const response = await fetch(`${targetBase}${pathname}`, {
    method,
    headers: requestHeaders,
    body: payload,
  });
  if (raw) return response;
  const text = await response.text();
  let data = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = { error: text };
    }
  }
  if (!response.ok) {
    const message = data?.error || data?.message || data?.detail || text || `HTTP ${response.status}`;
    const error = new Error(message);
    error.status = response.status;
    error.data = data;
    throw error;
  }
  return data;
}

export async function loginJava(username, password) {
  return javaFetch("/api/auth/login", { method: "POST", body: { username, password } });
}

export async function meJava(token) {
  return javaFetch("/api/auth/me", { token });
}

export async function listChatAgents(token) {
  const data = await javaFetch(
    `/api/v1/chat-agents?tenant=${encodeURIComponent(TENANT)}&namespace=${encodeURIComponent(NAMESPACE)}`,
    { token },
  );
  return data.items || [];
}

export async function listAgents(token) {
  const data = await javaFetch(
    `/api/v1/agents?tenant=${encodeURIComponent(TENANT)}&namespace=${encodeURIComponent(NAMESPACE)}`,
    { token },
  );
  return (data.items || []).filter((item) => item.status !== "archived");
}

export async function getAgent(token, agentId) {
  const catalog = await javaFetch(`/api/v1/agents/${encodeURIComponent(agentId)}`, { token });
  let definition = {};
  try {
    const body = await javaFetch(`/api/v1/agents/${encodeURIComponent(agentId)}/definition`, { token });
    definition = body.definition || {};
  } catch {
    definition = {};
  }
  return { catalog: catalog.agent, definition };
}

export async function createAgent(token, { name, description, system, model, labels }) {
  const agentKey = `${String(name || "bot")
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9_-]+/g, "-")
    .replace(/^-+|-+$/g, "") || "bot"}-${crypto.randomUUID().slice(0, 8)}`;
  const data = await javaFetch("/api/v1/agents", {
    method: "POST",
    token,
    body: {
      tenant: TENANT,
      namespace: NAMESPACE,
      agentKey,
      displayName: name,
      description: description || "",
      ownerType: "user",
      // 可选控制面 labels（如个人专属主 Bot 的私有归属标记）；未传时请求体与原先完全一致。
      ...(labels && typeof labels === "object" ? { labels } : {}),
      binding: { kind: "managed", priority: 100 },
      definition: {
        name,
        description: description || "",
        system: typeof system === "string" ? system : "",
        model: model || undefined,
        maxIters: 20,
      },
    },
  });
  return data.agent;
}

export async function renameAgent(token, agentId, name) {
  const current = await javaFetch(`/api/v1/agents/${encodeURIComponent(agentId)}`, { token });
  return javaFetch(`/api/v1/agents/${encodeURIComponent(agentId)}`, {
    method: "PATCH",
    token,
    body: { displayName: name, version: current.agent.version },
  });
}

export async function archiveAgent(token, agentId) {
  const current = await javaFetch(`/api/v1/agents/${encodeURIComponent(agentId)}`, { token });
  return javaFetch(`/api/v1/agents/${encodeURIComponent(agentId)}`, {
    method: "PATCH",
    token,
    body: { status: "archived", version: current.agent.version },
  });
}

export async function listChats(token) {
  const data = await javaFetch(
    `/api/v1/chats?tenant=${encodeURIComponent(TENANT)}&namespace=${encodeURIComponent(NAMESPACE)}`,
    { token },
  );
  return data.items || [];
}

export async function createChat(token, agentId, title) {
  const data = await javaFetch("/api/v1/chats", {
    method: "POST",
    token,
    body: { tenant: TENANT, namespace: NAMESPACE, agentId, title },
  });
  return data.chat;
}

export async function sendTurn(token, chatId, message) {
  return javaFetch(`/api/v1/chats/${encodeURIComponent(chatId)}/turns`, {
    method: "POST",
    token,
    body: { message },
  });
}

export async function listEvents(token, sessionId) {
  const data = await javaFetch(`/api/v1/sessions/${encodeURIComponent(sessionId)}/events`, { token });
  return data.events || [];
}

export async function abortSession(token, sessionId) {
  return javaFetch(`/api/v1/sessions/${encodeURIComponent(sessionId)}/abort`, { method: "POST", token });
}

export async function getControlSession(token, sessionId) {
  return javaFetch(`/api/v1/sessions/${encodeURIComponent(sessionId)}`, { token });
}

export async function resolveRuntimeSession(runtimeSessionId) {
  const response = await fetch(
    `${JAVA_CONTROL_BASE}/api/internal/sessions/${encodeURIComponent(runtimeSessionId)}/resolve`,
    { headers: { "X-Builder-Internal-Token": INTERNAL_TOKEN } },
  );
  const data = await response.json();
  if (!response.ok) {
    const error = new Error(data?.error || `HTTP ${response.status}`);
    error.status = response.status;
    throw error;
  }
  return data.session || data;
}

/**
 * 手动压缩会话上下文：调用数据面 POST /agentscope/sessions/{id}/compress（仅内部令牌可访问）。
 * 数据面地址沿用既有内部调用的 JAVA_DATA_BASE（可用 DATAPLANE_BASE 覆盖）。
 * 409 表示会话正在回复中，转换为 status=busy 的结果，便于前端给出中文提示。
 */
export async function compressRuntimeSession(runtimeSessionId) {
  const base = String(process.env.DATAPLANE_BASE || process.env.JAVA_DATA_BASE || JAVA_DATA_BASE).replace(/\/+$/, "");
  const internalToken = process.env.BUILDER_INTERNAL_TOKEN || INTERNAL_TOKEN;
  const response = await fetch(base + "/agentscope/sessions/" + encodeURIComponent(runtimeSessionId) + "/compress", {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-Builder-Internal-Token": internalToken,
    },
  });
  const text = await response.text();
  let data = null;
  if (text) {
    try {
      data = JSON.parse(text);
    } catch {
      data = null;
    }
  }
  if (response.status === 409) {
    return {
      sessionId: runtimeSessionId,
      command: "compress",
      status: "busy",
      beforeMessages: 0,
      afterMessages: 0,
      beforeChars: 0,
      afterChars: 0,
      detail: "session busy",
    };
  }
  if (!response.ok) {
    const error = new Error("上下文压缩失败（HTTP " + response.status + "）");
    error.status = response.status >= 400 && response.status < 600 ? response.status : 502;
    throw error;
  }
  if (!data || typeof data !== "object") {
    return { sessionId: runtimeSessionId, command: "compress", status: "unknown" };
  }
  return { ...data, command: "compress" };
}

export async function interruptRuntimeSession(runtimeSessionId, ownerId) {
  const response = await fetch(`${JAVA_DATA_BASE}/api/sessions/${encodeURIComponent(runtimeSessionId)}/events`, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-Builder-Internal-Token": INTERNAL_TOKEN,
      "X-Builder-Internal-User": ownerId,
    },
    body: JSON.stringify({ events: [{ type: "user.interrupt", payload: { source: "bot-adapter" } }] }),
  });
  const text = await response.text();
  if (!response.ok) {
    const error = new Error(text || `HTTP ${response.status}`);
    error.status = response.status;
    throw error;
  }
  return text ? JSON.parse(text) : { ok: true };
}


export async function submitToolConfirmation(runtimeSessionId, ownerId, { toolUseId, allow, denyMessage } = {}) {
  const payload = {
    tool_use_id: toolUseId,
    allow: Boolean(allow),
  };
  if (denyMessage) {
    payload.denyMessage = denyMessage;
  }
  const response = await fetch(`${JAVA_DATA_BASE}/api/sessions/${encodeURIComponent(runtimeSessionId)}/events`, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      "X-Builder-Internal-Token": INTERNAL_TOKEN,
      "X-Builder-Internal-User": ownerId,
    },
    body: JSON.stringify({ events: [{ type: "user.tool_confirmation", payload }] }),
  });
  const text = await response.text();
  if (!response.ok) {
    const error = new Error(text || `HTTP ${response.status}`);
    error.status = response.status;
    throw error;
  }
  return text ? JSON.parse(text) : { ok: true };
}

export async function openEventStream(token, sessionId, after = 0) {
  const query = after > 0 ? `?after=${after}` : "";
  return javaFetch(`/api/v1/sessions/${encodeURIComponent(sessionId)}/events/stream${query}`, {
    token,
    raw: true,
    headers: { Accept: "text/event-stream" },
  });
}

export async function listAutomations(token) {
  const data = await javaFetch(
    `/api/v1/automations?tenant=${encodeURIComponent(TENANT)}&namespace=${encodeURIComponent(NAMESPACE)}&limit=100&offset=0`,
    { token },
  );
  return data.items || [];
}

export async function createAutomation(token, body) {
  return javaFetch("/api/v1/automations", { method: "POST", token, body });
}

export async function updateAutomation(token, id, body) {
  return javaFetch(`/api/v1/automations/${encodeURIComponent(id)}`, { method: "PATCH", token, body });
}

export async function getAutomation(token, id) {
  return javaFetch(`/api/v1/automations/${encodeURIComponent(id)}`, { token });
}

export async function adminCreateUser(token, username, password) {
  return javaFetch("/api/admin/users", {
    method: "POST",
    token,
    body: { username, initialPassword: password, roles: ["user"] },
  });
}

export async function adminListUsers(token) {
  return javaFetch("/api/admin/users", { token });
}

export async function adminResetPassword(token, userId, password) {
  return javaFetch(`/api/admin/users/${encodeURIComponent(userId)}/password`, {
    method: "PATCH",
    token,
    body: { newPassword: password },
  });
}

export async function deleteAutomation(token, id, expectedVersion) {
  return javaFetch(
    `/api/v1/automations/${encodeURIComponent(id)}?expectedVersion=${encodeURIComponent(expectedVersion)}`,
    { method: "DELETE", token },
  );
}

export async function triggerAutomation(token, id, { test = false, idempotencyKey } = {}) {
  const headers = {};
  if (idempotencyKey) headers["Idempotency-Key"] = idempotencyKey;
  const query = test ? "?test=true" : "";
  return javaFetch(`/api/v1/automations/${encodeURIComponent(id)}/trigger${query}`, {
    method: "POST",
    token,
    headers,
    body: {},
  });
}

export async function listAutomationRuns(token, id, { limit = 25, offset = 0 } = {}) {
  const data = await javaFetch(
    `/api/v1/automations/${encodeURIComponent(id)}/runs?limit=${limit}&offset=${offset}`,
    { token },
  );
  return data.items || [];
}

export async function getAutomationRun(token, id, runId) {
  return javaFetch(
    `/api/v1/automations/${encodeURIComponent(id)}/runs/${encodeURIComponent(runId)}`,
    { token },
  );
}

export async function previewAutomationSchedule(token, schedule, timezone) {
  return javaFetch("/api/v1/automations/schedule-preview", {
    method: "POST",
    token,
    body: { schedule, timezone },
  });
}

export async function getAgentDefinition(token, agentId) {
  return javaFetch(`/api/v1/agents/${encodeURIComponent(agentId)}/definition`, { token });
}

export async function patchAgentDefinition(token, agentId, definition) {
  return javaFetch(`/api/v1/agents/${encodeURIComponent(agentId)}/definition`, {
    method: "PATCH",
    token,
    body: definition,
  });
}

export async function listChannels(token) {
  const data = await javaFetch("/api/channels", { token });
  if (Array.isArray(data)) return data;
  if (Array.isArray(data?.items)) return data.items;
  if (Array.isArray(data?.channels)) return data.channels;
  return [];
}

export async function getChannel(token, channelId) {
  return javaFetch(`/api/channels/${encodeURIComponent(channelId)}`, { token });
}

export async function listChannelTypes(token) {
  return javaFetch("/api/channels/types", { token });
}

export async function createChannel(token, body) {
  return javaFetch("/api/channels", { method: "POST", token, body });
}

export async function updateChannel(token, channelId, body) {
  return javaFetch(`/api/channels/${encodeURIComponent(channelId)}`, {
    method: "PUT",
    token,
    body,
  });
}

export async function deleteChannel(token, channelId) {
  return javaFetch(`/api/channels/${encodeURIComponent(channelId)}`, {
    method: "DELETE",
    token,
  });
}

export async function setChannelDefaultAgent(token, agentId, channelId) {
  return javaFetch(
    `/api/agents/${encodeURIComponent(agentId)}/channels/${encodeURIComponent(channelId)}/default`,
    { method: "POST", token, body: {} },
  );
}

export async function listConnectorTemplates(token, { includeUnpublished = false, baseUrl = "" } = {}) {
  const qs = includeUnpublished ? "?includeUnpublished=true" : "";
  const data = await javaFetch(`/api/connectors/templates${qs}`, {
    token,
    baseUrl: baseUrl || resolveControlBase(),
  });
  return Array.isArray(data?.items) ? data.items : Array.isArray(data) ? data : [];
}

export async function createConnectorTemplate(token, body, { realActorUserId = "", baseUrl = "" } = {}) {
  return javaFetch("/api/connectors/templates", {
    method: "POST",
    token,
    body,
    headers: realActorHeaders(realActorUserId),
    baseUrl: baseUrl || resolveControlBase(),
  });
}

export async function updateConnectorTemplate(token, templateId, body, { realActorUserId = "", baseUrl = "" } = {}) {
  return javaFetch(`/api/connectors/templates/${encodeURIComponent(templateId)}`, {
    method: "PUT",
    token,
    body,
    headers: realActorHeaders(realActorUserId),
    baseUrl: baseUrl || resolveControlBase(),
  });
}

export async function deleteConnectorTemplate(token, templateId, { realActorUserId = "", baseUrl = "" } = {}) {
  return javaFetch(`/api/connectors/templates/${encodeURIComponent(templateId)}`, {
    method: "DELETE",
    token,
    headers: realActorHeaders(realActorUserId),
    baseUrl: baseUrl || resolveControlBase(),
  });
}

export async function listBotConnectors(token, agentId) {
  const data = await javaFetch(`/api/agents/${encodeURIComponent(agentId)}/connectors`, { token });
  const items = Array.isArray(data?.items) ? data.items : Array.isArray(data) ? data : [];
  const canManage = typeof data?.canManage === "boolean" ? data.canManage : true;
  return { items, canManage };
}

export async function createBotConnector(token, agentId, body) {
  return javaFetch(`/api/agents/${encodeURIComponent(agentId)}/connectors`, {
    method: "POST",
    token,
    body,
  });
}

export async function updateBotConnector(token, agentId, bindingId, body) {
  return javaFetch(
    `/api/agents/${encodeURIComponent(agentId)}/connectors/${encodeURIComponent(bindingId)}`,
    { method: "PATCH", token, body },
  );
}

export async function deleteBotConnector(token, agentId, bindingId) {
  return javaFetch(
    `/api/agents/${encodeURIComponent(agentId)}/connectors/${encodeURIComponent(bindingId)}`,
    { method: "DELETE", token },
  );
}

export async function listGlobalConnectors(token, { scope = "all", realActorUserId = "", baseUrl = "" } = {}) {
  const qs = scope && scope !== "all" ? `?scope=${encodeURIComponent(scope)}` : "";
  const data = await javaFetch(`/api/global-connectors${qs}`, {
    token,
    headers: realActorHeaders(realActorUserId),
    baseUrl: baseUrl || resolveControlBase(),
  });
  const items = Array.isArray(data?.items) ? data.items : Array.isArray(data) ? data : [];
  const canManageOrg = Boolean(data?.canManageOrg);
  return { items, canManageOrg };
}

export async function createGlobalConnector(token, body, { realActorUserId = "", baseUrl = "" } = {}) {
  return javaFetch("/api/global-connectors", {
    method: "POST",
    token,
    body,
    headers: realActorHeaders(realActorUserId),
    baseUrl: baseUrl || resolveControlBase(),
  });
}

export async function updateGlobalConnector(token, connectorId, body, { realActorUserId = "", baseUrl = "" } = {}) {
  return javaFetch(`/api/global-connectors/${encodeURIComponent(connectorId)}`, {
    method: "PATCH",
    token,
    body,
    headers: realActorHeaders(realActorUserId),
    baseUrl: baseUrl || resolveControlBase(),
  });
}

export async function deleteGlobalConnector(token, connectorId, { realActorUserId = "", baseUrl = "" } = {}) {
  return javaFetch(`/api/global-connectors/${encodeURIComponent(connectorId)}`, {
    method: "DELETE",
    token,
    headers: realActorHeaders(realActorUserId),
    baseUrl: baseUrl || resolveControlBase(),
  });
}

export async function testGlobalConnector(token, connectorId, { realActorUserId = "", baseUrl = "" } = {}) {
  return javaFetch(`/api/global-connectors/${encodeURIComponent(connectorId)}/test`, {
    method: "POST",
    token,
    body: {},
    headers: realActorHeaders(realActorUserId),
    baseUrl: baseUrl || resolveControlBase(),
  });
}

export async function getBotConnectorPolicy(token, agentId, { realActorUserId = "", baseUrl = "" } = {}) {
  return javaFetch(`/api/agents/${encodeURIComponent(agentId)}/connector-policy`, {
    token,
    headers: realActorHeaders(realActorUserId),
    baseUrl: baseUrl || resolveControlBase(),
  });
}

export async function updateBotConnectorPolicy(token, agentId, body, { realActorUserId = "", baseUrl = "" } = {}) {
  return javaFetch(`/api/agents/${encodeURIComponent(agentId)}/connector-policy`, {
    method: "PUT",
    token,
    body,
    headers: realActorHeaders(realActorUserId),
    baseUrl: baseUrl || resolveControlBase(),
  });
}

export async function createConnectorSubmission(token, body) {
  return javaFetch("/api/connectors/submissions", { method: "POST", token, body });
}

export async function listMyConnectorSubmissions(token) {
  const data = await javaFetch("/api/connectors/submissions/mine", { token });
  return Array.isArray(data?.items) ? data.items : [];
}

export async function updateConnectorSubmission(token, submissionId, body, { realActorUserId = "", baseUrl = "" } = {}) {
  return javaFetch(`/api/connectors/submissions/${encodeURIComponent(submissionId)}`, {
    method: "PUT",
    token,
    body,
    headers: realActorHeaders(realActorUserId),
    baseUrl: baseUrl || resolveControlBase(),
  });
}

export async function listConnectorSubmissions(token, status = "pending", { baseUrl = "" } = {}) {
  const qs = status ? `?status=${encodeURIComponent(status)}` : "";
  const data = await javaFetch(`/api/connectors/submissions${qs}`, {
    token,
    baseUrl: baseUrl || resolveControlBase(),
  });
  return {
    items: Array.isArray(data?.items) ? data.items : [],
    pendingCount: typeof data?.pendingCount === "number" ? data.pendingCount : 0,
  };
}

export async function approveConnectorSubmission(token, submissionId, body = {}, { realActorUserId = "", baseUrl = "" } = {}) {
  return javaFetch(`/api/connectors/submissions/${encodeURIComponent(submissionId)}/approve`, {
    method: "POST",
    token,
    body,
    headers: realActorHeaders(realActorUserId),
    baseUrl: baseUrl || resolveControlBase(),
  });
}

export async function rejectConnectorSubmission(token, submissionId, body, { realActorUserId = "", baseUrl = "" } = {}) {
  return javaFetch(`/api/connectors/submissions/${encodeURIComponent(submissionId)}/reject`, {
    method: "POST",
    token,
    body,
    headers: realActorHeaders(realActorUserId),
    baseUrl: baseUrl || resolveControlBase(),
  });
}

export { TENANT, NAMESPACE };
