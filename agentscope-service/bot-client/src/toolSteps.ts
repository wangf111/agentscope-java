import { durationBetweenMs } from "./turnDuration.ts";

// 工具调用步骤卡片的纯逻辑：从历史消息 tool 块 / 派活子会话事件 / 实时 SSE 事件归一化为步骤，并生成摘要文案。
// 前端保留后端已保存的原始输出（上限 64 KiB，不截断到 600 字符、不改写为自然语言），仅对凭据与令牌做轻量脱敏。

export const MAX_TOOL_OUTPUT_CHARS = 65536;

export type ToolStepStatus = "running" | "done" | "error";

export interface ToolStep {
  key: string;
  toolUseId: string;
  toolName: string;
  status: ToolStepStatus;
  toolInput?: unknown;
  toolOutputPreview: string;
  durationMs: number | null;
  truncated?: boolean;
}

const SENSITIVE_KEY_RE =
  /(?:token|secret|password|passwd|api[_-]?key|authorization|cookie|credential|appsecret|access[_-]?token|private[_-]?key)/i;

const BEARER_RE = /\b(Bearer\s+)[A-Za-z0-9._~+/=-]{6,}/gi;
const PM_PAT_RE = /\bpm_pat_[A-Za-z0-9_-]{6,}/gi;
const SK_TOKEN_RE = /\bsk-[A-Za-z0-9_-]{8,}/g;
const KV_SECRET_RE =
  /((?:token|secret|password|passwd|api[_-]?key|authorization|cookie|credential|appsecret|access[_-]?token|private[_-]?key)["']?\s*[=:]\s*)("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|[^\s,;&}\]"']+)/gi;

/** 轻量凭据脱敏：保留原始换行、缩进与命令/测试输出，仅掩码常见密钥与令牌。 */
export function redactToolText(raw: string): string {
  let out = String(raw || "");
  out = out.replace(BEARER_RE, (_m, prefix) => prefix + "********");
  out = out.replace(PM_PAT_RE, "pm_pat_********");
  out = out.replace(SK_TOKEN_RE, "sk-********");
  out = out.replace(KV_SECRET_RE, (full, prefix, value) => {
    if (/^bearer$/i.test(String(value || "").trim())) return full;
    const quote = value.startsWith('"') ? '"' : value.startsWith("'") ? "'" : "";
    return prefix + quote + "********" + quote;
  });
  return out;
}

function redactValue(value: unknown, depth = 0): unknown {
  if (value == null || depth > 6) return value;
  if (typeof value === "string") return redactToolText(value);
  if (typeof value !== "object") return value;
  if (Array.isArray(value)) return value.map((item) => redactValue(item, depth + 1));
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(value as Record<string, unknown>)) {
    if (SENSITIVE_KEY_RE.test(k) && v !== undefined && v !== null && v !== "") {
      out[k] = "********";
    } else {
      out[k] = redactValue(v, depth + 1);
    }
  }
  return out;
}

function normalizeStatus(value: unknown, hasOutput: boolean): ToolStepStatus {
  const status = String(value || "");
  if (status === "running" || status === "done" || status === "error") return status;
  return hasOutput ? "done" : "running";
}

function normalizeDuration(value: unknown): number | null {
  return typeof value === "number" && Number.isFinite(value) && value >= 0 ? value : null;
}

function clipRawOutput(text: string): string {
  const safe = redactToolText(text);
  return safe.length > MAX_TOOL_OUTPUT_CHARS ? safe.slice(0, MAX_TOOL_OUTPUT_CHARS) + "…" : safe;
}

function previewOf(block: Record<string, unknown>): string {
  if (typeof block.toolOutput === "string" && block.toolOutput) {
    return clipRawOutput(block.toolOutput);
  }
  if (block.toolOutput !== undefined && block.toolOutput !== null && typeof block.toolOutput !== "string") {
    try {
      return clipRawOutput(JSON.stringify(redactValue(block.toolOutput), null, 2));
    } catch {
      // fall through
    }
  }
  if (typeof block.toolOutputPreview === "string" && block.toolOutputPreview) {
    return clipRawOutput(block.toolOutputPreview);
  }
  return "";
}

/** 历史消息回放：从 msg.content 中提取 type === "tool" 的块。 */
export function toolStepsFromContent(content: unknown): ToolStep[] {
  if (!Array.isArray(content)) return [];
  const steps: ToolStep[] = [];
  content.forEach((block, index) => {
    if (!block || typeof block !== "object" || (block as Record<string, unknown>).type !== "tool") return;
    const item = block as Record<string, unknown>;
    const toolUseId = String(item.toolUseId || "");
    const hasOutput =
      (item.toolOutput !== undefined && item.toolOutput !== null && item.toolOutput !== "") ||
      (typeof item.toolOutputPreview === "string" && item.toolOutputPreview !== "");
    steps.push({
      key: toolUseId || "tool-" + index,
      toolUseId,
      toolName: String(item.toolName || "工具"),
      status: normalizeStatus(item.status, hasOutput),
      toolInput: item.toolInput,
      toolOutputPreview: previewOf(item),
      durationMs: normalizeDuration(item.durationMs),
      truncated: Boolean(item.truncated),
    });
  });
  return steps;
}

function parseMeta(raw: unknown): Record<string, unknown> {
  if (raw && typeof raw === "object" && !Array.isArray(raw)) return raw as Record<string, unknown>;
  if (typeof raw === "string") {
    try {
      const parsed = JSON.parse(raw);
      if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) return parsed as Record<string, unknown>;
    } catch {
      return {};
    }
  }
  return {};
}

function eventToolUseId(event: Record<string, unknown>): string {
  const meta = parseMeta(event.frameworkMeta ?? event.metadata);
  return String(
    event.toolUseId || event.tool_use_id || meta.toolUseId || meta.tool_use_id || meta.toolCallId || meta.callId || "",
  ).trim();
}

function isErrorMeta(meta: Record<string, unknown>): boolean {
  const state = String(meta.state || meta.status || "").toUpperCase();
  return state === "ERROR" || state === "FAILED" || meta.isError === true || meta.is_error === true;
}

/** 将 Go 派活接口返回的子会话 toolEvents（agent.tool_use / agent.tool_result）归一化为步骤列表。 */
export function toolStepsFromDelegationEvents(events: unknown): ToolStep[] {
  if (!Array.isArray(events) || !events.length) return [];
  const steps: Array<ToolStep & { _startedAt?: string }> = [];
  events.forEach((raw, idx) => {
    if (!raw || typeof raw !== "object") return;
    const ev = raw as Record<string, unknown>;
    const type = String(ev.eventType || "");
    const meta = parseMeta(ev.frameworkMeta ?? ev.metadata);
    const id = eventToolUseId(ev);
    if (type === "agent.tool_use") {
      steps.push({
        key: id || "deleg-tool-" + (ev.seq ?? idx),
        toolUseId: id,
        toolName: String(ev.toolName || ev.name || "工具"),
        status: "running",
        toolInput: ev.toolInput,
        toolOutputPreview: "",
        durationMs: normalizeDuration(ev.durationMs),
        _startedAt: typeof ev.occurredAt === "string" ? ev.occurredAt : "",
      });
      return;
    }
    if (type === "agent.tool_result") {
      const name = String(ev.toolName || ev.name || "工具");
      let target =
        (id && steps.find((s) => s.toolUseId && s.toolUseId === id)) ||
        [...steps].reverse().find((s) => s.status === "running" && s.toolName === name) ||
        [...steps].reverse().find((s) => s.status === "running");
      const status: ToolStepStatus = isErrorMeta(meta) ? "error" : "done";
      const output = previewOf(ev);
      if (target) {
        target.status = status;
        target.toolOutputPreview = output;
        target.truncated = Boolean(meta.truncated || ev.truncated);
        const explicitDur = normalizeDuration(ev.durationMs);
        target.durationMs =
          explicitDur !== null
            ? explicitDur
            : durationBetweenMs(target._startedAt, typeof ev.occurredAt === "string" ? ev.occurredAt : "");
      } else {
        steps.push({
          key: id || "deleg-result-" + (ev.seq ?? idx),
          toolUseId: id,
          toolName: name,
          status,
          toolOutputPreview: output,
          durationMs: normalizeDuration(ev.durationMs),
          truncated: Boolean(meta.truncated || ev.truncated),
        });
      }
    }
  });
  return steps.map(({ _startedAt, ...rest }) => rest);
}

/** 合并本轮已落库步骤与实时流步骤：按 toolUseId 去重，避免流式增量丢失前序已落库步骤。 */
export function mergeToolSteps(persisted: ToolStep[], live: ToolStep[]): ToolStep[] {
  if (!persisted.length) return live;
  if (!live.length) return persisted;
  const out = [...persisted];
  const byId = new Map<string, number>();
  out.forEach((step, idx) => {
    if (step.toolUseId) byId.set(step.toolUseId, idx);
  });
  for (const step of live) {
    if (step.toolUseId && byId.has(step.toolUseId)) {
      const idx = byId.get(step.toolUseId)!;
      out[idx] = {
        ...out[idx],
        ...step,
        toolInput: step.toolInput ?? out[idx].toolInput,
        toolOutputPreview: step.toolOutputPreview || out[idx].toolOutputPreview,
        durationMs: step.durationMs ?? out[idx].durationMs,
        truncated: step.truncated ?? out[idx].truncated,
      };
    } else {
      if (step.toolUseId) byId.set(step.toolUseId, out.length);
      out.push(step);
    }
  }
  return out;
}

/** 实时流：TOOL_CALL_START 推入一步（执行中）。 */
export function applyToolCallStart(steps: ToolStep[], event: Record<string, unknown>): ToolStep[] {
  const toolUseId = String(event.toolUseId || event.tool_use_id || "");
  const toolName = String(event.tool_call_name || event.name || event.toolName || "工具");
  if (toolUseId) {
    const existingIdx = steps.findIndex((s) => s.toolUseId === toolUseId);
    if (existingIdx >= 0) {
      const next = [...steps];
      next[existingIdx] = {
        ...next[existingIdx],
        toolName: toolName || next[existingIdx].toolName,
        toolInput: event.toolInput ?? next[existingIdx].toolInput,
      };
      return next;
    }
  }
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

/** 实时流：TOOL_RESULT_END 更新对应步骤；若刷新中途仅收到结果则保留为独立已完成步骤。 */
export function applyToolResultEnd(steps: ToolStep[], event: Record<string, unknown>): ToolStep[] {
  const toolUseId = String(event.toolUseId || event.tool_use_id || "");
  const toolName = String(event.toolName || event.tool_call_name || event.name || "");
  const status: ToolStepStatus = event.status === "error" ? "error" : "done";
  const output = previewOf(event);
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
  if (index < 0) {
    if (!toolName && !output) return steps;
    return [
      ...steps,
      {
        key: toolUseId || "live-result-" + steps.length + "-" + (toolName || "tool"),
        toolUseId,
        toolName: toolName || "工具",
        status,
        toolOutputPreview: output,
        durationMs: normalizeDuration(event.durationMs),
        truncated: Boolean(event.truncated),
      },
    ];
  }
  const next = [...steps];
  next[index] = {
    ...next[index],
    status,
    toolOutputPreview: output,
    durationMs: normalizeDuration(event.durationMs),
    truncated: Boolean(event.truncated),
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

/** 折叠态胶囊摘要：执行中「正在调用 xxx…」；结束「已调用 N 个工具 · 1.4s」。 */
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

/** 入参摘要：脱敏敏感键后格式化为文本，保留命令内容。 */
export function inputPreview(input: unknown, maxLength = 4000): string {
  if (input === undefined || input === null) return "";
  let text: string;
  if (typeof input === "string") text = redactToolText(input);
  else {
    try {
      text = JSON.stringify(redactValue(input), null, 2);
    } catch {
      text = "";
    }
  }
  if (!text || text === "{}") return text === "{}" ? "{}" : "";
  return text.length > maxLength ? text.slice(0, maxLength) + "…" : text;
}
