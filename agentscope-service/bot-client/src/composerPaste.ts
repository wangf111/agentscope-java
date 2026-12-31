/** Collect files from a paste event so Chat can upload screenshots like attachments. */

const MAX_UPLOAD_BYTES = 20 * 1024 * 1024;

export function clipboardUploadFiles(data: DataTransfer | null | undefined): File[] {
  if (!data) return [];
  const collected: File[] = [];
  if (data.files?.length) {
    collected.push(...Array.from(data.files));
  } else {
    for (const item of Array.from(data.items || [])) {
      if (item.kind !== "file") continue;
      const file = item.getAsFile();
      if (file) collected.push(file);
    }
  }
  return collected.map((file, index) => namedPasteFile(file, index));
}

export function namedPasteFile(file: File, index = 0): File {
  const name = String(file.name || "").trim();
  if (name && name !== "blob") return file;
  const ext = extensionForType(file.type) || "png";
  const next = index === 0 ? `粘贴图片.${ext}` : `粘贴图片-${index + 1}.${ext}`;
  return new File([file], next, { type: file.type || `image/${ext}` });
}

export function uploadTooLarge(file: File): boolean {
  return file.size > MAX_UPLOAD_BYTES;
}

export function uploadErrorMessage(error: unknown): string {
  const raw = error instanceof Error ? error.message : String(error || "");
  const text = raw.trim();
  if (!text || text === "not found" || text.includes('"error":"not found"') || text.includes("HTTP 404")) {
    return "上传失败，请重试";
  }
  return text;
}

function extensionForType(type: string): string {
  const value = String(type || "").toLowerCase();
  if (value === "image/jpeg") return "jpg";
  if (value === "image/webp") return "webp";
  if (value === "image/gif") return "gif";
  if (value === "image/png") return "png";
  if (value.startsWith("image/")) return value.slice("image/".length) || "png";
  return "";
}
