import {
  ASK_USER_QUESTION_TOOL_NAME,
  OTHER_NOTE_PREFIX,
  USER_CHOICE_PREFIX,
  clampQuestionPageIndex,
  formatOtherNoteMessage,
  formatUserChoiceMessage,
  isDynamicQuestionTool,
  isEditableTarget,
  normalizeDynamicQuestionInput,
  parseUserAnswerMessage,
  stepQuestionPageIndex,
  type FloatingQuestionItem,
  type FloatingQuestionOption,
  type FloatingQuestionTone,
} from "./floatingQuestion.ts";

export {
  ASK_USER_QUESTION_TOOL_NAME,
  OTHER_NOTE_PREFIX,
  USER_CHOICE_PREFIX,
  clampQuestionPageIndex,
  formatOtherNoteMessage,
  formatUserChoiceMessage,
  isDynamicQuestionTool,
  isEditableTarget,
  normalizeDynamicQuestionInput,
  parseUserAnswerMessage,
  stepQuestionPageIndex,
  type FloatingQuestionItem,
  type FloatingQuestionOption,
  type FloatingQuestionTone,
};

export type ToolConfirmationStatus = "pending" | "approved" | "rejected" | "aborted";

export interface ToolConfirmationBlock {
  type?: "tool_confirmation";
  toolUseId: string;
  toolName: string;
  toolInput?: unknown;
  status: ToolConfirmationStatus;
  denyMessage?: string;
}

export interface ConfirmationOption {
  id: string;
  label: string;
  allow: boolean;
  denyMessage?: string;
  description?: string;
}

export interface ConfirmationSummary {
  title: string;
  riskHint: string;
  connectorLabel: string;
  actionLabel: string;
  targetHint: string;
}

export const DEFAULT_ABORTED_CONFIRMATION_MESSAGE = "会话已终止，该工具调用未执行";
export const DEFAULT_REJECT_CONFIRMATION_MESSAGE = "用户终止了该工具调用";

const SENSITIVE_KEY_RE =
  /token|secret|password|passwd|api[_-]?key|app[_-]?key|client[_-]?id|authorization|cookie|credential|appsecret|access[_-]?token|private[_-]?key|pat$/i;

const TARGET_FIELD_KEYS = [
  "title",
  "name",
  "subject",
  "summary",
  "processInstanceId",
  "process_instance_id",
  "taskId",
  "task_id",
  "orderId",
  "order_id",
  "id",
  "url",
  "path",
  "filePath",
  "file_path",
  "query",
  "keyword",
  "target",
  "recipient",
  "channel",
];

const ACTION_LABEL_RULES: Array<[RegExp, string, boolean]> = [
  [/^(approve|pass|accept)/i, "审批通过", false],
  [/^(reject|deny|refuse|decline)/i, "驳回", false],
  [/^(delete|remove|drop|destroy|purge|cancel)/i, "删除/取消", false],
  [/^(create|new|add|insert|open|init|start|submit|apply)/i, "创建/提交", false],
  [/^(update|edit|modify|patch|set|save|write|put|change)/i, "更新", false],
  [/^(send|post|publish|notify|reply|dispatch|trigger|push)/i, "发送", false],
  [/^(transfer|pay|charge|refund|withdraw)/i, "资金/交易操作", false],
  [/^(get|fetch|read|list|query|search|find|lookup|check|describe|show)/i, "查询", true],
  [/^(run|exec|execute|invoke|call)/i, "执行", false],
];

export function isToolConfirmationBlock(block: unknown): block is ToolConfirmationBlock {
  return Boolean(
    block &&
      typeof block === "object" &&
      (block as Record<string, unknown>).type === "tool_confirmation" &&
      typeof (block as Record<string, unknown>).toolUseId === "string" &&
      (block as Record<string, unknown>).toolUseId,
  );
}

export function sanitizeToolInputPreview(value: unknown, depth = 0): unknown {
  if (value == null || depth > 5) return value;
  if (typeof value === "string") {
    return value.length > 400 ? value.slice(0, 400) + "…" : value;
  }
  if (typeof value !== "object") return value;
  if (Array.isArray(value)) {
    return value.slice(0, 20).map((item) => sanitizeToolInputPreview(item, depth + 1));
  }
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(value as Record<string, unknown>)) {
    if (SENSITIVE_KEY_RE.test(k) && v !== undefined && v !== null && v !== "") {
      out[k] = "********";
    } else {
      out[k] = sanitizeToolInputPreview(v, depth + 1);
    }
  }
  return out;
}

export function formatToolInputPreview(input: unknown): string {
  const safe = sanitizeToolInputPreview(input ?? {});
  if (typeof safe === "string") return safe.trim() || "{}";
  try {
    return JSON.stringify(safe, null, 2);
  } catch {
    return String(safe ?? "{}");
  }
}

export function formatOtherNoteDenyMessage(note: string): string {
  return formatOtherNoteMessage(note);
}

function truncateText(text: string, maxLen = 36): string {
  const cleaned = text.replace(/\s+/g, " ").trim();
  if (cleaned.length <= maxLen) return cleaned;
  return cleaned.slice(0, maxLen) + "…";
}

function humanizeSlug(raw: string): string {
  const cleaned = raw.replace(/[_-]+/g, " ").replace(/([a-z])([A-Z])/g, "$1 $2").trim();
  return cleaned || raw;
}

function extractTargetHint(safeInput: unknown): string {
  if (!safeInput || typeof safeInput !== "object" || Array.isArray(safeInput)) return "";
  const record = safeInput as Record<string, unknown>;
  for (const key of TARGET_FIELD_KEYS) {
    if (SENSITIVE_KEY_RE.test(key)) continue;
    const val = record[key];
    if (typeof val === "string" && val.trim() && val !== "********") {
      return truncateText(val);
    }
    if (typeof val === "number" && Number.isFinite(val)) {
      return String(val);
    }
  }
  return "";
}

export function buildConfirmationSummary(
  item: Pick<ToolConfirmationBlock, "toolName" | "toolInput">,
): ConfirmationSummary {
  if (isDynamicQuestionTool(item.toolName)) {
    const normalized = normalizeDynamicQuestionInput("", item.toolInput);
    return {
      title: normalized.title,
      riskHint: normalized.description || "",
      connectorLabel: "业务问询",
      actionLabel: "请选择",
      targetHint: "",
    };
  }

  const safeInput = sanitizeToolInputPreview(item.toolInput ?? {});
  const rawName = String(item.toolName || "外部工具").trim() || "外部工具";
  const parts = rawName.split("__");
  const connectorRaw = parts.length > 1 ? parts[0] : "";
  const actionRaw = parts.length > 1 ? parts.slice(1).join("_") : rawName;

  const connectorLabel = connectorRaw ? humanizeSlug(connectorRaw) : "外部连接器";
  let actionLabel = humanizeSlug(actionRaw);
  let readOnly = false;

  for (const [pattern, zhLabel, isReadOnly] of ACTION_LABEL_RULES) {
    if (pattern.test(actionRaw)) {
      const remainder = actionRaw.replace(pattern, "").replace(/^[_-]+/, "");
      actionLabel = remainder ? `${zhLabel} ${humanizeSlug(remainder)}` : zhLabel;
      readOnly = isReadOnly;
      break;
    }
  }

  const targetHint = extractTargetHint(safeInput);

  let explicitTitle = "";
  if (safeInput && typeof safeInput === "object" && !Array.isArray(safeInput)) {
    const rec = safeInput as Record<string, unknown>;
    const candidate = rec.confirmTitle ?? rec.confirm_title ?? rec.confirmPrompt ?? rec.question;
    if (typeof candidate === "string" && candidate.trim() && candidate !== "********") {
      explicitTitle = truncateText(candidate, 80);
    }
  }

  const subject = targetHint ? `${actionLabel} · ${targetHint}` : actionLabel;
  const title = explicitTitle || `确认执行「${subject}」操作？`;
  const riskHint = readOnly
    ? `该操作将调用「${connectorLabel}」获取外部数据，请确认是否继续。`
    : `该操作将调用「${connectorLabel}」并可能改变真实状态，请确认是否继续。`;

  return {
    title,
    riskHint,
    connectorLabel,
    actionLabel,
    targetHint,
  };
}

export function resolveConfirmationOptions(
  item: Pick<ToolConfirmationBlock, "toolInput">,
): ConfirmationOption[] {
  const defaults: ConfirmationOption[] = [
    { id: "approve", label: "通过", allow: true },
    { id: "reject", label: "终止", allow: false, denyMessage: DEFAULT_REJECT_CONFIRMATION_MESSAGE },
  ];

  const input = item.toolInput;
  if (!input || typeof input !== "object" || Array.isArray(input)) {
    return defaults;
  }
  const rec = input as Record<string, unknown>;
  const rawOptions = Array.isArray(rec.options)
    ? rec.options
    : Array.isArray(rec.confirmOptions)
      ? rec.confirmOptions
      : null;

  if (!rawOptions || rawOptions.length === 0) {
    return defaults;
  }

  const parsed: ConfirmationOption[] = [];
  for (let i = 0; i < rawOptions.length && parsed.length < 9; i++) {
    const entry = rawOptions[i];
    if (typeof entry === "string" && entry.trim()) {
      const label = entry.trim();
      const allow = i === 0;
      parsed.push({
        id: `opt-${i + 1}`,
        label,
        allow,
        ...(allow ? {} : { denyMessage: `用户选择了「${label}」` }),
      });
    } else if (entry && typeof entry === "object" && !Array.isArray(entry)) {
      const obj = entry as Record<string, unknown>;
      const label = typeof obj.label === "string" ? obj.label.trim() : "";
      if (!label) continue;
      const allow = typeof obj.allow === "boolean" ? obj.allow : i === 0;
      const id = typeof obj.id === "string" && obj.id.trim() ? obj.id.trim() : `opt-${i + 1}`;
      const description =
        typeof obj.description === "string" && obj.description.trim() ? obj.description.trim() : undefined;
      const denyMessage =
        typeof obj.denyMessage === "string" && obj.denyMessage.trim()
          ? obj.denyMessage.trim()
          : allow
            ? undefined
            : `用户选择了「${label}」`;
      parsed.push({ id, label, allow, denyMessage, description });
    }
  }

  return parsed.length > 0 ? parsed : defaults;
}

export function collectPendingConfirmations(
  liveConfirmations: ToolConfirmationBlock[],
  messages: Array<{ content?: unknown }>,
): ToolConfirmationBlock[] {
  const byId = new Map<string, ToolConfirmationBlock>();
  const order: string[] = [];

  for (const msg of messages) {
    if (!Array.isArray(msg.content)) continue;
    for (const block of msg.content) {
      if (isToolConfirmationBlock(block)) {
        if (!byId.has(block.toolUseId)) order.push(block.toolUseId);
        byId.set(block.toolUseId, block);
      }
    }
  }

  for (const item of liveConfirmations) {
    if (!item.toolUseId) continue;
    const existing = byId.get(item.toolUseId);
    if (!existing) {
      order.push(item.toolUseId);
      byId.set(item.toolUseId, item);
    } else if (existing.status === "pending" && item.status !== "pending") {
      byId.set(item.toolUseId, item);
    }
  }

  const pending: ToolConfirmationBlock[] = [];
  for (const id of order) {
    const item = byId.get(id);
    if (item && item.status === "pending") {
      pending.push(item);
    }
  }
  return pending;
}

export function clampConfirmationPageIndex(index: number, total: number): number {
  return clampQuestionPageIndex(index, total);
}

export function stepConfirmationPageIndex(current: number, delta: -1 | 1, total: number): number {
  return stepQuestionPageIndex(current, delta, total);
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
      if (
        !isToolConfirmationBlock(block) ||
        block.status !== "pending" ||
        !abortedIds.has(block.toolUseId)
      ) {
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

export type ToolConfirmationQuestionItem = FloatingQuestionItem;

export function toFloatingQuestionItem(item: ToolConfirmationBlock): {
  question: ToolConfirmationQuestionItem;
  optionMap: Map<string, ConfirmationOption>;
} {
  if (isDynamicQuestionTool(item.toolName)) {
    const question = normalizeDynamicQuestionInput(item.toolUseId, item.toolInput);
    const optionMap = new Map<string, ConfirmationOption>();
    question.options.forEach((opt, idx) => {
      optionMap.set(opt.id, {
        id: opt.id,
        label: opt.label,
        allow: false,
        denyMessage: formatUserChoiceMessage(idx, opt),
        description: opt.description,
      });
    });
    return { question, optionMap };
  }

  const summary = buildConfirmationSummary(item);
  const resolvedOptions = resolveConfirmationOptions(item);
  const optionMap = new Map<string, ConfirmationOption>();
  const paramsText = formatToolInputPreview(item.toolInput);
  const hasParams = paramsText !== "{}" && paramsText !== "null" && paramsText !== "";

  const options: FloatingQuestionOption[] = resolvedOptions.map((opt, idx) => {
    optionMap.set(opt.id, opt);
    return {
      id: opt.id,
      label: opt.label,
      value: opt.allow ? "allow" : opt.denyMessage || opt.id,
      tone: (opt.allow
        ? "primary"
        : idx === resolvedOptions.length - 1
          ? "danger"
          : "default") as FloatingQuestionTone,
      description: opt.description,
    };
  });

  return {
    question: {
      id: item.toolUseId,
      title: summary.title,
      description: summary.riskHint,
      options,
      allowCustom: true,
      customPlaceholder: "其他补充…",
      detailTitle: "原始参数详情",
      detailBadge: item.toolName,
      detailContent: hasParams ? paramsText : "",
    },
    optionMap,
  };
}


export interface ToolApprovalMeta {
  displayName: string;
  impactScopeLabel: string;
  sourceLabel: string;
  reason: string;
  hardBoundary: boolean;
}

const IMPACT_LABELS: Record<string, string> = {
  personal: "仅本人",
  department: "本部门",
  enterprise: "全员",
  external: "对外",
};

const SOURCE_LABELS: Record<string, string> = {
  hard_boundary: "安全红线",
  enterprise_rule: "企业规则",
  personal_rule: "个人规则",
  auto_review: "自动审核",
  default_class: "默认归类",
  fail_closed: "安全拦截",
};

export function extractApprovalMeta(toolInput: unknown): ToolApprovalMeta | null {
  if (!toolInput || typeof toolInput !== "object" || Array.isArray(toolInput)) return null;
  const raw = (toolInput as Record<string, unknown>)._approvalMeta;
  if (!raw || typeof raw !== "object" || Array.isArray(raw)) return null;
  const m = raw as Record<string, unknown>;
  const scopeKey = String(m.impactScope || "personal").toLowerCase();
  const sourceKey = String(m.source || "auto_review").toLowerCase();
  return {
    displayName: String(m.displayName || "").trim(),
    impactScopeLabel: IMPACT_LABELS[scopeKey] || "仅本人",
    sourceLabel: SOURCE_LABELS[sourceKey] || "审批确认",
    reason: String(m.reason || "").trim(),
    hardBoundary: Boolean(m.hardBoundary),
  };
}
