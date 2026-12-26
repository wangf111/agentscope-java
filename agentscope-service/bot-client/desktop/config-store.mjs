import fs from "node:fs";
import path from "node:path";

export const APP_DISPLAY_NAME = "华大智能体工作台";
export const MIN_WINDOW_WIDTH = 960;
export const MIN_WINDOW_HEIGHT = 640;

export const DEFAULT_CONFIG = Object.freeze({
  mode: "embedded",
  remoteUrl: "",
  backendServiceUrl: "",
  updateFeedUrl: "",
  allowInsecureIntranetUpdate: true,
  minimizeToTray: true,
  windowBounds: {
    width: 1280,
    height: 840,
    x: null,
    y: null,
    maximized: false,
  },
});

const ALLOWED_KEYS = new Set(Object.keys(DEFAULT_CONFIG));

function isPrivateIpv4(hostname) {
  const m = /^(\d{1,3})\.(\d{1,3})\.(\d{1,3})\.(\d{1,3})$/.exec(hostname);
  if (!m) return false;
  const [a, b, c, d] = m.slice(1).map((n) => Number(n));
  if ([a, b, c, d].some((n) => n < 0 || n > 255)) return false;
  if (a === 127 || a === 10) return true;
  if (a === 192 && b === 168) return true;
  if (a === 172 && b >= 16 && b <= 31) return true;
  return false;
}

export const INVALID_UPDATE_FEED_URL_ERROR =
  "更新源地址格式无效，请填写以 http:// 或 https:// 开头的合法网址，或留空关闭";

export function validateUpdateFeedUrl(rawUrl) {
  const trimmed = typeof rawUrl === "string" ? rawUrl.trim() : rawUrl == null ? "" : String(rawUrl).trim();
  if (!trimmed) {
    return { ok: true, normalized: "" };
  }
  let parsed;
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

export function isAllowedHttpOrHttpsUrl(rawUrl, { allowInsecureIntranet = true } = {}) {
  const trimmed = String(rawUrl || "").trim();
  if (!trimmed) return false;
  let parsed;
  try {
    parsed = new URL(trimmed);
  } catch {
    return false;
  }
  if (parsed.protocol === "https:") return true;
  if (parsed.protocol !== "http:") return false;
  if (!allowInsecureIntranet) return false;
  const host = parsed.hostname.toLowerCase();
  if (host === "localhost" || host === "::1" || host === "[::1]") return true;
  if (isPrivateIpv4(host)) return true;
  if (host.endsWith(".local") || host.endsWith(".internal") || host.endsWith(".lan")) return true;
  return false;
}

export function sanitizeWindowBounds(bounds, displays = []) {
  const base = DEFAULT_CONFIG.windowBounds;
  const src = bounds && typeof bounds === "object" ? bounds : {};
  const width = Number.isFinite(Number(src.width))
    ? Math.max(MIN_WINDOW_WIDTH, Math.min(3840, Math.round(Number(src.width))))
    : base.width;
  const height = Number.isFinite(Number(src.height))
    ? Math.max(MIN_WINDOW_HEIGHT, Math.min(2160, Math.round(Number(src.height))))
    : base.height;
  let x = src.x !== null && src.x !== undefined && Number.isFinite(Number(src.x)) ? Math.round(Number(src.x)) : null;
  let y = src.y !== null && src.y !== undefined && Number.isFinite(Number(src.y)) ? Math.round(Number(src.y)) : null;
  const maximized = Boolean(src.maximized);

  if (x !== null && y !== null && Array.isArray(displays) && displays.length > 0) {
    const visible = displays.some((display) => {
      const area = display?.workArea || display;
      if (!area || !Number.isFinite(area.width) || !Number.isFinite(area.height)) return false;
      const ax = Number(area.x || 0);
      const ay = Number(area.y || 0);
      const overlapX = Math.min(x + width, ax + area.width) - Math.max(x, ax);
      const overlapY = Math.min(y + height, ay + area.height) - Math.max(y, ay);
      return overlapX >= 120 && overlapY >= 80;
    });
    if (!visible) {
      x = null;
      y = null;
    }
  }

  return { width, height, x, y, maximized };
}

export function sanitizeConfigPatch(current, patch, displays = []) {
  const next = {
    ...DEFAULT_CONFIG,
    ...(current && typeof current === "object" ? current : {}),
    windowBounds: {
      ...DEFAULT_CONFIG.windowBounds,
      ...(current?.windowBounds && typeof current.windowBounds === "object" ? current.windowBounds : {}),
    },
  };

  if (patch && typeof patch === "object") {
    for (const [key, value] of Object.entries(patch)) {
      if (!ALLOWED_KEYS.has(key)) continue;
      if (key === "mode") {
        next.mode = value === "remote" ? "remote" : "embedded";
      } else if (key === "remoteUrl" || key === "backendServiceUrl" || key === "updateFeedUrl") {
        next[key] = typeof value === "string" ? value.trim() : "";
      } else if (key === "allowInsecureIntranetUpdate" || key === "minimizeToTray") {
        next[key] = Boolean(value);
      } else if (key === "windowBounds") {
        next.windowBounds = sanitizeWindowBounds({ ...next.windowBounds, ...(value || {}) }, displays);
      }
    }
  }

  next.windowBounds = sanitizeWindowBounds(next.windowBounds, displays);
  return next;
}

export function createConfigStore(configPath) {
  function load(displays = []) {
    try {
      const raw = fs.readFileSync(configPath, "utf8");
      const parsed = JSON.parse(raw);
      return sanitizeConfigPatch(DEFAULT_CONFIG, parsed, displays);
    } catch {
      return sanitizeConfigPatch(DEFAULT_CONFIG, {}, displays);
    }
  }

  function save(patch, displays = []) {
    if (patch && typeof patch === "object" && Object.prototype.hasOwnProperty.call(patch, "updateFeedUrl")) {
      const check = validateUpdateFeedUrl(patch.updateFeedUrl);
      if (!check.ok) {
        throw new Error(check.error);
      }
    }
    const current = load(displays);
    const merged = sanitizeConfigPatch(current, patch, displays);
    const dir = path.dirname(configPath);
    fs.mkdirSync(dir, { recursive: true });
    const tmpPath = `${configPath}.${process.pid}.${Date.now()}.tmp`;
    fs.writeFileSync(tmpPath, JSON.stringify(merged, null, 2) + "\n", "utf8");
    fs.renameSync(tmpPath, configPath);
    return merged;
  }

  function reset() {
    const fresh = sanitizeConfigPatch(DEFAULT_CONFIG, {});
    const dir = path.dirname(configPath);
    fs.mkdirSync(dir, { recursive: true });
    fs.writeFileSync(configPath, JSON.stringify(fresh, null, 2) + "\n", "utf8");
    return fresh;
  }

  return { configPath, load, save, reset };
}
