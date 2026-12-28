// 个人专属主 Bot：每人首次登录自动创建仅本人可见的独立主 Bot。
// 纯依赖注入模块，便于单测；server.mjs 负责注入控制面 / store / plazaDb 依赖。

export const PERSONAL_PRIMARY_NAME = "我的工作助手";
export const PERSONAL_PRIMARY_DESCRIPTION = "个人专属主 Bot，仅本人可见，支持自由改名与配置";
export const PERSONAL_PRIMARY_SYSTEM = "你是用户的个人专属工作助手，负责理解目标、协调其他助手，并先给出清晰结论。";

// plazaDb KV 命名空间（listKV 返回 { items: { [key]: value } }）
export const KV_NS_USER_PRIMARY = "user_primary_bot"; // key = userId, value = { primary_bot_id, owner_id }
export const KV_NS_PRIVATE_META = "private_bot_meta"; // key = agentId, value = { visibility, owner_id, is_personal_primary }

export function parseLabels(labels) {
  if (!labels) return {};
  if (typeof labels === "string") {
    try {
      const parsed = JSON.parse(labels);
      return parsed && typeof parsed === "object" ? parsed : {};
    } catch {
      return {};
    }
  }
  return typeof labels === "object" ? labels : {};
}

function truthyFlag(value) {
  return value === true || value === "true" || value === 1 || value === "1";
}

function statusOf(error) {
  return Number(error?.status || 0);
}

/**
 * deps:
 *  - store: PlazaStore
 *  - plazaDb: PlazaDbClient | null
 *  - listAgents(token), listChatAgents(token), createAgent(token, body), getAgent(token, id)
 *  - getAdminToken(): Promise<string>
 */
export function createPrimaryBotService(deps) {
  const { store, plazaDb = null, listAgents, listChatAgents, createAgent, getAgent, getAdminToken } = deps;
  const locks = new Map();

  async function readKV(ns) {
    if (!plazaDb || typeof plazaDb.listKV !== "function") return {};
    try {
      const data = await plazaDb.listKV(ns);
      const items = data?.items;
      if (!items || typeof items !== "object") return {};
      const out = {};
      for (const [key, raw] of Object.entries(items)) {
        if (typeof raw === "string") {
          try {
            out[key] = JSON.parse(raw);
          } catch {
            out[key] = raw;
          }
        } else {
          out[key] = raw;
        }
      }
      return out;
    } catch {
      return {};
    }
  }

  async function writeKV(ns, key, value) {
    if (!plazaDb || typeof plazaDb.putKV !== "function") return;
    try {
      await plazaDb.putKV(ns, String(key), value);
    } catch {
      // KV 写失败不阻断：控制面 labels 与 store profile 仍可作为权威来源。
    }
  }

  /**
   * 权威目录：合并 user token 的 listAgents 与管理员 token 的 listAgents（labels 更完整）。
   * 返回 Map<id, agent>（含 labels / ownerRef / ownerType / status）。
   */
  async function loadCatalog(user) {
    const catalog = new Map();
    let userOk = false;
    let userItems = [];
    try {
      userItems = (await listAgents(user.token)) || [];
      userOk = true;
    } catch {
      userOk = false;
    }
    for (const item of userItems) {
      if (item?.id) catalog.set(item.id, { ...item });
    }
    // 普通用户的 listAgents 可能受 RBAC 限制失败、返回不全或 labels 被抹掉，统一补充管理员权威目录。
    try {
      const adminToken = await getAdminToken();
      if (adminToken && adminToken !== user.token) {
        const adminItems = (await listAgents(adminToken)) || [];
        for (const item of adminItems) {
          if (!item?.id) continue;
          const prev = catalog.get(item.id);
          const merged = { ...(prev || {}), ...item };
          const prevLabels = parseLabels(prev?.labels);
          const adminLabels = parseLabels(item.labels);
          merged.labels = Object.keys(adminLabels).length ? adminLabels : prevLabels;
          catalog.set(item.id, merged);
        }
      } else if (adminToken === user.token) {
        // admin 本人：user token 即权威
      }
    } catch {
      // 管理员目录不可用时退回 user 目录 + KV + store
    }
    return { catalog, userOk, userItems };
  }

  /** 汇总所有权威来源的私有归属：Map<agentId, { private: boolean, owner_id: string, personal: boolean }> */
  async function loadPrivateIndex(catalog) {
    const index = new Map();
    const mark = (agentId, ownerId, personal) => {
      const prev = index.get(agentId) || { private: false, owner_id: "", personal: false };
      index.set(agentId, {
        private: true,
        owner_id: prev.owner_id || (ownerId == null ? "" : String(ownerId)),
        personal: prev.personal || Boolean(personal),
      });
    };
    for (const [agentId, item] of catalog.entries()) {
      const labels = parseLabels(item.labels);
      const personal = truthyFlag(labels["plaza.personal_primary"]);
      if (labels["plaza.visibility"] === "private" || personal) {
        mark(agentId, labels["plaza.owner_id"], personal);
      }
    }
    const authoritative = new Set();
    for (const [agentId, item] of catalog.entries()) {
      const labels = parseLabels(item.labels);
      if (labels["plaza.visibility"] === "private" || truthyFlag(labels["plaza.personal_primary"])) authoritative.add(agentId);
    }
    const kvMeta = await readKV(KV_NS_PRIVATE_META);
    for (const [agentId, meta] of Object.entries(kvMeta)) {
      if (!meta || typeof meta !== "object") continue;
      if (meta.visibility === "private" || truthyFlag(meta.is_personal_primary)) {
        mark(agentId, meta.owner_id, truthyFlag(meta.is_personal_primary));
        authoritative.add(agentId);
      }
    }
    // user_primary_bot KV：登记的主 Bot 一定是该用户的个人主 Bot（权威）。
    const primaryOwners = new Map();
    const kvPrimary = await readKV(KV_NS_USER_PRIMARY);
    for (const [userId, value] of Object.entries(kvPrimary)) {
      const id = typeof value === "string" ? value : value?.primary_bot_id;
      if (id) primaryOwners.set(String(id), String(value?.owner_id || userId));
    }
    for (const [agentId, ownerId] of primaryOwners.entries()) mark(agentId, ownerId, true);
    // 本地 profile 只作为兜底：已被 control labels / KV 权威记录的 Bot，不再采纳 profile 中的私有与主 Bot 标记，
    // 避免普通 profile 写入污染权威判定。
    for (const [agentId, profile] of Object.entries(store.state.profiles || {})) {
      if (!profile || authoritative.has(agentId)) continue;
      if (profile.visibility === "private" || truthyFlag(profile.is_personal_primary)) {
        mark(agentId, profile.owner_id, truthyFlag(profile.is_personal_primary));
      }
    }
    return index;
  }

  function isArchived(item) {
    return !item || item.status === "archived" || Boolean(item.archivedAt);
  }

  function ownedPersonal(index, agentId, userId) {
    const meta = index.get(agentId);
    return Boolean(meta && meta.personal && meta.owner_id && meta.owner_id === String(userId));
  }

  async function readPersistedPrimary(userId) {
    if (plazaDb) {
      const kv = await readKV(KV_NS_USER_PRIMARY);
      const value = kv[String(userId)];
      const id = typeof value === "string" ? value : value?.primary_bot_id;
      if (id) return String(id);
    }
    return String(store.state.users?.[userId]?.primary_bot_id || "");
  }

  async function bindPrimary(user, agentId) {
    store.setPrimary(user.id, agentId);
    const profile = store.state.profiles?.[agentId];
    if (!profile || profile.visibility !== "private" || !truthyFlag(profile.is_personal_primary)) {
      store.upsertProfile(agentId, user.id, {
        visibility: "private",
        is_personal_primary: true,
        summary: profile?.summary || PERSONAL_PRIMARY_DESCRIPTION,
      }, { system: true });
      store.state.profiles[agentId].owner_id = String(user.id);
      store.save();
    }
    if (plazaDb) {
      await writeKV(KV_NS_USER_PRIMARY, user.id, { primary_bot_id: agentId, owner_id: String(user.id) });
      await writeKV(KV_NS_PRIVATE_META, agentId, {
        visibility: "private",
        owner_id: String(user.id),
        is_personal_primary: true,
      });
    }
    return store.user(user.id);
  }

  async function inheritModel(user, catalog, index) {
    const candidates = [...catalog.values()].filter((item) => !isArchived(item) && !index.get(item.id)?.private);
    candidates.sort((a, b) => {
      const an = a.displayName || a.name || "";
      const bn = b.displayName || b.name || "";
      return (bn === "资料助手") - (an === "资料助手");
    });
    for (const item of candidates.slice(0, 3)) {
      for (const token of [user.token]) {
        try {
          const detail = await getAgent(token, item.id);
          if (detail?.definition?.model) return detail.definition.model;
          break;
        } catch {
          // 普通用户可能无权读定义，尝试管理员 token
        }
      }
      try {
        const adminToken = await getAdminToken();
        const detail = await getAgent(adminToken, item.id);
        if (detail?.definition?.model) return detail.definition.model;
      } catch {
        // ignore
      }
    }
    return undefined;
  }

  async function createPersonalPrimary(user, catalog, index) {
    const model = await inheritModel(user, catalog, index);
    const body = {
      name: PERSONAL_PRIMARY_NAME,
      description: PERSONAL_PRIMARY_DESCRIPTION,
      system: PERSONAL_PRIMARY_SYSTEM,
      model,
      labels: {
        "plaza.visibility": "private",
        "plaza.owner_id": String(user.id),
        "plaza.personal_primary": "true",
      },
    };
    let created;
    try {
      created = await createAgent(user.token, body);
    } catch (error) {
      const status = statusOf(error);
      if (status !== 401 && status !== 403) throw error;
      // user 已由 currentUser 完成身份校验；仅此处代建，owner 严格锁定为 user.id。
      const adminToken = await getAdminToken();
      created = await createAgent(adminToken, body);
    }
    const agentId = created?.id || created?.agent?.id;
    if (!agentId) {
      const err = new Error("创建个人专属主 Bot 失败：控制面未返回 agent id");
      err.status = 502;
      throw err;
    }
    store.upsertProfile(agentId, user.id, {
      summary: PERSONAL_PRIMARY_DESCRIPTION,
      visibility: "private",
      is_personal_primary: true,
    }, { system: true });
    return agentId;
  }

  async function ensurePrimaryLocked(user) {
    const { catalog } = await loadCatalog(user);
    const index = await loadPrivateIndex(catalog);
    const persisted = await readPersistedPrimary(user.id);

    // 1. 已持久化且确为本人个人专属主 Bot（未归档）
    if (persisted && catalog.has(persisted) && !isArchived(catalog.get(persisted)) && ownedPersonal(index, persisted, user.id)) {
      if (store.state.users?.[user.id]?.primary_bot_id !== persisted) return bindPrimary(user, persisted);
      return store.user(user.id);
    }
    // 目录完全不可用时，若持久化 ID 在本地元数据中确认为本人个人主 Bot，则复用，避免重复创建。
    if (persisted && catalog.size === 0 && ownedPersonal(index, persisted, user.id)) {
      if (store.state.users?.[user.id]?.primary_bot_id !== persisted) return bindPrimary(user, persisted);
      return store.user(user.id);
    }

    // 2. 扫描已存在的本人个人专属主 Bot
    const existing = [...index.entries()]
      .filter(([agentId, meta]) => meta.personal && meta.owner_id === String(user.id))
      .map(([agentId]) => agentId)
      .filter((agentId) => (catalog.size === 0 ? true : catalog.has(agentId) && !isArchived(catalog.get(agentId))))
      .sort();
    if (existing.length) return bindPrimary(user, existing[0]);

    // 3. 创建（老账号原 primary 指向公共 Bot 时也走这里补建；不删除任何历史数据）
    const agentId = await createPersonalPrimary(user, catalog, index);
    return bindPrimary(user, agentId);
  }

  /** per-user 进程内并发幂等锁 */
  function ensurePrimary(user) {
    const key = String(user.id);
    if (locks.has(key)) return locks.get(key);
    const task = ensurePrimaryLocked(user).finally(() => {
      if (locks.get(key) === task) locks.delete(key);
    });
    locks.set(key, task);
    return task;
  }

  async function visibleAgents(user) {
    const chatAgents = (await listChatAgents(user.token)) || [];
    const { catalog, userItems } = await loadCatalog(user);
    const userItemsVisible = userItems;
    const index = await loadPrivateIndex(catalog);
    const map = new Map();
    // 可见集合仍以「当前用户 listAgents ∪ chat-agents」为准；管理员权威目录只用于判定私有归属，
    // 仅把「本人的私有 Bot」补入（代建的 Bot 在控制面归属管理员，本人列表里可能没有）。
    const uid = String(user.id);
    for (const item of userItemsVisible) {
      if (isArchived(item)) continue;
      map.set(item.id, {
        id: item.id,
        name: item.displayName || item.agentKey || item.id,
        description: item.description || "",
      });
    }
    for (const item of chatAgents) {
      if (!item?.id) continue;
      if (!map.has(item.id)) {
        map.set(item.id, { id: item.id, name: item.name, description: item.description || "" });
      } else if (item.name) {
        map.get(item.id).name = item.name;
      }
    }
    for (const item of catalog.values()) {
      if (isArchived(item) || map.has(item.id)) continue;
      const meta = index.get(item.id);
      if (meta?.private && meta.owner_id === uid) {
        map.set(item.id, { id: item.id, name: item.displayName || item.agentKey || item.id, description: item.description || "" });
      }
    }
    for (const [agentId, meta] of index.entries()) {
      if (!meta.private || meta.owner_id !== uid || map.has(agentId)) continue;
      const item = catalog.get(agentId);
      if (item && isArchived(item)) continue;
      if (!item && catalog.size > 0) continue; // 权威目录可用但已不存在（已归档/删除）
      map.set(agentId, {
        id: agentId,
        name: item?.displayName || store.state.profiles?.[agentId]?.name || PERSONAL_PRIMARY_NAME,
        description: item?.description || PERSONAL_PRIMARY_DESCRIPTION,
      });
    }
    const result = [];
    for (const item of map.values()) {
      const meta = index.get(item.id);
      if (meta?.private && meta.owner_id !== uid) continue;
      if (meta?.private && !meta.owner_id) continue; // 归属不明的私有 Bot 一律不展示
      result.push(item);
    }
    return result;
  }

  /** 是否为当前用户本人的私有（个人专属）主 Bot */
  async function isOwnPersonalPrimary(user, agentId) {
    if (!agentId) return false;
    const { catalog } = await loadCatalog(user);
    const index = await loadPrivateIndex(catalog);
    return ownedPersonal(index, agentId, user.id);
  }

  /** 目标 Bot 是否为私有 Bot（任意归属） */
  async function isPrivateBot(user, agentId) {
    const { catalog } = await loadCatalog(user);
    const index = await loadPrivateIndex(catalog);
    return Boolean(index.get(agentId)?.private);
  }

  /** 目标 Bot 的私有归属元数据：{ private, owner_id, personal } 或 null（非私有） */
  async function privateMeta(user, agentId) {
    if (!agentId) return null;
    const { catalog } = await loadCatalog(user);
    const index = await loadPrivateIndex(catalog);
    return index.get(agentId) || null;
  }

  /** 目标 Bot 是否为当前用户本人拥有的私有 Bot（含个人主 Bot） */
  async function isOwnPrivateBot(user, agentId) {
    const meta = await privateMeta(user, agentId);
    return Boolean(meta && meta.private && meta.owner_id && meta.owner_id === String(user.id));
  }

  return { ensurePrimary, visibleAgents, isOwnPersonalPrimary, isPrivateBot, loadCatalog, loadPrivateIndex, privateMeta, isOwnPrivateBot };
}
