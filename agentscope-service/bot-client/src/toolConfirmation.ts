export type ToolConfirmationStatus = "pending" | "approved" | "rejected" | "aborted";

export interface ToolConfirmationBlock {
  type?: "tool_confirmation";
  toolUseId: string;
  toolName: string;
  toolInput?: unknown;
  status: ToolConfirmationStatus;
  denyMessage?: string;
}

export const DEFAULT_ABORTED_CONFIRMATION_MESSAGE = "会话已终止，该工具调用未执行";

export function isToolConfirmationBlock(block: unknown): block is ToolConfirmationBlock {
  return Boolean(
    block &&
      typeof block === "object" &&
      (block as Record<string, unknown>).type === "tool_confirmation" &&
      typeof (block as Record<string, unknown>).toolUseId === "string" &&
      (block as Record<string, unknown>).toolUseId,
  );
}

export function collectPendingConfirmationIds(
  liveConfirmations: ToolConfirmationBlock[],
  messages: Array<{ content?: unknown }>,
): string[] {
  const ids = new Set<string>();
  for (const item of liveConfirmations) {
    if (item.status === "pending" && item.toolUseId) ids.add(item.toolUseId);
  }
  for (const msg of messages) {
    if (!Array.isArray(msg.content)) continue;
    for (const block of msg.content) {
      if (isToolConfirmationBlock(block) && block.status === "pending") {
        ids.add(block.toolUseId);
      }
    }
  }
  return Array.from(ids);
}

export function abortPendingConfirmations(
  items: ToolConfirmationBlock[],
  reason = DEFAULT_ABORTED_CONFIRMATION_MESSAGE,
): ToolConfirmationBlock[] {
  let changed = false;
  const next = items.map((item) => {
    if (item.status !== "pending") return item;
    changed = true;
    return {
      ...item,
      status: "aborted" as const,
      denyMessage: item.denyMessage || reason,
    };
  });
  return changed ? next : items;
}

export function abortPendingConfirmationsInMessages<T extends { content?: unknown }>(
  messages: T[],
  reason = DEFAULT_ABORTED_CONFIRMATION_MESSAGE,
): T[] {
  let anyChanged = false;
  const next = messages.map((msg) => {
    if (!Array.isArray(msg.content)) return msg;
    let msgChanged = false;
    const nextContent = msg.content.map((block: unknown) => {
      if (!isToolConfirmationBlock(block) || block.status !== "pending") return block;
      msgChanged = true;
      return {
        ...block,
        status: "aborted" as const,
        denyMessage: block.denyMessage || reason,
      };
    });
    if (!msgChanged) return msg;
    anyChanged = true;
    return { ...msg, content: nextContent };
  });
  return anyChanged ? next : messages;
}

export function applyAbortedConfirmationIdsToMessages<T extends { content?: unknown }>(
  messages: T[],
  abortedIds: ReadonlySet<string>,
  reason = DEFAULT_ABORTED_CONFIRMATION_MESSAGE,
): T[] {
  if (!abortedIds || abortedIds.size === 0) return messages;
  let anyChanged = false;
  const next = messages.map((msg) => {
    if (!Array.isArray(msg.content)) return msg;
    let msgChanged = false;
    const nextContent = msg.content.map((block: unknown) => {
      if (!isToolConfirmationBlock(block) || block.status !== "pending" || !abortedIds.has(block.toolUseId)) {
        return block;
      }
      msgChanged = true;
      return {
        ...block,
        status: "aborted" as const,
        denyMessage: block.denyMessage || reason,
      };
    });
    if (!msgChanged) return msg;
    anyChanged = true;
    return { ...msg, content: nextContent };
  });
  return anyChanged ? next : messages;
}
