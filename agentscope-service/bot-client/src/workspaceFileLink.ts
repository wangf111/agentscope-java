const FILE_EXT = "xlsx|xls|csv|pdf|zip|docx|md|txt|json|py|js|ts|go|java|sh|yaml|yml|html|css";
const FILENAME_RE = new RegExp(`^[\\w\\u4e00-\\u9fff._-]+\\.(?:${FILE_EXT})$`, "i");
const FIND_RE = new RegExp(`\`([^\`]+\\.(?:${FILE_EXT}))\`|([\\w\\u4e00-\\u9fff._-]+\\.(?:${FILE_EXT}))`, "gi");

export type WorkspaceFilePart = { type: "text" | "file"; text: string };

export function isWorkspaceFilename(value: string): boolean {
  return FILENAME_RE.test(String(value || "").trim());
}

export function splitWorkspaceFilenames(text: string): WorkspaceFilePart[] {
  const src = String(text || "");
  const out: WorkspaceFilePart[] = [];
  const re = new RegExp(FIND_RE.source, "gi");
  let last = 0;
  let match: RegExpExecArray | null;
  while ((match = re.exec(src))) {
    if (match.index > last) out.push({ type: "text", text: src.slice(last, match.index) });
    const name = String(match[1] || match[2] || "").trim();
    if (isWorkspaceFilename(name)) out.push({ type: "file", text: name });
    else out.push({ type: "text", text: match[0] });
    last = match.index + match[0].length;
  }
  if (last < src.length) out.push({ type: "text", text: src.slice(last) });
  return out.length ? out : [{ type: "text", text: src }];
}

export function findArtifactForFilename(
  artifacts: Array<{ name?: string; path?: string }> | null | undefined,
  filename: string,
): { name?: string; path?: string } | null {
  const want = String(filename || "").trim();
  if (!want) return null;
  for (const item of artifacts || []) {
    const name = String(item?.name || "").trim();
    const path = String(item?.path || "").trim();
    if (name === want || path === want || path.endsWith("/" + want)) return item;
  }
  return null;
}

export async function downloadWorkspaceFile(agentId: string, path: string, filename: string, token: string | null) {
  const headers = new Headers();
  if (token) headers.set("Authorization", `Bearer ${token}`);
  const response = await fetch(`/api/plaza/bots/${encodeURIComponent(agentId)}/artifacts/content?path=${encodeURIComponent(path)}`, {
    headers,
  });
  if (response.status === 404) {
    const err = new Error("missing");
    (err as Error & { code?: string }).code = "missing";
    throw err;
  }
  if (!response.ok) throw new Error("download failed");
  const blob = await response.blob();
  const href = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = href;
  link.download = filename;
  link.click();
  URL.revokeObjectURL(href);
}
