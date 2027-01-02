import { isUserMessage, type ChatMessageLike } from "./assistantBubbles.ts";
import type { DelegationRecord } from "./DelegationPanel.tsx";

export interface OptimisticUserMessage {
  id: string;
  text: string;
  files: string[];
  created_at: string;
}

export interface TurnPhaseInput {
  sending: boolean;
  running: boolean;
  hasPendingConfirmation: boolean;
  hasRunningTool: boolean;
  hasText: boolean;
  hasThinking: boolean;
}

/** 根据当前真实执行阶段返回精准状态文案，避免在请求尚未发出或工具执行/回复中一直误显「正在思考」。 */
export function deriveTurnPhaseLabel(input: TurnPhaseInput): string {
  if (input.hasPendingConfirmation) return "等待确认";
  if (input.hasRunningTool) return "执行工具中…";
  if (input.hasText && input.running) return "回复中…";
  if (input.hasThinking && input.running) return "思考中…";
  if (input.sending && !input.hasThinking && !input.hasText && !input.hasRunningTool) return "发送中…";
  if (input.running) return "思考中…";
  return "";
}

/** 判断乐观插入的本地用户消息是否仍需显示：一旦后端落库了本轮新的 user 消息即隐藏，避免重复气泡。 */
export function shouldShowOptimisticUserMessage(
  optimistic: OptimisticUserMessage | null,
  messages: ChatMessageLike[],
  baselineIds: ReadonlySet<string> | null,
): boolean {
  if (!optimistic) return false;
  if (!Array.isArray(messages) || messages.length === 0) return true;
  if (!baselineIds) return false;
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    const msg = messages[i];
    if (!isUserMessage(msg)) continue;
    const id = msg.id == null ? "" : String(msg.id);
    if (id && !baselineIds.has(id)) return false;
  }
  return true;
}

/** 筛选当前 Bot 作为被派活子 Bot 的委派记录（只读展示在子 Bot 对话主区，替代误显的「开始对话」）。 */
export function filterChildDelegations(
  items: DelegationRecord[],
  agentId: string,
): Array<{ delegation: DelegationRecord; steps: NonNullable<DelegationRecord["steps"]> }> {
  if (!agentId || !Array.isArray(items) || items.length === 0) return [];
  const out: Array<{ delegation: DelegationRecord; steps: NonNullable<DelegationRecord["steps"]> }> = [];
  for (const item of items) {
    if (item.coordinatorBotId === agentId) continue;
    const matched = (item.steps || []).filter((s) => s.targetBotId === agentId);
    if (matched.length > 0) {
      out.push({ delegation: item, steps: matched });
    }
  }
  return out;
}
