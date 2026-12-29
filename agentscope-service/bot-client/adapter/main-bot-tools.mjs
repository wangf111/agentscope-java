// 主 Bot 统一管理工具内部执行器（POST /internal/main-bot-tools/execute）
// 1. 强制 X-Builder-Internal-Token 常量时间鉴权
// 2. 经 resolveOwner 按会话解析真实用户，禁止派活子会话，禁止非本人主 Bot
// 3. 复用 adapter 自身 /bot-plaza/* /schedule/* /api/* 路由，100% 沿用页面 RBAC 与语义
// 4. 拒绝疑似明文密钥，引导调用 request_credential 安全凭证卡片
import { internalTokenMatches } from "./bot-management.mjs";

export const MAIN_BOT_TOOL_EXECUTE_PATH = "/internal/main-bot-tools/execute";

const SUSPECTED_SECRET_RE =
  /(pm_pat_[A-Za-z0-9._-]{6,}|sk-[A-Za-z0-9]{12,}|ghp_[A-Za-z0-9]{16,}|Bearer\s+[A-Za-z0-9._-]{12,})/i;

export function containsSuspectedSecret(val) {
  if (val == null) return false;
  if (typeof val === "string") return SUSPECTED_SECRET_RE.test(val);
  if (Array.isArray(val)) return val.some(containsSuspectedSecret);
  if (typeof val === "object") return Object.values(val).some(containsSuspectedSecret);
  return false;
}

function internalToken() {
  return String(
    process.env.BUILDER_INTERNAL_TOKEN ||
      process.env.AISTIO_INTERNAL_TOKEN ||
      "builder-internal-dev-token",
  ).trim();
}

export function createBffCaller(baseUrl, userToken) {
  const base = String(baseUrl || "").replace(/\/+$/, "");
  return async function bff(method, path, body) {
    const headers = {
      "Content-Type": "application/json",
      Authorization: "Bearer " + userToken,
    };
    const init = { method, headers };
    if (body !== undefined && method !== "GET" && method !== "DELETE") {
      init.body = JSON.stringify(body);
    }
    const resp = await fetch(base + path, init);
    const text = await resp.text();
    let data;
    try {
      data = text ? JSON.parse(text) : {};
    } catch {
      data = { raw: text };
    }
    if (!resp.ok) {
      const msg = data?.error || data?.message || ("请求失败（HTTP " + resp.status + "）");
      const err = new Error(msg);
      err.status = resp.status;
      err.data = data;
      throw err;
    }
    return data;
  };
}

function splitCsv(val) {
  if (Array.isArray(val)) return val.map((x) => String(x || "").trim()).filter(Boolean);
  return String(val || "")
    .split(/[,，\n]+/)
    .map((s) => s.trim())
    .filter(Boolean);
}

export async function resolveBotId(bff, nameOrId, currentAgentId) {
  const q = String(nameOrId || "").trim();
  if (!q) {
    if (currentAgentId) return currentAgentId;
    throw Object.assign(new Error("缺少 Bot 名称或 ID"), { status: 400 });
  }
  const home = await bff("GET", "/bot-plaza/home");
  const bots = Array.isArray(home?.bots) ? home.bots : [];
  const exactId = bots.find((b) => String(b.agent_id) === q);
  if (exactId) return exactId.agent_id;
  const exactNames = bots.filter((b) => String(b.name || "").trim() === q);
  if (exactNames.length === 1) return exactNames[0].agent_id;
  if (exactNames.length > 1) {
    throw Object.assign(
      new Error("存在多个同名 Bot「" + q + "」，请提供精确 ID：" + exactNames.map((b) => b.agent_id).join("、")),
      { status: 409 },
    );
  }
  const lower = q.toLowerCase();
  const fuzzy = bots.filter((b) => String(b.name || "").toLowerCase().includes(lower));
  if (fuzzy.length === 1) return fuzzy[0].agent_id;
  if (fuzzy.length > 1) {
    throw Object.assign(
      new Error("匹配到多个 Bot，请明确名称或 ID：" + fuzzy.map((b) => b.name + "(" + b.agent_id + ")").join("、")),
      { status: 409 },
    );
  }
  throw Object.assign(new Error("未找到可见的 Bot：" + q), { status: 404 });
}

async function resolveFolderId(bff, nameOrId) {
  const q = String(nameOrId || "").trim();
  if (!q) return "";
  const home = await bff("GET", "/bot-plaza/home");
  const folders = Array.isArray(home?.folders) ? home.folders : [];
  const exact = folders.find((f) => String(f.id) === q || String(f.name || "").trim() === q);
  if (!exact) throw Object.assign(new Error("未找到分组：" + q), { status: 404 });
  return exact.id;
}

async function resolveGroupId(bff, nameOrId) {
  const q = String(nameOrId || "").trim();
  if (!q) throw Object.assign(new Error("缺少群名称或 ID"), { status: 400 });
  const home = await bff("GET", "/bot-plaza/home");
  const groups = Array.isArray(home?.groups) ? home.groups : [];
  const exactId = groups.find((g) => String(g.id) === q);
  if (exactId) return exactId.id;
  const byName = groups.filter((g) => String(g.name || "").trim() === q);
  if (byName.length === 1) return byName[0].id;
  if (byName.length > 1) {
    throw Object.assign(
      new Error("存在多个同名群聊「" + q + "」，请指定 ID：" + byName.map((g) => g.id).join("、")),
      { status: 409 },
    );
  }
  throw Object.assign(new Error("未找到群聊：" + q), { status: 404 });
}

async function resolveItemId(bff, itemType, itemId, currentAgentId) {
  if (itemType === "bot") return resolveBotId(bff, itemId, currentAgentId);
  if (itemType === "group") return resolveGroupId(bff, itemId);
  return String(itemId || "").trim();
}

export const TOOL_HANDLERS = {
  // === Category A: Bot & Session Organization (26 tools; + create_bot = 27) ===
  async rename_bot({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const newName = String(args.new_name || "").trim();
    if (!newName) throw Object.assign(new Error("new_name 不能为空"), { status: 400 });
    const data = await bff("PATCH", "/bot-plaza/bots/" + encodeURIComponent(targetId), { name: newName });
    return { ok: true, agent_id: targetId, name: newName, result: data };
  },
  async delete_bot({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("DELETE", "/bot-plaza/bots/" + encodeURIComponent(targetId));
    return { ok: true, deleted_agent_id: targetId, result: data };
  },
  async set_primary_bot({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("POST", "/bot-plaza/primary", { agent_id: targetId });
    return { ok: true, primary_bot_id: targetId, result: data };
  },
  async get_bot_detail({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const detail = await bff("GET", "/bot-plaza/bots/" + encodeURIComponent(targetId));
    return {
      ok: true,
      agent_id: targetId,
      name: detail?.name || detail?.display_name || "",
      description: detail?.profile?.summary || detail?.description || "",
      system_prompt: detail?.system_prompt ?? "",
      rules: detail?.profile?.rules || "",
      visibility: detail?.visibility || detail?.profile?.visibility || "",
    };
  },
  async search_conversations({ bff, args }) {
    const q = String(args.query || "").trim().toLowerCase();
    const home = await bff("GET", "/bot-plaza/home");
    const bots = (home?.bots || [])
      .filter((b) => !q || String(b.name || "").toLowerCase().includes(q) || String(b.summary || "").toLowerCase().includes(q))
      .map((b) => ({ type: "bot", id: b.agent_id, name: b.name, summary: b.summary || "" }));
    const groups = (home?.groups || [])
      .filter((g) => !q || String(g.name || "").toLowerCase().includes(q))
      .map((g) => ({ type: "group", id: g.id, name: g.name }));
    return { ok: true, query: q, bots, groups, total: bots.length + groups.length };
  },
  async update_bot_rules({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const rules = String(args.rules ?? "").trim();
    const data = await bff("PATCH", "/bot-plaza/bots/" + encodeURIComponent(targetId), { rules });
    return { ok: true, agent_id: targetId, rules, result: data };
  },
  async add_bot_preference({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const content = String(args.content || "").trim();
    if (!content) throw Object.assign(new Error("偏好内容不能为空"), { status: 400 });
    const data = await bff("POST", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/preference", { content });
    return { ok: true, agent_id: targetId, result: data };
  },
  async create_sidebar_folder({ bff, args }) {
    const name = String(args.name || "").trim();
    if (!name) throw Object.assign(new Error("分组名称不能为空"), { status: 400 });
    const data = await bff("POST", "/bot-plaza/folders", { name });
    return { ok: true, folder: data };
  },
  async rename_sidebar_folder({ bff, args }) {
    const folderId = await resolveFolderId(bff, args.folder);
    const newName = String(args.new_name || "").trim();
    if (!newName) throw Object.assign(new Error("新分组名称不能为空"), { status: 400 });
    const data = await bff("PATCH", "/bot-plaza/folders/" + encodeURIComponent(folderId), { name: newName });
    return { ok: true, folder_id: folderId, name: newName, result: data };
  },
  async reorder_sidebar_folder({ bff, args }) {
    const folderId = await resolveFolderId(bff, args.folder);
    const direction = String(args.direction || "").trim();
    if (direction !== "up" && direction !== "down") {
      throw Object.assign(new Error("direction 必须为 up 或 down"), { status: 400 });
    }
    const data = await bff("POST", "/bot-plaza/folders/" + encodeURIComponent(folderId) + "/reorder", { direction });
    return { ok: true, folder_id: folderId, direction, result: data };
  },
  async delete_sidebar_folder({ bff, args }) {
    const folderId = await resolveFolderId(bff, args.folder);
    const data = await bff("DELETE", "/bot-plaza/folders/" + encodeURIComponent(folderId));
    return { ok: true, deleted_folder_id: folderId, result: data };
  },
  async move_conversation_to_folder({ bff, args, agentId }) {
    const itemType = String(args.item_type || "bot").trim();
    const itemId = await resolveItemId(bff, itemType, args.item_id, agentId);
    const folderId = args.folder ? await resolveFolderId(bff, args.folder) : "";
    const data = await bff("POST", "/bot-plaza/folders/move", {
      item_type: itemType,
      item_id: itemId,
      folder_id: folderId,
    });
    return { ok: true, item_type: itemType, item_id: itemId, folder_id: folderId, result: data };
  },
  async pin_conversation({ bff, args, agentId }) {
    const itemType = String(args.item_type || "bot").trim();
    const itemId = await resolveItemId(bff, itemType, args.item_id, agentId);
    const pinned = Boolean(args.pinned);
    const data = await bff("POST", "/bot-plaza/sidebar", { item_type: itemType, item_id: itemId, pinned });
    return { ok: true, item_type: itemType, item_id: itemId, pinned, result: data };
  },
  async hide_conversation({ bff, args, agentId }) {
    const itemType = String(args.item_type || "bot").trim();
    const itemId = await resolveItemId(bff, itemType, args.item_id, agentId);
    const data = await bff("POST", "/bot-plaza/sidebar", { item_type: itemType, item_id: itemId, hidden: true });
    return { ok: true, item_type: itemType, item_id: itemId, hidden: true, result: data };
  },
  async show_hidden_conversations({ bff }) {
    const home = await bff("GET", "/bot-plaza/home");
    const hidden = (home?.sidebar || []).filter((item) => item.hidden);
    for (const item of hidden) {
      await bff("POST", "/bot-plaza/sidebar", { item_type: item.item_type, item_id: item.item_id, hidden: false });
    }
    return { ok: true, restored_count: hidden.length };
  },
  async mark_conversation_unread({ bff, args, agentId }) {
    const kind = String(args.kind || "bot").trim();
    const refId = await resolveItemId(bff, kind, args.ref_id, agentId);
    const data = await bff("POST", "/bot-plaza/inbox/" + encodeURIComponent(kind) + "/" + encodeURIComponent(refId) + "/unread");
    return { ok: true, kind, ref_id: refId, result: data };
  },
  async create_group_chat({ bff, args, agentId }) {
    const name = String(args.name || "").trim();
    if (!name) throw Object.assign(new Error("群名称不能为空"), { status: 400 });
    const rawMembers = splitCsv(args.member_bots);
    const memberIds = [];
    for (const m of rawMembers) {
      memberIds.push(await resolveBotId(bff, m, agentId));
    }
    if (memberIds.length === 0) throw Object.assign(new Error("请至少指定 1 个成员 Bot"), { status: 400 });
    const data = await bff("POST", "/bot-plaza/groups", {
      name,
      member_bot_ids: memberIds,
      default_bot_id: memberIds[0],
    });
    return { ok: true, group: data?.group || data };
  },
  async rename_group_chat({ bff, args }) {
    const groupId = await resolveGroupId(bff, args.group);
    const newName = String(args.new_name || "").trim();
    if (!newName) throw Object.assign(new Error("新群名称不能为空"), { status: 400 });
    const data = await bff("PATCH", "/bot-plaza/groups/" + encodeURIComponent(groupId), { name: newName });
    return { ok: true, group_id: groupId, name: newName, result: data };
  },
  async delete_group_chat({ bff, args }) {
    const groupId = await resolveGroupId(bff, args.group);
    const data = await bff("DELETE", "/bot-plaza/groups/" + encodeURIComponent(groupId));
    return { ok: true, deleted_group_id: groupId, result: data };
  },
  async add_group_chat_members({ bff, args, agentId }) {
    const groupId = await resolveGroupId(bff, args.group);
    const rawMembers = splitCsv(args.member_bots);
    const memberIds = [];
    for (const m of rawMembers) {
      memberIds.push(await resolveBotId(bff, m, agentId));
    }
    const data = await bff("POST", "/bot-plaza/groups/" + encodeURIComponent(groupId) + "/members", {
      member_bot_ids: memberIds,
    });
    return { ok: true, group_id: groupId, added: memberIds, result: data };
  },
  async stop_group_chat({ bff, args }) {
    const groupId = await resolveGroupId(bff, args.group);
    const data = await bff("POST", "/bot-plaza/groups/" + encodeURIComponent(groupId) + "/stop", {});
    return { ok: true, group_id: groupId, result: data };
  },
  async send_group_chat_message({ bff, args, agentId }) {
    const groupId = await resolveGroupId(bff, args.group);
    const content = String(args.content || "").trim();
    if (!content) throw Object.assign(new Error("消息内容不能为空"), { status: 400 });
    const mentions = [];
    for (const m of splitCsv(args.mention_bots)) {
      mentions.push(await resolveBotId(bff, m, agentId));
    }
    const data = await bff("POST", "/bot-plaza/groups/" + encodeURIComponent(groupId) + "/messages", {
      content,
      mention_bot_ids: mentions,
    });
    return { ok: true, group_id: groupId, result: data };
  },
  async start_bot_thread({ bff, args, agentId }) {
    const botA = await resolveBotId(bff, args.bot_a, agentId);
    const botB = await resolveBotId(bff, args.bot_b, agentId);
    const content = String(args.content || "").trim();
    if (!content) throw Object.assign(new Error("互聊内容不能为空"), { status: 400 });
    const data = await bff("POST", "/bot-plaza/threads", { bot_a: botA, bot_b: botB, content });
    return { ok: true, thread: data?.thread || data };
  },
  async delete_bot_thread({ bff, args }) {
    const threadId = String(args.thread_id || "").trim();
    if (!threadId) throw Object.assign(new Error("缺少 thread_id"), { status: 400 });
    const data = await bff("DELETE", "/bot-plaza/threads/" + encodeURIComponent(threadId));
    return { ok: true, deleted_thread_id: threadId, result: data };
  },
  async cancel_delegation({ bff, args }) {
    const delegationId = String(args.delegation_id || "").trim();
    if (!delegationId) throw Object.assign(new Error("缺少 delegation_id"), { status: 400 });
    const data = await bff("POST", "/bot-plaza/delegations/" + encodeURIComponent(delegationId) + "/cancel", {});
    return { ok: true, delegation_id: delegationId, result: data };
  },
  async list_bot_artifacts({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("GET", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/artifacts");
    return { ok: true, agent_id: targetId, items: data?.items || data?.files || [] };
  },
};

export async function handleInternalMainBotToolExecute({
  req,
  res,
  readBody,
  json,
  botManagementService,
  store,
  resolvePrimaryBotId,
  getUserToken,
  adapterBaseUrl,
}) {
  const provided = String(req.headers["x-builder-internal-token"] || "");
  if (!internalTokenMatches(provided, internalToken())) {
    json(res, 401, { ok: false, error: "unauthorized internal token" });
    return true;
  }
  const body = (await readBody(req)) || {};
  const sessionId = String(body.sessionId || "").trim();
  const toolName = String(body.toolName || "").trim();
  const args = body.args && typeof body.args === "object" ? body.args : {};

  if (!sessionId || !toolName) {
    json(res, 400, { ok: false, error: "缺少 sessionId 或 toolName" });
    return true;
  }
  if (containsSuspectedSecret(args)) {
    json(res, 400, {
      ok: false,
      error: "检测到疑似明文密钥或令牌，请改用安全凭证卡片（request_credential）由用户在前端掩码填写",
    });
    return true;
  }
  const handler = TOOL_HANDLERS[toolName];
  if (!handler) {
    json(res, 404, { ok: false, error: "未知管理工具：" + toolName });
    return true;
  }

  let ownerInfo;
  try {
    ownerInfo = await botManagementService.resolveOwner(sessionId);
  } catch (err) {
    json(res, err?.status || 403, { ok: false, error: err?.message || "无法确认会话归属用户" });
    return true;
  }

  const userId = String(ownerInfo?.userId || "").trim();
  const agentId = String(ownerInfo?.agentId || "").trim();
  let primaryBotId = "";
  if (userId && store) {
    const primaryMap = store.state?.primaryBots || {};
    const entry = primaryMap[userId];
    primaryBotId = String(typeof entry === "string" ? entry : entry?.primary_bot_id || "").trim();
  }
  if (!primaryBotId && userId && typeof resolvePrimaryBotId === "function") {
    try {
      primaryBotId = String((await resolvePrimaryBotId(userId)) || "").trim();
    } catch {
      primaryBotId = "";
    }
  }
  if (!primaryBotId || !agentId || primaryBotId !== agentId) {
    json(res, 403, { ok: false, error: "管理工具仅对本人的主 Bot 开放" });
    return true;
  }

  const userToken = typeof getUserToken === "function" ? getUserToken(userId) : "";
  if (!userToken) {
    json(res, 401, { ok: false, error: "当前用户会话凭证已过期，请刷新页面重新登录" });
    return true;
  }

  const bff = createBffCaller(adapterBaseUrl, userToken);
  try {
    const result = await handler({ bff, args, userId, agentId, sessionId });
    json(res, 200, result);
  } catch (err) {
    json(res, err?.status || 500, { ok: false, error: err?.message || "执行失败" });
  }
  return true;
}
