export type UpdateFeedUrlValidationResult =
  | { ok: true; normalized: string }
  | { ok: false; error: string };

export const INVALID_UPDATE_FEED_URL_ERROR =
  "更新源地址格式无效，请填写以 http:// 或 https:// 开头的合法网址，或留空关闭";

export const INVALID_REMOTE_SERVER_URL_ERROR =
  "企业服务端地址格式无效，请填写以 http:// 或 https:// 开头的合法网址";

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

export function validateRemoteServerUrl(raw: unknown, allowEmpty = false): UpdateFeedUrlValidationResult {
  const trimmed = typeof raw === "string" ? raw.trim() : raw == null ? "" : String(raw).trim();
  if (!trimmed) {
    if (allowEmpty) return { ok: true, normalized: "" };
    return { ok: false, error: "请填写企业服务端地址（例如 https://harness.example.internal）" };
  }
  let parsed: URL;
  try {
    parsed = new URL(trimmed);
  } catch {
    return { ok: false, error: INVALID_REMOTE_SERVER_URL_ERROR };
  }
  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    return { ok: false, error: INVALID_REMOTE_SERVER_URL_ERROR };
  }
  if (!parsed.hostname || !parsed.hostname.trim()) {
    return { ok: false, error: INVALID_REMOTE_SERVER_URL_ERROR };
  }
  return { ok: true, normalized: trimmed };
}
