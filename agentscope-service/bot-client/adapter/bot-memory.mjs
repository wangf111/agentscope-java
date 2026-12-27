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

const CN_MOBILE_RE = /(?:^|[^0-9])(1[3-9][0-9]{9})(?:[^0-9]|$)/;
const BANK_CARD_CANDIDATE_RE = /(?:^|[^0-9])([0-9]{4}(?:[ -]?[0-9]{4}){3}(?:[ -]?[0-9]{1,3})?)(?:[^0-9]|$)/g;
const BANK_CARD_CTX_RE = /(银行卡|卡号|信用卡|借记卡|储蓄卡|bank[_\s-]?card|card[_\s-]?no)/i;

function isValidLuhn(digits) {
  if (!/^[0-9]{16,19}$/.test(digits)) return false;
  let sum = 0;
  let alt = false;
  for (let i = digits.length - 1; i >= 0; i -= 1) {
    let n = Number(digits[i]);
    if (alt) {
      n *= 2;
      if (n > 9) n -= 9;
    }
    sum += n;
    alt = !alt;
  }
  return sum % 10 === 0;
}

function containsSensitivePiiOrCard(raw) {
  if (CN_MOBILE_RE.test(raw)) return true;
  const hasCtx = BANK_CARD_CTX_RE.test(raw);
  BANK_CARD_CANDIDATE_RE.lastIndex = 0;
  let match;
  while ((match = BANK_CARD_CANDIDATE_RE.exec(raw)) !== null) {
    const digits = String(match[1] || "").replace(/[ -]/g, "");
    if (digits.length < 16 || digits.length > 19) continue;
    if (hasCtx || isValidLuhn(digits)) return true;
  }
  return false;
}

export function containsSensitiveSecret(text) {
  const raw = String(text || "").trim();
  if (!raw) return false;
  if (SECRET_PATTERNS.some((re) => re.test(raw))) return true;
  return containsSensitivePiiOrCard(raw);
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

const FACT_CATEGORY_ORDER = [
  { id: "profile", label: "关于我" },
  { id: "behavior", label: "偏好与规矩" },
  { id: "project", label: "项目与决策" },
];

/**
 * Format enabled cross-bot facts + legacy userProfile/projects + native memory_stores items into <memory_context>.
 * Layered order:
 *   1. 【用户个人偏好与项目背景（跨 Bot）】 (prioritizing structured facts by category, deduped with legacy profile/projects)
 *   2. 【当前 Bot 私有记忆】
 *   3. 【已审批公共知识】
 * When globalEnabled === false, returns "" immediately so pausing takes effect on the next turn.
 */
export function formatMemoryContext({
  globalEnabled = true,
  enabled = true,
  facts = [],
  userProfile = null,
  projectContexts = [],
  privateItems = [],
  publicItems = [],
  maxChars = 2800,
} = {}) {
  if (globalEnabled === false) return "";

  const globalLines = [];
  const seenGlobal = new Set();
  const pushGlobal = (line, dedupKey) => {
    const key = String(dedupKey || line).trim().toLowerCase();
    if (!key || seenGlobal.has(key)) return;
    seenGlobal.add(key);
    globalLines.push(line);
  };

  // 1a. Structured Grok-Bot facts grouped by category
  const cleanFacts = (Array.isArray(facts) ? facts : [])
    .map((f) => ({
      category: String(f?.category || "behavior").trim().toLowerCase(),
      fact: sanitizeLines(f?.fact),
    }))
    .filter((f) => f.fact);

  for (const group of FACT_CATEGORY_ORDER) {
    for (const f of cleanFacts) {
      if (f.category === group.id) {
        pushGlobal(`- [${group.label}] ${f.fact}`, f.fact);
      }
    }
  }

  // 1b. Legacy userProfile compatibility (deduped)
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
      pushGlobal(`- 身份与岗位：${roleTitle}`, roleTitle);
    }
    if (hasCustomStyle && cleanFacts.length === 0) {
      pushGlobal(`- 回复风格：${describeReplyStyle(userProfile)}`, `style:${describeReplyStyle(userProfile)}`);
    }
    for (const rule of rules) {
      pushGlobal(`- 长期规则：${rule}`, rule);
    }
  }

  // 1c. Legacy projectContexts compatibility (deduped)
  const projects = (Array.isArray(projectContexts) ? projectContexts : [])
    .filter((proj) => proj && proj.enabled !== false)
    .map((proj) => ({
      name: sanitizeLines(proj.name),
      summary: sanitizeLines(proj.summary),
    }))
    .filter((proj) => proj.name && proj.summary);

  for (const proj of projects) {
    pushGlobal(`- 项目「${proj.name}」：${proj.summary}`, `${proj.name}：${proj.summary}`);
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

const TOPIC_TOKENS = [
  "表格",
  "结论",
  "中文",
  "英文",
  "北京时间",
  "时区",
  "周报",
  "汇报",
  "代码",
  "方案",
  "架构",
  "岗位",
  "角色",
  "负责人",
  "项目",
];

/**
 * Match a newly extracted fact against existingFacts of the same category to detect corrections/conflicts.
 */
export function findConflictFactId(existingFacts = [], category = "", newFact = "") {
  const text = String(newFact || "").trim();
  if (!text || !Array.isArray(existingFacts) || !existingFacts.length) return "";
  const cat = String(category || "").trim().toLowerCase();
  const isCorrection = /(别用|不要用|不用|改用|换成|换方案|不再负责|改成|取消|改为)/.test(text);
  const candidates = existingFacts.filter((f) => String(f?.category || "").toLowerCase() === cat);
  if (!candidates.length) return "";

  // Check shared domain keywords or 2-gram Chinese overlap
  const matchedTokens = TOPIC_TOKENS.filter((tok) => text.includes(tok));
  for (const item of candidates) {
    const oldText = String(item?.fact || "");
    if (!oldText) continue;
    if (matchedTokens.some((tok) => oldText.includes(tok))) {
      if (isCorrection || matchedTokens.length >= 2) {
        return String(item.id || "");
      }
    }
  }
  if (isCorrection) {
    // Match any 2+ consecutive CJK chars shared between newFact and existing fact
    const chunks = text.match(/[\u4e00-\u9fa5]{2,}/g) || [];
    for (const item of candidates) {
      const oldText = String(item?.fact || "");
      if (chunks.some((ch) => !["以后", "不要", "别用", "改用", "不再", "已经", "现在"].includes(ch) && oldText.includes(ch))) {
        return String(item.id || "");
      }
    }
  }
  return "";
}

/**
 * Parse LLM extraction JSON (supports raw JSON string, fenced ```json block, or pre-parsed object).
 */
export function parseLlmMemoryOperations(raw) {
  let obj = raw;
  if (typeof raw === "string") {
    let s = raw.trim();
    if (s.startsWith("```")) {
      const nl = s.indexOf("\n");
      if (nl !== -1) s = s.slice(nl + 1);
      const endFence = s.lastIndexOf("```");
      if (endFence !== -1) s = s.slice(0, endFence);
      s = s.trim();
    }
    const start = s.indexOf("{");
    const end = s.lastIndexOf("}");
    if (start >= 0 && end > start) s = s.slice(start, end + 1);
    try {
      obj = JSON.parse(s);
    } catch {
      return [];
    }
  }
  const ops = Array.isArray(obj?.operations) ? obj.operations : Array.isArray(obj) ? obj : [];
  const validCategories = new Set(["profile", "behavior", "project"]);
  const out = [];
  for (const op of ops) {
    const action = String(op?.action || "").trim().toLowerCase();
    const category = String(op?.category || "").trim().toLowerCase();
    const fact = String(op?.fact || "").trim();
    const replaces_id = String(op?.replaces_id || "").trim();
    if (action === "delete") {
      if (replaces_id) out.push({ action: "delete", replaces_id });
      continue;
    }
    if (action !== "upsert" && action !== "replace") continue;
    if (!validCategories.has(category) || !fact || fact.length > 400 || containsSensitiveSecret(fact)) continue;
    out.push({ action, category, fact, replaces_id });
  }
  return out;
}

const EXPLICIT_MEMORY_RULES = [
  {
    regex: /(?:请帮我记住|请记住|帮我记住|记住一下|记住)[：:，,\s]*([^\n。；;]{3,160})/,
    path: "explicit-notes.md",
    scope: "bot_private",
    category: "behavior",
    title: "当前 Bot 记忆",
  },
  {
    regex: /(?:我目前在做|我正在做|我目前负责|我正在负责|我不再负责|项目换方案了|项目背景是|项目背景)[：:，,\s]*([^\n。；;]{3,180})/,
    path: "projects.md",
    scope: "project",
    category: "project",
    titleFn: inferProjectTitle,
    keepPrefix: true,
  },
  {
    regex: /(?:以后别用|以后不要用|不要用|以后都用|以后统一用|以后请用|以后回复都|以后都)[：:，,\s]*([^\n。；;]{3,160})/,
    path: "working-rules.md",
    scope: "profile",
    category: "behavior",
    title: "长期回复规则",
    keepPrefix: true,
  },
  {
    regex: /(?:我偏好|我的偏好是|我更喜欢|我喜欢)[：:，,\s]*([^\n。；;]{3,160})/,
    path: "preferences.md",
    scope: "profile",
    category: "behavior",
    title: "个人偏好",
  },
  {
    regex: /(?:我的习惯是|我的角色是|我的岗位是|我负责)[：:，,\s]*([^\n。；;]{3,160})/,
    path: "profile.md",
    scope: "profile",
    category: "profile",
    title: "个人身份与习惯",
  },
];

/**
 * Deterministically extract explicit long-term memory statements from a user turn.
 * Classifies each candidate into scope: "profile" | "project" | "bot_private" and fact category: "profile" | "behavior" | "project".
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
      const captured = match[1].trim();
      const content = rule.keepPrefix && /(别用|不要用|不再负责|换方案)/.test(clause) ? clause.trim() : captured;
      if (content.length < 3 || containsSensitiveSecret(content)) break;
      const key = `${rule.scope}::${rule.path}::${content}`;
      if (!seen.has(key)) {
        seen.add(key);
        const title = typeof rule.titleFn === "function" ? rule.titleFn(captured) : rule.title || "";
        results.push({
          path: rule.path,
          content,
          scope: rule.scope,
          category: rule.category || "behavior",
          title,
        });
      }
      break;
    }
  }
  return results;
}
