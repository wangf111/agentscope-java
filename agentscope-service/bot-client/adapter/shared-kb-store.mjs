import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";

export const ALLOWED_KB_EXTENSIONS = new Set([".md", ".txt", ".json", ".csv", ".yaml", ".yml"]);
export const MAX_KB_DOC_BYTES = 5 * 1024 * 1024; // 5 MB
export const MAX_KB_INJECT_CHARS = 3000;
export const MAX_KB_PG_CONTENT_CHARS = 262_144; // 256K chars synced to control-plane PG (cp.plaza_kv)

export function prepareSharedKbContentText(text, maxChars = MAX_KB_PG_CONTENT_CHARS) {
  const raw = String(text || "");
  if (!raw || raw.includes("\u0000")) return "";
  const cap = Math.max(1024, Number(maxChars) || MAX_KB_PG_CONTENT_CHARS);
  return raw.length > cap ? raw.slice(0, cap) : raw;
}
const SAFE_STORAGE_KEY_RE = /^[A-Za-z0-9][A-Za-z0-9._-]{1,180}$/;

export function resolveSharedKbRoot(dataDir) {
  const base = dataDir || process.env.BOT_DATA_DIR || path.resolve(process.cwd(), ".bot-data");
  return path.resolve(base, "shared-knowledge");
}

function assertSafeOriginalName(rawName) {
  const name = String(rawName || "").trim();
  if (!name || name.includes("..") || name.includes("/") || name.includes("\\")) {
    const err = new Error("非法文件名（禁止路径穿越）");
    err.status = 400;
    throw err;
  }
  const base = path.basename(name);
  if (!base || base === "." || base === "..") {
    const err = new Error("非法文件名");
    err.status = 400;
    throw err;
  }
  const ext = path.extname(base).toLowerCase();
  if (!ALLOWED_KB_EXTENSIONS.has(ext)) {
    const err = new Error("不支持的文件格式，仅支持 .md、.txt、.json、.csv、.yaml、.yml");
    err.status = 400;
    throw err;
  }
  return { originalName: base, ext };
}

export function validateSharedKbDocument({ originalName, contentBuffer }) {
  const { originalName: safeName, ext } = assertSafeOriginalName(originalName);
  const buf = Buffer.isBuffer(contentBuffer) ? contentBuffer : Buffer.from(contentBuffer || "");
  if (buf.length > MAX_KB_DOC_BYTES) {
    const err = new Error("单文件体积超过 5 MB 上限");
    err.status = 400;
    throw err;
  }
  // Reject binary spoofing: any NUL byte (0x00)
  if (buf.includes(0x00)) {
    const err = new Error("检测到二进制文件内容（含 NUL 字节），仅允许上传合法 UTF-8 纯文本文档");
    err.status = 400;
    throw err;
  }
  // Reject invalid UTF-8 byte sequences
  let text = "";
  try {
    text = new TextDecoder("utf-8", { fatal: true }).decode(buf);
  } catch {
    const err = new Error("文件不是合法的 UTF-8 文本编码，已拒绝上传");
    err.status = 400;
    throw err;
  }
  const sha256 = crypto.createHash("sha256").update(buf).digest("hex");
  return {
    originalName: safeName,
    ext,
    sizeBytes: buf.length,
    sha256,
    text,
    buffer: buf,
  };
}

function resolveSafeFilePath(dataDir, storageKey) {
  const key = String(storageKey || "").trim();
  if (!SAFE_STORAGE_KEY_RE.test(key) || key.includes("..")) {
    const err = new Error("非法存储键（路径穿越拦截）");
    err.status = 400;
    throw err;
  }
  const root = resolveSharedKbRoot(dataDir);
  const target = path.resolve(root, key);
  if (!target.startsWith(root + path.sep)) {
    const err = new Error("非法文件路径（超出资料库根目录边界）");
    err.status = 400;
    throw err;
  }
  return { root, target, key };
}

export function saveSharedKbFile({ dataDir, kbId, originalName, contentBuffer }) {
  const validated = validateSharedKbDocument({ originalName, contentBuffer });
  const kbPrefix = String(kbId || "kb").replace(/[^A-Za-z0-9_-]/g, "").slice(0, 24) || "kb";
  const rand = crypto.randomBytes(6).toString("hex");
  const storageKey = `${kbPrefix}_${Date.now()}_${rand}${validated.ext}`;
  const { root, target } = resolveSafeFilePath(dataDir, storageKey);
  fs.mkdirSync(root, { recursive: true });
  fs.writeFileSync(target, validated.buffer);
  return {
    originalName: validated.originalName,
    storageKey,
    sizeBytes: validated.sizeBytes,
    sha256: validated.sha256,
    contentText: prepareSharedKbContentText(validated.text),
  };
}

export function readSharedKbFile({ dataDir, storageKey }) {
  const { target } = resolveSafeFilePath(dataDir, storageKey);
  if (!fs.existsSync(target)) {
    const err = new Error("文档文件不存在或已被清理");
    err.status = 404;
    throw err;
  }
  return fs.readFileSync(target, "utf8");
}

export function deleteSharedKbFile({ dataDir, storageKey }) {
  try {
    const { target } = resolveSafeFilePath(dataDir, storageKey);
    if (fs.existsSync(target)) {
      fs.unlinkSync(target);
      return true;
    }
  } catch {
    // Ignore invalid key or already deleted file during cleanup
  }
  return false;
}

function tokenizeQuery(query) {
  const raw = String(query || "").toLowerCase().trim();
  if (!raw) return [];
  const tokens = new Set();
  // Latin / numeric words (>=2 chars)
  for (const m of raw.matchAll(/[a-z0-9_.-]{2,}/g)) {
    tokens.add(m[0]);
  }
  // CJK sequences -> 2-grams (or single char if length 1)
  for (const m of raw.matchAll(/[\u4e00-\u9fff]+/g)) {
    const seq = m[0];
    if (seq.length === 1) {
      tokens.add(seq);
    } else {
      for (let i = 0; i < seq.length - 1; i += 1) {
        tokens.add(seq.slice(i, i + 2));
      }
      if (seq.length <= 6) tokens.add(seq);
    }
  }
  return [...tokens];
}

function splitIntoChunks(text, chunkSize = 500) {
  const normalized = String(text || "").replace(/\r\n/g, "\n").trim();
  if (!normalized) return [];
  const paras = normalized.split(/\n{2,}/).map((p) => p.trim()).filter(Boolean);
  const chunks = [];
  let buf = "";
  for (const p of paras) {
    if (p.length > chunkSize) {
      if (buf) {
        chunks.push(buf);
        buf = "";
      }
      for (let i = 0; i < p.length; i += chunkSize) {
        chunks.push(p.slice(i, i + chunkSize));
      }
    } else if (buf.length + p.length + 2 <= chunkSize) {
      buf = buf ? `${buf}\n\n${p}` : p;
    } else {
      if (buf) chunks.push(buf);
      buf = p;
    }
  }
  if (buf) chunks.push(buf);
  return chunks;
}

export function extractRelevantSnippets({ queryText, docs, maxChars = MAX_KB_INJECT_CHARS, topK = 5 }) {
  if (!Array.isArray(docs) || docs.length === 0) return "";
  const cap = Math.max(200, Math.min(Number(maxChars) || MAX_KB_INJECT_CHARS, MAX_KB_INJECT_CHARS));
  const tokens = tokenizeQuery(queryText);

  const scored = [];
  let order = 0;
  for (const doc of docs) {
    const kbName = String(doc.kbName || "共享资料库").trim();
    const fileName = String(doc.originalName || "文档").trim();
    const chunks = splitIntoChunks(doc.content || "", 520);
    for (const chunk of chunks) {
      const lower = chunk.toLowerCase();
      let score = 0;
      for (const tok of tokens) {
        if (lower.includes(tok)) {
          score += tok.length >= 2 ? 2 : 1;
        }
      }
      scored.push({ kbName, fileName, chunk, score, order: order++ });
    }
  }
  if (!scored.length) return "";

  const matched = scored.filter((c) => c.score > 0).sort((a, b) => b.score - a.score || a.order - b.order);
  const picked = (matched.length > 0 ? matched : scored).slice(0, topK);

  const header = "【已挂载共享资料库参考片段】\n";
  let out = header;
  let count = 0;
  for (const item of picked) {
    const blockPrefix = `[来源：${item.kbName} / ${item.fileName}]\n`;
    const sep = count > 0 ? "\n\n" : "";
    const remaining = cap - out.length - sep.length - blockPrefix.length;
    if (remaining <= 40) break;
    let body = item.chunk;
    if (body.length > remaining) {
      body = body.slice(0, Math.max(0, remaining - 1)) + "…";
    }
    out += sep + blockPrefix + body;
    count += 1;
    if (out.length >= cap) break;
  }
  if (count === 0) return "";
  return out.length > cap ? out.slice(0, cap) : out;
}

export async function injectSharedKnowledgeContextForTurn({
  controlClient,
  dataDir,
  user,
  agentId,
  queryText,
  text,
  maxChars = MAX_KB_INJECT_CHARS,
}) {
  if (!controlClient || !user?.id || !agentId) return text;
  try {
    const resp = await controlClient.listBotSharedKBs(agentId, user.id, { includeDocs: true });
    const bindings = Array.isArray(resp?.items) ? resp.items : [];
    if (!bindings.length) return text;

    const docs = [];
    for (const b of bindings) {
      const kb = b?.kb;
      if (!kb || kb.status === "disabled") continue;
      const kbDocs = Array.isArray(kb.documents) ? kb.documents : [];
      for (const d of kbDocs) {
        if (!d?.storageKey) continue;
        try {
          const content = readSharedKbFile({ dataDir, storageKey: d.storageKey });
          if (content && content.trim()) {
            docs.push({
              kbId: kb.id,
              kbName: kb.name,
              originalName: d.originalName,
              content,
            });
          }
        } catch {
          // Skip missing/unreadable doc gracefully
        }
      }
    }
    if (!docs.length) return text;

    const snippetBlock = extractRelevantSnippets({ queryText, docs, maxChars });
    if (!snippetBlock) return text;
    return `${snippetBlock}\n\n${text}`;
  } catch {
    return text;
  }
}
