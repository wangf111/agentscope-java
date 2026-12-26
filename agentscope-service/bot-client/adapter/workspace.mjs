import fs from "node:fs";
import path from "node:path";

const INTERNAL_DIRS = new Set(["Memory", "skills", ".mcp", ".git", "__pycache__"]);

const SKILL_PACKS = {
  "meeting-minutes": {
    name: "meeting-minutes",
    description: "把会议材料整理成议程、纪要和待办，并写出可打开的文件。",
  },
  "research-brief": {
    name: "research-brief",
    description: "根据材料和问题做调研对比，输出结论先行的简报文件。",
  },
  "doc-draft": {
    name: "doc-draft",
    description: "把零散材料整理成可直接转发的文稿，并保存到工作区。",
  },
  "chief-dispatch": {
    name: "chief-dispatch",
    description: "拆解任务、协调其他 Bot，并把汇总结果写成可验收文件。",
  },
  "task-delivery": {
    name: "task-delivery",
    description: "把用户任务做成工作区里可打开的交付文件。",
  },
};

export function safeSegment(value, fallback = "default") {
  const cleaned = String(value || "")
    .trim()
    .replace(/\.\./g, "_").replace(/[^a-zA-Z0-9._-]/g, "_");
  if (!cleaned || cleaned === "." || cleaned === "..") return fallback;
  return cleaned;
}

export function workspaceRoot(baseDir, userIdOrAgentId, maybeAgentId) {
  if (maybeAgentId !== undefined) {
    return path.join(baseDir, safeSegment(userIdOrAgentId, "user"), safeSegment(maybeAgentId, "bot"));
  }
  return path.join(baseDir, safeSegment(userIdOrAgentId, "bot"));
}

export function prepareWorkspace(root) {
  fs.mkdirSync(path.join(root, "inbox"), { recursive: true });
  fs.mkdirSync(path.join(root, "outbox"), { recursive: true });
  fs.mkdirSync(path.join(root, "Memory"), { recursive: true });
  const index = path.join(root, "Memory", "MEMORY.md");
  if (!fs.existsSync(index)) fs.writeFileSync(index, "", "utf8");
}

export function safeFilename(name) {
  const raw = String(name || "").trim();
  if (!raw || raw.includes("..") || raw.includes("/") || raw.includes("\\")) {
    throw new Error("文件名不合法");
  }
  const cleaned = path.basename(raw).trim();
  if (!cleaned || cleaned === "." || cleaned === "..") throw new Error("文件名不合法");
  return cleaned;
}

export function saveUpload(root, filename, data) {
  prepareWorkspace(root);
  if (!data?.length) throw new Error("文件是空的");
  const name = safeFilename(filename);
  const target = path.join(root, "inbox", name);
  fs.writeFileSync(target, data);
  return { name, path: `inbox/${name}`, size: data.length };
}

export function safeArtifactPath(root, relative) {
  const target = path.resolve(root, relative);
  const base = path.resolve(root);
  if (target !== base && !target.startsWith(base + path.sep)) {
    throw new Error("只能访问当前 Bot 工作区里的文件");
  }
  const first = String(relative || "").split(/[\\/]/)[0];
  if (INTERNAL_DIRS.has(first)) throw new Error("不能访问内部目录");
  return target;
}

export function listArtifacts(root) {
  prepareWorkspace(root);
  const items = [];
  for (const folder of ["inbox", "outbox"]) {
    const base = path.join(root, folder);
    if (!fs.existsSync(base)) continue;
    walk(base, (file) => {
      const stat = fs.statSync(file);
      items.push({
        name: path.basename(file),
        path: path.relative(root, file).split(path.sep).join("/"),
        kind: folder,
        size: stat.size,
        updated_at: stat.mtimeMs / 1000,
      });
    });
  }
  return items;
}

export function skillPackForBot(name, summary = "") {
  const text = `${name} ${summary}`;
  let keys = ["task-delivery"];
  if (text.includes("会议")) keys = ["meeting-minutes", "task-delivery"];
  else if (text.includes("调研")) keys = ["research-brief", "task-delivery"];
  else if (text.includes("文档")) keys = ["doc-draft", "task-delivery"];
  else if (text.includes("秘书") || text.includes("协调") || text.includes("主 Bot")) {
    keys = ["chief-dispatch", "task-delivery"];
  }
  return keys.map((key) => SKILL_PACKS[key].name);
}

export function readMemory(root) {
  prepareWorkspace(root);
  const memoryDir = path.join(root, "Memory");
  const files = [];
  for (const name of fs.readdirSync(memoryDir).sort()) {
    if (!name.endsWith(".md")) continue;
    files.push({
      name,
      content: fs.readFileSync(path.join(memoryDir, name), "utf8").slice(0, 4000),
    });
  }
  const indexPath = path.join(memoryDir, "MEMORY.md");
  return {
    enabled: true,
    index: fs.existsSync(indexPath) ? fs.readFileSync(indexPath, "utf8").slice(0, 4000) : "",
    files,
  };
}

function refreshMemoryIndex(root) {
  const memoryDir = path.join(root, "Memory");
  const pointers = fs
    .readdirSync(memoryDir)
    .filter((name) => name.endsWith(".md") && name !== "MEMORY.md")
    .sort()
    .map((name) => `- [${name.replace(/\.md$/, "")}](${name}) — 对话后自动沉淀`);
  fs.writeFileSync(path.join(memoryDir, "MEMORY.md"), pointers.length ? `${pointers.join("\n")}\n` : "", "utf8");
}

export function rememberTurn(root, { userText = "", assistantText = "" } = {}) {
  prepareWorkspace(root);
  const note = [
    `## ${new Date().toISOString()}`,
    userText ? `用户：${String(userText).trim()}` : "",
    assistantText ? `助手：${String(assistantText).trim()}` : "",
    "",
  ]
    .filter(Boolean)
    .join("\n");
  if (!note.trim()) return readMemory(root);
  fs.appendFileSync(path.join(root, "Memory", "conversation.md"), `${note}\n`, "utf8");
  refreshMemoryIndex(root);
  return readMemory(root);
}

function walk(dir, visit) {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) walk(full, visit);
    else if (entry.isFile()) visit(full);
  }
}
