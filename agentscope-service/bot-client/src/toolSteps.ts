import { naturalizeAssistantText } from "./assistantBubbles.ts";
// 工具调用步骤卡片的纯逻辑：从历史消息 tool 块 / 实时 SSE 事件归一化为步骤，并生成摘要文案。
// 入参与结果在服务端 adapter/events.mjs 已脱敏；前端仅负责展示，不再做任何 HTML 注入。

export type ToolStepStatus = "running" | "done" | "error";

export interface ToolStep {
  key: string;
  toolUseId: string;
  toolName: string;
  status: ToolStepStatus;
  toolInput?: unknown;
  toolOutputPreview: string;
  durationMs: number | null;
}

function normalizeStatus(value: unknown, hasOutput: boolean): ToolStepStatus {
  const status = String(value || "");
  if (status === "running" || status === "done" || status === "error") return status;
  return hasOutput ? "done" : "running";
}

function normalizeDuration(value: unknown): number | null {
  return typeof value === "number" && Number.isFinite(value) && value >= 0 ? value : null;
}

function previewOf(block: Record<string, unknown>): string {
  if (typeof block.toolOutputPreview === "string" && block.toolOutputPreview) return naturalizeAssistantText(block.toolOutputPreview);
  const output = block.toolOutput;
  if (output === undefined || output === null) return "";
  if (typeof output === "string") {
    const text = output.length > 600 ? output.slice(0, 600) + "…" : output;
    return naturalizeAssistantText(text);
  }
  try {
    const text = JSON.stringify(output);
    const clipped = text.length > 600 ? text.slice(0, 600) + "…" : text;
    return naturalizeAssistantText(clipped);
  } catch {
    return "";
  }
}

/** 历史消息回放：从 msg.content 中提取 type === "tool" 的块。 */
export function toolStepsFromContent(content: unknown): ToolStep[] {
  if (!Array.isArray(content)) return [];
  const steps: ToolStep[] = [];
  content.forEach((block, index) => {
    if (!block || typeof block !== "object" || (block as Record<string, unknown>).type !== "tool") return;
    const item = block as Record<string, unknown>;
    const toolUseId = String(item.toolUseId || "");
    const hasOutput = item.toolOutput !== undefined && item.toolOutput !== null;
    steps.push({
      key: toolUseId || "tool-" + index,
      toolUseId,
      toolName: String(item.toolName || "工具"),
      status: normalizeStatus(item.status, hasOutput),
      toolInput: item.toolInput,
      toolOutputPreview: previewOf(item),
      durationMs: normalizeDuration(item.durationMs),
    });
  });
  return steps;
}

/** 实时流：TOOL_CALL_START 推入一步（执行中）。 */
export function applyToolCallStart(steps: ToolStep[], event: Record<string, unknown>): ToolStep[] {
  const toolUseId = String(event.toolUseId || event.tool_use_id || "");
  const toolName = String(event.tool_call_name || event.name || event.toolName || "工具");
  const step: ToolStep = {
    key: toolUseId || "live-" + steps.length + "-" + toolName,
    toolUseId,
    toolName,
    status: "running",
    toolInput: event.toolInput,
    toolOutputPreview: "",
    durationMs: null,
  };
  return [...steps, step];
}

/** 实时流：TOOL_RESULT_END 更新对应步骤（优先 toolUseId，其次同名最后一个执行中，再回退最后一个执行中）。 */
export function applyToolResultEnd(steps: ToolStep[], event: Record<string, unknown>): ToolStep[] {
  if (!steps.length) return steps;
  const toolUseId = String(event.toolUseId || event.tool_use_id || "");
  const toolName = String(event.toolName || event.tool_call_name || event.name || "");
  let index = toolUseId ? steps.findIndex((step) => step.toolUseId && step.toolUseId === toolUseId) : -1;
  if (index < 0) {
    for (let i = steps.length - 1; i >= 0; i -= 1) {
      if (steps[i].status === "running" && (!toolName || steps[i].toolName === toolName)) {
        index = i;
        break;
      }
    }
  }
  if (index < 0) {
    for (let i = steps.length - 1; i >= 0; i -= 1) {
      if (steps[i].status === "running") {
        index = i;
        break;
      }
    }
  }
  if (index < 0) return steps;
  const status: ToolStepStatus = event.status === "error" ? "error" : "done";
  const next = [...steps];
  next[index] = {
    ...next[index],
    status,
    toolOutputPreview: previewOf(event),
    durationMs: normalizeDuration(event.durationMs),
  };
  return next;
}

/** 中断/出错时，把仍在执行中的步骤标记为失败。 */
export function markRunningStepsFailed(steps: ToolStep[]): ToolStep[] {
  return steps.map((step) => (step.status === "running" ? { ...step, status: "error" } : step));
}

export function formatDuration(durationMs: number | null | undefined): string {
  if (typeof durationMs !== "number" || !Number.isFinite(durationMs) || durationMs < 0) return "";
  if (durationMs < 1000) return Math.round(durationMs) + "ms";
  return (durationMs / 1000).toFixed(1) + "s";
}

export function statusLabel(status: ToolStepStatus): string {
  if (status === "running") return "执行中";
  if (status === "error") return "失败";
  return "已完成";
}

export interface ToolStepsSummary {
  text: string;
  running: boolean;
  failed: number;
}

/** 折叠态胶囊摘要：执行中「正在调用 xxx…」；结束「已调用 N 个工具 · 1.4s」（耗时仅在全部步骤都有真实耗时或存在真实耗时时求和展示）。 */
export function summarizeToolSteps(steps: ToolStep[]): ToolStepsSummary {
  const runningStep = [...steps].reverse().find((step) => step.status === "running");
  const failed = steps.filter((step) => step.status === "error").length;
  if (runningStep) {
    return { text: "正在调用 " + runningStep.toolName + "…", running: true, failed };
  }
  const known = steps.filter((step) => step.durationMs != null);
  let text = "已调用 " + steps.length + " 个工具";
  if (known.length && known.length === steps.length) {
    const total = known.reduce((sum, step) => sum + (step.durationMs || 0), 0);
    text += " · " + formatDuration(total);
  }
  if (failed) text += " · " + failed + " 个失败";
  return { text, running: false, failed };
}

/** 入参摘要：对象转 JSON 文本，超长截断。 */
export function inputPreview(input: unknown, maxLength = 400): string {
  if (input === undefined || input === null) return "";
  let text: string;
  if (typeof input === "string") text = input;
  else {
    try {
      text = JSON.stringify(input);
    } catch {
      text = "";
    }
  }
  if (!text || text === "{}") return text === "{}" ? "{}" : "";
  return text.length > maxLength ? text.slice(0, maxLength) + "…" : text;
}
