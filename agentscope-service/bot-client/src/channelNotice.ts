export type ChannelNotice = { kind: "ok" | "err"; text: string };

export function channelNoticeHost(
  modalOpen: boolean,
  notice: ChannelNotice | null,
): "modal" | "page" | null {
  if (!notice) return null;
  return modalOpen ? "modal" : "page";
}
