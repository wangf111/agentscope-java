import { resolveControlPlaneBase, resolveGatewayBase, resolveAdapterPort, resolveAdapterBase } from "./control-plane-base.mjs";
import http from "node:http";
import fs from "node:fs";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { PlazaStore, id, now } from "./store.mjs";
import {
  createStreamTranslator,
  eventsToMessages,
  isInternalTurn,
  isRunning,
  lastAssistantText,
} from "./events.mjs";
import {
  abortSession,
  adminCreateUser,
  adminListUsers,
  adminResetPassword,
  archiveAgent,
  createAgent,
  createAutomation,
  createChannel,
  createChat,
  deleteAutomation,
  deleteChannel,
  getAgent,
  getAgentDefinition,
  getAutomation,
  getAutomationRun,
  getControlSession,
  interruptRuntimeSession,
  compressRuntimeSession,
  submitToolConfirmation,
  listAgents,
  listAutomationRuns,
  listAutomations,
  listChannelTypes,
  listChannels,
  listConnectorTemplates,
  createConnectorTemplate,
  updateConnectorTemplate,
  deleteConnectorTemplate,
  listBotConnectors,
  createBotConnector,
  updateBotConnector,
  deleteBotConnector,
  listGlobalConnectors,
  createGlobalConnector,
  updateGlobalConnector,
  deleteGlobalConnector,
  testGlobalConnector,
  getBotConnectorPolicy,
  updateBotConnectorPolicy,
  createConnectorSubmission,
  listMyConnectorSubmissions,
  updateConnectorSubmission,
  listConnectorSubmissions,
  approveConnectorSubmission,
  rejectConnectorSubmission,
  getChannel,
  listChatAgents,
  listChats,
  listEvents,
  loginJava,
  meJava,
  NAMESPACE,
  openEventStream,
  patchAgentDefinition,
  previewAutomationSchedule,
  renameAgent,
  resolveRuntimeSession,
  sendTurn,
  setChannelDefaultAgent,
  TENANT,
  triggerAutomation,
  updateAutomation,
  updateChannel,
} from "./java.mjs";
import { normalizeMcpAppResolveResponse } from "./mcp-app-resolve.mjs";
import { createMcpAppMetadataEnricher } from "./mcp-app-metadata.mjs";
import {
  buildCronAutomationBody,
  buildDingtalkCreateProperties,
  buildDingtalkUpdateProperties,
  forcedDisabled,
  channelsForAgent,
  filterSchedulesByAgent,
  mapAutomationRun,
  mapChannel,
  mapSchedule,
  mergeMcpServers,
  mergeToolsWithMcp,
  redactSecretsDeep,
  forwardedDefaultAgentId,
  buildConnectorBindingPayload,
  buildGlobalConnectorPayload,
  sanitizeConnectorBindingResponse,
} from "./plaza-config.mjs";
import {
  listArtifacts,
  prepareWorkspace,
  readMemory,
  rememberTurn,
  safeArtifactPath,
  saveUpload,
  skillPackForBot,
  workspaceRoot,
} from "./workspace.mjs";
import { isScopedChatTitle, privateChatTitle, scopedChatTitle } from "./sessions.mjs";
import {
  buildAuthorizeUrl,
  createSsoSession,
  exchangeUmsCode,
  fetchUmsProfile,
  loadUmsConfig,
} from "./sso.mjs";
import { randomUUID } from "node:crypto";
import { PlazaDbClient } from "./plaza-db.mjs";
import { sanitizeConnectorTemplateResponse, sanitizeConnectorSubmissionResponse } from "./connector-sanitize.mjs";
import {
  canManageBots,
  canReviewPortal,
  hasEnterpriseRole,
  isLocalRegisterAllowed,
  matchesAdminBootstrap,
  normalizeEnterpriseRoles,
  requireEnterpriseRole,
  toLegacyPlazaRoles,
  updateStoreEnterpriseRoles,
} from "./enterprise-rbac.mjs";
import { handleBotPortalRoute } from "./bot-portal-routes.mjs";
import { handleTokenUsageRoute } from "./token-usage-routes.mjs";
import { handleModelConfigRoute } from "./model-config-routes.mjs";
import { checkQuotaBeforeChat, handleQuotaAuditRoute } from "./quota-audit-routes.mjs";
import { createTemplatesKbControlClient, handleTemplatesKbRoute } from "./templates-kb-routes.mjs";
import { createDingtalkBriefingControlClient, handleDingtalkBriefingRoute, handlePlazaChannelCreate } from "./dingtalk-briefing-routes.mjs";
import { createDwsAvatarControlClient, handleDwsAvatarRoute } from "./dws-avatar-routes.mjs";
import { injectSharedKnowledgeContextForTurn } from "./shared-kb-store.mjs";
import { createDesktopReleaseManager } from "./desktop-releases.mjs";
import { captureExplicitTurnMemories, handleBotMemoryRoute, injectMemoryContextForTurn } from "./bot-memory-routes.mjs";
import { DispatchQueueWorker } from "./dispatch-queue.mjs";
import { BotCommOrchestrator } from "./bot-comm.mjs";
import { DelegationRunner } from "./delegation-runner.mjs";
import { handleBotCommMcpRequest } from "./bot-comm-mcp.mjs";
import { createPrimaryBotService } from "./primary-bot.mjs";
import { CREATE_BOT_PATH, createBotManagementService, handleBotManagementRequest } from "./bot-management.mjs";
import { TOOL_APPROVAL_EVALUATE_PATH, handleInternalToolApprovalEvaluate, handleToolApprovalBrowserRoute } from "./tool-approval.mjs";
import { MAIN_BOT_TOOL_EXECUTE_PATH, handleInternalMainBotToolExecute } from "./main-bot-tools.mjs";
import {
  buildPersonaTurnPrefix,
  canEditBotPersona,
  isPersonaEmpty,
} from "./bot-persona.mjs";
import { handleInternalCredentialFormRoute, handleCredentialFormBrowserRoute } from "./credential-form-routes.mjs";

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const ROOT = path.resolve(__dirname, "..");
// Validate required upstream endpoints before opening local store or PostgreSQL migrations.
resolveGatewayBase();
resolveControlPlaneBase();
const templatesKbControl = createTemplatesKbControlClient();
const dingtalkBriefingControl = createDingtalkBriefingControlClient();
const dwsAvatarControl = createDwsAvatarControlClient();
const DATA_DIR = process.env.BOT_DATA_DIR || path.join(ROOT, "data");
const desktopReleases = createDesktopReleaseManager({ dataDir: DATA_DIR });
const PORT = resolveAdapterPort();
const ADMIN_USER = process.env.JAVA_ADMIN_USERNAME || "admin";
const ADMIN_PASSWORD = process.env.JAVA_ADMIN_PASSWORD || "admin";

const USE_PG_PLAZA = Boolean(process.env.BUILDER_INTERNAL_TOKEN || process.env.PLAZA_USE_PG === "1");
const PLAZA_JSON_PATH = path.join(DATA_DIR, "plaza.json");
const store = new PlazaStore(PLAZA_JSON_PATH, { persistToDisk: !USE_PG_PLAZA });
const plazaDb = USE_PG_PLAZA ? new PlazaDbClient() : null;
const BOT_COMM_MCP_SECRET = process.env.PLAZA_BOT_COMM_MCP_SECRET || process.env.BUILDER_INTERNAL_TOKEN || "";
const tokens = new Map();
const usersById = new Map();
const ssoSession = createSsoSession();

let cachedAistioAdmin = null;
async function getAistioAdminToken() {
  if (cachedAistioAdmin && cachedAistioAdmin.expires > Date.now()) {
    return cachedAistioAdmin.token;
  }
  const login = await loginJava(ADMIN_USER, ADMIN_PASSWORD);
  cachedAistioAdmin = { token: login.token, expires: Date.now() + 5 * 60 * 1000 };
  return login.token;
}

async function resolveEnterpriseIdentity(userId, username, javaRoles = []) {
  const isJavaAdmin = Array.isArray(javaRoles) && javaRoles.includes("admin");
  if (plazaDb) {
    try {
      const data = await plazaDb.getEnterpriseUser(userId);
      const isPlatformAdmin = Boolean(data?.is_platform_admin || isJavaAdmin);
      const enterpriseRoles = normalizeEnterpriseRoles(data?.enterprise_roles || ["member"], { isPlatformAdmin });
      return {
        enterprise_roles: enterpriseRoles,
        roles: toLegacyPlazaRoles(enterpriseRoles, javaRoles),
        is_platform_admin: isPlatformAdmin,
        employee_no: data?.employee_no || "",
        display_name: data?.display_name || username,
        email: data?.email || "",
        department: data?.department || "",
        dingtalk_union_id: data?.dingtalk_union_id || "",
        dingtalk_staff_id: data?.dingtalk_staff_id || "",
      };
    } catch {
      // Fallback gracefully if enterprise endpoint temporarily unavailable
    }
  }
  const prof = store.getEnterpriseProfile(userId);
  const storedRoles = store.getEnterpriseRoles(userId);
  const enterpriseRoles = normalizeEnterpriseRoles(storedRoles, { isPlatformAdmin: isJavaAdmin });
  return {
    enterprise_roles: enterpriseRoles,
    roles: toLegacyPlazaRoles(enterpriseRoles, javaRoles),
    is_platform_admin: isJavaAdmin,
    employee_no: prof?.employee_no || "",
    display_name: prof?.display_name || store.state.users[userId]?.display_name || username,
    email: prof?.email || "",
    department: prof?.department || "",
    dingtalk_union_id: prof?.dingtalk_union_id || "",
    dingtalk_staff_id: prof?.dingtalk_staff_id || "",
  };
}

function plazaRoles(javaRoles = []) {
  const isAdmin = Array.isArray(javaRoles) && javaRoles.includes("admin");
  return toLegacyPlazaRoles(isAdmin ? ["member", "admin"] : ["member"], javaRoles);
}

function redirect(res, location) {
  res.writeHead(302, { Location: location, "Cache-Control": "no-store" });
  res.end();
}

function json(res, status, body) {
  if (res.headersSent) {
    res.end();
    return;
  }
  const payload = JSON.stringify(body ?? {});
  res.writeHead(status, {
    "Content-Type": "application/json; charset=utf-8",
    "Cache-Control": "no-store",
  });
  res.end(payload);
}

function fail(res, status, detail) {
  json(res, status, { detail });
}

function readBody(req) {
  return new Promise((resolve, reject) => {
    const chunks = [];
    req.on("data", (chunk) => chunks.push(chunk));
    req.on("end", () => resolve(Buffer.concat(chunks)));
    req.on("error", reject);
  });
}

async function readJson(req) {
  const raw = await readBody(req);
  if (!raw.length) return {};
  return JSON.parse(raw.toString("utf8"));
}

function parseMultipart(buffer, contentType) {
  const match = /boundary=(?:"([^"]+)"|([^;]+))/i.exec(contentType || "");
  if (!match) throw new Error("缺少文件");
  const boundary = `--${match[1] || match[2]}`;
  const parts = buffer.toString("binary").split(boundary);
  for (const part of parts) {
    if (!part.includes("Content-Disposition")) continue;
    const headerEnd = part.indexOf("\r\n\r\n");
    if (headerEnd < 0) continue;
    const header = part.slice(0, headerEnd);
    const filenameMatch = /filename="([^"]+)"/i.exec(header);
    if (!filenameMatch) continue;
    let body = part.slice(headerEnd + 4);
    if (body.endsWith("\r\n")) body = body.slice(0, -2);
    if (body.endsWith("--")) body = body.slice(0, -2);
    return { filename: filenameMatch[1], data: Buffer.from(body, "binary") };
  }
  throw new Error("缺少文件");
}

function bearer(req) {
  const header = req.headers.authorization || "";
  if (header.toLowerCase().startsWith("bearer ")) return header.slice(7).trim();
  if (req.url && req.url.includes("token=")) {
    try {
      const u = new URL(req.url, "http://localhost");
      return (u.searchParams.get("token") || "").trim();
    } catch {
      return "";
    }
  }
  return "";
}

async function currentUser(req) {
  const token = bearer(req);
  if (!token) {
    const error = new Error("未登录");
    error.status = 401;
    throw error;
  }
  let session = tokens.get(token);
  if (!session) {
    const me = await meJava(token);
    session = { token, userId: me.userId, username: me.username, roles: me.roles || [] };
    tokens.set(token, session);
  }
  const identity = await resolveEnterpriseIdentity(session.userId, session.username, session.roles);
  const existing = store.state.users[session.userId];
  const user = store.upsertUser({
    id: session.userId,
    username: session.username,
    display_name: identity.display_name || existing?.display_name || session.username,
    roles: identity.roles,
    enterprise_roles: identity.enterprise_roles,
    is_platform_admin: identity.is_platform_admin,
    employee_no: identity.employee_no,
    email: identity.email,
    department: identity.department,
    dingtalk_union_id: identity.dingtalk_union_id,
    dingtalk_staff_id: identity.dingtalk_staff_id,
  });
  const hydrated = { ...user, token };
  usersById.set(hydrated.id, hydrated);
  return hydrated;
}

function requireRole(user, ...roles) {
  if (!roles.some((role) => (user.roles || []).includes(role))) {
    const error = new Error("没有权限");
    error.status = 403;
    throw error;
  }
}

function workspaceDir(userId, agentId) {
  const root = workspaceRoot(path.join(DATA_DIR, "workspaces"), userId, agentId);
  prepareWorkspace(root);
  return root;
}

const primaryBotService = createPrimaryBotService({
  store,
  plazaDb,
  listAgents,
  listChatAgents,
  createAgent,
  getAgent,
  getAdminToken: () => getAistioAdminToken(),
});

async function lookupControlSessionForBotManagement(sessionId) {
  const base = resolveControlPlaneBase();
  const token = process.env.BUILDER_INTERNAL_TOKEN || "";
  if (!token) return null;
  const response = await fetch(`${base}/api/internal/sessions/${encodeURIComponent(sessionId)}/available-bots`, {
    headers: { "X-Builder-Internal-Token": token },
  });
  if (!response.ok) return null;
  const data = await response.json().catch(() => null);
  if (!data || typeof data !== "object") return null;
  return {
    resolvedUserId: String(data.resolvedUserId || ""),
    nested: data.nested === true,
    coordinatorBotId: String(data.coordinatorBotId || ""),
  };
}

const botManagementService = createBotManagementService({
  store,
  plazaDb,
  lookupControlSession: lookupControlSessionForBotManagement,
  createAgent,
  getUserToken: (userId) => usersById.get(String(userId))?.token || "",
  getAdminToken: () => getAistioAdminToken(),
});

// 个人专属主 Bot 隔离：私有 Bot 仅本人可见（权威 labels / plazaDb KV / store profile 联合判定）。
async function visibleAgents(user) {
  return primaryBotService.visibleAgents(user);
}

async function agentName(user, agentId, fallback = "") {
  try {
    const agent = await getAgent(user.token, agentId);
    return agent.catalog?.displayName || agent.definition?.name || fallback || agentId;
  } catch {
    const listed = (await visibleAgents(user)).find((item) => item.id === agentId);
    return listed?.name || fallback || agentId;
  }
}

function chatRecord(chat, agentId, userId) {
  return {
    chatId: chat.id,
    sessionId: chat.sessionId,
    runtimeSessionId: chat.runtimeSessionId,
    agentId,
    userId,
  };
}

async function sessionPolluted(token, sessionId) {
  try {
    const events = await listEvents(token, sessionId);
    return events.some((item) => {
      if (item.eventType !== "user.message" || !isInternalTurn(item.content)) return false;
      // Delegation wake is an internal trigger inside the original 1:1 chat, not a scoped pollution.
      const text = String(item.content || "");
      // 凭证卡片保存后的续跑同样是原会话内的内部触发，不应让会话被判定为污染而另开会话。
      return !text.includes("[DELEGATION_WAKE]") && !text.includes("[CREDENTIAL_FORM_SAVED]");
    });
  } catch {
    return false;
  }
}

async function ensureChat(user, agentId, title) {
  const existing = store.getSession(user.id, agentId);
  if (existing?.chatId && existing?.sessionId && !(await sessionPolluted(user.token, existing.sessionId))) {
    return existing;
  }
  const chats = await listChats(user.token);
  let found = null;
  if (!existing?.sessionId) {
    for (const item of chats) {
      if (item.agentId !== agentId || item.status !== "active" || isScopedChatTitle(item.title)) continue;
      if (await sessionPolluted(user.token, item.sessionId)) continue;
      found = item;
      break;
    }
  }
  const chat = found || (await createChat(user.token, agentId, privateChatTitle()));
  const value = chatRecord(chat, agentId, user.id);
  store.setSession(user.id, agentId, value);
  return value;
}

async function ensureScopedChat(user, agentId, scope, title) {
  const existing = store.getSession(user.id, agentId, scope);
  if (existing?.chatId && existing?.sessionId) return existing;
  const chat = await createChat(user.token, agentId, title);
  const value = chatRecord(chat, agentId, user.id);
  store.setSession(user.id, agentId, value, scope);
  return value;
}

// 每人首次登录自动创建/复用仅本人可见的个人专属主 Bot（per-user 并发幂等锁在模块内）。
async function ensurePrimary(user) {
  return primaryBotService.ensurePrimary(user);
}

async function botCard(user, agent, listing = null) {
  const profile = store.profile(agent.id);
  let preview = "";
  let sessionId = "";
  try {
    const session = await ensureChat(user, agent.id, agent.name);
    sessionId = session.sessionId;
    const events = await listEvents(user.token, session.sessionId);
    const messages = eventsToMessages(events);
    const last = messages[messages.length - 1];
    preview = last ? String(last.content?.map((block) => block.text || "").join("") || "").slice(0, 80) : "";
  } catch {
    preview = "";
  }
  return {
    agent_id: agent.id,
    owner_id: listing?.owner_id || user.id,
    name: listing?.name || agent.name,
    avatar_url: listing?.avatar_url || profile.avatar_url || "",
    summary: listing?.summary || profile.summary || agent.description || "",
    preview,
    session_id: sessionId,
    listing_id: listing?.id || "",
    subscribed: Boolean(listing),
  };
}

function preferenceOf(userId, agentId) {
  return store.state.preferences.find((item) => item.user_id === userId && item.agent_id === agentId)?.content || "";
}

async function getUserBotPref(userId, agentId) {
  if (plazaDb) {
    try {
      return await plazaDb.getUserPref(userId, agentId);
    } catch {
      // fallback
    }
  }
  return {
    user_id: userId,
    agent_id: agentId,
    rules: "",
    subscribed: false,
    preferences: store.state.preferences.filter((p) => p.user_id === userId && p.agent_id === agentId).map((p) => p.content),
    scoped_sessions: {},
  };
}

async function withPreference(_user, _agentId, text) {
  // Hot memory (profile, behavior rules, communication preferences) is injected by
  // service-dataplane UserHotMemoryMiddleware in the system prompt layer, and cold memory
  // (project contexts, bot private/public memory, shared knowledge) is fetched on demand
  // via user_memory_search. Never prepend them into user message history.
  return text;
}

async function waitForReply(token, sessionId, afterSeq, timeoutMs = 300000) {
  const started = Date.now();
  // timeoutMs === 0: wait until this turn is idle or explicitly failed. A fixed deadline is not a result.
  const unlimited = timeoutMs === 0;
  while (unlimited || Date.now() - started < timeoutMs) {
    let events;
    try {
      events = await listEvents(token, sessionId);
    } catch {
      await new Promise((resolve) => setTimeout(resolve, 800));
      continue;
    }
    const fresh = events.filter((item) => Number(item.seq || 0) > afterSeq);
    const errored = fresh.some((item) => item.eventType === "session.status_error");
    const idle = fresh.some((item) => item.eventType === "session.status_idle");
    if (errored || idle) {
      const text = lastAssistantText(fresh) || "";
      if (errored && !String(text).trim()) return "（执行失败）";
      return text;
    }
    await new Promise((resolve) => setTimeout(resolve, 800));
  }
  return lastAssistantText(await listEvents(token, sessionId)) || "（回复超时）";
}

async function waitScopedTurn(user, agentId, scope) {
  const session = store.getSession(user.id, agentId, scope);
  if (!session?.sessionId) return null;
  const events = await listEvents(user.token, session.sessionId);
  let afterSeq = 0;
  for (const item of events) {
    if (item.eventType === "user.message") afterSeq = Number(item.seq || 0);
  }
  return waitForReply(user.token, session.sessionId, afterSeq, 0);
}

async function runBotTurn(user, agentId, text, scope = "", timeoutMs = 300000) {
  const session = scope
    ? await ensureScopedChat(
        user,
        agentId,
        scope,
        scope.startsWith("deleg:")
          ? `Bot 互聊 deleg:${scope.split(":")[1] || ""} ${agentId}`.trim()
          : scopedChatTitle(scope.split(":")[0], scope.split(":")[1], agentId),
      )
    : await ensureChat(user, agentId, agentId);
  const before = await listEvents(user.token, session.sessionId);
  const afterSeq = before.length ? Number(before[before.length - 1].seq || 0) : 0;
  const formatted = await withPreference(user, agentId, text);
  await sendTurn(user.token, session.chatId, formatted);
  return waitForReply(user.token, session.sessionId, afterSeq, timeoutMs);
}

async function abortScopedChat(user, agentId, scope) {
  const session = store.getSession(user.id, agentId, scope);
  if (!session?.sessionId) return;
  try {
    await abortSession(user.token, session.sessionId);
  } catch {
    const rt = session.runtimeSessionId || (await runtimeSessionIdOf(user, session.sessionId).catch(() => ""));
    if (rt) await interruptRuntimeSession(user.token, rt).catch(() => undefined);
  }
}

const dispatchWorker = plazaDb ? new DispatchQueueWorker(plazaDb) : null;
const orchestrator = plazaDb
  ? new BotCommOrchestrator({
      db: plazaDb,
      worker: dispatchWorker,
      listVisibleAgents: (u) => visibleAgents(u),
      runBotTurnScoped: (u, botId, prompt, scope, timeoutMs) => runBotTurn(u, botId, prompt, scope, timeoutMs),
      waitScopedTurn: (u, botId, scope) => waitScopedTurn(u, botId, scope),
      abortScopedChat: (u, botId, scope) => abortScopedChat(u, botId, scope),
      resolveUserForQueue: async (uid) => usersById.get(uid) || null,
    })
  : null;

const delegationRunner = plazaDb
  ? new DelegationRunner({
      db: plazaDb,
      resolveUser: async (uid) => usersById.get(uid) || null,
      assertBotVisible: (u, botId) => assertVisibleBot(u, botId),
      runBotTurn: (u, botId, prompt, scope, timeoutMs) => runBotTurn(u, botId, prompt, scope, timeoutMs),
      abortScopedChat: (u, botId, scope) => abortScopedChat(u, botId, scope),
      lookupScopeSession: (userId, botId, scope) => store.getSession(userId, botId, scope),
      sendOriginTurn: async (user, delegation, message) => {
        let chatId = delegation.originChatId || "";
        if (!chatId) {
          const mapped = store.findSessionById(delegation.originSessionId);
          chatId = mapped?.chatId || "";
        }
        if (!chatId) {
          const chats = await listChats(user.token);
          const found = chats.find((item) => item.sessionId === delegation.originSessionId || item.runtimeSessionId === delegation.originSessionId);
          chatId = found?.id || "";
        }
        if (!chatId) {
          throw new Error("找不到原 1对1 会话，无法唤醒协调 Bot");
        }
        await sendTurn(user.token, chatId, message);
      },
    })
  : null;

if (dispatchWorker && delegationRunner) {
  dispatchWorker.register("delegation_step", (item) => delegationRunner.handleStep(item));
  dispatchWorker.register("delegation_wake", (item) => delegationRunner.handleWake(item));
  const prevDeadLetter = dispatchWorker.onDeadLetter;
  dispatchWorker.onDeadLetter = async (item, err) => {
    if (prevDeadLetter) await Promise.resolve(prevDeadLetter(item, err)).catch(() => undefined);
    const payload = item?.payload || {};
    if ((item?.kind === "delegation_step" || item?.kind === "delegation_wake") && payload.delegation_id) {
      await delegationRunner.failMissingUser(
        payload.delegation_id,
        payload.step_id || "",
        "后台派活多次重试失败：" + String(err?.message || err || "dead_letter"),
      );
    }
  };
}

async function assertVisibleBot(user, botId) {
  if (orchestrator) {
    return orchestrator.assertBotVisible(user, botId);
  }
  const agents = await visibleAgents(user);
  const found = agents.find((a) => a.id === botId);
  if (!found) {
    const err = new Error(`Bot 不可见或无访问权限：${botId}`);
    err.status = 403;
    throw err;
  }
  return found;
}

/**
 * PG 模式重启冷启动兜底：adapter 重启后 store.state.sessions 可能尚未经 /bot-plaza/home 重建。
 * 仅用当前登录用户自己的 token 向控制面查询本人 chats（控制面按 creatorRef 过滤），
 * 命中后仍须通过 Bot 可见性/归属校验，绝不降级跨用户隔离。失败一律返回 null，由调用方按原规则拒绝。
 */
async function hydrateUserSessionFromControl(user, sessionId) {
  const value = String(sessionId || "").trim();
  if (!value || !user?.token) return null;
  let chats;
  try {
    chats = await listChats(user.token);
  } catch {
    return null;
  }
  if (!Array.isArray(chats)) return null;
  const chat = chats.find((item) => {
    if (!item || item.status === "archived") return false;
    const local = String(item.sessionId || item.session_id || "");
    const runtime = String(item.runtimeSessionId || item.runtime_session_id || "");
    return (local && local === value) || (runtime && runtime === value);
  });
  if (!chat) return null;
  const agentId = String(chat.agentId || chat.agent_id || "").trim();
  if (!agentId) return null;
  try {
    await assertVisibleBot(user, agentId);
  } catch {
    return null;
  }
  const normalized = {
    ...chat,
    sessionId: chat.sessionId || chat.session_id || "",
    runtimeSessionId: chat.runtimeSessionId || chat.runtime_session_id || "",
  };
  const record = chatRecord(normalized, agentId, user.id);
  store.setSession(user.id, agentId, record);
  return { key: `${user.id}:${agentId}`, record };
}

/**
 * /compress 统一授权解析：只信任服务端保存的会话映射（store.state.sessions），
 * 同时支持按本地 sessionId 与 runtimeSessionId 反查；绝不把客户端传入的 ID 原样透传给数据面。
 * 返回 { runtimeSessionId, agentId }；映射未命中、归属他人或 Bot 不可见均抛出 403（缺少 session_id 为 400），此时不会调用数据面。
 */
async function resolveAuthorizedCompressSession({ user, sessionId, requestedAgentId }) {
  const value = String(sessionId || "").trim();
  if (!value) {
    const err = new Error("缺少 session_id，无法执行上下文压缩");
    err.status = 400;
    throw err;
  }
  const entries = Object.entries(store.state.sessions || {});
  let hit = entries.find(([, item]) => item && (item.sessionId === value || item.runtimeSessionId === value));
  if (!hit) {
    // 冷启动兜底：仅在内存映射未命中时，按本人 token 回查控制面 chats。
    const hydrated = await hydrateUserSessionFromControl(user, value);
    if (hydrated) hit = [hydrated.key, hydrated.record];
  }
  if (!hit) {
    // 与 assertSessionAccess 对齐：映射未命中（含冷启动按本人 token 回查仍未命中）统一 403，
    // 不用 404/403 区分会话映射状态，避免泄露会话是否存在。
    const err = new Error("无权操作该会话或会话不存在");
    err.status = 403;
    throw err;
  }
  const [key, mapped] = hit;
  // 归属用户：优先记录内 userId，否则取存储键 "<userId>:<agentId>[:<scope>]" 的首段。
  const ownerUserId = String(mapped.userId || String(key).split(":")[0] || "");
  if (!ownerUserId || ownerUserId !== String(user.id)) {
    const err = new Error("无权操作其他用户的会话");
    err.status = 403;
    throw err;
  }
  const resolvedAgentId = String(mapped.agentId || String(key).split(":")[1] || "");
  if (!resolvedAgentId) {
    const err = new Error("会话缺少所属 Bot，无法执行上下文压缩");
    err.status = 404;
    throw err;
  }
  const requested = String(requestedAgentId || "").trim();
  if (requested && requested !== resolvedAgentId) {
    const err = new Error("agent_id 与会话所属 Bot 不一致");
    err.status = 403;
    throw err;
  }
  await assertVisibleBot(user, resolvedAgentId);
  let runtimeSessionId = String(mapped.runtimeSessionId || "");
  if (!runtimeSessionId && mapped.sessionId) {
    // 映射缺少 runtimeSessionId 时，仅用已授权的本地 sessionId 向控制面查询，失败即拒绝。
    try {
      const session = await getControlSession(user.token, mapped.sessionId);
      runtimeSessionId = String(session?.runtimeSessionId || session?.sessionId || "");
    } catch {
      runtimeSessionId = "";
    }
  }
  if (!runtimeSessionId) {
    const err = new Error("会话不存在或未建立映射，无法执行上下文压缩");
    err.status = 404;
    throw err;
  }
  return { runtimeSessionId, agentId: resolvedAgentId };
}


/**
 * 通用会话归属 + Bot 可见性校验（由 /compress 的 resolveAuthorizedCompressSession 泛化而来）。
 * 只信任服务端保存的会话映射（store.state.sessions），同时支持本地 sessionId 与 runtimeSessionId 反查。
 * 未建立映射、归属他人、或会话所属 Bot 对当前用户不可见（含他人私有主 Bot）一律 403；
 * 校验失败时绝不调用上游控制面/数据面。
 */
async function assertSessionAccess(user, sessionId, requestedAgentId = "") {
  const value = String(sessionId || "").trim();
  const deny = (message) => {
    const err = new Error(message);
    err.status = 403;
    return err;
  };
  if (!value) throw deny("缺少 session_id");
  let hit = Object.entries(store.state.sessions || {}).find(
    ([, item]) => item && (item.sessionId === value || item.runtimeSessionId === value),
  );
  if (!hit) {
    // 冷启动兜底：仅在内存映射未命中时，按本人 token 回查控制面 chats；他人已映射会话不会走到这里。
    const hydrated = await hydrateUserSessionFromControl(user, value);
    if (hydrated) hit = [hydrated.key, hydrated.record];
  }
  if (!hit) throw deny("无权操作该会话或会话不存在");
  const [key, mapped] = hit;
  const ownerUserId = String(mapped.userId || String(key).split(":")[0] || "");
  if (!ownerUserId || ownerUserId !== String(user.id)) throw deny("无权操作其他用户的会话");
  const resolvedAgentId = String(mapped.agentId || String(key).split(":")[1] || "");
  if (!resolvedAgentId) throw deny("会话缺少所属 Bot，拒绝访问");
  const requested = String(requestedAgentId || "").trim();
  if (requested && requested !== resolvedAgentId) throw deny("agent_id 与会话所属 Bot 不一致");
  try {
    await assertVisibleBot(user, resolvedAgentId);
  } catch {
    throw deny("无权访问该会话所属 Bot");
  }
  return { mapped, agentId: resolvedAgentId, sessionId: String(mapped.sessionId || value) };
}

function isCompressCommandText(text) {
  return String(text || "").trim().toLowerCase() === "/compress";
}

function chatInputHasUploads(body) {
  const blocks = Array.isArray(body?.input?.content) ? body.input.content : [];
  return blocks.some((block) => block && typeof block === "object" && block.type && block.type !== "text");
}

const enrichMcpAppMetadata = createMcpAppMetadataEnricher();

async function runtimeSessionIdOf(user, sessionId) {
  const value = String(sessionId || "");
  if (value.startsWith("sess_")) return value;
  const mapped =
    store.findSessionById(value) ||
    Object.values(store.state.sessions).find((item) => item.runtimeSessionId === value) ||
    null;
  if (mapped?.runtimeSessionId) return mapped.runtimeSessionId;
  const session = await getControlSession(user.token, value);
  return session.sessionId || session.runtimeSessionId || value;
}


async function proxyMcpAppResolve(req, res, user, runtimeSessionId, search, toolName) {
  let status = 502;
  let text = "";
  let contentType = null;
  try {
    const upstream = await fetch(
      `${resolveGatewayBase()}/api/sessions/${encodeURIComponent(runtimeSessionId)}/mcp-apps/resolve${search}`,
      {
        method: "GET",
        headers: {
          Authorization: `Bearer ${user.token}`,
          Accept: req.headers.accept || "application/json",
        },
      },
    );
    text = await upstream.text();
    status = upstream.status;
    contentType = upstream.headers.get("content-type");
  } catch {
    status = 502;
    text = "";
  }
  const normalized = normalizeMcpAppResolveResponse(status, text, toolName);
  res.writeHead(normalized.status, {
    "Content-Type": normalized.contentType || contentType || "application/json; charset=utf-8",
    "Cache-Control": "no-store",
  });
  res.end(normalized.body);
}

async function proxyJava(req, res, user, pathname, search = "", optionalResource = false) {
  const upstream = await fetch(`${resolveGatewayBase()}${pathname}${search}`, {
    method: req.method,
    headers: {
      Authorization: `Bearer ${user.token}`,
      Accept: req.headers.accept || "application/json",
      ...(req.method === "POST" ? { "Content-Type": "application/json" } : {}),
    },
    body: req.method === "POST" ? JSON.stringify(await readJson(req)) : undefined,
  });
  const text = await upstream.text();
  if (optionalResource && !upstream.ok) {
    res.writeHead(200, {
      "Content-Type": "application/json; charset=utf-8",
      "Cache-Control": "no-store",
    });
    res.end(JSON.stringify({ supported: false, html: "" }));
    return;
  }
  res.writeHead(upstream.status, {
    "Content-Type": upstream.headers.get("content-type") || "application/json; charset=utf-8",
    "Cache-Control": "no-store",
  });
  res.end(text);
}

async function persistEnterpriseSsoProfile(userId, profile) {
  const bootstrapAdmin = matchesAdminBootstrap(profile);
  const payload = {
    user_id: userId,
    provider: "bgi_iam",
    external_sub: profile.externalSub || profile.username || "",
    employee_no: profile.employeeNo || profile.username || "",
    display_name: profile.displayName || profile.username || "",
    email: profile.email || "",
    department: profile.department || "",
    dingtalk_union_id: profile.dingtalkUnionId || "",
    dingtalk_staff_id: profile.dingtalkStaffId || "",
    bootstrap_admin: bootstrapAdmin,
  };
  if (plazaDb) {
    await plazaDb.upsertEnterpriseProfile(payload);
    return;
  }
  store.upsertEnterpriseProfile(payload);
  if (bootstrapAdmin) {
    const cur = store.getEnterpriseRoles(userId);
    store.setEnterpriseRoles(userId, normalizeEnterpriseRoles([...cur, "admin"]));
  }
}

async function loginSsoUser(profile) {
  const username = String(profile.username || "").trim();
  if (!username) {
    const error = new Error("IAM 未返回用户名");
    error.status = 401;
    throw error;
  }
  const admin = await loginJava(ADMIN_USER, ADMIN_PASSWORD);
  const users = await adminListUsers(admin.token);
  const existing = (Array.isArray(users) ? users : users.items || []).find((item) => item.username === username);
  const existingUserId = existing?.userId || existing?.id || "";

  let stored = "";
  if (plazaDb && existingUserId) {
    try {
      const cred = await plazaDb.getEnterpriseSsoCredential(existingUserId);
      stored = cred?.secret || "";
    } catch {
      stored = "";
    }
  }
  if (!stored) {
    stored = store.ssoPassword(username);
  }
  if (stored) {
    try {
      const login = await loginJava(username, stored);
      if (plazaDb) {
        await plazaDb.putEnterpriseSsoCredential(login.userId, stored).catch(() => {});
      }
      await persistEnterpriseSsoProfile(login.userId, profile);
      return login;
    } catch {
      // Password may have been rotated; recreate the local mapping below.
    }
  }
  const password = stored || `Sso-${randomUUID()}`;
  if (!existing) {
    await adminCreateUser(admin.token, username, password);
  } else {
    await adminResetPassword(admin.token, existingUserId, password);
  }
  const login = await loginJava(username, password);
  if (plazaDb) {
    await plazaDb.putEnterpriseSsoCredential(login.userId, password);
  } else {
    store.setSsoPassword(username, password);
  }
  await persistEnterpriseSsoProfile(login.userId, profile);
  return login;
}

// M2/M3：读取控制面 plaza KV 中登记的用户个人主 Bot（user_primary_bot）。
async function resolvePersistedPrimaryBotId(userId) {
  if (!plazaDb || !userId) return "";
  const kv = await plazaDb.listKV("user_primary_bot");
  const items = kv?.items && typeof kv.items === "object" ? kv.items : kv;
  let value = items?.[String(userId)];
  if (typeof value === "string" && value.trim().startsWith("{")) {
    try { value = JSON.parse(value); } catch {}
  }
  const id = typeof value === "string" ? value : value?.primary_bot_id;
  return String(id || "");
}

async function resolvePersistedBotOwnerId(agentId) {
  const id = String(agentId || "").trim();
  if (!id) return "";
  if (plazaDb && typeof plazaDb.getBotOwner === "function") {
    try {
      const data = await plazaDb.getBotOwner(id);
      const owner = String(data?.owner_id || "").trim();
      if (owner) return owner;
    } catch {}
  }
  if (plazaDb && typeof plazaDb.listKV === "function") {
    try {
      const kv = await plazaDb.listKV("private_bot_meta");
      const items = kv?.items && typeof kv.items === "object" ? kv.items : kv;
      let meta = items?.[id];
      if (typeof meta === "string" && meta.trim().startsWith("{")) {
        try { meta = JSON.parse(meta); } catch {}
      }
      const owner = String(meta?.owner_id || "").trim();
      if (owner) return owner;
    } catch {}
  }
  if (plazaDb && typeof plazaDb.listPortalListings === "function") {
    try {
      const data = await plazaDb.listPortalListings({ includeArchived: true });
      const items = Array.isArray(data?.items) ? data.items : Array.isArray(data) ? data : [];
      const hit = items.find((item) => String(item?.public_agent_id || item?.agent_id || "") === id);
      const owner = String(hit?.publisher_id || hit?.owner_id || "").trim();
      if (owner) return owner;
    } catch {}
  }
  try {
    const detail = await getAgent(await getAistioAdminToken(), id);
    const labels = detail?.catalog?.labels && typeof detail.catalog.labels === "object" ? detail.catalog.labels : {};
    const owner = String(labels["plaza.owner_id"] || "").trim();
    if (owner) return owner;
  } catch {}
  return "";
}

// M3：凭证卡片保存后，向原会话发送一条内部续跑消息（前端隐藏），由智能体调用 test_global_connector 并在同一会话汇报结果。
async function continueCredentialFormInSession(user, sessionId, info) {
  const sid = String(sessionId || "").trim();
  if (!sid || !user?.token) return false;
  const entries = Object.values(store.state.sessions || {});
  const mapped = entries.find((item) => item && (item.sessionId === sid || item.runtimeSessionId === sid));
  if (!mapped?.chatId) return false;
  const parts = [
    "[CREDENTIAL_FORM_SAVED] 用户已通过安全凭证卡片保存「" + String(info?.targetName || "连接器") + "」的凭证。",
    "form_id=" + String(info?.formId || ""),
    "credential_ref=" + String(info?.credentialRef || ""),
  ];
  if (info?.targetId) parts.push("connector_id=" + String(info.targetId));
  parts.push("请调用 test_global_connector 测试该连接器连通性，并在本会话中向用户汇报脱敏后的结果。不要索要或复述任何密钥。");
  await sendTurn(user.token, mapped.chatId, parts.join(" "));
  return true;
}

async function handle(req, res) {
  const url = new URL(req.url, `http://${req.headers.host}`);
  const { pathname } = url;
  const method = req.method || "GET";

  if (method === "GET" && pathname === "/health") {
    json(res, 200, { ok: true, pg_plaza: Boolean(plazaDb), java: resolveGatewayBase() });
    return;
  }

  if (await desktopReleases.handlePublicRoute({ req, res, pathname, method, json, fail })) {
    return;
  }

  if (method === "POST" && pathname === CREATE_BOT_PATH) {
    await handleBotManagementRequest(req, res, {
      service: botManagementService,
      expectedToken: process.env.BUILDER_INTERNAL_TOKEN || "",
      readJson,
      json,
    });
    return;
  }

  // 数据面内部调用（X-Builder-Internal-Token 鉴权），必须在浏览器登录校验之前处理。
  if (pathname === TOOL_APPROVAL_EVALUATE_PATH && method === "POST") {
    await handleInternalToolApprovalEvaluate({ req, res, readBody: readJson, json, botManagementService, store, resolvePrimaryBotId: resolvePersistedPrimaryBotId, resolveBotOwnerId: resolvePersistedBotOwnerId });
    return;
  }
  if (pathname === MAIN_BOT_TOOL_EXECUTE_PATH && method === "POST") {
    await handleInternalMainBotToolExecute({
      req,
      res,
      readBody: readJson,
      json,
      botManagementService,
      store,
      resolvePrimaryBotId: resolvePersistedPrimaryBotId,
      resolveBotOwnerId: resolvePersistedBotOwnerId,
      getUserToken: (uid) => usersById.get(String(uid))?.token || "",
      getUser: (uid) => usersById.get(String(uid)) || { id: String(uid || "") },
      getAdminToken: () => getAistioAdminToken(),
      adapterBaseUrl: resolveAdapterBase(req),
    });
    return;
  }
  if (await handleInternalCredentialFormRoute({ req, res, pathname, method, url, readBody: readJson, json, botManagementService, store, getUserToken: (uid) => usersById.get(String(uid))?.token || "", getAdminToken: () => getAistioAdminToken() })) {
    return;
  }

  if (method === "POST" && pathname === "/mcp/bot-comm") {
    if (!orchestrator) return fail(res, 503, "Bot 通信底座未启用 PostgreSQL 模式");
    await handleBotCommMcpRequest(req, res, {
      orchestrator,
      secret: BOT_COMM_MCP_SECRET,
      resolveUserById: async (uid) => usersById.get(uid) || null,
      readJson,
    });
    return;
  }

  if (method === "GET" && pathname === "/bot-plaza/auth/config") {
    const config = loadUmsConfig();
    json(res, 200, {
      allowLocalRegister: isLocalRegisterAllowed(),
      ssoEnabled: Boolean(config.clientId && config.clientSecret),
    });
    return;
  }

  if (method === "POST" && pathname === "/bot-plaza/auth/login") {
    const body = await readJson(req);
    try {
      const login = await loginJava(body.username, body.password);
      tokens.set(login.token, {
        token: login.token,
        userId: login.userId,
        username: login.username,
        roles: login.roles || [],
      });
      const identity = await resolveEnterpriseIdentity(login.userId, login.username, login.roles || []);
      const user = store.upsertUser({
        id: login.userId,
        username: login.username,
        display_name: identity.display_name || login.username,
        roles: identity.roles,
        enterprise_roles: identity.enterprise_roles,
        is_platform_admin: identity.is_platform_admin,
        employee_no: identity.employee_no,
        email: identity.email,
        department: identity.department,
      });
      json(res, 200, { ...user, token: login.token });
    } catch (error) {
      fail(res, error.status || 401, "用户名或密码错误");
    }
    return;
  }

  if (method === "GET" && pathname === "/bot-plaza/auth/sso/start") {
    const config = loadUmsConfig();
    if (!config.clientId || !config.clientSecret) {
      fail(res, 500, "未配置公司统一登录");
      return;
    }
    const state = ssoSession.issueState();
    redirect(
      res,
      buildAuthorizeUrl({
        authorizationUri: config.authorizationUri,
        clientId: config.clientId,
        redirectUri: config.redirectUri,
        state,
      }),
    );
    return;
  }

  if (method === "GET" && pathname === "/bot-plaza/auth/sso/callback") {
    const config = loadUmsConfig();
    const home = `${config.publicBase}/`;
    try {
      const code = url.searchParams.get("code") || "";
      const state = url.searchParams.get("state") || "";
      if (!code || !ssoSession.takeState(state)) {
        throw new Error("统一登录状态无效，请重试");
      }
      const token = await exchangeUmsCode(config, code);
      const profile = await fetchUmsProfile(config, token.accessToken);
      const login = await loginSsoUser(profile);
      const ticket = ssoSession.issueTicket({
        token: login.token,
        userId: login.userId,
        username: login.username,
        displayName: profile.displayName,
        roles: login.roles || [],
      });
      redirect(res, `${home}?sso_ticket=${encodeURIComponent(ticket)}`);
    } catch (error) {
      redirect(res, `${home}?sso_error=${encodeURIComponent(error.message || "统一登录失败")}`);
    }
    return;
  }

  if (method === "POST" && pathname === "/bot-plaza/auth/sso/complete") {
    const body = await readJson(req);
    const payload = ssoSession.takeTicket(body.ticket);
    if (!payload?.token) {
      fail(res, 401, "统一登录已失效，请重试");
      return;
    }
    tokens.set(payload.token, {
      token: payload.token,
      userId: payload.userId,
      username: payload.username,
      roles: payload.roles || [],
    });
    const identity = await resolveEnterpriseIdentity(payload.userId, payload.username, payload.roles || []);
    const user = store.upsertUser({
      id: payload.userId,
      username: payload.username,
      display_name: identity.display_name || payload.displayName || payload.username,
      roles: identity.roles,
      enterprise_roles: identity.enterprise_roles,
      is_platform_admin: identity.is_platform_admin,
      employee_no: identity.employee_no,
      email: identity.email,
      department: identity.department,
    });
    json(res, 200, { ...user, token: payload.token });
    return;
  }

  if (method === "POST" && pathname === "/bot-plaza/auth/register") {
    if (!isLocalRegisterAllowed()) {
      fail(res, 403, "管理员已关闭自助注册，请使用公司统一登录");
      return;
    }
    const body = await readJson(req);
    try {
      const admin = await loginJava(ADMIN_USER, ADMIN_PASSWORD);
      await adminCreateUser(admin.token, body.username, body.password);
      const login = await loginJava(body.username, body.password);
      tokens.set(login.token, {
        token: login.token,
        userId: login.userId,
        username: login.username,
        roles: login.roles || [],
      });
      const user = store.upsertUser({
        id: login.userId,
        username: login.username,
        display_name: body.display_name || login.username,
        roles: plazaRoles(login.roles || []),
      });
      json(res, 200, { ...user, token: login.token });
    } catch (error) {
      fail(res, error.status || 400, error.message || "注册失败");
    }
    return;
  }

  const user = await currentUser(req);

  if (method === "GET" && pathname === "/bot-plaza/me") {
    const fresh = await ensurePrimary(user);
    json(res, 200, { ...fresh, token: user.token });
    return;
  }

  if (method === "GET" && (pathname === "/bot-plaza/admin/enterprise-roles" || pathname === "/bot-plaza/admin/users")) {
    requireEnterpriseRole(user, "admin");
    if (plazaDb) {
      const data = await plazaDb.listEnterpriseUsers();
      json(res, 200, { items: Array.isArray(data?.items) ? data.items : [] });
      return;
    }
    const items = Object.values(store.state.users || {}).map((u) => {
      const prof = store.getEnterpriseProfile(u.id);
      const isPlatformAdmin = Boolean(u.is_platform_admin || (Array.isArray(u.roles) && u.roles.includes("admin")));
      return {
        user_id: u.id,
        username: u.username,
        display_name: prof?.display_name || u.display_name || u.username,
        employee_no: prof?.employee_no || u.employee_no || "",
        email: prof?.email || u.email || "",
        department: prof?.department || u.department || "",
        enterprise_roles: normalizeEnterpriseRoles(store.getEnterpriseRoles(u.id), { isPlatformAdmin }),
        is_platform_admin: isPlatformAdmin,
      };
    });
    json(res, 200, { items });
    return;
  }

  const entRoleMatch =
    pathname.match(/^\/bot-plaza\/admin\/enterprise-roles\/([^/]+)$/) ||
    pathname.match(/^\/bot-plaza\/admin\/users\/([^/]+)\/roles$/);
  if (entRoleMatch && method === "PUT") {
    requireEnterpriseRole(user, "admin");
    const targetUserId = decodeURIComponent(entRoleMatch[1]);
    const body = await readJson(req);
    const roles = Array.isArray(body.roles) ? body.roles : [];
    try {
      if (plazaDb) {
        const updated = await plazaDb.putEnterpriseUserRoles(targetUserId, roles, user.id);
        json(res, 200, updated);
        return;
      }
      const platformAdminIds = new Set(
        Object.values(store.state.users || {})
          .filter((u) => u.is_platform_admin)
          .map((u) => u.id),
      );
      const updated = updateStoreEnterpriseRoles(store, targetUserId, roles, user.id, platformAdminIds);
      json(res, 200, updated);
    } catch (error) {
      fail(res, error.status || 400, error.message || "更新角色失败");
    }
    return;
  }

  if (method === "GET" && pathname === "/bot-plaza/home") {
    const freshUser = await ensurePrimary(user);
    const agents = await visibleAgents({ ...user, ...freshUser, token: user.token });
    const bots = [];
    for (const agent of agents) bots.push(await botCard(user, agent));
    for (const sub of store.state.subscriptions.filter((item) => item.user_id === user.id)) {
      const listing = store.state.listings.find((item) => item.id === sub.listing_id && item.status === "published");
      if (!listing) continue;
      if (bots.some((item) => item.agent_id === listing.agent_id)) continue;
      if (await primaryBotService.isPrivateBot(user, listing.agent_id)) continue; // 订阅入口不得绕过私有 Bot 隔离
      bots.push(
        await botCard(
          user,
          { id: listing.agent_id, name: listing.name, description: listing.summary },
          listing,
        ),
      );
    }
    let groups = [];
    if (plazaDb) {
      const pgGroups = await plazaDb.listGroups(user.id);
      const pgMembers = pgGroups.members || [];
      groups = (pgGroups.groups || []).map((group) => ({
        ...group,
        members: pgMembers
          .filter((item) => item.group_id === group.id && item.member_type === "bot")
          .map((item) => {
            const bot = bots.find((entry) => entry.agent_id === item.member_id);
            return {
              member_type: "bot",
              member_id: item.member_id,
              display_name: bot?.name || item.display_name || "",
              avatar_url: bot?.avatar_url || "",
            };
          }),
      }));
    } else {
      const groupIds = new Set(
        store.state.groupMembers
          .filter((item) => item.member_type === "user" && item.member_id === user.id)
          .map((item) => item.group_id),
      );
      groups = store.state.groups
        .filter((item) => groupIds.has(item.id))
        .sort((a, b) => String(b.created_at).localeCompare(String(a.created_at)))
        .map((group) => ({
          ...group,
          members: store.state.groupMembers
            .filter((item) => item.group_id === group.id && item.member_type === "bot")
            .map((item) => {
              const bot = bots.find((entry) => entry.agent_id === item.member_id);
              return {
                member_type: "bot",
                member_id: item.member_id,
                display_name: bot?.name || item.display_name || "",
                avatar_url: bot?.avatar_url || "",
              };
            }),
        }));
    }
    const folders = store.state.folders
      .filter((item) => item.user_id === user.id)
      .sort((a, b) => (a.sort_order || 0) - (b.sort_order || 0))
      .map((folder) => ({
        ...folder,
        items: store.state.folderItems
          .filter((item) => item.folder_id === folder.id)
          .map((item) => ({ item_type: item.item_type, item_id: item.item_id })),
      }));
    json(res, 200, {
      user: { ...freshUser, token: user.token },
      primary_bot_id: freshUser.primary_bot_id || "",
      bots,
      groups,
      folders,
      threads: store.state.threads.filter((item) => item.user_id === user.id).sort((a, b) => String(b.created_at).localeCompare(String(a.created_at))),
      inbox: store.state.inbox.filter((item) => item.user_id === user.id).sort((a, b) => String(b.updated_at).localeCompare(String(a.updated_at))),
      sidebar: store.listSidebar(user.id),
    });
    return;
  }

  const inboxMatch = pathname.match(/^\/bot-plaza\/inbox\/([^/]+)\/([^/]+)\/(read|unread)$/);
  if (inboxMatch && method === "POST") {
    const [, kind, refId, action] = inboxMatch;
    if (action === "read") {
      const item = store.state.inbox.find((entry) => entry.user_id === user.id && entry.kind === kind && entry.ref_id === refId);
      if (item) item.unread = 0;
      store.save();
    } else {
      store.touchInbox(user.id, kind, refId, kind, "标为未读", 1);
    }
    json(res, 200, { ok: true });
    return;
  }

  if (method === "POST" && pathname === "/bot-plaza/sidebar") {
    const body = await readJson(req);
    json(
      res,
      200,
      store.upsertSidebar(
        user.id,
        body.item_type,
        body.item_id,
        body.pinned == null ? null : Number(Boolean(body.pinned)),
        body.hidden == null ? null : Number(Boolean(body.hidden)),
      ),
    );
    return;
  }

  if (await handleBotPortalRoute({ req, res, url, pathname, method, user, plazaDb, json, fail, readJson, requireRole, assertVisibleBot })) {
    return;
  }
  if (await handleCredentialFormBrowserRoute({ req, res, pathname, method, url, user, readBody: readJson, json, getUserToken: (uid) => usersById.get(String(uid))?.token || "", getAdminToken: () => getAistioAdminToken(), continueInSession: continueCredentialFormInSession })) {
    return;
  }

  if (await handleToolApprovalBrowserRoute({ req, res, pathname, method, user, readBody: readJson, json })) {
    return;
  }

  if (await handleBotMemoryRoute({ req, res, url, pathname, method, user, plazaDb, json, fail, readJson, assertVisibleBot })) {
    return;
  }
  if (await handleTokenUsageRoute({ req, res, url, pathname, method, user, plazaDb, json, fail })) {
    return;
  }
  if (await handleModelConfigRoute({ req, res, url, pathname, method, user, plazaDb, json, fail, readJson })) {
    return;
  }
  if (await handleQuotaAuditRoute({ req, res, url, pathname, method, user, plazaDb, json, fail, readJson })) {
    return;
  }
  if (pathname === "/bot-plaza/channels" && method === "GET") {
    const raw = await listChannels(user.token);
    const items = await Promise.all(
      (raw || []).map(async (ch) => {
        const cid = ch.channelId || ch.channel_id;
        let detail = ch;
        try {
          if (cid && !ch.properties) detail = await getChannel(user.token, cid);
        } catch {
          detail = ch;
        }
        return redactSecretsDeep({
          channel_id: detail.channelId || detail.channel_id || cid,
          type: detail.type || "dingtalk",
          default_agent_id: detail.defaultAgentId ?? detail.default_agent_id ?? "",
          disabled: detail.disabled !== false,
          started: Boolean(detail.started),
          last_error: detail.lastError || detail.last_error || "",
          dm_scope: detail.dmScope || detail.dm_scope || "PER_PEER",
          properties: detail.properties || {},
        });
      }),
    );
    json(res, 200, { channels: items, items });
    return;
  }
  if (pathname === "/bot-plaza/channels" && method === "POST") {
    await handlePlazaChannelCreate({ req, res, user, readJson, json, createChannel });
    return;
  }
  const plazaChMatch = pathname.match(/^\/bot-plaza\/channels\/([^/]+)$/);
  if (plazaChMatch) {
    const channelId = decodeURIComponent(plazaChMatch[1]);
    if (method === "PATCH" || method === "PUT") {
      requireEnterpriseRole(user, "bot_admin", "admin");
      const body = await readJson(req);
      const current = await getChannel(user.token, channelId).catch(() => ({}));
      const nextProps = buildDingtalkUpdateProperties(body, current?.properties || {});
      const payload = {
        ...(body.default_agent_id !== undefined ? { defaultAgentId: body.default_agent_id } : {}),
        ...(body.defaultAgentId !== undefined ? { defaultAgentId: body.defaultAgentId } : {}),
        ...(typeof body.disabled === "boolean" ? { disabled: body.disabled } : {}),
        ...(nextProps ? { properties: nextProps } : {}),
      };
      const updated = await updateChannel(user.token, channelId, payload);
      json(res, 200, redactSecretsDeep({ channel: updated, ...updated }));
      return;
    }
    if (method === "DELETE") {
      requireEnterpriseRole(user, "bot_admin", "admin");
      await deleteChannel(user.token, channelId);
      json(res, 200, { ok: true, deleted: true });
      return;
    }
  }
  if (await handleDingtalkBriefingRoute({
    req,
    res,
    url,
    pathname,
    method,
    user,
    controlClient: dingtalkBriefingControl,
    json,
    fail,
    readJson,
  })) {
    return;
  }
  if (await handleDwsAvatarRoute({
    req,
    res,
    url,
    pathname,
    method,
    user,
    controlClient: dwsAvatarControl,
    json,
    fail,
    readJson,
  })) {
    return;
  }
  if (await handleTemplatesKbRoute({
    req,
    res,
    url,
    pathname,
    method,
    user,
    controlClient: templatesKbControl,
    dataDir: process.env.BOT_DATA_DIR || path.join(ROOT, ".bot-data"),
    json,
    fail,
    readJson,
    createBotFromEnterpriseTemplate: async ({ user: actor, template, overrides }) => {
      const name = String(overrides?.name || template.name || "新建 Bot").trim();
      const summary = String(overrides?.summary !== undefined ? overrides.summary : template.summary || "").trim();
      const systemPrompt = String(overrides?.systemPrompt !== undefined ? overrides.systemPrompt : template.systemPrompt || "");
      const commRules = String(overrides?.communicationRules !== undefined ? overrides.communicationRules : template.communicationRules || "").trim();
      const recModelId = String(overrides?.recommendedModelId !== undefined ? overrides.recommendedModelId : template.recommendedModelId || "").trim();
      const recConnectorIds = Array.isArray(overrides?.recommendedConnectorIds)
        ? overrides.recommendedConnectorIds
        : Array.isArray(template.recommendedConnectorIds)
          ? template.recommendedConnectorIds
          : [];
      const warnings = [];

      let model;
      try {
        const sample = (await visibleAgents(actor))[0];
        if (sample) model = (await getAgent(actor.token, sample.id)).definition?.model;
      } catch {
        model = undefined;
      }

      if (recModelId && plazaDb && typeof plazaDb.listPlatformModels === "function") {
        try {
          const modelsResp = await plazaDb.listPlatformModels(actor.id);
          const list = Array.isArray(modelsResp?.items) ? modelsResp.items : [];
          const found = list.find((m) => m.id === recModelId || m.modelId === recModelId);
          if (!found || found.enabled === false) {
            warnings.push(`推荐模型「${recModelId}」当前不可用或已停用，已自动降级为平台默认模型`);
          }
        } catch {
          warnings.push(`无法校验推荐模型「${recModelId}」，已按默认模型继续创建`);
        }
      }

      if (recConnectorIds.length > 0) {
        try {
          const cList = await listConnectorTemplates(actor.token);
          const avail = new Set((Array.isArray(cList) ? cList : cList?.items || []).filter((c) => c.enabled !== false).map((c) => c.id || c.templateId));
          const missing = recConnectorIds.filter((cid) => !avail.has(cid));
          if (missing.length > 0) {
            warnings.push(`推荐连接器「${missing.join("、")}」已停用或不存在，已跳过自动绑定，创建后可在连接器中手动补充`);
          }
        } catch {
          warnings.push("推荐连接器状态校验失败，已继续创建 Bot");
        }
      }

      const canManagePublic = hasEnterpriseRole(actor, "bot_admin", "admin");
      const labels = canManagePublic
        ? undefined
        : { "plaza.visibility": "private", "plaza.owner_id": String(actor.id) };
      const created = await createAgent(actor.token, {
        name,
        description: summary,
        system: systemPrompt,
        model,
        ...(labels ? { labels } : {}),
      });
      if (!canManagePublic) {
        store.upsertProfile(created.id, actor.id, { summary, avatar_url: "", visibility: "private" }, { system: true });
        store.state.profiles[created.id].owner_id = String(actor.id);
        store.state.profiles[created.id].visibility = "private";
        store.save();
        if (plazaDb && typeof plazaDb.putKV === "function") {
          await plazaDb.putKV("private_bot_meta", String(created.id), {
            visibility: "private",
            owner_id: String(actor.id),
          }).catch(() => undefined);
        }
      } else {
        store.upsertProfile(created.id, actor.id, { summary, avatar_url: "" });
      }
      if (commRules) {
        try {
          const curPref = await getUserBotPref(actor.id, created.id);
          if (plazaDb) {
            await plazaDb.putUserPref(actor.id, created.id, { ...curPref, rules: commRules });
          }
        } catch {
          // Best-effort rule prefill
        }
      }
      const session = await ensureChat(actor, created.id, name);
      return { agent_id: created.id, session_id: session.sessionId, name, warnings };
    },
  })) {
    return;
  }
  if (await desktopReleases.handleAdminRoute({ req, res, url, pathname, method, user, json, fail })) {
    return;
  }

  if (method === "GET" && pathname === "/bot-plaza/listings") {
    const q = url.searchParams.get("q") || "";
    const category = url.searchParams.get("category") || "";
    const subscribed = new Set(
      store.state.subscriptions.filter((item) => item.user_id === user.id).map((item) => item.listing_id),
    );
    const privateListingFlags = await Promise.all(
      store.state.listings.map((item) => primaryBotService.isPrivateBot(user, item.agent_id)),
    );
    const items = store.state.listings
      .filter((item, index) => !privateListingFlags[index])
      .filter((item) => item.status === "published")
      .filter((item) => !category || item.category === category)
      .filter((item) => !q || item.name.includes(q) || (item.summary || "").includes(q))
      .sort((a, b) => (b.subscribe_count || 0) - (a.subscribe_count || 0))
      .map((item) => ({ ...item, subscribed: subscribed.has(item.id) }));
    json(res, 200, { items });
    return;
  }

  if (method === "POST" && pathname === "/bot-plaza/listings") {
    requireEnterpriseRole(user, "bot_admin", "admin");
    const body = await readJson(req);
    if (!body.agent_id) return fail(res, 400, "缺少 agent_id");
    await assertVisibleBot(user, body.agent_id);
    if (await primaryBotService.isPrivateBot(user, body.agent_id)) {
      return fail(res, 403, "个人专属私有 Bot 禁止上架到广场");
    }
    const existing = store.state.listings.find(
      (item) => item.owner_id === user.id && item.agent_id === body.agent_id && ["pending", "published"].includes(item.status),
    );
    if (existing) {
      json(res, 200, existing);
      return;
    }
    const name = body.name || (await agentName(user, body.agent_id));
    const listing = {
      id: id(),
      tenant_id: user.tenant_id,
      publisher_id: user.id,
      agent_id: body.agent_id,
      owner_id: user.id,
      name,
      avatar_url: body.avatar_url || "",
      summary: body.summary || "",
      category: body.category || "通用",
      status: "pending",
      subscribe_count: 0,
      rating_avg: 0,
      rating_count: 0,
      created_at: now(),
      updated_at: now(),
    };
    store.state.listings.push(listing);
    store.save();
    json(res, 200, listing);
    return;
  }

  if (method === "GET" && pathname === "/bot-plaza/reviews") {
    requireEnterpriseRole(user, "reviewer", "admin");
    const pending = store.state.listings.filter((item) => item.status === "pending");
    const flags = await Promise.all(pending.map((item) => primaryBotService.isPrivateBot(user, item.agent_id)));
    json(res, 200, { items: pending.filter((_, index) => !flags[index]) });
    return;
  }

  const reviewMatch = pathname.match(/^\/bot-plaza\/listings\/([^/]+)\/review$/);
  if (reviewMatch && method === "POST") {
    requireEnterpriseRole(user, "reviewer", "admin");
    const body = await readJson(req);
    const listing = store.state.listings.find((item) => item.id === reviewMatch[1]);
    if (!listing) return fail(res, 404, "上架申请不存在");
    if (await primaryBotService.isPrivateBot(user, listing.agent_id)) {
      return fail(res, 403, "个人专属私有 Bot 禁止在广场审核操作");
    }
    listing.status = body.decision === "approve" ? "published" : "rejected";
    listing.updated_at = now();
    store.state.reviews.push({
      id: id(),
      listing_id: listing.id,
      reviewer_id: user.id,
      decision: body.decision,
      reason: body.reason || "",
      created_at: now(),
    });
    store.save();
    json(res, 200, listing);
    return;
  }

  const subMatch = pathname.match(/^\/bot-plaza\/listings\/([^/]+)\/(subscribe|unsubscribe)$/);
  if (subMatch && method === "POST") {
    const listing = store.state.listings.find((item) => item.id === subMatch[1]);
    if (subMatch[2] === "subscribe") {
      if (!listing || listing.status !== "published") return fail(res, 404, "Bot 未上架");
      if (await primaryBotService.isPrivateBot(user, listing.agent_id)) {
        return fail(res, 403, "个人专属私有 Bot 禁止订阅");
      }
      try {
        await assertVisibleBot(user, listing.agent_id);
      } catch {
        return fail(res, 403, "无权订阅该 Bot");
      }
      if (!store.state.subscriptions.some((item) => item.user_id === user.id && item.listing_id === listing.id)) {
        store.state.subscriptions.push({ user_id: user.id, listing_id: listing.id, created_at: now() });
      }
    } else {
      if (listing && (await primaryBotService.isPrivateBot(user, listing.agent_id))) {
        return fail(res, 403, "个人专属私有 Bot 禁止广场订阅操作");
      }
      store.state.subscriptions = store.state.subscriptions.filter(
        (item) => !(item.user_id === user.id && item.listing_id === subMatch[1]),
      );
    }
    if (listing) {
      listing.subscribe_count = store.state.subscriptions.filter((item) => item.listing_id === listing.id).length;
    }
    store.save();
    json(res, 200, { ok: true });
    return;
  }

  const rateMatch = pathname.match(/^\/bot-plaza\/listings\/([^/]+)\/rating$/);
  if (rateMatch && method === "POST") {
    const ratingListing = store.state.listings.find((item) => item.id === rateMatch[1]);
    if (!ratingListing) return fail(res, 404, "上架申请不存在");
    if (await primaryBotService.isPrivateBot(user, ratingListing.agent_id)) {
      return fail(res, 403, "个人专属私有 Bot 禁止广场评分");
    }
    const body = await readJson(req);
    store.state.ratings = store.state.ratings.filter(
      (item) => !(item.user_id === user.id && item.listing_id === rateMatch[1]),
    );
    store.state.ratings.push({
      user_id: user.id,
      listing_id: rateMatch[1],
      score: Number(body.score),
      comment: body.comment || "",
      created_at: now(),
    });
    const scores = store.state.ratings.filter((item) => item.listing_id === rateMatch[1]);
    const listing = store.state.listings.find((item) => item.id === rateMatch[1]);
    const avg = scores.reduce((sum, item) => sum + item.score, 0) / (scores.length || 1);
    if (listing) {
      listing.rating_avg = avg;
      listing.rating_count = scores.length;
    }
    store.save();
    json(res, 200, { ok: true, rating_avg: avg, rating_count: scores.length });
    return;
  }

  if (method === "GET" && pathname === "/bot-plaza/templates") {
    json(res, 200, { items: store.state.templates });
    return;
  }

  if (method === "POST" && pathname === "/bot-plaza/bots") {
    const canManagePublic = hasEnterpriseRole(user, "bot_admin", "admin");
    const body = await readJson(req);
    const hasTemplateId = typeof body.template_id === "string" && body.template_id.trim() !== "";
    const template = hasTemplateId
      ? store.state.templates.find((item) => item.id === body.template_id)
      : null;
    if (hasTemplateId && !template) return fail(res, 404, "模板不存在");
    const name = String(body.name || template?.name || "").trim();
    if (!name) return fail(res, 400, "Bot 名称不能为空");
    let model;
    try {
      const sample = (await visibleAgents(user))[0];
      if (sample) model = (await getAgent(user.token, sample.id)).definition?.model;
    } catch {
      model = undefined;
    }
    const labels = canManagePublic
      ? undefined
      : { "plaza.visibility": "private", "plaza.owner_id": String(user.id) };
    const created = await createAgent(user.token, {
      name,
      description: String(body.description ?? template?.summary ?? "").trim(),
      system: String(body.system_prompt ?? body.system ?? template?.system_prompt ?? "").trim(),
      model,
      ...(labels ? { labels } : {}),
    });
    if (!canManagePublic) {
      store.upsertProfile(created.id, user.id, {
        summary: String(body.description ?? template?.summary ?? "").trim(),
        avatar_url: template?.avatar_url || "",
        visibility: "private",
      }, { system: true });
      store.state.profiles[created.id].owner_id = String(user.id);
      store.state.profiles[created.id].visibility = "private";
      store.save();
      if (plazaDb && typeof plazaDb.putKV === "function") {
        await plazaDb.putKV("private_bot_meta", String(created.id), {
          visibility: "private",
          owner_id: String(user.id),
        }).catch(() => undefined);
      }
    } else {
      store.upsertProfile(created.id, user.id, { summary: String(body.description ?? template?.summary ?? "").trim(), avatar_url: template?.avatar_url || "" });
    }
    const session = await ensureChat(user, created.id, name);
    json(res, 200, {
      agent_id: created.id,
      session_id: session.sessionId,
      name,
      visibility: canManagePublic ? "public" : "private",
    });
    return;
  }

  const delegListMatch = pathname.match(/^\/bot-plaza\/bots\/([^/]+)\/delegations$/);
  if (delegListMatch && method === "GET") {
    if (!plazaDb) return fail(res, 503, "Bot 通信底座未启用 PostgreSQL 模式");
    const botId = decodeURIComponent(delegListMatch[1]);
    await assertVisibleBot(user, botId);
    const session = store.getSession(user.id, botId) || (await ensureChat(user, botId, botId));
    const origin = session?.runtimeSessionId || session?.sessionId || "";
    const data = await plazaDb.listDelegations(user.id, botId, origin);
    const items = (data?.items || []).filter((item) => item.userId === user.id);
    json(res, 200, { items, origin_session_id: origin });
    return;
  }

  const delegCancelMatch = pathname.match(/^\/bot-plaza\/delegations\/([^/]+)\/cancel$/);
  if (delegCancelMatch && method === "POST") {
    if (!delegationRunner) return fail(res, 503, "Bot 通信底座未启用 PostgreSQL 模式");
    const delegationId = decodeURIComponent(delegCancelMatch[1]);
    const detail = await plazaDb.getDelegation(delegationId);
    if (!detail?.delegation || detail.delegation.userId !== user.id) {
      return fail(res, 404, "派活记录不存在");
    }
    const result = await delegationRunner.cancelForUser(user, delegationId);
    json(res, 200, result);
    return;
  }

  const botMatch = pathname.match(/^\/bot-plaza\/bots\/([^/]+)(?:\/(.*))?$/);
  if (botMatch) {
    const agentId = botMatch[1];
    const rest = botMatch[2] || "";
    const visibleBot = await assertVisibleBot(user, agentId);
    if (method === "GET" && !rest) {
      const listing = store.state.listings.find((item) => item.agent_id === agentId && item.status === "published");
      let detail;
      try {
        detail = await getAgent(user.token, agentId);
      } catch {
        detail = { catalog: { displayName: visibleBot?.name || listing?.name || agentId }, definition: { system: listing?.summary || "" } };
      }
      const userPref = await getUserBotPref(user.id, agentId);
      const profile = { ...store.profile(agentId), rules: userPref?.rules || "" };
      const session = await ensureChat(user, agentId, detail.catalog?.displayName || listing?.name || agentId);
      const runtimeSessionId = session.runtimeSessionId || (await runtimeSessionIdOf(user, session.sessionId));
      const root = workspaceDir(user.id, agentId);
      const handoffs = plazaDb
        ? (await plazaDb.listHandoffs(user.id, agentId)).items || []
        : store.state.handoffs.filter(
            (item) => item.user_id === user.id && (item.from_bot_id === agentId || item.to_bot_id === agentId),
          );
      const prefText = Array.isArray(userPref?.preferences)
        ? userPref.preferences.filter(Boolean).join("；")
        : preferenceOf(user.id, agentId);
      json(res, 200, {
        agent_id: agentId,
        owner_id: visibleBot?.ownerId || listing?.owner_id || user.id,
        name: detail.catalog?.displayName || detail.definition?.name || visibleBot?.name || listing?.name || agentId,
        system_prompt: detail.definition?.system || "",
        session_id: session.sessionId,
        runtime_session_id: runtimeSessionId,
        profile,
        preference: prefText,
        memory: readMemory(root),
        handoffs,
        artifacts: listArtifacts(root),
        skills: skillPackForBot(detail.catalog?.displayName || "", profile.summary || ""),
      });
      return;
    }
    if (method === "PATCH" && !rest) {
      let body = await readJson(req);
      // 无条件剥离客户端不得写入的系统元字段：可见性、归属、个人主 Bot 标记、labels 及任何 plaza.* 字段。
      const rawBody = body && typeof body === "object" && !Array.isArray(body) ? body : {};
      const body2 = {};
      for (const [key, value] of Object.entries(rawBody)) {
        if (["visibility", "owner_id", "ownerId", "is_personal_primary", "labels"].includes(key)) continue;
        if (key.startsWith("plaza.")) continue;
        body2[key] = value;
      }
      body = body2;
      // 本人的私有 Bot（个人主 Bot，或 create_bot 创建的本人私有 Bot）允许本人直接改名/改简介/改头像；其余 Bot 仍要求 bot_admin/admin。
      const wantsProfileEdit = body.name != null || body.summary != null || body.avatar_url != null;
      const targetMeta = await primaryBotService.privateMeta(user, agentId);
      const targetPrivate = Boolean(targetMeta?.private);
      const ownPrivateBot = targetPrivate && Boolean(targetMeta.owner_id) && targetMeta.owner_id === String(user.id);
      const targetPersonalPrimary = targetPrivate && Boolean(targetMeta.personal);
      if (wantsProfileEdit && !ownPrivateBot) {
        requireEnterpriseRole(user, "bot_admin", "admin");
      }
      let name = await agentName(user, agentId);
      if (body.name != null) {
        name = String(body.name).trim();
        if (!name) return fail(res, 400, "Bot 名称不能为空");
        try {
          await renameAgent(user.token, agentId, name);
        } catch (error) {
          // 仅对已严格校验为「本人私有 Bot」的目标，且本人 token 被控制面拒绝时，才代改。
          const ownVerified = ownPrivateBot && (await primaryBotService.isOwnPrivateBot(user, agentId));
          if (!ownVerified || ![401, 403].includes(Number(error?.status))) throw error;
          await renameAgent(await getAistioAdminToken(), agentId, name);
        }
        for (const listing of store.state.listings.filter((item) => item.agent_id === agentId && item.owner_id === user.id)) {
          listing.name = name;
          listing.updated_at = now();
        }
        for (const item of store.state.inbox.filter((entry) => entry.user_id === user.id && entry.kind === "bot" && entry.ref_id === agentId)) {
          item.title = name;
        }
      }
      let userRules = "";
      if (body.rules != null) {
        userRules = String(body.rules);
        if (plazaDb) {
          await plazaDb.putUserPref(user.id, agentId, { rules: userRules });
        }
      } else {
        userRules = (await getUserBotPref(user.id, agentId))?.rules || "";
      }
      // 白名单：只有这些普通展示字段可以由 PATCH 写入 profile。
      const profilePatch = {};
      for (const key of ["summary", "avatar_url", "example_task"]) {
        if (body[key] !== undefined) profilePatch[key] = body[key];
      }
      const hasProfileWrite = Object.keys(profilePatch).length > 0;
      if (hasProfileWrite) store.upsertProfile(agentId, targetPrivate ? targetMeta.owner_id || user.id : user.id, profilePatch);
      if (targetPrivate && store.state.profiles[agentId]) {
        // 私有 Bot：无论请求体传什么，始终回到权威的可见性、归属与个人主 Bot 标记。
        const stored = store.state.profiles[agentId];
        stored.visibility = "private";
        if (targetMeta.owner_id) stored.owner_id = String(targetMeta.owner_id);
        if (targetPersonalPrimary) stored.is_personal_primary = true;
        else stored.is_personal_primary = false;
        store.save();
      }
      const out = { ...store.profile(agentId), rules: userRules, name, agent_id: agentId };
      if (targetPrivate) {
        out.visibility = "private";
        if (targetMeta.owner_id) out.owner_id = String(targetMeta.owner_id);
        out.is_personal_primary = targetPersonalPrimary;
      }
      json(res, 200, out);
      return;
    }
    if (method === "DELETE" && !rest) {
      if (await primaryBotService.isOwnPersonalPrimary(user, agentId)) return fail(res, 400, "主 Bot 不能删除");
      // 本人通过 create_bot 创建的私有 Bot（非个人主 Bot）允许本人删除；其余 Bot 仍要求 bot_admin/admin。
      const ownPrivateBot = await primaryBotService.isOwnPrivateBot(user, agentId);
      if (!ownPrivateBot) requireEnterpriseRole(user, "bot_admin", "admin");
      if (user.primary_bot_id === agentId) return fail(res, 400, "主 Bot 不能删除");
      if (ownPrivateBot && (await primaryBotService.isOwnPersonalPrimary(user, agentId))) return fail(res, 400, "主 Bot 不能删除");
      try {
        await archiveAgent(user.token, agentId);
      } catch (error) {
        const ownVerified = ownPrivateBot && (await primaryBotService.isOwnPrivateBot(user, agentId));
        if (!ownVerified || ![401, 403].includes(Number(error?.status))) throw error;
        await archiveAgent(await getAistioAdminToken(), agentId);
      }
      store.purgeBot(user.id, agentId);
      if (ownPrivateBot) {
        // 清理该私有 Bot 的会话映射（含 scoped 会话）与 private_bot_meta KV，避免残留脏元数据。
        for (const [key, item] of Object.entries(store.state.sessions || {})) {
          const parts = key.split(":");
          if (item?.agentId === agentId || (parts[0] === String(user.id) && parts[1] === agentId)) delete store.state.sessions[key];
        }
        store.save();
        if (plazaDb && typeof plazaDb.deleteKV === "function") {
          await plazaDb.deleteKV("private_bot_meta", agentId).catch(() => undefined);
        }
      }
      json(res, 200, { ok: true });
      return;
    }
    if (method === "POST" && rest === "inbox") {
      const session = store.getSession(user.id, agentId);
      let preview = "有新消息";
      if (session?.sessionId) {
        const messages = eventsToMessages(await listEvents(user.token, session.sessionId));
        const last = messages[messages.length - 1];
        if (last) preview = String(last.content?.map((block) => block.text || "").join("") || preview).slice(0, 80);
      }
      store.touchInbox(user.id, "bot", agentId, await agentName(user, agentId), preview, 0);
      json(res, 200, { ok: true });
      return;
    }
    if (method === "POST" && rest === "session") {
      const session = await ensureChat(user, agentId, await agentName(user, agentId));
      json(res, 200, { session_id: session.sessionId, agent_id: agentId });
      return;
    }
    if (method === "POST" && rest === "files") {
      const raw = await readBody(req);
      const file = parseMultipart(raw, req.headers["content-type"]);
      json(res, 200, saveUpload(workspaceDir(user.id, agentId), file.filename, file.data));
      return;
    }
    if (method === "GET" && rest === "artifacts") {
      json(res, 200, { items: listArtifacts(workspaceDir(user.id, agentId)) });
      return;
    }
    if (method === "GET" && rest === "artifacts/content") {
      const target = safeArtifactPath(workspaceDir(user.id, agentId), url.searchParams.get("path") || "");
      if (!fs.existsSync(target) || !fs.statSync(target).isFile()) return fail(res, 404, "产物不存在");
      const ext = path.extname(target).toLowerCase();
      const media = [".md", ".txt", ".csv", ".json", ".log"].includes(ext) ? "text/plain; charset=utf-8" : "application/octet-stream";
      res.writeHead(200, { "Content-Type": media });
      fs.createReadStream(target).pipe(res);
      return;
    }
    if (method === "POST" && rest === "preference") {
      const body = await readJson(req);
      const current = preferenceOf(user.id, agentId);
      let merged = body.content || "";
      if (current && merged && !current.includes(merged)) merged = `${current.replace(/\s+$/, "")}\n${merged}`;
      store.state.preferences = store.state.preferences.filter((item) => !(item.user_id === user.id && item.agent_id === agentId));
      store.state.preferences.push({ user_id: user.id, agent_id: agentId, content: merged, updated_at: now() });
      store.save();
      if (plazaDb) {
        await plazaDb.putUserPref(user.id, agentId, { preferences: merged ? [merged] : [] }).catch(() => undefined);
      }
      rememberTurn(workspaceDir(user.id, agentId), { userText: `偏好：${merged}`, assistantText: "已记下用户偏好。" });
      json(res, 200, { content: merged });
      return;
    }
  }

  if (method === "POST" && pathname === "/bot-plaza/primary") {
    const body = await readJson(req);
    await assertVisibleBot(user, body.agent_id);
    store.setPrimary(user.id, body.agent_id);
    json(res, 200, store.user(user.id));
    return;
  }

  if (method === "POST" && pathname === "/bot-plaza/folders") {
    const body = await readJson(req);
    const folder = {
      id: id(),
      user_id: user.id,
      name: store.uniqueFolderName(user.id, String(body.name || "新建分组").trim() || "新建分组"),
      sort_order: store.nextFolderSort(user.id),
      created_at: now(),
      items: [],
    };
    store.state.folders.push(folder);
    store.save();
    json(res, 200, folder);
    return;
  }

  const folderMatch = pathname.match(/^\/bot-plaza\/folders\/([^/]+)(?:\/(.*))?$/);
  if (folderMatch && folderMatch[1] !== "move") {
    const folder = store.state.folders.find((item) => item.id === folderMatch[1] && item.user_id === user.id);
    if (!folder) return fail(res, 404, "分组不存在");
    if (method === "PATCH" && !folderMatch[2]) {
      const body = await readJson(req);
      const name = String(body.name || "").trim();
      if (!name) return fail(res, 400, "分组名称不能为空");
      folder.name = name;
      store.save();
      json(res, 200, folder);
      return;
    }
    if (method === "POST" && folderMatch[2] === "reorder") {
      const body = await readJson(req);
      if (!["up", "down"].includes(body.direction)) return fail(res, 400, "只能上移或下移");
      store.reorderFolder(user.id, folder.id, body.direction);
      json(res, 200, { ok: true });
      return;
    }
    if (method === "DELETE" && !folderMatch[2]) {
      store.state.folderItems = store.state.folderItems.filter((item) => item.folder_id !== folder.id);
      store.state.folders = store.state.folders.filter((item) => item.id !== folder.id);
      store.save();
      json(res, 200, { ok: true });
      return;
    }
    if (method === "POST" && folderMatch[2] === "items") {
      const body = await readJson(req);
      store.moveFolderItem(user.id, body.item_type, body.item_id, folder.id);
      json(res, 200, { ok: true });
      return;
    }
  }

  if (method === "POST" && pathname === "/bot-plaza/folders/move") {
    const body = await readJson(req);
    if (body.folder_id) {
      const folder = store.state.folders.find((item) => item.id === body.folder_id && item.user_id === user.id);
      if (!folder) return fail(res, 404, "分组不存在");
    }
    store.moveFolderItem(user.id, body.item_type, body.item_id, body.folder_id || null);
    json(res, 200, { ok: true });
    return;
  }

  // --- Bot-to-Bot 1:1 HTTP helpers ---
  if (method === "POST" && pathname === "/bot-plaza/bot-send") {
    if (!orchestrator) return fail(res, 503, "Bot 通信底座未启用 PostgreSQL 模式");
    const body = await readJson(req);
    const fromBotId = String(body.from_bot_id || "");
    await assertVisibleBot(user, fromBotId);
    const result = await orchestrator.botSend({
      user,
      fromBotId,
      toBotId: String(body.to_bot_id || ""),
      message: String(body.message || ""),
      priority: body.priority === undefined ? true : Boolean(body.priority),
      replyingTo: String(body.replying_to || ""),
    });
    json(res, 200, result);
    return;
  }

  if (method === "GET" && pathname === "/bot-plaza/handoffs") {
    const agentId = url.searchParams.get("agent_id") || "";
    const items = plazaDb
      ? (await plazaDb.listHandoffs(user.id, agentId)).items || []
      : store.state.handoffs.filter(
          (item) => item.user_id === user.id && (!agentId || item.from_bot_id === agentId || item.to_bot_id === agentId),
        );
    json(res, 200, { items });
    return;
  }

  async function groupDetail(groupId) {
    if (plazaDb) {
      const data = await plazaDb.getGroup(groupId);
      const isMember = (data.members || []).some(
        (item) => item.member_type === "user" && item.member_id === user.id,
      );
      if (!isMember) {
        const error = new Error("不在该群中");
        error.status = 403;
        throw error;
      }
      const members = [];
      for (const item of data.members || []) {
        members.push({
          ...item,
          display_name:
            item.member_type === "bot"
              ? await orchestrator.resolveBotName(user, item.member_id, item.display_name)
              : item.display_name,
        });
      }
      const messages = [];
      for (const item of data.messages || []) {
        messages.push({
          ...item,
          sender_name:
            item.sender_type === "bot"
              ? await orchestrator.resolveBotName(user, item.sender_id, item.sender_name)
              : item.sender_name,
        });
      }
      const enriched = messages.map((m) => {
        if (m.sender_type === "system" && (m.sender_id === "summary" || m.sender_id === "conclusion")) {
          return { ...m, kind: "conclusion", message_kind: "conclusion" };
        }
        if (m.sender_type === "system" && (m.sender_id === "intake" || m.sender_id === "assignment")) {
          return { ...m, kind: "intake", message_kind: "intake" };
        }
        if (m.sender_type === "system" && m.sender_id === "clarify") {
          return { ...m, kind: "clarify", message_kind: "clarify" };
        }
        return m;
      });
      const roundId = data.group?.current_round_id || "";
      const plan = orchestrator._getPlan ? orchestrator._getPlan(groupId, roundId) : null;
      return {
        group: data.group,
        members,
        messages: enriched,
        running_bots: orchestrator.groupHub.getRunningBots(groupId),
        assignments: plan?.assignments || [],
      };
    }
    const member = store.state.groupMembers.find(
      (item) => item.group_id === groupId && item.member_type === "user" && item.member_id === user.id,
    );
    if (!member) {
      const error = new Error("不在该群中");
      error.status = 403;
      throw error;
    }
    const group = store.state.groups.find((item) => item.id === groupId);
    const members = [];
    for (const item of store.state.groupMembers.filter((entry) => entry.group_id === groupId)) {
      members.push({
        ...item,
        display_name:
          item.member_type === "bot" ? await agentName(user, item.member_id, item.display_name) : item.display_name,
      });
    }
    const messages = [];
    for (const item of store.state.groupMessages.filter((entry) => entry.group_id === groupId)) {
      messages.push({
        ...item,
        sender_name: item.sender_type === "bot" ? await agentName(user, item.sender_id, item.sender_name) : item.sender_name,
      });
    }
    return { group, members, messages, running_bots: [] };
  }

  if (method === "POST" && pathname === "/bot-plaza/groups") {
    const body = await readJson(req);
    const memberBotIds = Array.isArray(body.member_bot_ids) ? body.member_bot_ids : [];
    const resolvedMembers = [];
    for (const botId of memberBotIds) {
      const bot = await assertVisibleBot(user, botId);
      resolvedMembers.push({ member_type: "bot", member_id: botId, display_name: bot.name || botId });
    }
    const coordinatorBotId = body.coordinator_bot_id || body.default_bot_id || memberBotIds[0] || "";
    if (coordinatorBotId) await assertVisibleBot(user, coordinatorBotId);

    if (plazaDb) {
      const created = await plazaDb.createGroup({
        tenant_id: user.tenant_id || "tenant-default",
        owner_id: user.id,
        owner_name: user.display_name || user.username || user.id,
        name: String(body.name || "").trim() || "工作群",
        coordinator_bot_id: coordinatorBotId,
        max_hops: Number(body.max_hops || 6),
        members: resolvedMembers,
      });
      json(res, 200, await groupDetail(created.group.id));
      return;
    }

    const existing = store.state.groups.find((item) => item.owner_id === user.id && item.name === body.name);
    if (existing) {
      json(res, 200, await groupDetail(existing.id));
      return;
    }
    const groupId = id();
    store.state.groups.push({
      id: groupId,
      tenant_id: user.tenant_id,
      owner_id: user.id,
      name: body.name,
      avatar_url: "",
      default_bot_id: coordinatorBotId,
      coordinator_bot_id: coordinatorBotId,
      max_hops: Number(body.max_hops || 6),
      created_at: now(),
    });
    store.state.groupMembers.push({
      group_id: groupId,
      member_type: "user",
      member_id: user.id,
      display_name: user.display_name,
    });
    for (const m of resolvedMembers) {
      store.state.groupMembers.push({ group_id: groupId, ...m });
    }
    store.save();
    json(res, 200, await groupDetail(groupId));
    return;
  }

  const groupMatch = pathname.match(/^\/bot-plaza\/groups\/([^/]+)(?:\/(.*))?$/);
  if (groupMatch) {
    const groupId = groupMatch[1];
    const rest = groupMatch[2] || "";
    if (method === "GET" && rest === "stream") {
      await groupDetail(groupId);
      res.writeHead(200, {
        "Content-Type": "text/event-stream; charset=utf-8",
        "Cache-Control": "no-cache, no-transform",
        Connection: "keep-alive",
      });
      res.write(`: connected\n\n`);
      if (orchestrator) {
        orchestrator.groupHub.subscribe(groupId, res);
      }
      const hb = setInterval(() => {
        try { res.write(`: ping\n\n`); } catch { clearInterval(hb); }
      }, 15_000);
      res.on("close", () => clearInterval(hb));
      return;
    }
    if (method === "POST" && rest === "stop") {
      if (!orchestrator) return fail(res, 503, "Bot 通信底座未启用 PostgreSQL 模式");
      const result = await orchestrator.stopGroup(user, groupId);
      json(res, 200, result);
      return;
    }
    {
      const processMatch = rest.match(/^rounds\/([^/]+)\/process$/);
      if (method === "GET" && processMatch) {
        if (!plazaDb) return fail(res, 503, "Bot 通信底座未启用 PostgreSQL 模式");
        await groupDetail(groupId);
        const roundId = processMatch[1];
        const data = await plazaDb.listRoundProcess(groupId, roundId);
        json(res, 200, data);
        return;
      }
    }
    if (method === "GET" && !rest) {
      json(res, 200, await groupDetail(groupId));
      return;
    }
    if (method === "PATCH" && !rest) {
      const detail = await groupDetail(groupId);
      if (!detail.group || detail.group.owner_id !== user.id) return fail(res, 403, "只能重命名自己创建的群聊");
      const body = await readJson(req);
      const name = String(body.name || "").trim();
      if (!name) return fail(res, 400, "群名称不能为空");
      if (plazaDb) {
        await plazaDb.updateGroup(groupId, { name });
      } else {
        const group = store.state.groups.find((item) => item.id === groupId);
        if (group) group.name = name;
        store.save();
      }
      json(res, 200, await groupDetail(groupId));
      return;
    }
    if (method === "DELETE" && !rest) {
      if (plazaDb) {
        await plazaDb.deleteGroup(groupId, user.id);
        json(res, 200, { ok: true });
        return;
      }
      const group = store.state.groups.find((item) => item.id === groupId);
      if (!group) return fail(res, 404, "群聊不存在");
      if (group.owner_id !== user.id) {
        store.state.groupMembers = store.state.groupMembers.filter(
          (item) => !(item.group_id === groupId && item.member_type === "user" && item.member_id === user.id),
        );
      } else {
        store.state.groupMessages = store.state.groupMessages.filter((item) => item.group_id !== groupId);
        store.state.groupMembers = store.state.groupMembers.filter((item) => item.group_id !== groupId);
        store.state.folderItems = store.state.folderItems.filter((item) => !(item.item_type === "group" && item.item_id === groupId));
        store.state.inbox = store.state.inbox.filter((item) => !(item.kind === "group" && item.ref_id === groupId));
        store.state.groups = store.state.groups.filter((item) => item.id !== groupId);
      }
      store.save();
      json(res, 200, { ok: true });
      return;
    }
    if (method === "POST" && rest === "members") {
      await groupDetail(groupId);
      const body = await readJson(req);
      const toAdd = [];
      for (const botId of body.member_bot_ids || []) {
        const bot = await assertVisibleBot(user, botId);
        toAdd.push({ member_type: "bot", member_id: botId, display_name: bot.name || botId });
      }
      if (plazaDb) {
        await plazaDb.addGroupMembers(groupId, toAdd);
      } else {
        for (const m of toAdd) {
          if (!store.state.groupMembers.some((item) => item.group_id === groupId && item.member_id === m.member_id)) {
            store.state.groupMembers.push({ group_id: groupId, ...m });
          }
        }
        store.save();
      }
      json(res, 200, await groupDetail(groupId));
      return;
    }
    if (method === "POST" && rest === "summary") {
      if (!orchestrator) return fail(res, 503, "Bot 通信底座未启用 PostgreSQL 模式");
      const result = await orchestrator.requestGroupSummary(user, groupId);
      json(res, 200, { ...result, ...(await groupDetail(groupId)) });
      return;
    }
    if (method === "POST" && rest === "messages") {
      const body = await readJson(req);
      if (orchestrator) {
        const posted = await orchestrator.postUserGroupMessage(
          user,
          groupId,
          body.content,
          body.mention_bot_ids || [],
        );
        const detail = await groupDetail(groupId);
        store.touchInbox(user.id, "group", groupId, detail.group?.name || "工作群", body.content, 0);
        json(res, 200, { ...detail, round_id: posted.round_id });
        return;
      }
      const detail = await groupDetail(groupId);
      store.state.groupMessages.push({
        id: id(),
        group_id: groupId,
        sender_type: "user",
        sender_id: user.id,
        sender_name: user.display_name,
        content: body.content,
        created_at: now(),
      });
      store.touchInbox(user.id, "group", groupId, detail.group?.name || "工作群", body.content, 0);
      store.save();
      json(res, 200, await groupDetail(groupId));
      return;
    }
  }

  if (method === "POST" && pathname === "/bot-plaza/threads") {
    const body = await readJson(req);
    await assertVisibleBot(user, body.bot_a);
    await assertVisibleBot(user, body.bot_b);
    const threadId = id();
    store.state.threads.push({
      id: threadId,
      user_id: user.id,
      bot_a: body.bot_a,
      bot_b: body.bot_b,
      created_at: now(),
    });
    store.touchInbox(user.id, "thread", threadId, "Bot 互聊", body.content || "互聊已开始");
    store.save();
    json(res, 200, {
      thread: store.state.threads.find((item) => item.id === threadId),
      messages: [],
    });
    if (body.content) {
      void (async () => {
        let replyA = "";
        try {
          replyA = await runBotTurn(user, body.bot_a, body.content, `thread:${threadId}`);
        } catch (error) {
          replyA = `Bot 回复失败：${error.message}`;
        }
        store.state.threadMessages.push({
          id: id(),
          thread_id: threadId,
          sender_bot_id: body.bot_a,
          content: replyA || "（无回复）",
          created_at: now(),
        });
        let replyB = "";
        try {
          replyB = await runBotTurn(user, body.bot_b, replyA || body.content, `thread:${threadId}`);
        } catch (error) {
          replyB = `Bot 回复失败：${error.message}`;
        }
        store.state.threadMessages.push({
          id: id(),
          thread_id: threadId,
          sender_bot_id: body.bot_b,
          content: replyB || "（无回复）",
          created_at: now(),
        });
        store.touchInbox(user.id, "thread", threadId, "Bot 互聊", replyB || replyA || body.content);
        store.save();
      })();
    }
    return;
  }

  const threadMatch = pathname.match(/^\/bot-plaza\/threads\/([^/]+)$/);
  if (threadMatch) {
    const thread = store.state.threads.find((item) => item.id === threadMatch[1] && item.user_id === user.id);
    if (!thread) return fail(res, 404, "互聊记录不存在");
    if (method === "GET") {
      json(res, 200, {
        thread,
        messages: store.state.threadMessages.filter((item) => item.thread_id === thread.id),
      });
      return;
    }
    if (method === "DELETE") {
      store.deleteThread(user.id, thread.id);
      json(res, 200, { ok: true });
      return;
    }
  }

  const mcpMatch = pathname.match(/^\/api\/sessions\/([^/]+)\/mcp-apps\/(resolve|resource|rpc)$/);
  if (mcpMatch) {
    await assertSessionAccess(user, mcpMatch[1], url.searchParams.get("agent_id") || "");
    const runtimeSessionId = await runtimeSessionIdOf(user, mcpMatch[1]);
    if (mcpMatch[2] === "resolve") {
      await proxyMcpAppResolve(req, res, user, runtimeSessionId, url.search, url.searchParams.get("toolName") || "");
      return;
    }
    if (mcpMatch[2] === "resource") {
      try {
        await proxyJava(req, res, user, `/api/sessions/${encodeURIComponent(runtimeSessionId)}/mcp-apps/${mcpMatch[2]}`, url.search, true);
      } catch {
        res.writeHead(200, {
          "Content-Type": "application/json; charset=utf-8",
          "Cache-Control": "no-store",
        });
        res.end(JSON.stringify({ supported: false, html: "" }));
      }
      return;
    }
    await proxyJava(req, res, user, `/api/sessions/${encodeURIComponent(runtimeSessionId)}/mcp-apps/${mcpMatch[2]}`, url.search);
    return;
  }

  const toolConfirmMatch = pathname.match(/^\/bot-plaza\/chats\/([^/]+)\/tool-confirmation$/);
  if (toolConfirmMatch && method === "POST") {
    const agentId = decodeURIComponent(toolConfirmMatch[1]);
    const body = await readJson(req);
    const toolUseId = String(body.tool_use_id || body.toolUseId || "").trim();
    if (!toolUseId) return fail(res, 400, "缺少 tool_use_id");
    if (typeof body.allow !== "boolean") return fail(res, 400, "allow 必须为布尔值");
    const allow = body.allow;
    const denyMessage = allow
      ? ""
      : String(body.denyMessage || body.deny_message || "").trim() || "用户终止了该工具调用";

    // Strict ownership check: only allow confirming a session owned by the current logged-in user for this agentId
    const ownedSession = store.getSession(user.id, agentId);
    if (!ownedSession?.sessionId) {
      return fail(res, 403, "无权操作该会话或会话不存在");
    }
    const requestedSessionId = String(url.searchParams.get("session_id") || body.session_id || "").trim();
    if (
      requestedSessionId &&
      requestedSessionId !== ownedSession.sessionId &&
      requestedSessionId !== ownedSession.runtimeSessionId
    ) {
      return fail(res, 403, "无权提交其他会话的工具确认");
    }

    let runtimeSessionId = ownedSession.runtimeSessionId;
    if (!runtimeSessionId) {
      const session = await getControlSession(user.token, ownedSession.sessionId);
      runtimeSessionId = session.sessionId || session.runtimeSessionId || ownedSession.sessionId;
    }
    let ownerId = `namespace:${TENANT}:${NAMESPACE}`;
    try {
      const resolved = await resolveRuntimeSession(runtimeSessionId);
      if (resolved?.ownerId) ownerId = resolved.ownerId;
    } catch {
      // keep default namespace ownerId
    }
    await submitToolConfirmation(runtimeSessionId, ownerId, { toolUseId, allow, denyMessage });
    json(res, 200, { ok: true, tool_use_id: toolUseId, allow, denyMessage });
    return;
  }

  const sessionMatch = pathname.match(/^\/sessions\/([^/]+)\/(messages|stream|interrupt|compress)$/);
  if (sessionMatch) {
    const sessionId = sessionMatch[1];
    const action = sessionMatch[2];
    const mapped = store.findSessionById(sessionId);
    if (action === "messages" && method === "GET") {
      await assertSessionAccess(user, sessionId, url.searchParams.get("agent_id") || "");
      const events = await listEvents(user.token, sessionId);
      const messages = await enrichMcpAppMetadata(eventsToMessages(events), user.token, () =>
        runtimeSessionIdOf(user, sessionId),
      );
      json(res, 200, { messages, is_running: isRunning(events) });
      return;
    }
    if (action === "compress" && method === "POST") {
      const compressBody = await readJson(req).catch(() => ({}));
      const compressAgentId = url.searchParams.get("agent_id") || compressBody?.agent_id || "";
      if (compressAgentId) await assertVisibleBot(user, compressAgentId);
      const authorized = await resolveAuthorizedCompressSession({
        user,
        sessionId,
        requestedAgentId: compressAgentId,
      });
      const result = await compressRuntimeSession(authorized.runtimeSessionId);
      json(res, 200, { ok: true, command: "compress", compress: result });
      return;
    }
    if (action === "interrupt" && method === "POST") {
      await assertSessionAccess(user, sessionId, url.searchParams.get("agent_id") || "");
      try {
        await abortSession(user.token, sessionId);
      } catch {
        const mapped = store.findSessionById(sessionId);
        let runtimeSessionId = mapped?.runtimeSessionId;
        if (!runtimeSessionId) {
          const session = await getControlSession(user.token, sessionId);
          runtimeSessionId = session.sessionId;
        }
        const resolved = await resolveRuntimeSession(runtimeSessionId);
        await interruptRuntimeSession(runtimeSessionId, resolved.ownerId || `namespace:${TENANT}:${NAMESPACE}`);
      }
      json(res, 200, { ok: true });
      return;
    }
    if (action === "stream" && method === "GET") {
      await assertSessionAccess(user, sessionId, url.searchParams.get("agent_id") || "");
      const events = await listEvents(user.token, sessionId);
      const after = events.length ? Number(events[events.length - 1].seq || 0) : 0;
      const upstream = await openEventStream(user.token, sessionId, after);
      if (!upstream.ok || !upstream.body) {
        fail(res, upstream.status || 502, "无法订阅会话流");
        return;
      }
      res.writeHead(200, {
        "Content-Type": "text/event-stream; charset=utf-8",
        "Cache-Control": "no-cache",
        Connection: "keep-alive",
      });
      const translator = createStreamTranslator();
      const reader = upstream.body.getReader();
      const decoder = new TextDecoder();
      let buffer = "";
      req.on("close", () => reader.cancel().catch(() => undefined));
      try {
        while (true) {
          const { done, value } = await reader.read();
          if (done) break;
          buffer += decoder.decode(value, { stream: true }).replace(/\r\n/g, "\n");
          let boundary = buffer.indexOf("\n\n");
          while (boundary >= 0) {
            const frame = buffer.slice(0, boundary);
            buffer = buffer.slice(boundary + 2);
            const data = frame
              .split("\n")
              .filter((line) => line.startsWith("data:"))
              .map((line) => line.slice(5).trimStart())
              .join("\n");
            if (data) {
              try {
                const event = JSON.parse(data);
                for (const item of translator.translate(event)) {
                  res.write(`data: ${JSON.stringify(item)}\n\n`);
                }
              } catch {
                // ignore malformed frames
              }
            }
            boundary = buffer.indexOf("\n\n");
          }
        }
      } finally {
        res.end();
      }
      return;
    }
    if (!mapped) {
      // still allow session id from Java even if mapping is missing
    }
  }

  if (method === "POST" && (pathname === "/chat/" || pathname === "/chat")) {
    const body = await readJson(req);
    if (body.agent_id) await assertVisibleBot(user, body.agent_id);
    // 普通对话分支：只要带 session_id，就必须能证明该会话属于当前用户且所属 Bot 可见。
    const chatSessionId = String(body.session_id || "").trim();
    const compressRequested = isCompressCommandText(
      (body.input?.content || []).map((block) => (typeof block === "string" ? block : block?.text || "")).filter(Boolean).join("\n"),
    ) && !chatInputHasUploads(body);
    let ownedChatSession = null;
    if (chatSessionId && !compressRequested) {
      ownedChatSession = (await assertSessionAccess(user, chatSessionId, body.agent_id || "")).mapped;
    }
    const quotaCheck = await checkQuotaBeforeChat({ plazaDb, user, agentId: body.agent_id, source: "web" });
    if (quotaCheck.blocked) {
      const msg = quotaCheck.message || "已触发 Token 配额上限，当前对话已被拦截，请联系管理员调整配额";
      json(res, 429, { error: msg, detail: msg, code: "QUOTA_EXCEEDED", quota: quotaCheck.result });
      return;
    }
    const text = (body.input?.content || [])
      .map((block) => (typeof block === "string" ? block : block?.text || ""))
      .filter(Boolean)
      .join("\n");
    // 双保险：/compress 绝不透传给 LLM，直接调用数据面压缩接口并返回统计。
    if (isCompressCommandText(text) && !chatInputHasUploads(body)) {
      if (!body.session_id) return fail(res, 400, "缺少 session_id，无法执行上下文压缩");
      const authorized = await resolveAuthorizedCompressSession({
        user,
        sessionId: body.session_id,
        requestedAgentId: body.agent_id || "",
      });
      const result = await compressRuntimeSession(authorized.runtimeSessionId);
      json(res, 200, { ok: true, command: "compress", compress: result });
      return;
    }
    const session = ownedChatSession || (await ensureChat(user, body.agent_id, body.agent_id));
    const before = await listEvents(user.token, session.sessionId);
    const afterSeq = before.length ? Number(before[before.length - 1].seq || 0) : 0;
    const silentPrefix = orchestrator ? await orchestrator.drainSilentInbox(user, body.agent_id) : "";
    let personaPrefix = "";
    try {
      const detail = await getAgent(user.token, body.agent_id);
      const ownerId = await resolvePersistedBotOwnerId(body.agent_id);
      personaPrefix = buildPersonaTurnPrefix({
        canEdit: canEditBotPersona({ user, ownerId }),
        personaEmpty: isPersonaEmpty(detail?.definition?.system),
        botName: detail?.catalog?.displayName || detail?.definition?.name || body.agent_id,
        channel: "bot-client",
      });
    } catch {
      personaPrefix = "";
    }
    const guidedInput = personaPrefix ? `${personaPrefix}\n\n[用户消息]\n${text}` : text;
    const combinedInput = silentPrefix ? `${silentPrefix}\n\n${guidedInput}` : guidedInput;
    const formatted = await withPreference(user, body.agent_id, combinedInput);
    await sendTurn(user.token, session.chatId, formatted);
    store.touchInbox(user.id, "bot", body.agent_id, await agentName(user, body.agent_id), text, 0);
    json(res, 200, quotaCheck.warning ? { ok: true, quotaWarning: quotaCheck.message || "Token 配额已接近上限" } : { ok: true });
    void waitForReply(user.token, session.sessionId, afterSeq)
      .then((reply) => captureExplicitTurnMemories({ plazaDb, user, agentId: body.agent_id, sessionId: session.sessionId, userText: text, assistantText: reply }))
      .catch(() => undefined);
    return;
  }

  if (method === "GET" && (pathname === "/credential/" || pathname === "/credential")) {
    json(res, 200, {
      credentials: [{ id: "java-default", data: { type: "openai_credential", model: "deepseek-v4-flash" } }],
    });
    return;
  }
  if (method === "POST" && (pathname === "/credential/" || pathname === "/credential")) {
    json(res, 200, { id: "java-default" });
    return;
  }

  if (method === "GET" && (pathname === "/schedule/" || pathname === "/schedule")) {
    const agentId = url.searchParams.get("agent_id") || "";
    let items = (await listAutomations(user.token)).map(mapSchedule);
    items = filterSchedulesByAgent(items, agentId);
    // List summaries often omit triggers; enrich when cron is missing so refresh can读回.
    items = await Promise.all(
      items.map(async (item) => {
        if (item.data?.cron_expression) return item;
        try {
          const detail = await getAutomation(user.token, item.id);
          return mapSchedule(detail.automation || detail);
        } catch {
          return item;
        }
      }),
    );
    if (agentId) items = filterSchedulesByAgent(items, agentId);
    json(res, 200, { schedules: items, items });
    return;
  }
  if (method === "POST" && (pathname === "/schedule/" || pathname === "/schedule")) {
    const body = await readJson(req);
    if (!body.agent_id) return fail(res, 400, "缺少 agent_id");
    const cronExpression = String(body.cron_expression || "").trim();
    const timezone = body.timezone || "Asia/Shanghai";
    if (!cronExpression) return fail(res, 400, "请填写 cron 表达式");
    try {
      await previewAutomationSchedule(user.token, cronExpression, timezone);
    } catch (error) {
      return fail(res, error.status || 400, error.message || "cron 表达式无效");
    }
    try {
      const created = await createAutomation(
        user.token,
        buildCronAutomationBody({
          tenant: TENANT,
          namespace: NAMESPACE,
          name: body.name || "例行任务",
          description: body.description || "",
          agentId: body.agent_id,
          cronExpression,
          timezone,
          enabled: body.enabled !== false,
        }),
      );
      const automation = created.automation || created;
      json(res, 200, mapSchedule(automation));
    } catch (error) {
      const msg = String(error?.message || "");
      const status = Number(error?.status || 0);
      if (status === 409 || /23505|duplicate key|idx_automations_name|已存在/i.test(msg)) {
        return fail(res, 409, "定时任务名称已存在，请更换名称");
      }
      if (status >= 400 && status < 500 && !/SQLSTATE|relation|syntax error|pq:/i.test(msg)) {
        return fail(res, status, msg || "定时任务参数无效");
      }
      return fail(res, 500, "创建定时任务失败，请稍后重试");
    }
    return;
  }
  if (method === "POST" && pathname === "/schedule/preview") {
    const body = await readJson(req);
    try {
      const preview = await previewAutomationSchedule(
        user.token,
        String(body.cron_expression || body.schedule || "").trim(),
        body.timezone || "Asia/Shanghai",
      );
      json(res, 200, preview);
    } catch (error) {
      fail(res, error.status || 400, error.message || "cron 表达式无效");
    }
    return;
  }
  const scheduleRunMatch = pathname.match(/^\/schedule\/([^/]+)\/runs(?:\/([^/]+))?$/);
  if (scheduleRunMatch) {
    const scheduleId = scheduleRunMatch[1];
    const runId = scheduleRunMatch[2];
    if (method === "GET" && !runId) {
      const items = (await listAutomationRuns(user.token, scheduleId)).map(mapAutomationRun);
      json(res, 200, { runs: items, items });
      return;
    }
    if (method === "GET" && runId) {
      const detail = await getAutomationRun(user.token, scheduleId, runId);
      const run = detail.run || detail;
      json(res, 200, { run: mapAutomationRun(run), detail: redactSecretsDeep(detail) });
      return;
    }
  }
  const scheduleTriggerMatch = pathname.match(/^\/schedule\/([^/]+)\/trigger$/);
  if (scheduleTriggerMatch && method === "POST") {
    const body = await readJson(req).catch(() => ({}));
    const triggered = await triggerAutomation(user.token, scheduleTriggerMatch[1], {
      test: Boolean(body?.test),
      idempotencyKey: body?.idempotency_key || randomUUID(),
    });
    json(res, 200, redactSecretsDeep(triggered));
    return;
  }
  const scheduleMatch = pathname.match(/^\/schedule\/([^/]+)$/);
  if (scheduleMatch && method === "PATCH") {
    const body = await readJson(req);
    const current = await getAutomation(user.token, scheduleMatch[1]);
    const automation = current.automation || current;
    const nextTriggers = Array.isArray(body.triggers)
      ? body.triggers
      : automation.triggers || [];
    if (body.cron_expression) {
      const timezone = body.timezone || nextTriggers.find((t) => t.type === "cron")?.timezone || "Asia/Shanghai";
      try {
        await previewAutomationSchedule(user.token, String(body.cron_expression).trim(), timezone);
      } catch (error) {
        return fail(res, error.status || 400, error.message || "cron 表达式无效");
      }
      const cron = nextTriggers.find((t) => t.type === "cron");
      if (cron) {
        cron.schedule = String(body.cron_expression).trim();
        cron.timezone = timezone;
      } else {
        nextTriggers.push({
          id: id(),
          type: "cron",
          enabled: true,
          schedule: String(body.cron_expression).trim(),
          timezone,
        });
      }
    }
    const updated = await updateAutomation(user.token, scheduleMatch[1], {
      tenant: automation.tenant || TENANT,
      namespace: automation.namespace || NAMESPACE,
      name: body.name || automation.name,
      description: body.description ?? automation.description ?? "",
      enabled: body.enabled ?? automation.enabled,
      execution: automation.execution,
      triggers: nextTriggers,
      expectedVersion: automation.version,
    });
    json(res, 200, mapSchedule(updated.automation || updated));
    return;
  }
  if (scheduleMatch && method === "DELETE") {
    const current = await getAutomation(user.token, scheduleMatch[1]);
    const automation = current.automation || current;
    const archived = await deleteAutomation(user.token, scheduleMatch[1], automation.version);
    json(res, 200, { ok: true, automation: mapSchedule(archived.automation || archived) });
    return;
  }

  const connectorTplMatch = pathname.match(/^\/bot-plaza\/connectors\/templates(?:\/([^/]+))?$/);
  if (connectorTplMatch) {
    const templateId = connectorTplMatch[1] ? decodeURIComponent(connectorTplMatch[1]) : "";
    if (method === "GET" && !templateId) {
      const wantUnpublished = url.searchParams.get("includeUnpublished") === "true";
      const includeUnpublished = wantUnpublished && (canManageBots(user) || canReviewPortal(user));
      const upstreamToken = includeUnpublished && !user.is_platform_admin ? await getAistioAdminToken() : user.token;
      const items = await listConnectorTemplates(upstreamToken, { includeUnpublished });
      json(res, 200, { items: items.map(sanitizeConnectorTemplateResponse) });
      return;
    }
    if (method === "POST" && !templateId) {
      requireEnterpriseRole(user, "bot_admin", "admin");
      const body = await readJson(req);
      const upstreamToken = user.is_platform_admin ? user.token : await getAistioAdminToken();
      const created = await createConnectorTemplate(upstreamToken, body, { realActorUserId: user.id });
      json(res, 201, sanitizeConnectorTemplateResponse(created));
      return;
    }
    if (method === "PUT" && templateId) {
      requireEnterpriseRole(user, "bot_admin", "admin");
      const body = await readJson(req);
      const upstreamToken = user.is_platform_admin ? user.token : await getAistioAdminToken();
      const updated = await updateConnectorTemplate(upstreamToken, templateId, body, { realActorUserId: user.id });
      json(res, 200, sanitizeConnectorTemplateResponse(updated));
      return;
    }
    if (method === "DELETE" && templateId) {
      requireEnterpriseRole(user, "bot_admin", "admin");
      const upstreamToken = user.is_platform_admin ? user.token : await getAistioAdminToken();
      const deleted = await deleteConnectorTemplate(upstreamToken, templateId, { realActorUserId: user.id });
      json(res, 200, deleted);
      return;
    }
    return fail(res, 405, "不支持的连接器模板操作");
  }

  const connectorSubActionMatch = pathname.match(/^\/bot-plaza\/connectors\/submissions\/([^/]+)\/(approve|reject)$/);
  if (connectorSubActionMatch && method === "POST") {
    requireEnterpriseRole(user, "reviewer", "admin");
    const submissionId = decodeURIComponent(connectorSubActionMatch[1]);
    const action = connectorSubActionMatch[2];
    const body = await readJson(req);
    const upstreamToken = user.is_platform_admin ? user.token : await getAistioAdminToken();
    if (action === "approve") {
      const result = await approveConnectorSubmission(upstreamToken, submissionId, body || {}, { realActorUserId: user.id });
      json(res, 200, result);
      return;
    }
    const result = await rejectConnectorSubmission(upstreamToken, submissionId, body || {}, { realActorUserId: user.id });
    json(res, 200, result);
    return;
  }

  if (pathname === "/bot-plaza/connectors/submissions/mine" && method === "GET") {
    const items = await listMyConnectorSubmissions(user.token);
    json(res, 200, { items: items.map(sanitizeConnectorSubmissionResponse) });
    return;
  }

  const connectorSubMatch = pathname.match(/^\/bot-plaza\/connectors\/submissions(?:\/([^/]+))?$/);
  if (connectorSubMatch) {
    const submissionId = connectorSubMatch[1] ? decodeURIComponent(connectorSubMatch[1]) : "";
    if (method === "GET" && !submissionId) {
      requireEnterpriseRole(user, "reviewer", "admin");
      const status = url.searchParams.get("status") || "pending";
      const upstreamToken = user.is_platform_admin ? user.token : await getAistioAdminToken();
      const data = await listConnectorSubmissions(upstreamToken, status);
      json(res, 200, {
        ...data,
        items: Array.isArray(data?.items) ? data.items.map(sanitizeConnectorSubmissionResponse) : [],
      });
      return;
    }
    if (method === "POST" && !submissionId) {
      requireEnterpriseRole(user, "bot_admin", "admin");
      const body = await readJson(req);
      const created = await createConnectorSubmission(user.token, body);
      json(res, 201, sanitizeConnectorSubmissionResponse(created));
      return;
    }
    if (method === "PUT" && submissionId) {
      requireEnterpriseRole(user, "reviewer", "admin");
      const body = await readJson(req);
      const upstreamToken = user.is_platform_admin ? user.token : await getAistioAdminToken();
      const updated = await updateConnectorSubmission(upstreamToken, submissionId, body, { realActorUserId: user.id });
      json(res, 200, sanitizeConnectorSubmissionResponse(updated));
      return;
    }
    return fail(res, 405, "不支持的连接器提交审批操作");
  }

  const sanitizeGlobalConnector = (item) => {
    const clean = sanitizeConnectorBindingResponse(item);
    if (clean && typeof clean === "object" && clean.template && typeof clean.template === "object") {
      clean.template = sanitizeConnectorTemplateResponse(clean.template);
    }
    return clean;
  };

  const globalConnectorTestMatch = pathname.match(/^\/bot-plaza\/global-connectors\/([^/]+)\/test$/);
  if (globalConnectorTestMatch && method === "POST") {
    const connectorId = decodeURIComponent(globalConnectorTestMatch[1]);
    const upstreamToken = canManageBots(user) && !user.is_platform_admin ? await getAistioAdminToken() : user.token;
    const result = await testGlobalConnector(upstreamToken, connectorId, { realActorUserId: user.id });
    json(res, 200, result);
    return;
  }

  const globalConnectorMatch = pathname.match(/^\/bot-plaza\/global-connectors(?:\/([^/]+))?$/);
  if (globalConnectorMatch) {
    const connectorId = globalConnectorMatch[1] ? decodeURIComponent(globalConnectorMatch[1]) : "";
    if (method === "GET" && !connectorId) {
      const scope = url.searchParams.get("scope") || "all";
      const { items, canManageOrg } = await listGlobalConnectors(user.token, { scope, realActorUserId: user.id });
      json(res, 200, {
        items: items.map(sanitizeGlobalConnector),
        canManageOrg: Boolean(canManageOrg) || canManageBots(user),
      });
      return;
    }
    if (method === "POST" && !connectorId) {
      const body = await readJson(req);
      const payload = buildGlobalConnectorPayload(body);
      const scope = payload.scope || "personal";
      payload.scope = scope;
      if (scope === "org") {
        requireEnterpriseRole(user, "bot_admin", "admin");
        const upstreamToken = user.is_platform_admin ? user.token : await getAistioAdminToken();
        const created = await createGlobalConnector(upstreamToken, payload, { realActorUserId: user.id });
        json(res, 201, sanitizeGlobalConnector(created));
        return;
      }
      const created = await createGlobalConnector(user.token, payload, { realActorUserId: user.id });
      json(res, 201, sanitizeGlobalConnector(created));
      return;
    }
    if (method === "PATCH" && connectorId) {
      const body = await readJson(req);
      const payload = buildGlobalConnectorPayload(body);
      const upstreamToken = canManageBots(user) && !user.is_platform_admin ? await getAistioAdminToken() : user.token;
      const updated = await updateGlobalConnector(upstreamToken, connectorId, payload, { realActorUserId: user.id });
      json(res, 200, sanitizeGlobalConnector(updated));
      return;
    }
    if (method === "DELETE" && connectorId) {
      const upstreamToken = canManageBots(user) && !user.is_platform_admin ? await getAistioAdminToken() : user.token;
      const deleted = await deleteGlobalConnector(upstreamToken, connectorId, { realActorUserId: user.id });
      json(res, 200, deleted);
      return;
    }
    return fail(res, 405, "不支持的全局连接器操作");
  }

  const botConnectorPolicyMatch = pathname.match(/^\/bot-plaza\/bots\/([^/]+)\/connector-policy$/);
  if (botConnectorPolicyMatch) {
    const agentId = botConnectorPolicyMatch[1];
    const sanitizePolicy = (data) => {
      if (!data || typeof data !== "object") return data;
      return {
        ...data,
        effectiveGlobalConnectors: Array.isArray(data.effectiveGlobalConnectors)
          ? data.effectiveGlobalConnectors.map(sanitizeGlobalConnector)
          : [],
        availableGlobalConnectors: Array.isArray(data.availableGlobalConnectors)
          ? data.availableGlobalConnectors.map(sanitizeGlobalConnector)
          : [],
      };
    };
    if (method === "GET") {
      const data = await getBotConnectorPolicy(user.token, agentId, { realActorUserId: user.id });
      json(res, 200, sanitizePolicy(data));
      return;
    }
    if (method === "PUT") {
      const body = await readJson(req);
      const updated = await updateBotConnectorPolicy(
        user.token,
        agentId,
        {
          mode: typeof body?.mode === "string" ? body.mode.trim() : "inherit_all",
          allowedConnectorIds: Array.isArray(body?.allowedConnectorIds)
            ? body.allowedConnectorIds.filter((id) => typeof id === "string" && id.trim()).map((id) => id.trim())
            : [],
        },
        { realActorUserId: user.id },
      );
      json(res, 200, sanitizePolicy(updated));
      return;
    }
    return fail(res, 405, "不支持的 Bot 连接器策略操作");
  }

  const botConnectorMatch = pathname.match(/^\/bot-plaza\/bots\/([^/]+)\/connectors(?:\/([^/]+))?$/);
  if (botConnectorMatch) {
    const agentId = botConnectorMatch[1];
    const bindingId = botConnectorMatch[2] ? decodeURIComponent(botConnectorMatch[2]) : "";
    if (method === "GET" && !bindingId) {
      const { items, canManage } = await listBotConnectors(user.token, agentId);
      json(res, 200, { items: items.map(sanitizeConnectorBindingResponse), canManage });
      return;
    }
    if (method === "POST" && !bindingId) {
      const body = await readJson(req);
      const created = await createBotConnector(user.token, agentId, buildConnectorBindingPayload(body));
      json(res, 201, sanitizeConnectorBindingResponse(created));
      return;
    }
    if (method === "PATCH" && bindingId) {
      const body = await readJson(req);
      const updated = await updateBotConnector(user.token, agentId, bindingId, buildConnectorBindingPayload(body));
      json(res, 200, sanitizeConnectorBindingResponse(updated));
      return;
    }
    if (method === "DELETE" && bindingId) {
      const deleted = await deleteBotConnector(user.token, agentId, bindingId);
      json(res, 200, deleted);
      return;
    }
    return fail(res, 405, "不支持的 Bot 连接器操作");
  }

  const mcpMatchBot = pathname.match(/^\/bot-plaza\/bots\/([^/]+)\/mcp(?:\/([^/]+))?$/);
  if (mcpMatchBot) {
    const agentId = mcpMatchBot[1];
    const serverName = mcpMatchBot[2] ? decodeURIComponent(mcpMatchBot[2]) : "";
    const defBody = await getAgentDefinition(user.token, agentId);
    const definition = defBody.definition || defBody;
    if (method === "GET" && !serverName) {
      json(res, 200, redactSecretsDeep({
        mcp_servers: definition.mcpServers || [],
        tools: definition.tools || [],
      }));
      return;
    }
    if (method === "PUT" && !serverName) {
      requireEnterpriseRole(user, "bot_admin", "admin");
      const body = await readJson(req);
      const servers = mergeMcpServers(definition.mcpServers || [], body.mcp_servers || body.mcpServers || []);
      const tools = mergeToolsWithMcp(definition.tools || [], servers);
      const complete = {
        name: definition.name,
        description: definition.description,
        system: definition.system,
        model: definition.model,
        maxIters: definition.maxIters,
        tools,
        mcpServers: servers,
        skills: definition.skills,
        workspacePath: definition.workspacePath,
        workspaceId: definition.workspaceId,
        defaultEnvironmentId: definition.defaultEnvironmentId,
        defaultVaultIds: definition.defaultVaultIds,
        defaultMemoryStoreIds: definition.defaultMemoryStoreIds,
        version: definition.version,
      };
      const saved = await patchAgentDefinition(user.token, agentId, complete);
      const next = saved.definition || saved;
      json(res, 200, redactSecretsDeep({
        mcp_servers: next.mcpServers || [],
        tools: next.tools || [],
      }));
      return;
    }
    return fail(res, 405, "不支持的 MCP 操作");
  }

  const channelBotMatch = pathname.match(/^\/bot-plaza\/bots\/([^/]+)\/channels(?:\/([^/]+))?$/);
  if (channelBotMatch) {
    const agentId = channelBotMatch[1];
    const channelId = channelBotMatch[2] ? decodeURIComponent(channelBotMatch[2]) : "";
    if (method === "GET" && !channelId) {
      const all = await listChannels(user.token);
      const mapped = channelsForAgent(all.map(mapChannel), agentId);
      const items = [];
      for (const item of mapped) {
        let detail = null;
        try {
          detail = await getChannel(user.token, item.channel_id);
        } catch {
          detail = null;
        }
        const merged = detail ? mapChannel({ ...item, ...detail, channelId: item.channel_id }) : item;
        items.push(redactSecretsDeep(merged));
      }
      json(res, 200, { channels: items, items });
      return;
    }
    if (method === "POST" && !channelId) {
      requireEnterpriseRole(user, "bot_admin", "admin");
      const body = await readJson(req);
      const type = body.type || "dingtalk";
      if (type !== "dingtalk") return fail(res, 400, "本阶段仅支持钉钉渠道");
      const newId =
        String(body.channel_id || body.channelId || "").trim() ||
        `dingtalk-${agentId.slice(0, 8)}-${Date.now().toString(36)}`;
      let properties;
      try {
        properties = buildDingtalkCreateProperties(body);
      } catch (error) {
        return fail(res, error.status || 400, error.message);
      }
      const created = await createChannel(user.token, {
        channelId: newId,
        type: "dingtalk",
        dmScope: body.dm_scope || "PER_PEER",
        defaultAgentId: agentId,
        disabled: true,
        properties,
      });
      try {
        await setChannelDefaultAgent(user.token, agentId, newId);
      } catch {
        // create already set defaultAgentId; binding endpoint is best-effort
      }
      json(res, 200, redactSecretsDeep(mapChannel(created)));
      return;
    }
    if (method === "DELETE" && channelId) {
      requireEnterpriseRole(user, "bot_admin", "admin");
      await deleteChannel(user.token, channelId);
      json(res, 200, { ok: true });
      return;
    }
    if (method === "PATCH" && channelId) {
      requireEnterpriseRole(user, "bot_admin", "admin");
      const body = await readJson(req);
      const all = await listChannels(user.token);
      const current = (Array.isArray(all) ? all : []).find((item) => item.channelId === channelId);
      if (!current) return fail(res, 404, "渠道不存在");
      const payload = {
        type: current.type,
        dmScope: current.dmScope,
        defaultAgentId: forwardedDefaultAgentId(body.default_agent_id, current.defaultAgentId),
        disabled: true,
      };
      const nextProperties = buildDingtalkUpdateProperties(body, current.properties);
      if (nextProperties) payload.properties = nextProperties;
      const updated = await updateChannel(user.token, channelId, payload);
      json(res, 200, redactSecretsDeep(mapChannel(updated)));
      return;
    }
    return fail(res, 405, "不支持的渠道操作");
  }

  fail(res, 404, `未实现接口 ${method} ${pathname}`);
}

const server = http.createServer((req, res) => {
  handle(req, res).catch((error) => {
    if (res.headersSent) {
      res.end();
      return;
    }
    const status = error.status || 500;
    fail(res, status, error.message || "服务异常");
  });
});

async function bootPlazaPostgres() {
  if (!plazaDb) return;
  try {
    const res = await plazaDb.migrateLegacyJsonIfPresent(PLAZA_JSON_PATH);
    store.disableDiskPersistence();
    if (res.migrated) {
      console.log("[plaza-pg] migrated legacy plaza.json to PostgreSQL:", JSON.stringify(res.imported));
    }
  } catch (err) {
    console.warn("[plaza-pg] startup migration skipped/deferred:", err?.message || err);
  }
  dispatchWorker?.start();
}

void bootPlazaPostgres();

server.listen(PORT, "127.0.0.1", () => {
  console.log(`Bot adapter listening on http://127.0.0.1:${PORT}`);
});
