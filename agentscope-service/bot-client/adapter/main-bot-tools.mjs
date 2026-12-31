import { resolveAdapterBase } from "./control-plane-base.mjs";
// 主 Bot 统一管理工具内部执行器（POST /internal/main-bot-tools/execute）
// 1. 强制 X-Builder-Internal-Token 常量时间鉴权
// 2. 经 resolveOwner 按会话解析真实用户，禁止派活子会话，禁止非本人主 Bot
// 3. 复用 adapter 自身 /bot-plaza/* /schedule/* /api/* 路由，100% 沿用页面 RBAC 与语义
// 4. 拒绝疑似明文密钥，引导调用 request_credential 安全凭证卡片
import { internalTokenMatches } from "./bot-management.mjs";
import { botOwnerIdFromStore, ownerCanTrainSessionBot } from "./owner-bot-train.mjs";
import {
  PERSONA_DENY_MESSAGE,
  canEditBotPersona,
  saveBotPersona,
} from "./bot-persona.mjs";
import { getAgentDefinition, patchAgentDefinition } from "./java.mjs";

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


export const MAX_RESULT_CHARS = 2000;
export const MAX_LIST_ITEMS = 20;

const SENSITIVE_KEY_RE =
  /(secret|token|pat|password|passwd|apikey|api_key|appkey|app_key|appsecret|app_secret|clientid|client_id|clientsecret|client_secret|webhook|authorization|credential|ciphertext|private_key)/i;

function sanitizeValue(val, depth = 0) {
  if (val == null || typeof val === "boolean" || typeof val === "number") return val;
  if (typeof val === "string") {
    if (SUSPECTED_SECRET_RE.test(val)) return "[REDACTED]";
    return val.length > 220 ? val.slice(0, 220) + "…" : val;
  }
  if (depth >= 4) return "[…]";
  if (Array.isArray(val)) {
    const sliced = val.slice(0, MAX_LIST_ITEMS).map((item) => sanitizeValue(item, depth + 1));
    return sliced;
  }
  if (typeof val === "object") {
    const out = {};
    for (const [k, v] of Object.entries(val)) {
      if (SENSITIVE_KEY_RE.test(k)) continue;
      if (v === undefined || v === null || v === "") continue;
      if (depth === 0 && k === "result" && typeof v === "object") {
        // Drop raw BFF dumps at top-level; keep only compact id/name/status if present
        const slim = {};
        for (const keep of ["id", "agent_id", "channel_id", "connectorId", "name", "status", "mode", "enabled", "disabled", "ok"]) {
          if (v[keep] !== undefined && v[keep] !== null && v[keep] !== "") slim[keep] = sanitizeValue(v[keep], depth + 1);
        }
        if (Object.keys(slim).length > 0) out.detail = slim;
        continue;
      }
      out[k] = sanitizeValue(v, depth + 1);
    }
    return out;
  }
  return String(val).slice(0, 120);
}

export function compactToolResult(toolName, raw) {
  const base = raw && typeof raw === "object" ? sanitizeValue(raw, 0) : { ok: true, value: sanitizeValue(raw, 0) };
  if (typeof base.ok !== "boolean") base.ok = true;
  // Annotate truncation for any capped list
  if (raw && typeof raw === "object") {
    for (const [k, v] of Object.entries(raw)) {
      if (Array.isArray(v) && v.length > MAX_LIST_ITEMS) {
        base.total = base.total ?? v.length;
        base.returned = MAX_LIST_ITEMS;
        base.truncated = true;
      }
    }
  }
  let serialized = JSON.stringify(base);
  if (serialized.length <= MAX_RESULT_CHARS) return base;

  // Hard cap: shrink arrays progressively then keep essential scalar fields
  const slim = { ok: base.ok, tool: toolName };
  for (const [k, v] of Object.entries(base)) {
    if (k === "ok") continue;
    if (Array.isArray(v)) {
      slim[k] = v.slice(0, 5);
      slim.total = base.total ?? v.length;
      slim.truncated = true;
    } else if (typeof v !== "object") {
      slim[k] = v;
    }
  }
  serialized = JSON.stringify(slim);
  if (serialized.length <= MAX_RESULT_CHARS) return slim;
  return {
    ok: base.ok,
    tool: toolName,
    truncated: true,
    summary: serialized.slice(0, MAX_RESULT_CHARS - 120) + "…",
  };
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

async function resolveScheduleId(bff, nameOrId) {
  const q = String(nameOrId || "").trim();
  if (!q) throw Object.assign(new Error("缺少定时任务名称或 ID"), { status: 400 });
  const data = await bff("GET", "/schedule/");
  const list = data?.schedules || data?.items || [];
  const exactId = list.find((s) => String(s.id) === q);
  if (exactId) return exactId.id;
  const byName = list.filter((s) => String(s.name || "").trim() === q);
  if (byName.length === 1) return byName[0].id;
  if (byName.length > 1) {
    throw Object.assign(new Error("存在多个同名定时任务「" + q + "」，请指定 ID：" + byName.map((s) => s.id).join("、")), { status: 409 });
  }
  throw Object.assign(new Error("未找到定时任务：" + q), { status: 404 });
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
  async save_bot_persona({ args, userId, agentId, getUserToken, getAdminToken }) {
    const system = String(args.system || "").trim();
    if (!system) throw Object.assign(new Error("人设不能为空"), { status: 400 });
    return saveBotPersona({
      agentId,
      system,
      description: String(args.description || "").trim(),
      getDefinition: getAgentDefinition,
      patchDefinition: patchAgentDefinition,
      userToken: typeof getUserToken === "function" ? getUserToken(userId) : "",
      adminToken: typeof getAdminToken === "function" ? await getAdminToken() : "",
    });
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
  // === Category B: Connectors (28 tools; + test_global_connector = 29) ===
  async list_connector_templates({ bff, args }) {
    const inc = args.include_unpublished ? "?includeUnpublished=true" : "";
    const data = await bff("GET", "/bot-plaza/connectors/templates" + inc);
    const q = String(args.query || "").trim().toLowerCase();
    const items = (data?.items || data?.templates || []).filter(
      (t) => !q || String(t.name || t.displayName || "").toLowerCase().includes(q) || String(t.description || "").toLowerCase().includes(q),
    );
    return { ok: true, total: items.length, items: items.map((t) => ({ id: t.id, name: t.name || t.displayName, category: t.category || "", published: t.published })) };
  },
  async get_connector_template({ bff, args }) {
    const data = await bff("GET", "/bot-plaza/connectors/templates?includeUnpublished=true");
    const q = String(args.template || "").trim();
    const hit = (data?.items || data?.templates || []).find((t) => String(t.id) === q || String(t.name || t.displayName || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到连接器模板：" + q), { status: 404 });
    return { ok: true, template: hit };
  },
  async publish_connector_template({ bff, args }) {
    const data = await bff("POST", "/bot-plaza/connectors/templates", {
      name: String(args.name || "").trim(),
      endpoint: String(args.endpoint || "").trim(),
      category: String(args.category || "general").trim(),
      description: String(args.description || "").trim(),
    });
    return { ok: true, template: data };
  },
  async set_connector_template_published({ bff, args }) {
    const all = await bff("GET", "/bot-plaza/connectors/templates?includeUnpublished=true");
    const q = String(args.template || "").trim();
    const hit = (all?.items || all?.templates || []).find((t) => String(t.id) === q || String(t.name || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到连接器模板：" + q), { status: 404 });
    const data = await bff("PUT", "/bot-plaza/connectors/templates/" + encodeURIComponent((hit.connectorId || hit.channel_id || hit.id)), { ...hit, published: Boolean(args.published) });
    return { ok: true, template_id: (hit.connectorId || hit.channel_id || hit.id), published: Boolean(args.published), result: data };
  },
  async delete_connector_template({ bff, args }) {
    const all = await bff("GET", "/bot-plaza/connectors/templates?includeUnpublished=true");
    const q = String(args.template || "").trim();
    const hit = (all?.items || all?.templates || []).find((t) => String(t.id) === q || String(t.name || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到连接器模板：" + q), { status: 404 });
    const data = await bff("DELETE", "/bot-plaza/connectors/templates/" + encodeURIComponent((hit.connectorId || hit.channel_id || hit.id)));
    return { ok: true, deleted_template_id: (hit.connectorId || hit.channel_id || hit.id), result: data };
  },
  async list_global_connectors({ bff, args }) {
    const scope = ["all", "org", "personal"].includes(String(args.scope || "")) ? String(args.scope) : "all";
    const data = await bff("GET", "/bot-plaza/global-connectors?scope=" + encodeURIComponent(scope));
    const items = (data?.items || data?.connectors || []).map((c) => ({
      id: c.connectorId || c.id || "",
      name: c.displayName || c.name || c.serverName || "",
      scope: c.scope || (c.ownerUserId ? "personal" : "org"),
      enabled: c.enabled !== false,
      template_id: c.templateId || "",
    }));
    return { ok: true, scope, total: items.length, items };
  },
  async create_global_connector({ bff, args }) {
    const data = await bff("POST", "/bot-plaza/global-connectors", {
      scope: "org",
      displayName: String(args.name || "").trim(),
      templateId: String(args.template || "").trim() || undefined,
      endpoint: String(args.endpoint || "").trim() || undefined,
    });
    return { ok: true, connector: data };
  },
  async create_personal_connector({ bff, args }) {
    const data = await bff("POST", "/bot-plaza/global-connectors", {
      scope: "personal",
      displayName: String(args.name || "").trim(),
      templateId: String(args.template || "").trim() || undefined,
      endpoint: String(args.endpoint || "").trim() || undefined,
    });
    return { ok: true, connector: data };
  },
  async update_global_connector({ bff, args }) {
    const list = await bff("GET", "/bot-plaza/global-connectors?scope=org");
    const q = String(args.connector || "").trim();
    const hit = (list?.items || list?.connectors || []).find((c) => String(c.connectorId || c.id || "") === q || String(c.displayName || c.name || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到企业连接器：" + q), { status: 404 });
    const body = {};
    if (args.name) body.displayName = String(args.name).trim();
    if (args.endpoint) body.endpoint = String(args.endpoint).trim();
    const data = await bff("PATCH", "/bot-plaza/global-connectors/" + encodeURIComponent((hit.connectorId || hit.channel_id || hit.id)), body);
    return { ok: true, connector_id: (hit.connectorId || hit.channel_id || hit.id), result: data };
  },
  async update_personal_connector({ bff, args }) {
    const list = await bff("GET", "/bot-plaza/global-connectors?scope=personal");
    const q = String(args.connector || "").trim();
    const hit = (list?.items || list?.connectors || []).find((c) => String(c.connectorId || c.id || "") === q || String(c.displayName || c.name || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到个人连接器：" + q), { status: 404 });
    const body = {};
    if (args.name) body.displayName = String(args.name).trim();
    if (args.endpoint) body.endpoint = String(args.endpoint).trim();
    const data = await bff("PATCH", "/bot-plaza/global-connectors/" + encodeURIComponent((hit.connectorId || hit.channel_id || hit.id)), body);
    return { ok: true, connector_id: (hit.connectorId || hit.channel_id || hit.id), result: data };
  },
  async set_global_connector_enabled({ bff, args }) {
    const list = await bff("GET", "/bot-plaza/global-connectors?scope=all");
    const q = String(args.connector || "").trim();
    const hit = (list?.items || list?.connectors || []).find((c) => String(c.connectorId || c.id || "") === q || String(c.displayName || c.name || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到连接器：" + q), { status: 404 });
    const data = await bff("PATCH", "/bot-plaza/global-connectors/" + encodeURIComponent((hit.connectorId || hit.channel_id || hit.id)), { enabled: Boolean(args.enabled) });
    return { ok: true, connector_id: (hit.connectorId || hit.channel_id || hit.id), enabled: Boolean(args.enabled), result: data };
  },
  async delete_global_connector({ bff, args }) {
    const list = await bff("GET", "/bot-plaza/global-connectors?scope=all");
    const q = String(args.connector || "").trim();
    const hit = (list?.items || list?.connectors || []).find((c) => String(c.connectorId || c.id || "") === q || String(c.displayName || c.name || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到连接器：" + q), { status: 404 });
    const data = await bff("DELETE", "/bot-plaza/global-connectors/" + encodeURIComponent((hit.connectorId || hit.channel_id || hit.id)));
    return { ok: true, deleted_connector_id: (hit.connectorId || hit.channel_id || hit.id), result: data };
  },
  async get_bot_connector_policy({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("GET", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/connector-policy");
    return { ok: true, agent_id: targetId, policy: data };
  },
  async set_bot_connector_allowlist({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const wanted = splitCsv(args.connectors);
    if (wanted.length === 0) throw Object.assign(new Error("请至少指定 1 个允许的连接器"), { status: 400 });
    const all = await bff("GET", "/bot-plaza/global-connectors?scope=all");
    const list = all?.items || all?.connectors || [];
    const allowedIds = [];
    for (const w of wanted) {
      const hit =
        list.find((c) => String(c.connectorId || c.id || "") === w) ||
        list.find((c) => String(c.displayName || c.name || c.serverName || "").trim() === w) ||
        list.find((c) => String(c.displayName || c.name || c.serverName || "").toLowerCase().includes(w.toLowerCase()));
      if (!hit) throw Object.assign(new Error("未找到连接器：" + w), { status: 404 });
      allowedIds.push((hit.connectorId || hit.channel_id || hit.id));
    }
    const data = await bff("PUT", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/connector-policy", {
      mode: "allowlist",
      allowedConnectorIds: allowedIds,
    });
    return { ok: true, agent_id: targetId, mode: data?.mode || "allowlist", allowed_ids: data?.allowedConnectorIds || allowedIds };
  },
  async reset_bot_connector_policy({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("PUT", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/connector-policy", {
      mode: "inherit_all",
      allowedConnectorIds: [],
    });
    return { ok: true, agent_id: targetId, mode: data?.mode || "inherit_all", allowed_ids: [] };
  },
  async list_bot_connectors({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const [bindings, policy, globals] = await Promise.all([
      bff("GET", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/connectors"),
      bff("GET", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/connector-policy").catch(() => null),
      bff("GET", "/bot-plaza/global-connectors?scope=all").catch(() => ({ items: [] })),
    ]);
    return {
      ok: true,
      agent_id: targetId,
      policy,
      bindings: bindings?.items || bindings?.connectors || [],
      global_connectors: (globals?.items || globals?.connectors || []).map((c) => ({
        id: c.id,
        name: c.displayName || c.name || "",
        scope: c.scope || "",
        enabled: c.enabled !== false,
      })),
    };
  },
  async add_bot_connector_binding({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("POST", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/connectors", {
      templateId: String(args.template || "").trim(),
      serverName: String(args.server_name || "").trim() || undefined,
    });
    return { ok: true, agent_id: targetId, binding: data };
  },
  async set_bot_connector_binding_enabled({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const bid = String(args.binding_id || "").trim();
    const data = await bff("PATCH", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/connectors/" + encodeURIComponent(bid), {
      enabled: Boolean(args.enabled),
    });
    return { ok: true, agent_id: targetId, binding_id: bid, enabled: Boolean(args.enabled), result: data };
  },
  async update_bot_connector_binding({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const bid = String(args.binding_id || "").trim();
    const body = {};
    if (args.server_name) body.serverName = String(args.server_name).trim();
    const data = await bff("PATCH", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/connectors/" + encodeURIComponent(bid), body);
    return { ok: true, agent_id: targetId, binding_id: bid, result: data };
  },
  async remove_bot_connector_binding({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const bid = String(args.binding_id || "").trim();
    const data = await bff("DELETE", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/connectors/" + encodeURIComponent(bid));
    return { ok: true, agent_id: targetId, deleted_binding_id: bid, result: data };
  },
  async list_bot_manual_mcp({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("GET", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/mcp");
    return { ok: true, agent_id: targetId, mcp_servers: data?.mcp_servers || [] };
  },
  async save_bot_manual_mcp({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const url = String(args.url || "").trim();
    if (/[?&](token|key|api_key|secret|access_token)=/i.test(url)) {
      throw Object.assign(new Error("MCP 地址包含疑似凭证参数，请改用安全凭证卡片填写"), { status: 400 });
    }
    const existing = await bff("GET", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/mcp");
    const list = Array.isArray(existing?.mcp_servers) ? [...existing.mcp_servers] : [];
    const name = String(args.name || "").trim();
    const idx = list.findIndex((x) => String(x?.name || "") === name);
    const entry = { name, url, transport: String(args.transport || "streamable_http").trim() };
    if (idx >= 0) list[idx] = entry;
    else list.push(entry);
    const data = await bff("PUT", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/mcp", { mcp_servers: list });
    return { ok: true, agent_id: targetId, mcp_servers: data?.mcp_servers || list };
  },
  async delete_bot_manual_mcp({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const name = String(args.name || "").trim();
    const existing = await bff("GET", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/mcp");
    const list = (existing?.mcp_servers || []).filter((x) => String(x?.name || "") !== name);
    const data = await bff("PUT", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/mcp", { mcp_servers: list });
    return { ok: true, agent_id: targetId, deleted_name: name, mcp_servers: data?.mcp_servers || list };
  },
  async submit_connector_manifest({ bff, args }) {
    const data = await bff("POST", "/bot-plaza/connectors/submissions", {
      name: String(args.name || "").trim(),
      endpoint: String(args.endpoint || "").trim(),
      description: String(args.description || "").trim(),
    });
    return { ok: true, submission: data };
  },
  async list_my_connector_submissions({ bff }) {
    const data = await bff("GET", "/bot-plaza/connectors/submissions/mine");
    return { ok: true, items: data?.items || data?.submissions || [] };
  },
  async list_connector_submissions({ bff, args }) {
    const st = String(args.status || "pending").trim();
    const data = await bff("GET", "/bot-plaza/connectors/submissions?status=" + encodeURIComponent(st));
    return { ok: true, status: st, items: data?.items || data?.submissions || [] };
  },
  async approve_connector_submission({ bff, args }) {
    const sid = String(args.submission_id || "").trim();
    const data = await bff("POST", "/bot-plaza/connectors/submissions/" + encodeURIComponent(sid) + "/approve", {
      reviewNote: String(args.review_note || "").trim(),
    });
    return { ok: true, submission_id: sid, result: data };
  },
  async reject_connector_submission({ bff, args }) {
    const sid = String(args.submission_id || "").trim();
    const data = await bff("POST", "/bot-plaza/connectors/submissions/" + encodeURIComponent(sid) + "/reject", {
      reviewNote: String(args.review_note || "").trim(),
    });
    return { ok: true, submission_id: sid, result: data };
  },
  // === Category D: Models (14 tools) ===
  async get_conversation_model({ bff, args, agentId, sessionId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("GET", "/bot-plaza/models/conversations/" + encodeURIComponent(sessionId) + "?agentId=" + encodeURIComponent(targetId));
    return { ok: true, session_id: sessionId, agent_id: targetId, preference: data };
  },
  async set_conversation_model({ bff, args, agentId, sessionId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const q = String(args.model || "").trim();
    if (!q) throw Object.assign(new Error("请指定要切换的模型名称或 ID"), { status: 400 });
    const [plat, pers] = await Promise.all([
      bff("GET", "/bot-plaza/models/platform").catch(() => ({ items: [] })),
      bff("GET", "/bot-plaza/models/personal").catch(() => ({ items: [] })),
    ]);
    const matchModel = (list) =>
      (list || []).find((m) => String(m.id) === q || String(m.name || m.displayName || "").trim() === q || String(m.modelId || m.model_id || "").trim() === q) ||
      (list || []).find((m) => String(m.name || m.displayName || m.modelId || "").toLowerCase().includes(q.toLowerCase()));
    let scope = String(args.scope || "").trim();
    let hit = null;
    if (scope === "personal") hit = matchModel(pers?.items);
    else if (scope === "platform") hit = matchModel(plat?.items);
    else {
      hit = matchModel(plat?.items);
      if (hit) scope = "platform";
      else {
        hit = matchModel(pers?.items);
        if (hit) scope = "personal";
      }
    }
    if (!hit) throw Object.assign(new Error("未找到可用模型：" + q), { status: 404 });
    const payload = {
      agentId: targetId,
      modelSource: scope,
      modelRefId: (hit.connectorId || hit.channel_id || hit.id),
      platformModelId: scope === "platform" ? (hit.connectorId || hit.channel_id || hit.id) : undefined,
      personalModelId: scope === "personal" ? (hit.connectorId || hit.channel_id || hit.id) : undefined,
    };
    const data = await bff("PUT", "/bot-plaza/models/conversations/" + encodeURIComponent(sessionId), payload);
    return {
      ok: true,
      session_id: sessionId,
      agent_id: targetId,
      model_id: (hit.connectorId || hit.channel_id || hit.id),
      model_name: hit.name || hit.displayName || hit.modelId || q,
      scope,
      result: data,
    };
  },
  async reset_conversation_model({ bff, args, agentId, sessionId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("DELETE", "/bot-plaza/models/conversations/" + encodeURIComponent(sessionId));
    return { ok: true, session_id: sessionId, agent_id: targetId, result: data };
  },
  async list_platform_models({ bff, args }) {
    const q = args.include_disabled ? "?includeDisabled=1" : "";
    const data = await bff("GET", "/bot-plaza/models/platform" + q);
    const items = (data?.items || []).map((m) => ({
      id: m.id,
      name: m.name || m.displayName || "",
      model_id: m.modelId || m.model_id || "",
      provider: m.provider || "",
      enabled: m.enabled !== false,
      is_default: Boolean(m.isDefault || m.is_default),
    }));
    return { ok: true, total: items.length, items };
  },
  async save_platform_model({ bff, args }) {
    const body = {
      name: String(args.name || "").trim(),
      modelId: String(args.model_id || "").trim(),
      provider: String(args.provider || "openai").trim(),
      baseUrl: String(args.base_url || "").trim() || undefined,
    };
    const id = String(args.id || "").trim();
    const data = id
      ? await bff("PUT", "/bot-plaza/models/platform/" + encodeURIComponent(id), body)
      : await bff("POST", "/bot-plaza/models/platform", body);
    return { ok: true, model: data };
  },
  async set_platform_model_enabled({ bff, args }) {
    const list = await bff("GET", "/bot-plaza/models/platform?includeDisabled=1");
    const q = String(args.model || "").trim();
    const hit = (list?.items || []).find((m) => String(m.id) === q || String(m.name || m.displayName || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到平台模型：" + q), { status: 404 });
    const data = await bff("PUT", "/bot-plaza/models/platform/" + encodeURIComponent((hit.connectorId || hit.channel_id || hit.id)), { ...hit, enabled: Boolean(args.enabled) });
    return { ok: true, model_id: (hit.connectorId || hit.channel_id || hit.id), enabled: Boolean(args.enabled), result: data };
  },
  async set_default_platform_model({ bff, args }) {
    const list = await bff("GET", "/bot-plaza/models/platform?includeDisabled=1");
    const q = String(args.model || "").trim();
    const hit = (list?.items || []).find((m) => String(m.id) === q || String(m.name || m.displayName || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到平台模型：" + q), { status: 404 });
    const data = await bff("PUT", "/bot-plaza/models/platform/" + encodeURIComponent((hit.connectorId || hit.channel_id || hit.id)), { ...hit, isDefault: true });
    return { ok: true, default_model_id: (hit.connectorId || hit.channel_id || hit.id), result: data };
  },
  async delete_platform_model({ bff, args }) {
    const list = await bff("GET", "/bot-plaza/models/platform?includeDisabled=1");
    const q = String(args.model || "").trim();
    const hit = (list?.items || []).find((m) => String(m.id) === q || String(m.name || m.displayName || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到平台模型：" + q), { status: 404 });
    const data = await bff("DELETE", "/bot-plaza/models/platform/" + encodeURIComponent((hit.connectorId || hit.channel_id || hit.id)));
    return { ok: true, deleted_model_id: (hit.connectorId || hit.channel_id || hit.id), result: data };
  },
  async list_personal_models({ bff }) {
    const data = await bff("GET", "/bot-plaza/models/personal");
    const items = (data?.items || []).map((m) => ({
      id: m.id,
      name: m.name || m.displayName || "",
      model_id: m.modelId || m.model_id || "",
      provider: m.provider || "",
      enabled: m.enabled !== false,
    }));
    return { ok: true, total: items.length, items };
  },
  async save_personal_model({ bff, args }) {
    const body = {
      name: String(args.name || "").trim(),
      modelId: String(args.model_id || "").trim(),
      provider: String(args.provider || "openai").trim(),
      baseUrl: String(args.base_url || "").trim() || undefined,
    };
    const id = String(args.id || "").trim();
    const data = id
      ? await bff("PUT", "/bot-plaza/models/personal/" + encodeURIComponent(id), body)
      : await bff("POST", "/bot-plaza/models/personal", body);
    return { ok: true, model: data };
  },
  async set_personal_model_enabled({ bff, args }) {
    const list = await bff("GET", "/bot-plaza/models/personal");
    const q = String(args.model || "").trim();
    const hit = (list?.items || []).find((m) => String(m.id) === q || String(m.name || m.displayName || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到个人模型：" + q), { status: 404 });
    const data = await bff("PUT", "/bot-plaza/models/personal/" + encodeURIComponent((hit.connectorId || hit.channel_id || hit.id)), { ...hit, enabled: Boolean(args.enabled) });
    return { ok: true, model_id: (hit.connectorId || hit.channel_id || hit.id), enabled: Boolean(args.enabled), result: data };
  },
  async delete_personal_model({ bff, args }) {
    const list = await bff("GET", "/bot-plaza/models/personal");
    const q = String(args.model || "").trim();
    const hit = (list?.items || []).find((m) => String(m.id) === q || String(m.name || m.displayName || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到个人模型：" + q), { status: 404 });
    const data = await bff("DELETE", "/bot-plaza/models/personal/" + encodeURIComponent((hit.connectorId || hit.channel_id || hit.id)));
    return { ok: true, deleted_model_id: (hit.connectorId || hit.channel_id || hit.id), result: data };
  },
  async get_bot_model_config({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("GET", "/bot-plaza/models/bots/" + encodeURIComponent(targetId));
    return { ok: true, agent_id: targetId, config: data };
  },
  async set_bot_model_config({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const body = {};
    if (args.temperature !== undefined) body.temperature = Number(args.temperature);
    if (args.max_tokens !== undefined) body.maxTokens = Number(args.max_tokens);
    if (args.history_rounds !== undefined) body.historyRounds = Number(args.history_rounds);
    if (args.model) {
      const plat = await bff("GET", "/bot-plaza/models/platform").catch(() => ({ items: [] }));
      const q = String(args.model).trim();
      const hit = (plat?.items || []).find((m) => String(m.id) === q || String(m.name || m.displayName || "").trim() === q);
      if (hit) {
        body.modelSource = "platform";
        body.modelRefId = (hit.connectorId || hit.channel_id || hit.id);
        body.platformModelId = (hit.connectorId || hit.channel_id || hit.id);
      }
    }
    const data = await bff("PUT", "/bot-plaza/models/bots/" + encodeURIComponent(targetId), body);
    return { ok: true, agent_id: targetId, config: data };
  },
  // === Category E: Schedules (10 tools) ===
  async list_schedules({ bff, args, agentId, userId }) {
    const q = args.bot ? "?agent_id=" + encodeURIComponent(await resolveBotId(bff, args.bot, agentId)) : "";
    const data = await bff("GET", "/schedule/" + q);
    const raw = data?.schedules || data?.items || [];
    // 工具层按创建人隔离（若记录带有 createdBy/ownerId 则仅保留本人或可见记录）
    const items = raw
      .filter((s) => !s.createdBy || String(s.createdBy) === String(userId))
      .map((s) => ({
        id: s.id,
        name: s.name || "",
        agent_id: s.agentId || s.agent_id || "",
        cron: s.cron_expression || s.schedule || "",
        timezone: s.timezone || "Asia/Shanghai",
        enabled: s.enabled !== false && s.status !== "paused",
      }));
    return { ok: true, total: items.length, items };
  },
  async create_schedule({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const name = String(args.name || "").trim();
    const cron = String(args.cron_expression || "").trim();
    const prompt = String(args.prompt || "").trim();
    if (!name || !cron || !prompt) {
      throw Object.assign(new Error("name、cron_expression、prompt 均不能为空"), { status: 400 });
    }
    const data = await bff("POST", "/schedule/", {
      agent_id: targetId,
      name,
      cron_expression: cron,
      schedule: cron,
      prompt,
      timezone: String(args.timezone || "Asia/Shanghai").trim(),
      enabled: args.enabled !== false,
    });
    return { ok: true, agent_id: targetId, schedule: data?.schedule || data };
  },
  async update_schedule({ bff, args }) {
    const sid = await resolveScheduleId(bff, args.schedule);
    const body = {};
    if (args.name) body.name = String(args.name).trim();
    if (args.cron_expression) {
      body.cron_expression = String(args.cron_expression).trim();
      body.schedule = body.cron_expression;
    }
    if (args.prompt) body.prompt = String(args.prompt).trim();
    if (args.timezone) body.timezone = String(args.timezone).trim();
    const data = await bff("PATCH", "/schedule/" + encodeURIComponent(sid), body);
    return { ok: true, schedule_id: sid, result: data };
  },
  async set_schedule_enabled({ bff, args }) {
    const sid = await resolveScheduleId(bff, args.schedule);
    const enabled = Boolean(args.enabled);
    const data = await bff("PATCH", "/schedule/" + encodeURIComponent(sid), { enabled, status: enabled ? "active" : "paused" });
    return { ok: true, schedule_id: sid, enabled, result: data };
  },
  async trigger_schedule({ bff, args }) {
    const sid = await resolveScheduleId(bff, args.schedule);
    const data = await bff("POST", "/schedule/" + encodeURIComponent(sid) + "/trigger", {});
    return { ok: true, schedule_id: sid, result: data };
  },
  async list_schedule_runs({ bff, args }) {
    const sid = await resolveScheduleId(bff, args.schedule);
    const data = await bff("GET", "/schedule/" + encodeURIComponent(sid) + "/runs");
    return { ok: true, schedule_id: sid, runs: data?.runs || data?.items || [] };
  },
  async delete_schedule({ bff, args }) {
    const sid = await resolveScheduleId(bff, args.schedule);
    const data = await bff("DELETE", "/schedule/" + encodeURIComponent(sid));
    return { ok: true, deleted_schedule_id: sid, result: data };
  },
  async set_schedule_delivery_targets({ bff, args }) {
    const sid = await resolveScheduleId(bff, args.schedule);
    const names = splitCsv(args.targets);
    const targetIds = [];
    if (names.length > 0) {
      const all = await bff("GET", "/api/dingtalk-group-targets");
      const list = all?.items || all?.targets || [];
      for (const n of names) {
        const hit = list.find((t) => String(t.id) === n || String(t.name || "").trim() === n);
        if (!hit) throw Object.assign(new Error("未找到钉钉推群目标：" + n), { status: 404 });
        targetIds.push((hit.connectorId || hit.channel_id || hit.id));
      }
    }
    const data = await bff("PUT", "/schedule/" + encodeURIComponent(sid) + "/delivery-targets", { targetIds });
    return { ok: true, schedule_id: sid, target_ids: targetIds, result: data };
  },
  async deliver_schedule_briefing({ bff, args }) {
    const sid = await resolveScheduleId(bff, args.schedule);
    const data = await bff("POST", "/schedule/" + encodeURIComponent(sid) + "/deliver-briefing", {});
    return { ok: true, schedule_id: sid, result: data };
  },
  async list_schedule_delivery_logs({ bff, args }) {
    const sid = await resolveScheduleId(bff, args.schedule);
    const data = await bff("GET", "/schedule/" + encodeURIComponent(sid) + "/delivery-logs");
    return { ok: true, schedule_id: sid, logs: data?.logs || data?.items || [] };
  },
  // === Category C (Part 1): Enterprise Channels, Bot Channels & DingTalk Group Targets (12 tools) ===
  async list_bot_channels({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("GET", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/channels");
    return { ok: true, agent_id: targetId, items: data?.items || data?.channels || [] };
  },
  async list_enterprise_channels({ bff }) {
    const data = await bff("GET", "/bot-plaza/channels");
    const items = (data?.items || data?.channels || []).map((c) => ({
      id: c.channel_id || c.id || "",
      name: c.name || c.displayName || c.channel_id || "",
      type: c.type || "dingtalk",
      agent_id: c.default_agent_id || c.agentId || c.agent_id || "",
      disabled: Boolean(c.disabled || c.status === "disabled"),
    }));
    return { ok: true, total: items.length, items };
  },
  async create_enterprise_channel({ bff, args, agentId }) {
    const body = { type: "dingtalk", name: String(args.name || "").trim() };
    if (args.bot) body.agent_id = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("POST", "/bot-plaza/channels", body);
    return { ok: true, channel: data };
  },
  async update_enterprise_channel({ bff, args, agentId }) {
    const list = await bff("GET", "/bot-plaza/channels");
    const q = String(args.channel || "").trim();
    const hit = (list?.items || list?.channels || []).find((c) => String(c.channel_id || c.id || "") === q || String(c.name || c.displayName || c.channel_id || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到企业通道：" + q), { status: 404 });
    const body = {};
    if (args.name) body.name = String(args.name).trim();
    if (args.description !== undefined) body.properties = { ...(hit.properties || {}), description: String(args.description).trim() };
    if (args.bot) body.default_agent_id = await resolveBotId(bff, args.bot, agentId);
    const channelId = (hit.connectorId || hit.channel_id || hit.id);
    const data = await bff("PATCH", "/bot-plaza/channels/" + encodeURIComponent(channelId), body);
    const listed = await bff("GET", "/bot-plaza/channels");
    const after = (listed?.items || listed?.channels || []).find((c) => String(c.channel_id || c.id || "") === String(channelId)) || data?.channel || data || {};
    const props = after.properties || {};
    if (args.name && String(props.name || after.name || "").trim() !== String(args.name).trim()) {
      throw Object.assign(new Error("企业通道名称未保存成功"), { status: 502 });
    }
    if (args.description !== undefined && String(props.description || "").trim() !== String(args.description).trim()) {
      throw Object.assign(new Error("企业通道说明未保存成功"), { status: 502 });
    }
    return {
      ok: true,
      channel_id: channelId,
      name: props.name || after.name || "",
      description: props.description || "",
      default_agent_id: after.default_agent_id || after.defaultAgentId || "",
      updated: body,
      result: data,
    };
  },
  async set_enterprise_channel_disabled({ bff, args }) {
    const list = await bff("GET", "/bot-plaza/channels");
    const q = String(args.channel || "").trim();
    const hit = (list?.items || list?.channels || []).find((c) => String(c.channel_id || c.id || "") === q || String(c.name || c.displayName || c.channel_id || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到企业通道：" + q), { status: 404 });
    const disabled = Boolean(args.disabled);
    const data = await bff("PATCH", "/bot-plaza/channels/" + encodeURIComponent((hit.connectorId || hit.channel_id || hit.id)), { disabled, status: disabled ? "disabled" : "active" });
    return { ok: true, channel_id: (hit.connectorId || hit.channel_id || hit.id), disabled, result: data };
  },
  async delete_enterprise_channel({ bff, args }) {
    const list = await bff("GET", "/bot-plaza/channels");
    const q = String(args.channel || "").trim();
    const hit = (list?.items || list?.channels || []).find((c) => String(c.channel_id || c.id || "") === q || String(c.name || c.displayName || c.channel_id || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到企业通道：" + q), { status: 404 });
    const data = await bff("DELETE", "/bot-plaza/channels/" + encodeURIComponent((hit.connectorId || hit.channel_id || hit.id)));
    return { ok: true, deleted_channel_id: (hit.connectorId || hit.channel_id || hit.id), result: data };
  },
  async list_dingtalk_group_targets({ bff, args }) {
    const q = args.scope ? "?scope=" + encodeURIComponent(String(args.scope)) : "";
    const data = await bff("GET", "/api/dingtalk-group-targets" + q);
    const items = (data?.items || data?.targets || []).map((t) => ({
      id: t.id,
      name: t.name || "",
      scope: t.scope || "",
      status: t.status || (t.enabled === false ? "disabled" : "active"),
    }));
    return { ok: true, total: items.length, items };
  },
  async create_dingtalk_group_target({ bff, args }) {
    return {
      ok: false,
      needs_credential_card: true,
      hint: "创建钉钉群推送目标需要 Webhook URL 与加签 Secret，请调用 request_credential(target_type=\"dingtalk_group_target\", operation=\"create\", target=\"" + String(args.name || "").trim() + "\") 弹出安全凭证卡片。",
    };
  },
  async update_dingtalk_group_target({ bff, args }) {
    const all = await bff("GET", "/api/dingtalk-group-targets");
    const q = String(args.target || "").trim();
    const hit = (all?.items || all?.targets || []).find((t) => String(t.id) === q || String(t.name || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到钉钉推群目标：" + q), { status: 404 });
    const body = { ...hit };
    if (args.name) body.name = String(args.name).trim();
    const data = await bff("PUT", "/api/dingtalk-group-targets/" + encodeURIComponent((hit.connectorId || hit.channel_id || hit.id)), body);
    return { ok: true, target_id: (hit.connectorId || hit.channel_id || hit.id), result: data };
  },
  async set_dingtalk_group_target_status({ bff, args }) {
    const all = await bff("GET", "/api/dingtalk-group-targets");
    const q = String(args.target || "").trim();
    const hit = (all?.items || all?.targets || []).find((t) => String(t.id) === q || String(t.name || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到钉钉推群目标：" + q), { status: 404 });
    const enabled = Boolean(args.enabled);
    const data = await bff("PUT", "/api/dingtalk-group-targets/" + encodeURIComponent((hit.connectorId || hit.channel_id || hit.id)), { ...hit, enabled, status: enabled ? "active" : "disabled" });
    return { ok: true, target_id: (hit.connectorId || hit.channel_id || hit.id), enabled, result: data };
  },
  async delete_dingtalk_group_target({ bff, args }) {
    const all = await bff("GET", "/api/dingtalk-group-targets");
    const q = String(args.target || "").trim();
    const hit = (all?.items || all?.targets || []).find((t) => String(t.id) === q || String(t.name || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到钉钉推群目标：" + q), { status: 404 });
    const data = await bff("DELETE", "/api/dingtalk-group-targets/" + encodeURIComponent((hit.connectorId || hit.channel_id || hit.id)));
    return { ok: true, deleted_target_id: (hit.connectorId || hit.channel_id || hit.id), result: data };
  },
  async test_dingtalk_group_target({ bff, args }) {
    const all = await bff("GET", "/api/dingtalk-group-targets");
    const q = String(args.target || "").trim();
    const hit = (all?.items || all?.targets || []).find((t) => String(t.id) === q || String(t.name || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到钉钉推群目标：" + q), { status: 404 });
    const data = await bff("POST", "/api/dingtalk-group-targets/" + encodeURIComponent((hit.connectorId || hit.channel_id || hit.id)) + "/test", args.message ? { message: String(args.message) } : {});
    return { ok: true, target_id: (hit.connectorId || hit.channel_id || hit.id), result: data };
  },
  // === Category C (Part 2): DWS Avatar (15 tools) ===
  async get_dws_avatar_status({ bff }) {
    const data = await bff("GET", "/bot-plaza/dws-avatar/account");
    const acc = data?.account || data || {};
    return { ok: true, status: acc.status || "unbound", emergency_stopped: Boolean(acc.emergencyStopped || acc.emergency_stopped), default_mode: acc.defaultMode || acc.default_mode || "" };
  },
  async start_dws_avatar_login({ bff }) {
    const data = await bff("POST", "/bot-plaza/dws-avatar/login/start", {});
    return { ok: true, login_id: data?.loginId || data?.id || "", status: data?.status || "pending", message: data?.message || "已发起 DWS 授权，请按提示完成扫码确认" };
  },
  async get_dws_avatar_login_status({ bff }) {
    const data = await bff("GET", "/bot-plaza/dws-avatar/login/status");
    return { ok: true, status: data?.status || "idle", message: data?.message || "" };
  },
  async update_dws_avatar_settings({ bff, args, agentId }) {
    const body = {};
    if (args.default_mode) body.defaultMode = String(args.default_mode).trim();
    if (args.enabled !== undefined) body.enabled = Boolean(args.enabled);
    if (args.bot) body.defaultAgentId = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("PUT", "/bot-plaza/dws-avatar/account/settings", body);
    return { ok: true, updated: body, status: data?.status || "updated" };
  },
  async emergency_stop_dws_avatar({ bff }) {
    const data = await bff("POST", "/bot-plaza/dws-avatar/emergency-stop", {});
    return { ok: true, emergency_stopped: true, status: data?.status || "stopped" };
  },
  async resume_dws_avatar({ bff }) {
    const data = await bff("POST", "/bot-plaza/dws-avatar/resume", {});
    return { ok: true, emergency_stopped: false, status: data?.status || "active" };
  },
  async unbind_dws_avatar({ bff }) {
    await bff("DELETE", "/bot-plaza/dws-avatar/account");
    return { ok: true, unbound: true };
  },
  async list_dws_avatar_routes({ bff }) {
    const data = await bff("GET", "/bot-plaza/dws-avatar/routes");
    const items = (data?.items || data?.routes || []).map((r) => ({ id: r.id || r.routeId, name: r.name || "", mode: r.mode || "", enabled: r.enabled !== false }));
    return { ok: true, total: items.length, items };
  },
  async save_dws_avatar_route({ bff, args, agentId }) {
    const body = { name: String(args.name || "").trim(), mode: String(args.mode || "draft").trim(), chatType: String(args.chat_type || "all").trim() };
    if (args.bot) body.agentId = await resolveBotId(bff, args.bot, agentId);
    const rid = String(args.route_id || "").trim();
    const data = rid
      ? await bff("PUT", "/bot-plaza/dws-avatar/routes/" + encodeURIComponent(rid), body)
      : await bff("POST", "/bot-plaza/dws-avatar/routes", body);
    return { ok: true, route_id: data?.id || data?.routeId || rid, name: body.name, mode: body.mode };
  },
  async set_dws_avatar_route_enabled({ bff, args }) {
    const rid = String(args.route_id || "").trim();
    const enabled = Boolean(args.enabled);
    await bff("PATCH", "/bot-plaza/dws-avatar/routes/" + encodeURIComponent(rid), { enabled });
    return { ok: true, route_id: rid, enabled };
  },
  async delete_dws_avatar_route({ bff, args }) {
    const rid = String(args.route_id || "").trim();
    await bff("DELETE", "/bot-plaza/dws-avatar/routes/" + encodeURIComponent(rid));
    return { ok: true, deleted_route_id: rid };
  },
  async list_dws_avatar_drafts({ bff, args }) {
    const st = String(args.status || "pending").trim();
    const data = await bff("GET", "/bot-plaza/dws-avatar/drafts?status=" + encodeURIComponent(st));
    const items = (data?.items || data?.drafts || []).map((d) => ({ id: d.id || d.draftId, target: d.targetName || d.chatTitle || "", preview: String(d.content || "").slice(0, 80), status: d.status || st }));
    return { ok: true, total: items.length, items };
  },
  async send_dws_avatar_draft({ bff, args }) {
    const did = String(args.draft_id || "").trim();
    const body = args.content ? { content: String(args.content) } : {};
    await bff("POST", "/bot-plaza/dws-avatar/drafts/" + encodeURIComponent(did) + "/send", body);
    return { ok: true, draft_id: did, sent: true };
  },
  async dismiss_dws_avatar_draft({ bff, args }) {
    const did = String(args.draft_id || "").trim();
    await bff("POST", "/bot-plaza/dws-avatar/drafts/" + encodeURIComponent(did) + "/dismiss", {});
    return { ok: true, draft_id: did, dismissed: true };
  },
  async list_dws_avatar_audit_logs({ bff, args }) {
    const lim = Math.min(20, Math.max(1, Number(args.limit || 20)));
    const data = await bff("GET", "/bot-plaza/dws-avatar/audit-logs?limit=" + lim);
    const items = (data?.items || data?.logs || []).map((l) => ({ id: l.id, action: l.action || l.eventType || "", status: l.status || "", at: l.createdAt || l.created_at || "" }));
    return { ok: true, total: items.length, items };
  },
  // === Category F: Skills (1) ===
  async list_bot_skills({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const detail = await bff("GET", "/bot-plaza/bots/" + encodeURIComponent(targetId));
    const skills = detail?.skills || detail?.definition?.skills || detail?.skill_refs || [];
    const items = Array.isArray(skills) ? skills.map((s) => (typeof s === "string" ? { name: s } : { name: s.name || s.id || "", description: s.description || "" })) : [];
    return { ok: true, agent_id: targetId, total: items.length, items };
  },
  // === Category G: Members & Roles (2) ===
  async list_enterprise_members({ bff, args }) {
    const data = await bff("GET", "/bot-plaza/admin/enterprise-roles");
    const q = String(args.query || "").trim().toLowerCase();
    const items = (data?.items || [])
      .filter((u) => !q || String(u.username || "").toLowerCase().includes(q) || String(u.display_name || "").toLowerCase().includes(q))
      .map((u) => ({ user_id: u.user_id || u.id, username: u.username || "", display_name: u.display_name || "", roles: u.enterprise_roles || [] }));
    return { ok: true, total: items.length, items };
  },
  async set_member_roles({ bff, args }) {
    const list = await bff("GET", "/bot-plaza/admin/enterprise-roles");
    const q = String(args.user || "").trim();
    const hit = (list?.items || []).find((u) => String(u.user_id || u.id) === q || String(u.username || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到企业成员：" + q), { status: 404 });
    const roles = splitCsv(args.roles);
    const uid = hit.user_id || hit.id;
    const data = await bff("PUT", "/bot-plaza/admin/enterprise-roles/" + encodeURIComponent(uid), { enterprise_roles: roles });
    return { ok: true, user_id: uid, username: hit.username, enterprise_roles: data?.enterprise_roles || roles };
  },
  // === Category H: Quota & Audit (6) ===
  async get_quota_status({ bff, args, agentId }) {
    const q = args.bot ? "?agentId=" + encodeURIComponent(await resolveBotId(bff, args.bot, agentId)) : "";
    const data = await bff("GET", "/bot-plaza/quota/status" + q);
    return { ok: true, status: data?.status || data?.state || "ok", used_tokens: data?.usedTokens ?? data?.used_tokens ?? 0, limit_tokens: data?.limitTokens ?? data?.limit_tokens ?? 0, warning: data?.warning || "" };
  },
  async list_quota_rules({ bff }) {
    const data = await bff("GET", "/bot-plaza/quota/rules");
    const items = (data?.items || []).map((r) => ({ id: r.id, name: r.name || "", scope: r.scope || "", enabled: r.enabled !== false, daily_limit: r.dailyTokenLimit ?? r.daily_token_limit ?? 0 }));
    return { ok: true, total: items.length, items };
  },
  async save_quota_rule({ bff, args }) {
    const body = { name: String(args.name || "").trim(), scope: String(args.scope || "user").trim() };
    if (args.daily_token_limit !== undefined) body.dailyTokenLimit = Number(args.daily_token_limit);
    if (args.monthly_token_limit !== undefined) body.monthlyTokenLimit = Number(args.monthly_token_limit);
    const id = String(args.id || "").trim();
    const data = id
      ? await bff("PUT", "/bot-plaza/quota/rules/" + encodeURIComponent(id), body)
      : await bff("POST", "/bot-plaza/quota/rules", body);
    return { ok: true, rule_id: data?.id || id, name: body.name, scope: body.scope };
  },
  async set_quota_rule_enabled({ bff, args }) {
    const all = await bff("GET", "/bot-plaza/quota/rules");
    const q = String(args.rule || "").trim();
    const hit = (all?.items || []).find((r) => String(r.id) === q || String(r.name || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到配额规则：" + q), { status: 404 });
    const enabled = Boolean(args.enabled);
    await bff("PUT", "/bot-plaza/quota/rules/" + encodeURIComponent(hit.id), { ...hit, enabled });
    return { ok: true, rule_id: hit.id, name: hit.name, enabled };
  },
  async delete_quota_rule({ bff, args }) {
    const all = await bff("GET", "/bot-plaza/quota/rules");
    const q = String(args.rule || "").trim();
    const hit = (all?.items || []).find((r) => String(r.id) === q || String(r.name || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到配额规则：" + q), { status: 404 });
    await bff("DELETE", "/bot-plaza/quota/rules/" + encodeURIComponent(hit.id));
    return { ok: true, deleted_rule_id: hit.id, name: hit.name };
  },
  async list_audit_logs({ bff, args }) {
    const qs = new URLSearchParams();
    qs.set("limit", String(Math.min(20, Math.max(1, Number(args.limit || 20)))));
    if (args.action) qs.set("action", String(args.action).trim());
    const data = await bff("GET", "/bot-plaza/audit/logs?" + qs.toString());
    const items = (data?.items || data?.logs || []).map((l) => ({ id: l.id, action: l.action || "", actor: l.actorUsername || l.actor_username || "", resource: l.resourceType || l.resource_type || "", at: l.createdAt || l.created_at || "" }));
    return { ok: true, total: data?.total ?? items.length, items };
  },
  // === Category I: Desktop Releases (2) ===
  async list_desktop_releases({ bff }) {
    const data = await bff("GET", "/bot-plaza/desktop-releases");
    const items = (data?.items || data?.releases || []).map((r) => ({ version: r.version || "", platform: r.platform || "", current: Boolean(r.current || r.isCurrent), published_at: r.publishedAt || r.createdAt || "" }));
    return { ok: true, total: items.length, items };
  },
  async delete_desktop_release({ bff, args }) {
    const ver = String(args.version || "").trim();
    if (!ver) throw Object.assign(new Error("缺少 version"), { status: 400 });
    await bff("DELETE", "/bot-plaza/desktop-releases/" + encodeURIComponent(ver));
    return { ok: true, deleted_version: ver };
  },
  // === Category J: Plaza (9) + Shared KB (8) + User Memory (7) + Bot Memory & Evolution (9) + Usage (1) = 34 tools ===
  async list_plaza_listings({ bff, args }) {
    const qs = new URLSearchParams();
    if (args.query) qs.set("q", String(args.query).trim());
    if (args.category) qs.set("category", String(args.category).trim());
    const suffix = qs.toString() ? "?" + qs.toString() : "";
    const data = await bff("GET", "/bot-plaza/portal/listings" + suffix);
    const items = (data?.items || data?.listings || []).map((l) => ({ id: l.id || l.listing_id, name: l.name || l.title || "", category: l.category || "", summary: String(l.summary || "").slice(0, 80) }));
    return { ok: true, total: items.length, items };
  },
  async get_plaza_listing_package({ bff, args }) {
    const all = await bff("GET", "/bot-plaza/portal/listings");
    const q = String(args.listing || "").trim();
    const hit = (all?.items || all?.listings || []).find((l) => String(l.id || l.listing_id) === q || String(l.name || l.title || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到广场条目：" + q), { status: 404 });
    return { ok: true, id: hit.id || hit.listing_id, name: hit.name || hit.title, summary: hit.summary || "", category: hit.category || "", skills: hit.skills || [], connectors: hit.connectors || [] };
  },
  async install_plaza_bot({ bff, args }) {
    const all = await bff("GET", "/bot-plaza/portal/listings");
    const q = String(args.listing || "").trim();
    const hit = (all?.items || all?.listings || []).find((l) => String(l.id || l.listing_id) === q || String(l.name || l.title || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到广场条目：" + q), { status: 404 });
    const data = await bff("POST", "/bot-plaza/portal/import", { listing_id: hit.id || hit.listing_id, name: args.name ? String(args.name).trim() : undefined });
    return { ok: true, agent_id: data?.agent_id || data?.id || "", name: data?.name || args.name || hit.name };
  },
  async export_bot_package({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("POST", "/bot-plaza/portal/preview-export", { agent_id: targetId });
    return { ok: true, agent_id: targetId, package_name: data?.package?.meta?.name || data?.name || "", warnings: data?.warnings || [] };
  },
  async preview_bot_publish({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("POST", "/bot-plaza/portal/preview-export", { agent_id: targetId });
    return { ok: true, agent_id: targetId, ready: data?.ready !== false, warnings: data?.warnings || [] };
  },
  async submit_bot_to_plaza({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("POST", "/bot-plaza/portal/submissions", { agent_id: targetId, title: args.title ? String(args.title).trim() : undefined, summary: args.summary ? String(args.summary).trim() : undefined });
    return { ok: true, submission_id: data?.id || data?.submission?.id || "", agent_id: targetId, status: data?.status || "pending" };
  },
  async publish_bot_to_plaza_directly({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("POST", "/bot-plaza/portal/listings/direct", { agent_id: targetId, title: args.title ? String(args.title).trim() : undefined, summary: args.summary ? String(args.summary).trim() : undefined });
    return { ok: true, listing_id: data?.id || data?.listing?.id || "", agent_id: targetId };
  },
  async list_plaza_submissions({ bff, args }) {
    const st = String(args.status || "").trim();
    const data = await bff("GET", "/bot-plaza/portal/submissions" + (st ? "?status=" + encodeURIComponent(st) : ""));
    const items = (data?.items || data?.submissions || []).map((s) => ({ id: s.id, title: s.title || s.name || "", status: s.status || "", submitter: s.submitter || "" }));
    return { ok: true, total: items.length, items };
  },
  async review_plaza_submission({ bff, args }) {
    const sid = String(args.submission_id || "").trim();
    const decision = String(args.decision || "").trim();
    await bff("POST", "/bot-plaza/portal/submissions/" + encodeURIComponent(sid) + "/review", { decision, comment: String(args.comment || "").trim() });
    return { ok: true, submission_id: sid, decision };
  },
  async list_shared_kbs({ bff, args }) {
    const q = String(args.query || "").trim();
    const data = await bff("GET", "/bot-plaza/shared-kb" + (q ? "?q=" + encodeURIComponent(q) : ""));
    const items = (data?.items || []).map((k) => ({ id: k.id, name: k.name || "", scope: k.scopeType || k.scope || "", doc_count: k.documentCount ?? k.doc_count ?? 0 }));
    return { ok: true, total: items.length, items };
  },
  async preview_shared_kb_document({ bff, args }) {
    const all = await bff("GET", "/bot-plaza/shared-kb");
    const q = String(args.kb || "").trim();
    const hit = (all?.items || []).find((k) => String(k.id) === q || String(k.name || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到共享资料库：" + q), { status: 404 });
    const data = await bff("GET", "/bot-plaza/shared-kb/" + encodeURIComponent(hit.id) + "/documents/" + encodeURIComponent(String(args.doc_id || "")) + "/preview");
    return { ok: true, kb_id: hit.id, doc_id: args.doc_id, file_name: data?.fileName || "", excerpt: String(data?.content || data?.preview || "").slice(0, 200) };
  },
  async save_shared_kb({ bff, args }) {
    const body = { name: String(args.name || "").trim(), description: String(args.description || "").trim(), scopeType: String(args.scope || "personal").trim() };
    const id = String(args.id || "").trim();
    const data = id
      ? await bff("PUT", "/bot-plaza/shared-kb/" + encodeURIComponent(id), body)
      : await bff("POST", "/bot-plaza/shared-kb", body);
    return { ok: true, kb_id: data?.id || id, name: body.name, scope: body.scopeType };
  },
  async delete_shared_kb({ bff, args }) {
    const all = await bff("GET", "/bot-plaza/shared-kb");
    const q = String(args.kb || "").trim();
    const hit = (all?.items || []).find((k) => String(k.id) === q || String(k.name || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到共享资料库：" + q), { status: 404 });
    await bff("DELETE", "/bot-plaza/shared-kb/" + encodeURIComponent(hit.id));
    return { ok: true, deleted_kb_id: hit.id, name: hit.name };
  },
  async delete_shared_kb_document({ bff, args }) {
    const all = await bff("GET", "/bot-plaza/shared-kb");
    const q = String(args.kb || "").trim();
    const hit = (all?.items || []).find((k) => String(k.id) === q || String(k.name || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到共享资料库：" + q), { status: 404 });
    await bff("DELETE", "/bot-plaza/shared-kb/" + encodeURIComponent(hit.id) + "/documents/" + encodeURIComponent(String(args.doc_id || "")));
    return { ok: true, kb_id: hit.id, deleted_doc_id: args.doc_id };
  },
  async list_bot_shared_kbs({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("GET", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/shared-kb");
    const items = (data?.items || []).map((k) => ({ id: k.id || k.kbId, name: k.name || "" }));
    return { ok: true, agent_id: targetId, total: items.length, items };
  },
  async bind_bot_shared_kb({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const all = await bff("GET", "/bot-plaza/shared-kb");
    const q = String(args.kb || "").trim();
    const hit = (all?.items || []).find((k) => String(k.id) === q || String(k.name || "").trim() === q);
    if (!hit) throw Object.assign(new Error("未找到共享资料库：" + q), { status: 404 });
    await bff("POST", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/shared-kb", { kbId: hit.id });
    return { ok: true, agent_id: targetId, kb_id: hit.id, kb_name: hit.name };
  },
  async unbind_bot_shared_kb({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const all = await bff("GET", "/bot-plaza/shared-kb");
    const q = String(args.kb || "").trim();
    const hit = (all?.items || []).find((k) => String(k.id) === q || String(k.name || "").trim() === q);
    const kbId = hit ? hit.id : q;
    await bff("DELETE", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/shared-kb/" + encodeURIComponent(kbId));
    return { ok: true, agent_id: targetId, unbound_kb_id: kbId };
  },
  async list_user_memory({ bff, args }) {
    const qs = new URLSearchParams();
    if (args.category) qs.set("category", String(args.category).trim());
    if (args.query) qs.set("q", String(args.query).trim());
    const suffix = qs.toString() ? "?" + qs.toString() : "";
    const data = await bff("GET", "/bot-plaza/user-memory/facts" + suffix);
    const items = (data?.items || data?.facts || []).map((f) => ({ id: f.id || f.fact_id, category: f.category || "", content: String(f.fact || f.content || "").slice(0, 120) }));
    return { ok: true, total: items.length, items };
  },
  async update_user_memory_settings({ bff, args }) {
    const patch = {};
    if (args.enabled !== undefined) patch.enabled = Boolean(args.enabled);
    if (args.summary !== undefined) patch.summary = String(args.summary).trim();
    await bff("PUT", "/bot-plaza/user-memory/profile", patch);
    return { ok: true, updated: patch };
  },
  async add_user_memory_fact({ bff, args }) {
    const content = String(args.content || "").trim();
    if (!content) throw Object.assign(new Error("记忆内容不能为空"), { status: 400 });
    const data = await bff("POST", "/bot-plaza/user-memory/facts", { category: String(args.category || "preference").trim(), fact: content, content });
    return { ok: true, fact_id: data?.id || data?.fact?.id || "", category: args.category || "preference", content };
  },
  async update_user_memory_fact({ bff, args }) {
    const fid = String(args.fact_id || "").trim();
    const body = { fact: String(args.content || "").trim(), content: String(args.content || "").trim() };
    if (args.category) body.category = String(args.category).trim();
    await bff("PATCH", "/bot-plaza/user-memory/facts/" + encodeURIComponent(fid), body);
    return { ok: true, fact_id: fid, content: body.content };
  },
  async delete_user_memory_fact({ bff, args }) {
    const fid = String(args.fact_id || "").trim();
    await bff("DELETE", "/bot-plaza/user-memory/facts/" + encodeURIComponent(fid));
    return { ok: true, deleted_fact_id: fid };
  },
  async undo_user_memory_fact({ bff, args }) {
    const fid = String(args.fact_id || "").trim();
    await bff("POST", "/bot-plaza/user-memory/facts/" + encodeURIComponent(fid) + "/undo", {});
    return { ok: true, fact_id: fid, undone: true };
  },
  async review_user_memory_suggestion({ bff, args }) {
    const sid = String(args.suggestion_id || "").trim();
    const dec = String(args.decision || "").trim() === "accept" ? "accept" : "dismiss";
    await bff("POST", "/bot-plaza/user-memory/suggestions/" + encodeURIComponent(sid) + "/" + dec, {});
    return { ok: true, suggestion_id: sid, decision: dec };
  },
  async set_bot_memory_enabled({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const enabled = Boolean(args.enabled);
    await bff("PUT", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/memory/toggle", { enabled });
    return { ok: true, agent_id: targetId, enabled };
  },
  async get_bot_memory({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("GET", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/memory");
    const items = (data?.items || []).map((i) => ({ path: i.path || "", updated_at: i.updatedAt || i.updated_at || "" }));
    return { ok: true, agent_id: targetId, enabled: data?.enabled !== false, total: items.length, items };
  },
  async save_bot_memory_item({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    await bff("PUT", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/memory/items", { path: String(args.path || "").trim(), content: String(args.content || "") });
    return { ok: true, agent_id: targetId, path: String(args.path || "").trim() };
  },
  async delete_bot_memory_item({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const p = String(args.path || "").trim();
    await bff("DELETE", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/memory/items?path=" + encodeURIComponent(p));
    return { ok: true, agent_id: targetId, deleted_path: p };
  },
  async list_bot_memory_versions({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const p = String(args.path || "").trim();
    const data = await bff("GET", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/memory/versions?path=" + encodeURIComponent(p));
    const items = (data?.versions || data?.items || []).map((v) => ({ version: v.version, at: v.createdAt || v.created_at || "" }));
    return { ok: true, agent_id: targetId, path: p, total: items.length, items };
  },
  async rollback_bot_memory_item({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    await bff("POST", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/memory/rollback", { path: String(args.path || "").trim(), version: Number(args.version) });
    return { ok: true, agent_id: targetId, path: args.path, version: Number(args.version) };
  },
  async create_bot_evolution_proposal({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const data = await bff("POST", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/evolution/proposals", {
      title: String(args.title || "").trim(),
      proposed_system_prompt: String(args.proposed_system_prompt || "").trim(),
      reason: String(args.reason || "").trim(),
    });
    return { ok: true, agent_id: targetId, proposal_id: data?.id || data?.proposal?.id || "", title: args.title };
  },
  async review_bot_evolution_proposal({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    const pid = String(args.proposal_id || "").trim();
    await bff("POST", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/evolution/proposals/" + encodeURIComponent(pid) + "/review", {
      decision: String(args.decision || "").trim(),
      comment: String(args.comment || "").trim(),
    });
    return { ok: true, agent_id: targetId, proposal_id: pid, decision: args.decision };
  },
  async rollback_bot_evolution_version({ bff, args, agentId }) {
    const targetId = await resolveBotId(bff, args.bot, agentId);
    await bff("POST", "/bot-plaza/bots/" + encodeURIComponent(targetId) + "/evolution/rollback", {
      target_version: Number(args.target_version),
      reason: String(args.reason || "").trim(),
    });
    return { ok: true, agent_id: targetId, target_version: Number(args.target_version) };
  },
  async get_token_usage({ bff, args }) {
    const qs = new URLSearchParams();
    qs.set("range", String(args.range || "7d").trim());
    if (args.scope) qs.set("scope", String(args.scope).trim());
    const data = await bff("GET", "/bot-plaza/token-usage?" + qs.toString());
    return {
      ok: true,
      range: args.range || "7d",
      scope: data?.scope || args.scope || "mine",
      total_tokens: data?.totalTokens ?? data?.total_tokens ?? data?.summary?.total_tokens ?? 0,
      input_tokens: data?.inputTokens ?? data?.input_tokens ?? data?.summary?.input_tokens ?? 0,
      output_tokens: data?.outputTokens ?? data?.output_tokens ?? data?.summary?.output_tokens ?? 0,
    };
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
  resolveBotOwnerId,
  getUserToken,
  getUser,
  getAdminToken,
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
    const message =
      toolName === "save_bot_persona"
        ? PERSONA_DENY_MESSAGE
        : err?.message || "无法确认会话归属用户";
    json(res, err?.status || 403, { ok: false, error: message });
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
  const isPrimary = Boolean(primaryBotId && agentId && primaryBotId === agentId);
  let ownerId = botOwnerIdFromStore(store, agentId);
  if (!ownerId && typeof resolveBotOwnerId === "function") {
    try {
      ownerId = String((await resolveBotOwnerId(agentId)) || "").trim();
    } catch {
      ownerId = "";
    }
  }
  if (toolName === "save_bot_persona") {
    const user = typeof getUser === "function" ? await getUser(userId) : { id: userId };
    if (!canEditBotPersona({ user: user || { id: userId }, ownerId })) {
      json(res, 403, { ok: false, error: PERSONA_DENY_MESSAGE });
      return true;
    }
  } else {
    const train = ownerCanTrainSessionBot({
      userId,
      agentId,
      ownerId,
      toolName,
      isPrimary,
    });
    if (!train.ok) {
      json(res, 403, { ok: false, error: train.error || "管理工具仅对本人的主 Bot 开放" });
      return true;
    }
    if (train.forceBotId) {
      args.bot = train.forceBotId;
    }
  }

  const userToken = typeof getUserToken === "function" ? getUserToken(userId) : "";
  if (!userToken) {
    json(res, 401, { ok: false, error: "当前用户会话凭证已过期，请刷新页面重新登录" });
    return true;
  }

  const bff = createBffCaller(adapterBaseUrl || resolveAdapterBase(req), userToken);
  try {
    const result = await handler({ bff, args, userId, agentId, sessionId, getUserToken, getAdminToken });
    json(res, 200, compactToolResult(toolName, result));
  } catch (err) {
    json(res, err?.status || 500, { ok: false, error: err?.message || "执行失败" });
  }
  return true;
}
