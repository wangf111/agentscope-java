export const CHANNEL_CENTER_TABS = {
  channels: "钉钉机器人",
  targets: "定时推群",
  personal: "我的钉钉分身",
} as const;

export const CHANNEL_CENTER_HINTS = {
  channels: "把 Bot 接到钉钉。接好后，同事就能在钉钉里找它提问。",
  targets: "先准备好要推送的群。之后每个 Bot 的定时任务都能直接选用。",
  personal: "用你自己的钉钉连接分身。连好后，分身才能帮你看消息。",
} as const;

export function channelStatusLabel(disabled: boolean): string {
  return disabled ? "已暂停" : "正在接待";
}

export function channelAskSummary(props: {
  allowGroupChat?: boolean;
  autoAnswerFromKnowledge?: boolean;
  autoAnswerGroups?: unknown[];
}): string {
  if (props.autoAnswerFromKnowledge) {
    const count = Array.isArray(props.autoAnswerGroups) ? props.autoAnswerGroups.length : 0;
    if (count > 0) return `${count} 个群可以不 @ 提问`;
    return "免 @ 还没准备好，请先选群并连接钉钉";
  }
  if (props.allowGroupChat) return "群里 @ 机器人即可提问";
  return "目前只接待私聊";
}

export function dwsRuleSentence(input: {
  triggerSource: string;
  botName: string;
  actionMode: string;
}): string {
  const when =
    input.triggerSource === "o2o_all"
      ? "有人单聊找你"
      : input.triggerSource === "at_me"
        ? "有人在群里 @ 你"
        : "有人单聊找你，或在群里 @ 你";
  const action =
    input.actionMode === "direct_reply"
      ? "直接回复"
      : input.actionMode === "summary_only"
        ? "只汇总提醒你"
        : "先写成草稿给你确认";
  return `${when}时，交给 ${input.botName || "指定 Bot"} ${action}`;
}

export function dwsStatusLabel(
  account: { status?: string; emergencyStopped?: boolean } | null | undefined,
): string {
  if (account?.emergencyStopped) return "已暂停";
  if (!account || account.status === "unbound") return "还没连接";
  if (account.status === "connected") return "已连接";
  if (account.status === "authorizing") return "等待扫码";
  if (account.status === "paused") return "已暂停";
  return "需要重新连接";
}
