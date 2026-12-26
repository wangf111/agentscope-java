export type FloatingQuestionTone = "default" | "primary" | "danger";
export type FloatingQuestionOptionTone = FloatingQuestionTone;

export interface FloatingQuestionOption {
  id: string;
  label: string;
  value: string;
  tone?: FloatingQuestionTone;
  description?: string;
}

export interface FloatingQuestionItem {
  id: string;
  title: string;
  description?: string;
  options: FloatingQuestionOption[];
  allowCustom?: boolean;
  customPlaceholder?: string;
  detailTitle?: string;
  detailBadge?: string;
  detailContent?: string;
}

export const ASK_USER_QUESTION_TOOL_NAME = "ask_user_question";
export const USER_CHOICE_PREFIX = "用户选择：";
export const OTHER_NOTE_PREFIX = "用户补充意见：";
export const MAX_DYNAMIC_QUESTION_OPTIONS = 6;
export const DEFAULT_DYNAMIC_QUESTION_TITLE = "请选择后续操作";
export const EMPTY_OPTIONS_FALLBACK_HINT =
  "当前无预设选项，请直接在下方「其他补充…」输入您的处理意见。";

export function isDynamicQuestionTool(toolName: string | null | undefined): boolean {
  return String(toolName ?? "").trim() === ASK_USER_QUESTION_TOOL_NAME;
}

export function clampQuestionPageIndex(index: number, total: number): number {
  if (!Number.isFinite(total) || total <= 0) return 0;
  if (!Number.isFinite(index) || index < 0) return 0;
  if (index >= total) return total - 1;
  return Math.floor(index);
}

export function stepQuestionPageIndex(current: number, delta: -1 | 1, total: number): number {
  if (!Number.isFinite(total) || total <= 1) return 0;
  const safeCurrent = clampQuestionPageIndex(current, total);
  return clampQuestionPageIndex(safeCurrent + delta, total);
}

export function isEditableTarget(target: unknown): boolean {
  if (!target || typeof target !== "object") return false;
  const el = target as {
    tagName?: unknown;
    isContentEditable?: unknown;
    getAttribute?: (name: string) => string | null;
    closest?: (selector: string) => unknown;
  };
  const tag = typeof el.tagName === "string" ? el.tagName.toUpperCase() : "";
  if (tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT") {
    return true;
  }
  if (el.isContentEditable === true) {
    return true;
  }
  if (typeof el.getAttribute === "function") {
    const ce = el.getAttribute("contenteditable");
    if (ce === "" || ce === "true" || ce === "plaintext-only") {
      return true;
    }
  }
  if (typeof el.closest === "function") {
    if (
      el.closest(
        'input, textarea, select, [contenteditable="true"], [contenteditable=""], [contenteditable="plaintext-only"]',
      )
    ) {
      return true;
    }
  }
  return false;
}

export function formatUserChoiceMessage(
  index: number,
  option: Pick<FloatingQuestionOption, "label" | "value">,
): string {
  const label = String(option.label ?? "").trim();
  if (!label) return "";
  const value = String(option.value ?? "").trim();
  const suffix = value && value !== label ? `（value=${value}）` : "";
  return `${USER_CHOICE_PREFIX}${index + 1} ${label}${suffix}`;
}

export function formatOtherNoteMessage(note: string): string {
  const trimmed = String(note ?? "").trim();
  if (!trimmed) return "";
  return `${OTHER_NOTE_PREFIX}${trimmed}`;
}

export type ParsedUserAnswer =
  | { kind: "choice"; text: string }
  | { kind: "note"; text: string }
  | { kind: "other"; text: string };

export function parseUserAnswerMessage(message: string | null | undefined): ParsedUserAnswer {
  const raw = String(message ?? "").trim();
  if (raw.startsWith(USER_CHOICE_PREFIX)) {
    return { kind: "choice", text: raw.slice(USER_CHOICE_PREFIX.length).trim() };
  }
  if (raw.startsWith(OTHER_NOTE_PREFIX)) {
    return { kind: "note", text: raw.slice(OTHER_NOTE_PREFIX.length).trim() };
  }
  return { kind: "other", text: raw };
}

function normalizeTone(raw: unknown): FloatingQuestionTone | undefined {
  if (raw === "default" || raw === "primary" || raw === "danger") {
    return raw;
  }
  return undefined;
}

export function normalizeDynamicQuestionInput(id: string, rawInput: unknown): FloatingQuestionItem {
  const rec =
    rawInput && typeof rawInput === "object" && !Array.isArray(rawInput)
      ? (rawInput as Record<string, unknown>)
      : {};

  const rawTitle =
    typeof rec.title === "string"
      ? rec.title.trim()
      : typeof rec.question === "string"
        ? rec.question.trim()
        : "";
  const title = rawTitle || DEFAULT_DYNAMIC_QUESTION_TITLE;

  const rawDesc =
    typeof rec.description === "string"
      ? rec.description.trim()
      : typeof rec.subtitle === "string"
        ? rec.subtitle.trim()
        : "";

  const rawOptions = Array.isArray(rec.options) ? rec.options : [];
  const options: FloatingQuestionOption[] = [];

  for (let i = 0; i < rawOptions.length && options.length < MAX_DYNAMIC_QUESTION_OPTIONS; i++) {
    const entry = rawOptions[i];
    if (typeof entry === "string") {
      const label = entry.trim();
      if (!label) continue;
      const optIdx = options.length + 1;
      options.push({
        id: `opt-${optIdx}`,
        label,
        value: label,
      });
    } else if (entry && typeof entry === "object" && !Array.isArray(entry)) {
      const obj = entry as Record<string, unknown>;
      const label = typeof obj.label === "string" ? obj.label.trim() : "";
      if (!label) continue;
      const optIdx = options.length + 1;
      const rawId = typeof obj.id === "string" ? obj.id.trim() : "";
      const rawVal = typeof obj.value === "string" ? obj.value.trim() : "";
      const rawOptDesc = typeof obj.description === "string" ? obj.description.trim() : "";
      const tone = normalizeTone(obj.tone);
      options.push({
        id: rawId || `opt-${optIdx}`,
        label,
        value: rawVal || label,
        ...(rawOptDesc ? { description: rawOptDesc } : {}),
        ...(tone ? { tone } : {}),
      });
    }
  }

  const explicitAllowCustom =
    typeof rec.allow_custom === "boolean"
      ? rec.allow_custom
      : typeof rec.allowCustom === "boolean"
        ? rec.allowCustom
        : true;

  const emptyFallback = options.length === 0;
  const allowCustom = emptyFallback ? true : explicitAllowCustom;
  const description = emptyFallback
    ? rawDesc
      ? `${rawDesc}（${EMPTY_OPTIONS_FALLBACK_HINT}）`
      : EMPTY_OPTIONS_FALLBACK_HINT
    : rawDesc || undefined;

  return {
    id,
    title,
    description,
    options,
    allowCustom,
    customPlaceholder: emptyFallback ? "请输入您的回复或处理意见…" : "其他补充…",
  };
}
