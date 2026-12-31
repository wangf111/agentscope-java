// Bot 主人可在自己创建的 Bot 会话里调教该 Bot：记忆、规则、偏好与进化提案。
// 任意 Bot 会话都可以为当前用户创建新 Bot。企业通道等全局管理操作仍只在主 Bot 会话开放。
// 公开 Bot 的访客不能改主人的配置。

export const OWNER_SELF_TRAIN_TOOLS = new Set([
  "get_bot_detail",
  "update_bot_rules",
  "add_bot_preference",
  "save_bot_persona",
  "set_bot_memory_enabled",
  "get_bot_memory",
  "save_bot_memory_item",
  "delete_bot_memory_item",
  "list_bot_memory_versions",
  "rollback_bot_memory_item",
  "create_bot_evolution_proposal",
  "rollback_bot_evolution_version",
]);

export function isOwnerSelfTrainTool(toolName) {
  return OWNER_SELF_TRAIN_TOOLS.has(String(toolName || "").trim());
}

export function botOwnerIdFromStore(store, agentId) {
  const id = String(agentId || "").trim();
  if (!id || !store?.state) return "";
  const profileOwner = String(store.state.profiles?.[id]?.owner_id || "").trim();
  if (profileOwner) return profileOwner;
  const listing = (store.state.listings || []).find(
    (item) => item && String(item.agent_id || item.public_agent_id || "") === id && item.owner_id,
  );
  if (listing) return String(listing.owner_id).trim();
  const published = (store.state.listings || []).find(
    (item) => item && String(item.public_agent_id || "") === id && (item.publisher_id || item.owner_id),
  );
  return published ? String(published.owner_id || published.publisher_id).trim() : "";
}

export function ownerCanTrainSessionBot({ userId, agentId, ownerId, toolName, isPrimary }) {
  if (isPrimary) return { ok: true };
  if (String(toolName || "").trim() === "create_bot") {
    const uid = String(userId || "").trim();
    if (!uid) return { ok: false, error: "无法确认会话归属用户" };
    return { ok: true };
  }
  if (!isOwnerSelfTrainTool(toolName)) {
    return { ok: false, error: "该操作请在主 Bot 会话中进行" };
  }
  const uid = String(userId || "").trim();
  const botId = String(agentId || "").trim();
  const owner = String(ownerId || "").trim();
  if (!uid || !botId || !owner || owner !== uid) {
    return { ok: false, error: "只有 Bot 主人可以调教该 Bot" };
  }
  return { ok: true, forceBotId: botId };
}
