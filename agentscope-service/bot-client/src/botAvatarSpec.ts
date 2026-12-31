export const BOT_AVATAR_SHAPES = [
  "circle",
  "bean",
  "squircle",
  "diamond",
  "tablet",
  "hex",
  "pentagon",
  "oval",
  "pill",
  "play",
  "badge",
  "star",
  "gem",
] as const;

export type BotAvatarShape = (typeof BOT_AVATAR_SHAPES)[number];

export const BOT_AVATAR_COLORS = [
  "#111111",
  "#8b5a2b",
  "#ef4444",
  "#f97316",
  "#f59e0b",
  "#22c55e",
  "#14b8a6",
  "#3b82f6",
  "#8b5cf6",
  "#ec4899",
  "#9ca3af",
] as const;

export type BotAvatarSpec = {
  shape: BotAvatarShape;
  color: string;
};

const TOKEN_PREFIX = "botface:v1:";

const SHAPE_PATHS: Record<BotAvatarShape, string> = {
  circle: "M32 6a26 26 0 1 1 0 52 26 26 0 1 1 0-52Z",
  bean: "M18 14c10-10 28-8 34 4 6 11 4 28-8 36-12 8-28 4-34-8-6-12-2-24 8-32Z",
  squircle: "M18 8h28c8 0 14 6 14 14v20c0 8-6 14-14 14H18C10 56 4 50 4 42V22C4 14 10 8 18 8Z",
  diamond: "M32 5 58 32 32 59 6 32 32 5Z",
  tablet: "M14 12h36c7 0 12 5 12 12v16c0 7-5 12-12 12H14C7 52 2 47 2 40V24c0-7 5-12 12-12Z",
  hex: "M32 5 56 18v28L32 59 8 46V18L32 5Z",
  pentagon: "M32 6 58 24 48 56H16L6 24 32 6Z",
  oval: "M32 8c16 0 26 10 26 24s-10 24-26 24S6 46 6 32 16 8 32 8Z",
  pill: "M20 14h24c10 0 16 8 16 18s-6 18-16 18H20C10 50 4 42 4 32s6-18 16-18Z",
  play: "M16 10c2-2 6-2 8 0l28 18c4 3 4 9 0 12L24 58c-4 2-10-1-10-6V16c0-3 0-5 2-6Z",
  badge: "M32 6 54 16v18c0 14-10 22-22 26C20 56 10 48 10 34V16L32 6Z",
  star: "M32 5 39 24h20l-16 12 6 20-17-12-17 12 6-20L5 24h20L32 5Z",
  gem: "M20 8h24l14 16-26 34L6 24 20 8Z",
};

export function isBotAvatarShape(value: string): value is BotAvatarShape {
  return (BOT_AVATAR_SHAPES as readonly string[]).includes(value);
}

export function encodeBotAvatar(spec: BotAvatarSpec): string {
  return `${TOKEN_PREFIX}${spec.shape}:${spec.color}`;
}

export function parseBotAvatar(url?: string | null): BotAvatarSpec | null {
  const raw = (url || "").trim();
  if (!raw.startsWith(TOKEN_PREFIX)) return null;
  const [, , shape, color] = raw.split(":");
  if (!isBotAvatarShape(shape) || !/^#[0-9a-fA-F]{6}$/.test(color || "")) return null;
  return { shape, color };
}

export function isLegacyLetterAvatar(url?: string | null): boolean {
  const raw = url || "";
  return raw.includes("<text") || raw.includes("%3Ctext");
}

export function isImageAvatar(url?: string | null): boolean {
  const raw = (url || "").trim();
  if (!raw || parseBotAvatar(raw) || isLegacyLetterAvatar(raw)) return false;
  return /^(https?:|data:image\/|\/)/i.test(raw);
}

function hashName(name: string): number {
  let hash = 0;
  for (const char of name || "Bot") hash = (hash * 31 + char.charCodeAt(0)) >>> 0;
  return hash;
}

export function defaultBotAvatar(name: string): BotAvatarSpec {
  const hash = hashName(name);
  return {
    shape: BOT_AVATAR_SHAPES[hash % BOT_AVATAR_SHAPES.length],
    color: BOT_AVATAR_COLORS[hash % BOT_AVATAR_COLORS.length],
  };
}

export function resolveBotAvatar(name: string, url?: string | null): BotAvatarSpec | { image: string } {
  const parsed = parseBotAvatar(url);
  if (parsed) return parsed;
  if (isImageAvatar(url)) return { image: url!.trim() };
  return defaultBotAvatar(name);
}

export function randomBotAvatar(): BotAvatarSpec {
  return {
    shape: BOT_AVATAR_SHAPES[Math.floor(Math.random() * BOT_AVATAR_SHAPES.length)],
    color: BOT_AVATAR_COLORS[Math.floor(Math.random() * BOT_AVATAR_COLORS.length)],
  };
}

export function botAvatarSvg(spec: BotAvatarSpec, size = 64): string {
  const path = SHAPE_PATHS[spec.shape];
  return `<svg xmlns="http://www.w3.org/2000/svg" width="${size}" height="${size}" viewBox="0 0 64 64" aria-hidden="true"><path d="${path}" fill="${spec.color}"/><ellipse cx="25" cy="30" rx="4.2" ry="7.2" fill="#fff"/><ellipse cx="39" cy="30" rx="4.2" ry="7.2" fill="#fff"/></svg>`;
}

export function botAvatarDataUri(spec: BotAvatarSpec): string {
  return `data:image/svg+xml;charset=utf-8,${encodeURIComponent(botAvatarSvg(spec, 128))}`;
}
