/** 一轮对话的总耗时：从用户发问到 Bot 给出最终回复。 */

export function parseTimeMs(value: unknown): number | null {
  if (typeof value === "number" && Number.isFinite(value)) return value;
  const text = String(value || "").trim();
  if (!text) return null;
  const parsed = Date.parse(text);
  return Number.isFinite(parsed) ? parsed : null;
}

export function durationBetweenMs(startedAt: unknown, endedAt: unknown): number | null {
  const start = parseTimeMs(startedAt);
  const end = parseTimeMs(endedAt);
  if (start == null || end == null) return null;
  const diff = end - start;
  return diff >= 0 ? diff : null;
}

export function formatTurnDuration(durationMs: number | null | undefined): string {
  if (typeof durationMs !== "number" || !Number.isFinite(durationMs) || durationMs < 0) return "";
  const totalSeconds = durationMs > 0 && durationMs < 1000 ? 1 : Math.max(0, Math.round(durationMs / 1000));
  if (totalSeconds < 60) return `${totalSeconds}秒`;
  const minutes = Math.floor(totalSeconds / 60);
  const seconds = totalSeconds % 60;
  return seconds ? `${minutes}分${seconds}秒` : `${minutes}分`;
}

export function turnDurationLabel(durationMs: number | null | undefined, running = false): string {
  const text = formatTurnDuration(durationMs);
  if (!text) return "";
  return running ? `已用时 ${text}` : `用时 ${text}`;
}

export function liveTurnDurationMs(startedAt: unknown, nowMs = Date.now()): number | null {
  const start = parseTimeMs(startedAt);
  if (start == null) return null;
  const diff = nowMs - start;
  return diff >= 0 ? diff : 0;
}

export function lastUserStartedAt(messages: Array<{ role?: unknown; name?: unknown; created_at?: unknown }>): string {
  for (let i = (messages || []).length - 1; i >= 0; i -= 1) {
    const msg = messages[i];
    if (msg && (msg.role === "user" || msg.name === "user") && msg.created_at) {
      return String(msg.created_at);
    }
  }
  return "";
}
