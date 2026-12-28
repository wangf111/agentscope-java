/** /compress 命令识别与中文反馈格式化（纯函数，便于单测）。 */

export function isCompressCommand(text: string, hasUploads: boolean): boolean {
  return !hasUploads && String(text || "").trim().toLowerCase() === "/compress";
}

export type CompressFeedback = { tone: "success" | "info" | "error"; title: string; detail: string };

function toCount(value: unknown): number | null {
  if (value === null || value === undefined || value === "") return null;
  const n = Number(value);
  return Number.isFinite(n) && n >= 0 ? Math.round(n) : null;
}

/** 将压缩接口返回格式化为清晰中文反馈；不回显内部 ID、英文内部 detail 或堆栈。 */
export function formatCompressFeedback(result: any): CompressFeedback {
  const src =
    result && typeof result === "object" && result.compress && typeof result.compress === "object"
      ? result.compress
      : result;
  const status = String(src?.status || "").toLowerCase();
  const beforeMessages = toCount(src?.beforeMessages);
  const afterMessages = toCount(src?.afterMessages);
  const beforeChars = toCount(src?.beforeChars);
  const afterChars = toCount(src?.afterChars);

  if (status === "compacted") {
    const parts: string[] = [];
    if (beforeMessages !== null && afterMessages !== null) {
      parts.push("消息 " + beforeMessages + " → " + afterMessages + " 条");
    }
    if (beforeChars !== null && afterChars !== null) {
      const freed = Math.max(0, beforeChars - afterChars);
      parts.push("字符 " + beforeChars + " → " + afterChars + "（释放 " + freed + " 字符）");
    }
    return { tone: "success", title: "上下文压缩完成", detail: parts.join("，") || "已完成上下文压缩。" };
  }
  if (status === "skipped") {
    const detail =
      beforeMessages !== null && beforeMessages > 0
        ? "当前消息数较少（" + beforeMessages + " 条），暂不需要压缩。"
        : "当前上下文较短，暂不需要压缩。";
    return { tone: "info", title: "当前上下文无需压缩", detail };
  }
  if (status === "busy") {
    return { tone: "info", title: "会话正在回复中", detail: "请等待当前回复完成后再执行 /compress。" };
  }
  return { tone: "error", title: "上下文压缩失败", detail: "暂时无法完成压缩，请稍后重试。" };
}
