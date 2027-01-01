import { stripInjectedMemoryContext } from "./memory-text.ts";

const FILE_HINT_RE =
  /(?:\n\n)?请处理工作区文件：\n((?:inbox\/[^\n]+\n?)+)交付结果请写到 outbox\/。\s*$/;

export function buildFileHint(paths: string[]): string {
  if (!paths.length) return "";
  return `\n\n请处理工作区文件：\n${paths.join("\n")}\n交付结果请写到 outbox/。`;
}

export function fileNameFromPath(path: string): string {
  const cleaned = String(path || "").replace(/\\/g, "/").trim();
  const parts = cleaned.split("/").filter(Boolean);
  return parts[parts.length - 1] || cleaned;
}

export function visibleUserMessage(text: unknown): { text: string; files: string[] } {
  const raw = stripInjectedMemoryContext(text);
  const match = raw.match(FILE_HINT_RE);
  if (!match) return { text: raw, files: [] };
  const files = match[1]
    .split("\n")
    .map((line) => fileNameFromPath(line))
    .filter(Boolean);
  const visible = raw.slice(0, match.index).trim();
  return { text: visible, files };
}

export function visibleUserPreview(text: unknown): string {
  const visible = visibleUserMessage(text);
  if (visible.text && visible.files.length) {
    return `${visible.text}（附件：${visible.files.join("、")}）`;
  }
  if (visible.files.length) return `附件：${visible.files.join("、")}`;
  return visible.text;
}


const INTERNAL_WAKE_RE =
  /^(?:\[系统回传[·\s]*后台协作完成\]|\[DELEGATION_WAKE\]|\[后台协作完成\])/;

export function isInternalWakeMessage(text: unknown): boolean {
  const raw = stripInjectedMemoryContext(text).trim();
  if (!raw) return false;
  return INTERNAL_WAKE_RE.test(raw);
}
