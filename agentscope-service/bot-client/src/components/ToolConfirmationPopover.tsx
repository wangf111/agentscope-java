import { useMemo } from "react";
import {
  formatOtherNoteDenyMessage,
  toFloatingQuestionItem,
  type ConfirmationOption,
  type ToolConfirmationBlock,
} from "../toolConfirmation";
import {
  FloatingQuestionPopover,
  type FloatingQuestionItem,
  type FloatingQuestionOption,
} from "./FloatingQuestionPopover";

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
  const { questionItems, lookup } = useMemo(() => {
    const qItems: FloatingQuestionItem[] = [];
    const map = new Map<string, Map<string, ConfirmationOption>>();
    for (const item of items) {
      const { question, optionMap } = toFloatingQuestionItem(item);
      qItems.push(question);
      map.set(item.toolUseId, optionMap);
    }
    return { questionItems: qItems, lookup: map };
  }, [items]);

  async function handleSelectOption(itemId: string, option: FloatingQuestionOption) {
    const resolved = lookup.get(itemId)?.get(option.id);
    if (!resolved) return;
    await onDecide(itemId, resolved.allow, resolved.allow ? undefined : resolved.denyMessage);
  }

  async function handleSubmitCustom(itemId: string, text: string) {
    const denyMessage = formatOtherNoteDenyMessage(text);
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
      ariaLabel="待确认工具调用"
    />
  );
}
