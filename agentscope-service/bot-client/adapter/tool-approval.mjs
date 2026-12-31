import { resolveControlPlaneBase } from "./control-plane-base.mjs";
// M2 审批框架：adapter 路由与数据面内部评估代理。
// 所有工具调用均经 resolveOwner 按会话真实用户鉴权，绝不信任模型参数里的用户身份。
import { internalTokenMatches } from "./bot-management.mjs";
import { botOwnerIdFromStore } from "./owner-bot-train.mjs";
import { PERSONA_DENY_MESSAGE } from "./bot-persona.mjs";

export const TOOL_APPROVAL_EVALUATE_PATH = "/internal/bot-management/tool-approval/evaluate";

const controlPlaneBase = () => resolveControlPlaneBase();

function internalToken() {
  return String(
    process.env.BUILDER_INTERNAL_TOKEN ||
      process.env.AISTIO_INTERNAL_TOKEN ||
      "builder-internal-dev-token",
  ).trim();
}

async function forwardControlApproval(method, cpPath, userId, body) {
  const url = controlPlaneBase() + cpPath;
  const init = {
    method,
    headers: {
      "Content-Type": "application/json",
      "X-Builder-Internal-Token": internalToken(),
      "X-Builder-Internal-User": String(userId || ""),
    },
  };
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

export async function handleInternalToolApprovalEvaluate({
  req,
  res,
  readBody,
  json,
  botManagementService,
  store,
  resolvePrimaryBotId,
  resolveBotOwnerId,
}) {
  const provided = String(req.headers["x-builder-internal-token"] || "");
  if (!internalTokenMatches(provided, internalToken())) {
    json(res, 401, { error: "unauthorized internal token" });
    return true;
  }
  const body = (await readBody(req)) || {};
  const sessionId = String(body.sessionId || "").trim();
  if (!sessionId) {
    json(res, 400, { decision: "deny", source: "guard", reason: "缺少 sessionId" });
    return true;
  }

  let ownerInfo = null;
  let isDelegated = false;
  try {
    ownerInfo = await botManagementService.resolveOwner(sessionId);
  } catch (err) {
    if (err?.code === "nested_delegation_forbidden") {
      isDelegated = true;
    } else {
      json(res, 200, {
        decision: "deny",
        source: "guard",
        reason:
          String(body.toolName || "") === "save_bot_persona"
            ? PERSONA_DENY_MESSAGE
            : err?.message || "无法确认会话归属用户",
      });
      return true;
    }
  }

  const userId = String(ownerInfo?.userId || "").trim();
  const agentId = String(ownerInfo?.agentId || "").trim();
  let isMainBot = false;
  let isBotOwner = false;
  if (userId && agentId && store) {
    const primaryMap = store.state?.primaryBots || {};
    let primaryId = String(primaryMap[userId] || "").trim();
    if (!primaryId && typeof resolvePrimaryBotId === "function") {
      // 主 Bot 登记以控制面 plaza KV（user_primary_bot）为权威来源，adapter 本地 store 可能没有该映射。
      try {
        primaryId = String((await resolvePrimaryBotId(userId)) || "").trim();
      } catch {
        primaryId = "";
      }
    }
    if (primaryId) {
      isMainBot = primaryId === agentId;
    } else {
      const prof = store.state?.profiles?.[agentId];
      isMainBot = Boolean(prof?.isPrimaryBot || prof?.is_primary_bot || prof?.primaryOwnerId === userId);
    }
    let ownerId = botOwnerIdFromStore(store, agentId);
    if (!ownerId && typeof resolveBotOwnerId === "function") {
      try {
        ownerId = String((await resolveBotOwnerId(agentId)) || "").trim();
      } catch {
        ownerId = "";
      }
    }
    isBotOwner = Boolean(ownerId && ownerId === userId);
  }

  const evalPayload = {
    userId,
    sessionId,
    toolName: String(body.toolName || ""),
    toolCategory: String(body.toolCategory || ""),
    defaultApproval: String(body.defaultApproval || ""),
    hardBoundary: Boolean(body.hardBoundary),
    requiredRole: String(body.requiredRole || ""),
    resourceOwner: String(body.resourceOwner || userId),
    resourceScope: String(body.resourceScope || "personal"),
    botVisibility: String(body.botVisibility || "private"),
    isMainBot,
    isBotOwner,
    isDelegated,
    argsSummary: body.argsSummary || {},
  };

  try {
    const { status, data } = await forwardControlApproval(
      "POST",
      "/api/internal/tool-approval/evaluate",
      userId,
      evalPayload,
    );
    json(res, status, data);
  } catch {
    json(res, 502, {
      decision: body.hardBoundary ? "ask" : "deny",
      source: "fail_closed",
      reason: "审批控制面暂不可用",
    });
  }
  return true;
}

export async function handleToolApprovalBrowserRoute({
  req,
  res,
  pathname,
  method,
  user,
  readBody,
  json,
}) {
  if (!pathname.startsWith("/bot-plaza/tool-approval")) {
    return false;
  }
  const userId = String(user?.id || user?.userId || "").trim();
  if (!userId) {
    json(res, 401, { error: "请先登录" });
    return true;
  }

  const suffix = pathname.slice("/bot-plaza/tool-approval".length);
  const cpPath = "/api/internal/tool-approval" + suffix;
  const body = method === "GET" || method === "DELETE" ? undefined : await readBody(req);
  try {
    const { status, data } = await forwardControlApproval(method, cpPath, userId, body);
    json(res, status, data);
  } catch {
    json(res, 502, { error: "审批服务暂不可用" });
  }
  return true;
}
