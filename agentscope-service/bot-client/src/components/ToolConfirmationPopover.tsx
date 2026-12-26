import { useMemo } from "react";
import {
  formatOtherNoteMessage,
  isDynamicQuestionTool,
  type FloatingQuestionItem,
  type FloatingQuestionOption,
} from "../floatingQuestion";
import {
  toFloatingQuestionItem,
  type ConfirmationOption,
  type ToolConfirmationBlock,
} from "../toolConfirmation";
import { FloatingQuestionPopover } from "./FloatingQuestionPopover";

export interface ToolConfirmationPopoverProps {
  items: ToolConfirmationBlock[];
  collapsed: boolean;
  onCollapsedChange: (collapsed: boolean) => void;
  onDecide: (toolUseId: string, allow: boolean, denyMessage?: string) => Promise<void>;
}

export function ToolConfirmationPopover({
  items,
  collapsed,
  onCollapsedChange,
  onDecide,
}: ToolConfirmationPopoverProps) {
  const { questionItems, lookup, allDynamic } = useMemo(() => {
    const qItems: FloatingQuestionItem[] = [];
    const map = new Map<string, Map<string, ConfirmationOption>>();
    let dynamicOnly = items.length > 0;
    for (const item of items) {
      if (!isDynamicQuestionTool(item.toolName)) dynamicOnly = false;
      const { question, optionMap } = toFloatingQuestionItem(item);
      qItems.push(question);
      map.set(item.toolUseId, optionMap);
    }
    return { questionItems: qItems, lookup: map, allDynamic: dynamicOnly };
  }, [items]);

  async function handleSelectOption(itemId: string, option: FloatingQuestionOption) {
    const resolved = lookup.get(itemId)?.get(option.id);
    if (!resolved) return;
    await onDecide(itemId, resolved.allow, resolved.allow ? undefined : resolved.denyMessage);
  }

  async function handleSubmitCustom(itemId: string, text: string) {
    const denyMessage = formatOtherNoteMessage(text);
    if (!denyMessage) return;
    await onDecide(itemId, false, denyMessage);
  }

  return (
    <FloatingQuestionPopover
      items={questionItems}
      collapsed={collapsed}
      onCollapsedChange={onCollapsedChange}
      onSelectOption={handleSelectOption}
      onSubmitCustom={handleSubmitCustom}
      collapsedText={
        allDynamic
          ? (count) => `有 ${count} 项业务问询待回复 · 点击展开`
          : undefined
      }
      ariaLabel={allDynamic ? "待回复业务问询" : "待确认工具调用"}
    />
  );
}
