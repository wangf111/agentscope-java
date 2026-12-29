// M3 安全凭证表单卡片：adapter 路由与自动续跑代理。
// 严禁将凭证请求体写入聊天消息、事件流、本地 store 或日志。
import { internalTokenMatches } from "./bot-management.mjs";

export const CREDENTIAL_FORMS_INTERNAL_PREFIX = "/internal/bot-management/credential-forms";
export const CONNECTOR_TEST_INTERNAL_PATH = "/internal/bot-management/connectors/test";

// In-memory metadata-only index by userId+agentId (NEVER stores tokens or credential values).
const formsByUserAgent = new Map();

function controlPlaneBase() {
  return String(
    process.env.AISTIO_CONTROL_URL ||
      process.env.CONTROL_BASE ||
      process.env.JAVA_BASE ||
      "http://127.0.0.1:28080",
  ).replace(/\/+$/, "");
}

function internalToken() {
  return String(
    process.env.BUILDER_INTERNAL_TOKEN ||
      process.env.AISTIO_INTERNAL_TOKEN ||
      "builder-internal-dev-token",
  ).trim();
}

function setNoStore(res) {
  res.setHeader("Cache-Control", "no-store, no-cache, must-revalidate, private");
  res.setHeader("Pragma", "no-cache");
}

function isExternalImSession(sessionId, store) {
  const sid = String(sessionId || "").toLowerCase();
  if (sid.startsWith("dingtalk:") || sid.startsWith("feishu:") || sid.startsWith("wecom:") || sid.startsWith("channel:")) {
    return true;
  }
  const entries = Object.entries(store?.state?.sessions || {});
  const hit = entries.find(([, v]) => v && (v.sessionId === sessionId || v.runtimeSessionId === sessionId));
  if (hit) {
    const [key, mapped] = hit;
    const lk = String(key || "").toLowerCase();
    const sc = String(mapped?.scope || "").toLowerCase();
    if (lk.includes("dingtalk") || lk.includes("feishu") || sc.startsWith("im:") || sc.startsWith("channel:")) {
      return true;
    }
  }
  return false;
}

function trackFormMetadata(userId, agentId, meta) {
  if (!userId || !meta?.formId) return;
  const key = userId + ":" + (agentId || "_all");
  const list = formsByUserAgent.get(key) || [];
  const next = list.filter((item) => item.formId !== meta.formId);
  next.push({
    formId: meta.formId,
    title: meta.title || "填写安全凭证",
    targetType: meta.targetType || "",
    targetName: meta.targetName || "",
    targetId: meta.targetId || "",
    scope: meta.scope || "personal",
    operation: meta.operation || "create",
    purpose: meta.purpose || "initial_setup",
    fields: Array.isArray(meta.fields) ? meta.fields : [],
    status: meta.status || "pending",
    credentialRef: meta.credentialRef || "",
    expiresAt: meta.expiresAt || "",
    autoContinuation: meta.autoContinuation || null,
    sessionId: meta.sessionId || "",
    agentId: meta.agentId || "",
  });
  formsByUserAgent.set(key, next.slice(-20));
}

function updateTrackedForm(userId, formId, patch) {
  for (const [key, list] of formsByUserAgent.entries()) {
    if (!key.startsWith(userId + ":")) continue;
    let touched = false;
    const next = list.map((item) => {
      if (item.formId !== formId) return item;
      touched = true;
      return { ...item, ...patch };
    });
    if (touched) formsByUserAgent.set(key, next);
  }
}

function findTrackedForm(userId, formId) {
  for (const [key, list] of formsByUserAgent.entries()) {
    if (!key.startsWith(userId + ":")) continue;
    const hit = list.find((item) => item.formId === formId);
    if (hit) return hit;
  }
  return null;
}

function resumeWanted(data) {
  return data?.targetType === "personal_connector" || data?.targetType === "global_connector";
}

async function forwardControlForm(method, cpPath, userId, body, extraHeaders = {}) {
  const url = controlPlaneBase() + cpPath;
  const headers = {
    "Content-Type": "application/json",
    "X-Builder-Internal-Token": internalToken(),
    "X-Builder-Internal-User": String(userId || ""),
    ...extraHeaders,
  };
  const init = { method, headers };
  if (body !== undefined && method !== "GET" && method !== "DELETE") {
    init.body = JSON.stringify(body);
  }
  const resp = await fetch(url, init);
  const text = await resp.text();
  let data = null;
  try {
    data = text ? JSON.parse(text) : {};
  } catch {
    data = { error: text || "invalid response" };
  }
  return { status: resp.status, data };
}

async function runConnectorConnectivityTest(connectorId, userId, getUserToken, getAdminToken, bearerHeader = "") {
  if (!connectorId) return null;
  const explicit = String(bearerHeader || "").replace(/^Bearer\s+/i, "").trim();
  const tok = explicit || (typeof getUserToken === "function" ? getUserToken(userId) : "") || (typeof getAdminToken === "function" ? await getAdminToken() : "");
  const headers = { "Content-Type": "application/json" };
  if (tok) {
    headers["Authorization"] = "Bearer " + tok;
  } else {
    headers["X-Builder-Internal-Token"] = internalToken();
    headers["X-Builder-Internal-User"] = String(userId || "");
  }
  try {
    const resp = await fetch(
      controlPlaneBase() + "/api/global-connectors/" + encodeURIComponent(connectorId) + "/test",
      { method: "POST", headers, body: "{}" },
    );
    const text = await resp.text();
    let data = {};
    try {
      data = text ? JSON.parse(text) : {};
    } catch {
      data = { message: "连接测试返回格式异常" };
    }
    const ok = resp.ok && (data.ok === true || data.status === "ok" || data.status === "passed");
    return {
      tested: true,
      ok,
      testStatus: ok ? "passed" : "failed",
      testMessage: String(data.message || data.error || (ok ? "连通性测试通过" : "连通性测试失败")),
      toolCount: Number(data.toolCount ?? data.tools?.length ?? 0),
    };
  } catch {
    return {
      tested: true,
      ok: false,
      testStatus: "failed",
      testMessage: "连通性测试请求失败",
      toolCount: 0,
    };
  }
}

export async function handleInternalCredentialFormRoute({
  req,
  res,
  pathname,
  method,
  url,
  readBody,
  json,
  botManagementService,
  store,
  getUserToken,
  getAdminToken,
}) {
  if (!pathname.startsWith(CREDENTIAL_FORMS_INTERNAL_PREFIX) && pathname !== CONNECTOR_TEST_INTERNAL_PATH) {
    return false;
  }
  setNoStore(res);
  const provided = String(req.headers["x-builder-internal-token"] || "");
  if (!internalTokenMatches(provided, internalToken())) {
    json(res, 401, { ok: false, error: "unauthorized internal token" });
    return true;
  }

  // POST /internal/bot-management/connectors/test
  if (pathname === CONNECTOR_TEST_INTERNAL_PATH && method === "POST") {
    const body = (await readBody(req)) || {};
    const sessionId = String(body.sessionId || "").trim();
    const connectorId = String(body.connectorId || "").trim();
    if (!sessionId || !connectorId) {
      json(res, 400, { ok: false, error: "sessionId and connectorId are required" });
      return true;
    }
    try {
      const owner = await botManagementService.resolveOwner(sessionId);
      const result = await runConnectorConnectivityTest(connectorId, owner.userId, getUserToken, getAdminToken);
      json(res, 200, result || { ok: false, testStatus: "failed", testMessage: "无法执行测试" });
    } catch (err) {
      json(res, Number(err?.status || 403), { ok: false, error: err?.message || "鉴权失败" });
    }
    return true;
  }

  // POST /internal/bot-management/credential-forms
  if (pathname === CREDENTIAL_FORMS_INTERNAL_PREFIX && method === "POST") {
    const body = (await readBody(req)) || {};
    const sessionId = String(body.sessionId || "").trim();
    if (!sessionId) {
      json(res, 400, { ok: false, error: "缺少 sessionId" });
      return true;
    }
    if (body.channelType && !["web", "desktop"].includes(String(body.channelType).toLowerCase())) {
      json(res, 200, { ok: false, externalImFallback: true, message: "请到网页端填写" });
      return true;
    }
    if (isExternalImSession(sessionId, store)) {
      json(res, 200, { ok: false, externalImFallback: true, message: "请到网页端填写" });
      return true;
    }
    let owner;
    try {
      owner = await botManagementService.resolveOwner(sessionId);
    } catch (err) {
      json(res, Number(err?.status || 403), { ok: false, error: err?.message || "无法确认会话归属" });
      return true;
    }
    const { status, data } = await forwardControlForm("POST", "/api/internal/credential-forms", owner.userId, {
      ...body,
      agentId: owner.agentId || body.agentId || "",
    });
    if (status >= 200 && status < 300 && data?.formId) {
      trackFormMetadata(owner.userId, owner.agentId, { ...data, sessionId, agentId: owner.agentId || "" });
    }
    json(res, status, data);
    return true;
  }

  // GET /internal/bot-management/credential-forms/:formId/status
  const statusMatch = pathname.match(/^\/internal\/bot-management\/credential-forms\/([^/]+)\/status$/);
  if (statusMatch && method === "GET") {
    const formId = decodeURIComponent(statusMatch[1]);
    const sessionId = String(url?.searchParams?.get("sessionId") || "").trim();
    if (!sessionId) {
      json(res, 400, { error: "sessionId is required" });
      return true;
    }
    let owner;
    try {
      owner = await botManagementService.resolveOwner(sessionId);
    } catch (err) {
      json(res, Number(err?.status || 403), { error: err?.message || "鉴权失败" });
      return true;
    }
    const { status, data } = await forwardControlForm(
      "GET",
      "/api/internal/credential-forms/" + encodeURIComponent(formId) + "/status",
      owner.userId,
    );
    json(res, status, data);
    return true;
  }

  return false;
}

export async function handleCredentialFormBrowserRoute({
  req,
  res,
  pathname,
  method,
  url,
  user,
  readBody,
  json,
  getUserToken,
  getAdminToken,
  continueInSession,
}) {
  if (!pathname.startsWith("/bot-plaza/credential-forms")) {
    return false;
  }
  setNoStore(res);
  const userId = String(user?.id || user?.userId || "").trim();
  if (!userId) {
    json(res, 401, { error: "请先登录" });
    return true;
  }

  // GET /bot-plaza/credential-forms?agentId=... (metadata list for current user)
  if (pathname === "/bot-plaza/credential-forms" && method === "GET") {
    const agentId = String(url?.searchParams?.get("agentId") || "").trim();
    const byId = new Map();
    for (const item of formsByUserAgent.get(userId + ":_all") || []) byId.set(item.formId, item);
    if (agentId) {
      for (const item of formsByUserAgent.get(userId + ":" + agentId) || []) byId.set(item.formId, item);
    }
    // 以控制面状态为准：同一目标新建卡片会把旧的 pending 卡片置为 cancelled，避免前端对已失效卡片再次 open（409）。
    const items = [];
    for (const item of byId.values()) {
      let next = item;
      if (item.status === "pending") {
        try {
          const st = await forwardControlForm("GET", "/api/internal/credential-forms/" + encodeURIComponent(item.formId) + "/status", userId);
          if (st.status === 200 && st.data?.status && st.data.status !== "pending") {
            next = { ...item, status: st.data.status };
            updateTrackedForm(userId, item.formId, { status: st.data.status });
          } else if (st.status === 404) {
            next = { ...item, status: "expired" };
          }
        } catch {}
      }
      if (next.status === "cancelled" || next.status === "expired" || next.status === "failed") continue;
      items.push(next);
    }
    json(res, 200, { items });
    return true;
  }

  // POST /bot-plaza/credential-forms (optional direct browser creation for demo/testing, bound to logged-in user)
  if (pathname === "/bot-plaza/credential-forms" && method === "POST") {
    const body = (await readBody(req)) || {};
    const { status, data } = await forwardControlForm("POST", "/api/internal/credential-forms", userId, body);
    if (status >= 200 && status < 300 && data?.formId) {
      trackFormMetadata(userId, String(body.agentId || ""), data);
    }
    json(res, status, data);
    return true;
  }

  const m = pathname.match(/^\/bot-plaza\/credential-forms\/([^/]+)(?:\/(open|submit|cancel))?$/);
  if (!m) {
    return false;
  }
  const formId = decodeURIComponent(m[1]);
  const action = m[2] || "status";

  if (action === "status" && method === "GET") {
    const { status, data } = await forwardControlForm(
      "GET",
      "/api/internal/credential-forms/" + encodeURIComponent(formId) + "/status",
      userId,
    );
    json(res, status, data);
    return true;
  }

  if (action === "open" && method === "POST") {
    const { status, data } = await forwardControlForm(
      "POST",
      "/api/internal/credential-forms/" + encodeURIComponent(formId) + "/open",
      userId,
      {},
    );
    json(res, status, data);
    return true;
  }

  if (action === "cancel" && method === "POST") {
    const { status, data } = await forwardControlForm(
      "POST",
      "/api/internal/credential-forms/" + encodeURIComponent(formId) + "/cancel",
      userId,
      {},
    );
    if (status >= 200 && status < 300) {
      updateTrackedForm(userId, formId, { status: "cancelled" });
    }
    json(res, status, data);
    return true;
  }

  if (action === "submit" && method === "POST") {
    const formToken = String(req.headers["x-credential-form-token"] || "").trim();
    const body = (await readBody(req)) || {};
    // Forward directly to control plane without logging or persisting values!
    const { status, data } = await forwardControlForm(
      "POST",
      "/api/internal/credential-forms/" + encodeURIComponent(formId) + "/submit",
      userId,
      { values: body.values || {} },
      { "X-Credential-Form-Token": formToken },
    );
    if (status >= 200 && status < 300 && data?.status === "saved") {
      let autoContinuation = null;
      if ((data.targetType === "personal_connector" || data.targetType === "global_connector") && data.targetId) {
        const resumeRes = await forwardControlForm(
          "POST",
          "/api/internal/credential-forms/" + encodeURIComponent(formId) + "/mark-resumed",
          userId,
          {},
        );
        if (resumeRes.data?.firstResume !== false) {
          autoContinuation = await runConnectorConnectivityTest(data.targetId, userId, getUserToken, getAdminToken, String(req.headers.authorization || ""));
        }
      }
      let agentContinued = false;
      if (typeof continueInSession === "function" && resumeWanted(data)) {
        const tracked = findTrackedForm(userId, formId);
        try {
          agentContinued = await continueInSession(user, tracked?.sessionId || "", {
            formId,
            targetName: data.targetName || tracked?.targetName || "",
            credentialRef: data.credentialRef || "",
            targetId: data.targetId || "",
          });
        } catch {
          agentContinued = false;
        }
      }
      updateTrackedForm(userId, formId, {
        status: "saved",
        credentialRef: data.credentialRef || "",
        targetId: data.targetId || "",
        autoContinuation,
      });
      json(res, status, { ...data, autoContinuation, agentContinued });
      return true;
    }
    json(res, status, data);
    return true;
  }

  return false;
}
