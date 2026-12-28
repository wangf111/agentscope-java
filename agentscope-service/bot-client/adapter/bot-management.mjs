// 对话式创建 Bot（create_bot）：数据面经内部令牌调用的 adapter 内部接口。
import { createHash, timingSafeEqual } from "node:crypto";

export const CREATE_BOT_PATH = "/internal/bot-management/create-bot";
export const MAX_NAME_CHARS = 64;
export const MAX_DESCRIPTION_CHARS = 500;
export const MAX_SYSTEM_PROMPT_CHARS = 8000;

function digest(value) {
  return createHash("sha256").update(String(value ?? ""), "utf8").digest();
}

/** 常量时间比较；服务端未配置内部令牌时一律拒绝。 */
export function internalTokenMatches(provided, expected) {
  const want = String(expected || "");
  if (!want) return false;
  return timingSafeEqual(digest(provided), digest(want));
}

function httpError(status, message, code) {
  const err = new Error(message);
  err.status = status;
  if (code) err.code = code;
  return err;
}

export function validateCreateBotInput(body) {
  const name = String(body?.name ?? "").trim();
  if (!name) throw httpError(400, "Bot 名称不能为空", "invalid_name");
  if ([...name].length > MAX_NAME_CHARS) {
    throw httpError(400, `Bot 名称过长，最多 ${MAX_NAME_CHARS} 个字符`, "invalid_name");
  }
  const description = String(body?.description ?? "").trim();
  if ([...description].length > MAX_DESCRIPTION_CHARS) {
    throw httpError(400, `Bot 简介过长，最多 ${MAX_DESCRIPTION_CHARS} 个字符`, "invalid_description");
  }
  const systemPrompt = String(body?.systemPrompt ?? body?.system_prompt ?? "").trim();
  if ([...systemPrompt].length > MAX_SYSTEM_PROMPT_CHARS) {
    throw httpError(400, `system_prompt 过长，最多 ${MAX_SYSTEM_PROMPT_CHARS} 个字符`, "invalid_system_prompt");
  }
  const sessionId = String(body?.sessionId ?? body?.session_id ?? "").trim();
  if (!sessionId) throw httpError(400, "缺少 sessionId", "missing_session");
  return { sessionId, name, description, systemPrompt };
}

function keyIsDelegationScope(key) {
  const parts = String(key || "").split(":");
  return parts.length >= 3 && parts.slice(2).join(":").startsWith("deleg:");
}

/**
 * deps:
 *  - store, plazaDb
 *  - lookupControlSession(sessionId): Promise<{ resolvedUserId, nested, coordinatorBotId } | null>
 *  - createAgent(token, body), getUserToken(userId), getAdminToken()
 */
export function createBotManagementService(deps) {
  const { store, plazaDb = null, lookupControlSession, createAgent, getUserToken, getAdminToken } = deps;

  async function resolveOwner(sessionId) {
    const entries = Object.entries(store.state.sessions || {});
    const hit = entries.find(
      ([, item]) => item && (item.sessionId === sessionId || item.runtimeSessionId === sessionId),
    );
    // 控制面是 delegation 子会话判定与真人归属的权威来源（available-bots 返回 nested / resolvedUserId）。
    let control = null;
    try {
      control = await lookupControlSession(sessionId);
    } catch {
      control = null;
    }
    if (control?.nested) {
      throw httpError(403, "禁止在派活子会话中创建 Bot", "nested_delegation_forbidden");
    }
    if (hit) {
      const [key, mapped] = hit;
      if (keyIsDelegationScope(key) || String(mapped.scope || "").startsWith("deleg:")) {
        throw httpError(403, "禁止在派活子会话中创建 Bot", "nested_delegation_forbidden");
      }
      const owner = String(mapped.userId || String(key).split(":")[0] || "").trim();
      if (owner && control?.resolvedUserId && String(control.resolvedUserId) !== owner) {
        throw httpError(403, "会话归属不一致，拒绝创建 Bot", "owner_mismatch");
      }
      if (owner) return { userId: owner, agentId: String(mapped.agentId || "") };
    }
    const resolved = String(control?.resolvedUserId || "").trim();
    if (!resolved || resolved.startsWith("namespace:")) {
      throw httpError(403, "无法确定会话所属用户，拒绝创建 Bot", "owner_unresolved");
    }
    return { userId: resolved, agentId: String(control?.coordinatorBotId || "") };
  }

  async function markPrivate(agentId, userId, description) {
    store.upsertProfile(agentId, userId, {
      summary: description || "",
      visibility: "private",
    }, { system: true });
    store.state.profiles[agentId].owner_id = String(userId);
    store.state.profiles[agentId].visibility = "private";
    delete store.state.profiles[agentId].is_personal_primary;
    store.save();
    if (plazaDb && typeof plazaDb.putKV === "function") {
      try {
        await plazaDb.putKV("private_bot_meta", String(agentId), {
          visibility: "private",
          owner_id: String(userId),
        });
      } catch {
        // KV 写失败不阻断：labels 与 store profile 仍是权威来源。
      }
    }
  }

  async function createForSession(body) {
    const input = validateCreateBotInput(body);
    const owner = await resolveOwner(input.sessionId);
    const labels = {
      "plaza.visibility": "private",
      "plaza.owner_id": String(owner.userId),
    };
    const payload = {
      name: input.name,
      description: input.description,
      system: input.systemPrompt || `你是${input.name}。`,
      labels,
    };
    let created;
    const userToken = typeof getUserToken === "function" ? getUserToken(owner.userId) : "";
    if (userToken) {
      try {
        created = await createAgent(userToken, payload);
      } catch (error) {
        const status = Number(error?.status || 0);
        if (status !== 401 && status !== 403) throw error;
      }
    }
    if (!created) {
      // 与 primary-bot.mjs 一致的管理员代建兜底；归属仍由 labels 严格锁定为真人 userId。
      const adminToken = await getAdminToken();
      created = await createAgent(adminToken, payload);
    }
    const agentId = created?.id || created?.agent?.id;
    if (!agentId) throw httpError(502, "创建 Bot 失败：控制面未返回 agent id", "create_failed");
    await markPrivate(agentId, owner.userId, input.description);
    return {
      ok: true,
      bot: {
        id: String(agentId),
        name: created?.displayName || created?.name || input.name,
        description: input.description,
      },
    };
  }

  return { createForSession, resolveOwner };
}

export async function handleBotManagementRequest(req, res, { service, expectedToken, readJson, json }) {
  if (!internalTokenMatches(req.headers["x-builder-internal-token"], expectedToken)) {
    json(res, 401, { ok: false, error: "内部令牌无效", code: "invalid_internal_token" });
    return;
  }
  let body;
  try {
    body = await readJson(req);
  } catch {
    json(res, 400, { ok: false, error: "请求体不是合法 JSON", code: "invalid_json" });
    return;
  }
  try {
    const result = await service.createForSession(body);
    json(res, 200, result);
  } catch (error) {
    const status = Number(error?.status || 500);
    json(res, status >= 400 && status < 600 ? status : 500, {
      ok: false,
      error: error?.message || "创建 Bot 失败",
      ...(error?.code ? { code: error.code } : {}),
    });
  }
}
