export type UpdateFeedUrlValidationResult =
  | { ok: true; normalized: string }
  | { ok: false; error: string };

export const INVALID_UPDATE_FEED_URL_ERROR =
  "更新源地址格式无效，请填写以 http:// 或 https:// 开头的合法网址，或留空关闭";

export function validateUpdateFeedUrl(raw: unknown): UpdateFeedUrlValidationResult {
  const trimmed = typeof raw === "string" ? raw.trim() : raw == null ? "" : String(raw).trim();
  if (!trimmed) {
    return { ok: true, normalized: "" };
  }
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return { ok: false, error: INVALID_UPDATE_FEED_URL_ERROR };
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    return { ok: false, error: INVALID_UPDATE_FEED_URL_ERROR };
  }
  if (!parsed.hostname || !parsed.hostname.trim()) {
    return { ok: false, error: INVALID_UPDATE_FEED_URL_ERROR };
  }
  return { ok: true, normalized: trimmed };
}
