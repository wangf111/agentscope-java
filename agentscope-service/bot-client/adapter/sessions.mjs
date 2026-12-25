export function sessionStoreKey(userId, agentId, scope = "") {
  return scope ? `${userId}:${agentId}:${scope}` : `${userId}:${agentId}`;
}

export function privateChatTitle() {
  return "Bot 对话";
}

export function scopedChatTitle(kind, id, botName) {
  const label = kind === "group" ? "群聊" : "互聊";
  return `Bot ${label} ${id} ${botName || ""}`.trim();
}

export function isScopedChatTitle(title) {
  const value = String(title || "");
  return value.startsWith("Bot 群聊 ") || value.startsWith("Bot 互聊 ");
}
