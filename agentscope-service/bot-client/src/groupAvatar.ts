export type GroupFace = {
  name: string;
  url?: string;
};

export function groupFaces(group: any, bots: any[] = []): GroupFace[] {
  const botMap = new Map((bots || []).map((bot: any) => [bot.agent_id, bot]));
  const members = Array.isArray(group?.members) ? group.members : [];
  const fromMembers = members
    .filter((member: any) => !member.member_type || member.member_type === "bot")
    .map((member: any) => {
      const bot = botMap.get(member.member_id || member.agent_id);
      return {
        name: bot?.name || member.display_name || member.name || "B",
        url: bot?.avatar_url || member.avatar_url || "",
      };
    });
  if (fromMembers.length) return fromMembers.slice(0, 4);
  return (group?.member_bot_ids || []).slice(0, 4).map((id: string) => {
    const bot = botMap.get(id);
    return { name: bot?.name || "B", url: bot?.avatar_url || "" };
  });
}

export function groupAvatarLayout(count: number): 1 | 2 | 3 | 4 {
  if (count <= 1) return 1;
  if (count === 2) return 2;
  if (count === 3) return 3;
  return 4;
}
