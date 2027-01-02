/** 从主 Bot 对话消息中提取 create_bot 成功创建的 Bot，供「打开新 Bot」按钮使用。 */

export type CreatedBotRef = { id: string; name: string };

const ID_RE = /Bot id[：:]\s*([A-Za-z0-9_.:-]+)/;

function outputText(value: unknown): string {
  if (typeof value === "string") return value;
  if (value == null) return "";
  try {
    return JSON.stringify(value);
  } catch {
    return "";
  }
}

function nameFromText(text: string): string {
  const m = text.match(/Bot[：:\s]+([^，,。\n]+)/);
  if (!m) return "";
  const name = m[1].trim();
  if (!name || name.startsWith("id")) return "";
  return name;
}

function idFromOutput(value: unknown): string {
  if (value && typeof value === "object") {
    const obj = value as Record<string, unknown>;
    const bot = obj.bot && typeof obj.bot === "object" ? (obj.bot as Record<string, unknown>) : null;
    const id = (bot && typeof bot.id === "string" && bot.id) || (typeof obj.id === "string" ? obj.id : "");
    if (id) return String(id).trim();
  }
  const text = outputText(value);
  const m = text.match(ID_RE);
  return m ? m[1].replace(/[。．.]+$/, "") : "";
}

function failed(block: any): boolean {
  const status = String(block?.status || "").toLowerCase();
  return status === "error" || status === "failed" || status === "running";
}

/** 同时适用于流式结束后重新载入的历史消息，以及整页刷新后从后端事件重建的历史消息。 */
export function createdBotsFromContent(content: unknown): CreatedBotRef[] {
  if (!Array.isArray(content)) return [];
  const found: CreatedBotRef[] = [];
  const seen = new Set<string>();
  for (const block of content) {
    if (!block || typeof block !== "object") continue;
    if ((block as any).type !== "tool") continue;
    if (String((block as any).toolName || "") !== "create_bot") continue;
    if (failed(block)) continue;
    const output = (block as any).toolOutput ?? (block as any).toolOutputPreview;
    const id = idFromOutput(output);
    if (!id || seen.has(id)) continue;
    seen.add(id);
    let name = "";
    if (output && typeof output === "object") {
      const bot = (output as any).bot;
      if (bot && typeof bot.name === "string") name = bot.name.trim();
    }
    if (!name) name = nameFromText(outputText(output));
    found.push({ id, name });
  }
  return found;
}

export function createdBotAvailability(
  bot: CreatedBotRef,
  bots: Array<{ agent_id?: string; name?: string }> | null | undefined,
): { available: boolean; name: string } {
  if (!Array.isArray(bots)) return { available: true, name: bot.name };
  const hit = bots.find((item) => item && item.agent_id === bot.id);
  if (!hit) return { available: false, name: bot.name };
  return { available: true, name: (hit.name || bot.name || "").trim() };
}
