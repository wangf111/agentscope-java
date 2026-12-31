// 助手气泡去重与同轮合并（纯函数，便于单测）。
// 背景：工具调用进行中，思考/工具事件已落库，4 秒轮询会把本轮已落库的 assistant 渲染成历史气泡，
// 与底部仍在运行的 live 气泡重叠。这里只决定「哪些历史气泡不渲染」，不改动消息数据本身，
// 因此挂在该消息下的确认卡与 MCP App 仍按原消息渲染。

export type ChatMessageLike = {
  id?: unknown;
  role?: unknown;
  name?: unknown;
  content?: unknown;
  [key: string]: unknown;
};

export function isUserMessage(msg: ChatMessageLike | undefined | null): boolean {
  return Boolean(msg && (msg.role === "user" || msg.name === "user"));
}

function isAssistantMessage(msg: ChatMessageLike | undefined | null): boolean {
  return Boolean(msg) && !isUserMessage(msg);
}

function blocksOf(content: unknown): any[] {
  if (Array.isArray(content)) return content;
  if (typeof content === "string") return content ? [{ type: "text", text: content }] : [];
  return [];
}

function thinkingText(block: any): string {
  return block && typeof block === "object" && block.type === "thinking" ? String(block.thinking || "") : "";
}

function textOfBlock(block: any): string {
  if (typeof block === "string") return block;
  if (block && typeof block === "object" && block.type === "text") return String(block.text || "");
  return "";
}

/** 合并两段思考：相同或互相包含时只保留较长的一段，避免重复拼接。 */
export function mergeThinkingText(a: string, b: string): string {
  const left = String(a || "").trim();
  const right = String(b || "").trim();
  if (!left) return right;
  if (!right) return left;
  if (left === right || left.includes(right)) return left;
  if (right.includes(left)) return right;
  return left + "\n\n" + right;
}

function mergeText(a: string, b: string): string {
  if (!a) return b;
  if (!b) return a;
  if (a === b) return a;
  return a + "\n" + b;
}

function mergeAssistantPair(prev: ChatMessageLike, next: ChatMessageLike): ChatMessageLike {
  const prevBlocks = blocksOf(prev.content);
  const nextBlocks = blocksOf(next.content);
  let thinking = "";
  for (const block of [...prevBlocks, ...nextBlocks]) thinking = mergeThinkingText(thinking, thinkingText(block));
  const texts: string[] = [];
  for (const block of [...prevBlocks, ...nextBlocks]) {
    const text = textOfBlock(block);
    if (!text) continue;
    if (texts.length && texts[texts.length - 1] === text) continue;
    texts.push(text);
  }
  const merged: any[] = [];
  if (thinking) merged.push({ type: "thinking", thinking });
  if (texts.length) merged.push({ type: "text", text: texts.reduce((acc, item) => mergeText(acc, item), "") });
  const seenConfirm = new Map<string, number>();
  const seenTool = new Map<string, number>();
  for (const block of [...prevBlocks, ...nextBlocks]) {
    if (!block || typeof block !== "object") continue;
    if (block.type === "thinking" || block.type === "text") continue;
    if (block.type === "tool_confirmation" && block.toolUseId) {
      const key = String(block.toolUseId);
      if (seenConfirm.has(key)) {
        merged[seenConfirm.get(key)!] = block;
        continue;
      }
      seenConfirm.set(key, merged.length);
    }
    if (block.type === "tool" && block.toolUseId) {
      const key = String(block.toolUseId);
      if (seenTool.has(key)) {
        merged[seenTool.get(key)!] = block;
        continue;
      }
      seenTool.set(key, merged.length);
    }
    merged.push(block);
  }
  const startedAt = prev.started_at || prev.created_at || next.started_at || "";
  const endedAt = next.ended_at || next.created_at || prev.ended_at || prev.created_at || "";
  const startMs = Date.parse(String(startedAt || ""));
  const endMs = Date.parse(String(endedAt || ""));
  const durationMs =
    Number.isFinite(startMs) && Number.isFinite(endMs) && endMs >= startMs ? endMs - startMs : (next.durationMs ?? prev.durationMs ?? null);
  return { ...prev, content: merged, started_at: startedAt, ended_at: endedAt, created_at: endedAt || prev.created_at, durationMs };
}

/**
 * 防御性合并：同一轮（两条用户消息之间）连续的 assistant 消息合并为一条，
 * 顺序为 思考 → 正文 → 确认卡/工具等其它块。用户消息是轮次边界，不会跨轮合并。
 */
export function mergeConsecutiveAssistantMessages<T extends ChatMessageLike>(messages: T[]): T[] {
  const out: T[] = [];
  for (const msg of messages || []) {
    const prev = out[out.length - 1];
    if ((msg as { credentialBoundary?: boolean }).credentialBoundary || (prev as { credentialBoundary?: boolean } | undefined)?.credentialBoundary) {
      out.push(msg);
      continue;
    }
    if (prev && isAssistantMessage(prev) && isAssistantMessage(msg)) {
      out[out.length - 1] = mergeAssistantPair(prev, msg) as T;
      continue;
    }
    out.push(msg);
  }
  return out;
}

export type SuppressOptions = {
  /** 本轮是否仍在运行（或 live 气泡仍在显示本轮内容） */
  active: boolean;
  /** 本轮开始前已存在的消息 id；用于避免把上一轮已结束的助手消息误判为本轮 */
  baselineIds?: ReadonlySet<string> | null;
};

/**
 * 返回需要抑制「气泡本身」的历史消息下标集合：本轮仍在进行时，最后一条用户消息之后、
 * 且不在本轮开始前基线中的 assistant 消息。只影响气泡渲染，不影响确认卡与 MCP App。
 */
export function suppressedHistoryBubbleIndexes(
  messages: ChatMessageLike[],
  { active, baselineIds }: SuppressOptions,
): Set<number> {
  const suppressed = new Set<number>();
  if (!active || !Array.isArray(messages) || messages.length === 0) return suppressed;
  let lastUser = -1;
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    if (isUserMessage(messages[i])) {
      lastUser = i;
      break;
    }
  }
  // 本轮用户消息尚未进入列表（发送后、刷新前）：最后一条是上一轮的助手消息，不能抑制。
  if (lastUser < 0 || lastUser === messages.length - 1) return suppressed;
  for (let i = lastUser + 1; i < messages.length; i += 1) {
    const msg = messages[i];
    if (!isAssistantMessage(msg)) continue;
    const id = msg.id == null ? "" : String(msg.id);
    if (baselineIds && id && baselineIds.has(id)) continue;
    suppressed.add(i);
  }
  return suppressed;
}

export type LiveFallback = { thinking: string; text: string; tools: any[] };

/** 被抑制的本轮历史 assistant 中已落库的思考、正文与工具块，供 live 内容为空时兜底显示。 */
export function persistedCurrentTurnContent(messages: ChatMessageLike[], suppressed: ReadonlySet<number>): LiveFallback {
  let thinking = "";
  let text = "";
  const tools: any[] = [];
  for (const index of [...suppressed].sort((a, b) => a - b)) {
    for (const block of blocksOf(messages[index]?.content)) {
      const t = thinkingText(block);
      if (t) thinking = mergeThinkingText(thinking, t);
      const x = textOfBlock(block);
      if (x) text = mergeText(text, x);
      if (block && typeof block === "object" && block.type === "tool") tools.push(block);
    }
  }
  return { thinking, text, tools };
}

function summarizeJsonSnippet(raw: string): string {
  const unescaped = raw.replace(/\\"/g, '"');
  try {
    const data = JSON.parse(unescaped);
    if (data && typeof data === "object" && !Array.isArray(data)) {
      if (data.ok === false || data.error) {
        return "操作未执行：" + String(data.error || data.summary || "请检查后重试");
      }
      if (typeof data.summary === "string" && data.summary.trim() && !data.summary.trim().startsWith("{")) {
        return data.summary.trim();
      }
      if (data.tested === true || data.testStatus || data.testMessage) {
        const ok = data.ok === true || data.testStatus === "passed";
        const msg = typeof data.testMessage === "string" ? data.testMessage : "";
        return ok ? ("连通性测试通过" + (msg ? "，" + msg : "")) : ("连通性测试未通过" + (msg ? "：" + msg : ""));
      }
      if (typeof data.message === "string" && data.message.trim()) return data.message.trim();
      return "操作已完成";
    }
    if (Array.isArray(data)) return "共返回 " + data.length + " 条结果";
  } catch {
    return "操作已完成";
  }
  return "操作已完成";
}

/** 对话正文里若夹带工具 JSON（含被转义的 JSON 字符串），改写成自然语言，不把原始 JSON 展示给用户。 */
export function naturalizeAssistantText(text: string): string {
  const source = String(text || "");
  if (!source.includes("{")) return source;
  let out = "";
  let i = 0;
  while (i < source.length) {
    const start = source.indexOf("{", i);
    if (start < 0) {
      out += source.slice(i);
      break;
    }
    out += source.slice(i, start);
    let depth = 0;
    let end = -1;
    let inString = false;
    let escaped = false;
    for (let j = start; j < source.length; j += 1) {
      const ch = source[j];
      if (inString) {
        if (escaped) escaped = false;
        else if (ch === "\\") escaped = true;
        else if (ch === '"') inString = false;
        continue;
      }
      if (ch === '"') {
        inString = true;
        continue;
      }
      if (ch === "{") depth += 1;
      else if (ch === "}") {
        depth -= 1;
        if (depth === 0) {
          end = j;
          break;
        }
      }
    }
    if (end < 0) {
      out += source.slice(start);
      break;
    }
    const snippet = source.slice(start, end + 1);
    const looksJson = /"[^"]+"\s*:/.test(snippet) || /\\"[^"]+\\"\s*:/.test(snippet);
    out += looksJson ? summarizeJsonSnippet(snippet) : snippet;
    i = end + 1;
  }
  return out.replace(/"([^"]*(?:操作已完成|连通性测试|操作未执行)[^"]*)"/g, "$1");
}
