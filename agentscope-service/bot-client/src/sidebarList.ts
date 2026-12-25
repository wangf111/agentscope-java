export function listedSidebarBots<T extends { agent_id: string }>(bots: T[], primaryBotId = ""): T[] {
  if (!primaryBotId) return bots;
  return bots.filter((bot) => bot.agent_id !== primaryBotId);
}
