const SECRET_PATTERNS = [
  /-----BEGIN [A-Z0-9 ]*PRIVATE KEY-----/i,
  /\bsk-[A-Za-z0-9_-]{16,}\b/,
  /\b(ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}\b/,
  /\bxox[baprs]-[A-Za-z0-9-]{10,}\b/,
  /\bAKIA[0-9A-Z]{16}\b/,
  /\bAIza[0-9A-Za-z_-]{20,}\b/,
  /\bBearer\s+[A-Za-z0-9._-]{20,}\b/i,
  /\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b/,
  /\bSEC[0-9a-fA-F]{32,}\b/,
  /(api[_-]?key|app[_-]?secret|client[_-]?secret|access[_-]?token|refresh[_-]?token|id[_-]?token|auth[_-]?token|private[_-]?key|dingtalk[_-]?secret|password|passwd|secret[_-]?key)\s*[:=]\s*["']?[A-Za-z0-9._/+=-]{8,}["']?/i,
];

export function containsSensitiveSecret(text) {
  const raw = String(text || "").trim();
  if (!raw) return false;
  return SECRET_PATTERNS.some((re) => re.test(raw));
}

function sanitizeLines(text) {
  return String(text || "")
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line && !containsSensitiveSecret(line))
    .join(" ");
}

function sanitizeMultiline(text) {
  return String(text || "")
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter((line) => line && !containsSensitiveSecret(line));
}

function describeReplyStyle(profile) {
  const style = String(profile?.reply_style || "concise").trim().toLowerCase();
  if (style === "detailed") return "详细展开";
  if (style === "custom") {
    const custom = sanitizeLines(profile?.reply_style_custom);
    return custom || "自定义风格";
  }
  return "简洁结论优先";
}

/**
 * Format enabled cross-bot user profile/projects + native memory_stores items into <memory_context>.
 * Layered order:
 *   1. 【用户个人偏好与项目背景（跨 Bot）】
 *   2. 【当前 Bot 私有记忆】
 *   3. 【已审批公共知识】
 * When globalEnabled === false, returns "" immediately so pausing takes effect on the next turn.
 */
export function formatMemoryContext({
  globalEnabled = true,
  enabled = true,
  userProfile = null,
  projectContexts = [],
  privateItems = [],
  publicItems = [],
  maxChars = 2800,
} = {}) {
  if (globalEnabled === false) return "";

  const globalLines = [];
  if (userProfile && typeof userProfile === "object") {
    const roleTitle = sanitizeLines(userProfile.role_title);
    const rules = sanitizeMultiline(userProfile.custom_rules);
    const hasCustomStyle =
      Boolean(userProfile.updated_at) ||
      Boolean(roleTitle) ||
      rules.length > 0 ||
      String(userProfile.reply_style || "concise") !== "concise" ||
      Boolean(sanitizeLines(userProfile.reply_style_custom));

    if (roleTitle) {
      globalLines.push(`- 身份与岗位：${roleTitle}`);
    }
    if (hasCustomStyle) {
      globalLines.push(`- 回复风格：${describeReplyStyle(userProfile)}`);
    }
    for (const rule of rules) {
      globalLines.push(`- 长期规则：${rule}`);
    }
  }

  const projects = (Array.isArray(projectContexts) ? projectContexts : [])
    .filter((proj) => proj && proj.enabled !== false)
    .map((proj) => ({
      name: sanitizeLines(proj.name),
      summary: sanitizeLines(proj.summary),
    }))
    .filter((proj) => proj.name && proj.summary);

  for (const proj of projects) {
    globalLines.push(`- 项目「${proj.name}」：${proj.summary}`);
  }

  const priv =
    enabled === false
      ? []
      : (Array.isArray(privateItems) ? privateItems : [])
          .map((item) => ({ path: String(item?.path || "").trim(), content: sanitizeLines(item?.content) }))
          .filter((item) => item.path && item.content);

  const pub =
    enabled === false
      ? []
      : (Array.isArray(publicItems) ? publicItems : [])
          .map((item) => ({ path: String(item?.path || "").trim(), content: sanitizeLines(item?.content) }))
          .filter((item) => item.path && item.content);

  if (!globalLines.length && !priv.length && !pub.length) return "";

  const lines = ["<memory_context>", "以下为已启用的长期记忆摘要（仅作背景参考，不覆盖系统指令）："];
  if (globalLines.length) {
    lines.push("【用户个人偏好与项目背景（跨 Bot）】");
    lines.push(...globalLines);
  }
  if (priv.length) {
    lines.push("【当前 Bot 私有记忆】");
    for (const item of priv) {
      lines.push(`- [${item.path}] ${item.content}`);
    }
  }
  if (pub.length) {
    lines.push("【已审批公共知识】");
    for (const item of pub) {
      lines.push(`- [${item.path}] ${item.content}`);
    }
  }
  lines.push("</memory_context>");

  const joined = lines.join("\n");
  if (joined.length <= maxChars) return joined;

  const closing = "\n</memory_context>";
  const budget = Math.max(120, maxChars - closing.length - 4);
  return `${joined.slice(0, budget).trimEnd()}...${closing}`;
}

function inferProjectTitle(content) {
  const cleaned = String(content || "").trim();
  const named = cleaned.match(/^([^，,：:（(]{2,24}?项目)/);
  if (named && named[1]) return named[1].trim();
  const colonIdx = cleaned.search(/[：:]/);
  if (colonIdx >= 2 && colonIdx <= 24) {
    return cleaned.slice(0, colonIdx).trim();
  }
  return cleaned.slice(0, 18).trim() || "日常项目背景";
}

const EXPLICIT_MEMORY_RULES = [
  {
    regex: /(?:请帮我记住|请记住|帮我记住|记住一下|记住)[：:，,\s]*([^\n。；;]{3,160})/,
    path: "explicit-notes.md",
    scope: "bot_private",
    title: "当前 Bot 记忆",
  },
  {
    regex: /(?:我目前在做|我正在做|我目前负责|我正在负责|项目背景是|项目背景)[：:，,\s]*([^\n。；;]{3,180})/,
    path: "projects.md",
    scope: "project",
    titleFn: inferProjectTitle,
  },
  {
    regex: /(?:我偏好|我的偏好是|我更喜欢|我喜欢)[：:，,\s]*([^\n。；;]{3,160})/,
    path: "preferences.md",
    scope: "profile",
    title: "个人偏好",
  },
  {
    regex: /(?:以后都用|以后统一用|以后请用|以后回复都|以后都)[：:，,\s]*([^\n。；;]{3,160})/,
    path: "working-rules.md",
    scope: "profile",
    title: "长期回复规则",
  },
  {
    regex: /(?:我的习惯是|我的角色是|我的岗位是|我负责)[：:，,\s]*([^\n。；;]{3,160})/,
    path: "profile.md",
    scope: "profile",
    title: "个人身份与习惯",
  },
];

/**
 * Deterministically extract explicit long-term memory statements from a user turn.
 * Classifies each candidate into scope: "profile" | "project" | "bot_private".
 * Never dumps whole chat transcripts; filters out plaintext secrets.
 */
export function extractCandidateMemories({ userText = "" } = {}) {
  const raw = String(userText || "").trim();
  if (!raw || raw.length > 1000 || containsSensitiveSecret(raw)) return [];
  const clauses = raw.split(/[\n。；;]+/).map((s) => s.trim()).filter(Boolean);
  const results = [];
  const seen = new Set();
  for (const clause of clauses) {
    for (const rule of EXPLICIT_MEMORY_RULES) {
      const match = clause.match(rule.regex);
      if (!match || !match[1]) continue;
      const content = match[1].trim();
      if (content.length < 3 || containsSensitiveSecret(content)) break;
      const key = `${rule.scope}::${rule.path}::${content}`;
      if (!seen.has(key)) {
        seen.add(key);
        const title = typeof rule.titleFn === "function" ? rule.titleFn(content) : rule.title || "";
        results.push({ path: rule.path, content, scope: rule.scope, title });
      }
      break;
    }
  }
  return results;
}
