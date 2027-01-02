export type LibrarySource = "产出" | "聊天上传" | "链接";

export type LibraryFileItem = {
  key: string;
  name: string;
  path: string;
  source: LibrarySource;
  size?: number;
  sha256?: string;
  updated_at?: number;
};

export type LibraryLinkItem = {
  key: string;
  source: "链接";
  title: string;
  url: string;
  fromMessageId?: string;
};

const URL_RE = /https?:\/\/[^\s<>"')\]]+/gi;

export function fileNameOf(path: string): string {
  const cleaned = String(path || "").replace(/\\/g, "/");
  const parts = cleaned.split("/").filter(Boolean);
  return parts[parts.length - 1] || cleaned;
}

export function isInboxPath(path: string): boolean {
  const p = String(path || "").replace(/\\/g, "/");
  return p === "inbox" || p.startsWith("inbox/");
}

export function librarySourceOfPath(path: string): Exclude<LibrarySource, "链接"> {
  return isInboxPath(path) ? "聊天上传" : "产出";
}

export function isImagePath(path: string): boolean {
  return /\.(png|jpe?g|gif|webp|bmp|svg)$/i.test(String(path || ""));
}

export function buildLibraryFiles(
  artifacts: Array<{ name?: string; path?: string; size?: number; sha256?: string; updated_at?: number }> | null | undefined,
  removed: string[] = [],
): LibraryFileItem[] {
  const removedSet = new Set((removed || []).map((x) => String(x)));
  const out: LibraryFileItem[] = [];
  for (const item of artifacts || []) {
    const path = String(item?.path || "").trim();
    if (!path || removedSet.has(path)) continue;
    out.push({
      key: "file:" + path,
      name: String(item?.name || fileNameOf(path)),
      path,
      source: librarySourceOfPath(path),
      size: typeof item?.size === "number" ? item.size : undefined,
      sha256: item?.sha256 ? String(item.sha256) : undefined,
      updated_at: typeof item?.updated_at === "number" ? item.updated_at : undefined,
    });
  }
  return out;
}

export function extractChatLinks(
  messages: Array<{ id?: string; role?: string; text?: string; content?: string }> | null | undefined,
): LibraryLinkItem[] {
  const seen = new Set<string>();
  const out: LibraryLinkItem[] = [];
  for (const msg of messages || []) {
    const text = String(msg?.text ?? msg?.content ?? "");
    if (!text) continue;
    const re = new RegExp(URL_RE.source, "gi");
    let match: RegExpExecArray | null;
    while ((match = re.exec(text))) {
      let url = String(match[0] || "");
      url = url.replace(/[.,;:!?)]+$/g, "");
      if (!url || seen.has(url)) continue;
      seen.add(url);
      out.push({
        key: "link:" + url,
        source: "链接",
        title: url,
        url,
        fromMessageId: msg?.id ? String(msg.id) : undefined,
      });
    }
  }
  return out;
}

export function filterLibraryItems<T extends { name?: string; path?: string; title?: string; url?: string; source?: string }>(
  items: T[],
  query: string,
): T[] {
  const q = String(query || "").trim().toLowerCase();
  if (!q) return items;
  return items.filter((item) => {
    const hay = [item.name, item.path, item.title, item.url, item.source]
      .map((x) => String(x || "").toLowerCase())
      .join("\n");
    return hay.includes(q);
  });
}

export function shareLibraryPath(agentId: string, path: string): string {
  const origin = typeof window !== "undefined" ? window.location.origin : "";
  return (
    origin +
    "/api/plaza/bots/" +
    encodeURIComponent(agentId) +
    "/artifacts/content?path=" +
    encodeURIComponent(path)
  );
}

export function sortLibraryFiles(items: LibraryFileItem[], stars: string[]): LibraryFileItem[] {
  const starSet = new Set(stars || []);
  return [...items].sort((a, b) => {
    const as = starSet.has(a.path) ? 0 : 1;
    const bs = starSet.has(b.path) ? 0 : 1;
    if (as !== bs) return as - bs;
    return a.name.localeCompare(b.name, "zh");
  });
}
