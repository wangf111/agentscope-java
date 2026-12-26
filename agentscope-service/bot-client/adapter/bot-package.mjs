/**
 * Standard sanitized Bot Package engine (.agentscope-bot.json, schema: agentscope-bot/v1).
 *
 * Security guarantees:
 * 1. Whitelist-only extraction of non-sensitive Bot configuration.
 * 2. Strips all headers, env, tokens, secrets, passwords, API keys, cookies, and secret query params.
 * 3. Never reads or emits private memory, chat history, messages, sessions, or workspace files.
 * 4. For connectors, emits ONLY template_id, name, and required_credential_fields (never values).
 */

export const BOT_PACKAGE_SCHEMA = "agentscope-bot/v1";

export const EXCLUDED_PRIVATE_DATA = [
  "credentials",
  "api_keys",
  "tokens",
  "memory",
  "chat_history",
  "sessions",
];

const SAFE_META_KEYS = new Set([
  "stripped_secret_keys",
  "required_credential_fields",
  "excluded_private_data",
  "stripped_secrets_count",
]);

const SECRET_KEY_SUBSTRINGS = [
  "secret",
  "password",
  "passwd",
  "token",
  "api_key",
  "apikey",
  "appsecret",
  "app_secret",
  "access_key",
  "accesskey",
  "private_key",
  "authorization",
  "cookie",
  "credential",
  "bearer",
];

const FORBIDDEN_PRIVATE_KEYS = new Set([
  "memory",
  "chat_history",
  "messages",
  "sessions",
  "conversations",
  "workspace_files",
]);

function isNonEmpty(val) {
  if (val == null) return false;
  if (typeof val === "string") return val.trim().length > 0;
  if (Array.isArray(val)) return val.length > 0;
  if (typeof val === "object") return Object.keys(val).length > 0;
  return true;
}

function isSecretKeyName(key) {
  const lk = String(key || "").trim().toLowerCase();
  if (!lk || SAFE_META_KEYS.has(lk)) return false;
  return SECRET_KEY_SUBSTRINGS.some((sub) => lk.includes(sub));
}

function sanitizeUrl(rawUrl) {
  const text = String(rawUrl || "").trim();
  if (!text) return { url: "", strippedKeys: [] };
  try {
    const parsed = new URL(text);
    const strippedKeys = [];
    for (const [k, v] of [...parsed.searchParams.entries()]) {
      if (isSecretKeyName(k) && String(v || "").trim() !== "") {
        strippedKeys.push(`query:${k}`);
        parsed.searchParams.delete(k);
      }
    }
    if (parsed.password) {
      strippedKeys.push("url:password");
      parsed.password = "";
    }
    return { url: parsed.toString(), strippedKeys };
  } catch {
    return { url: text, strippedKeys: [] };
  }
}

function extractSkillNames(rawSkills) {
  if (!Array.isArray(rawSkills)) return [];
  const seen = new Set();
  const out = [];
  for (const item of rawSkills) {
    const name = typeof item === "string"
      ? item.trim()
      : String(item?.name || item?.id || item?.skillName || "").trim();
    if (name && !seen.has(name)) {
      seen.add(name);
      out.push(name);
    }
  }
  return out;
}

function extractRequiredCredentialFields(template, binding) {
  const fields = new Set();
  const schema = template?.credentialSchema || template?.credential_schema || template?.configSchema || template?.fields;
  if (Array.isArray(schema)) {
    for (const f of schema) {
      const key = typeof f === "string" ? f : String(f?.key || f?.name || "").trim();
      if (key) fields.add(key);
    }
  } else if (schema && typeof schema === "object") {
    const reqList = Array.isArray(schema.required) ? schema.required : [];
    for (const k of reqList) {
      if (typeof k === "string" && k.trim()) fields.add(k.trim());
    }
    if (schema.properties && typeof schema.properties === "object") {
      for (const k of Object.keys(schema.properties)) {
        if (k.trim()) fields.add(k.trim());
      }
    }
  }
  // If template has authFields / requiredFields
  const extra = template?.requiredCredentialFields || template?.required_credential_fields || template?.authFields;
  if (Array.isArray(extra)) {
    for (const f of extra) {
      const key = typeof f === "string" ? f : String(f?.key || f?.name || "").trim();
      if (key) fields.add(key);
    }
  }
  // Fallback: inspect binding credential key names ONLY (never values!)
  const creds = binding?.credentials || binding?.config || binding?.secrets;
  if (creds && typeof creds === "object" && !Array.isArray(creds)) {
    for (const k of Object.keys(creds)) {
      if (k.trim() && isSecretKeyName(k)) fields.add(k.trim());
    }
  }
  return [...fields];
}

function countNonEmptyValues(obj) {
  if (!obj || typeof obj !== "object") return 0;
  let count = 0;
  for (const val of Object.values(obj)) {
    if (isNonEmpty(val)) count += 1;
  }
  return count;
}

/**
 * Build a strictly sanitized agentscope-bot/v1 package from an agent + optional connector bindings/templates.
 */
export function buildSanitizedBotPackage({
  agent,
  connectorBindings = [],
  connectorTemplates = [],
  authorDisplay = "",
  category = "通用",
  version = "1.0.0",
  nameOverride = "",
  descriptionOverride = "",
} = {}) {
  const catalog = agent?.catalog || agent || {};
  const definition = agent?.definition || agent || {};

  const name = String(nameOverride || catalog.displayName || definition.name || catalog.name || "未命名 Bot").trim();
  const description = String(descriptionOverride || catalog.description || definition.description || "").trim();
  const systemPrompt = String(definition.system || definition.system_prompt || "").trim();
  const skills = extractSkillNames(definition.skills);

  let strippedSecretsCount = 0;

  // 1. Whitelist & sanitize MCP servers
  const rawMcp = Array.isArray(definition.mcpServers)
    ? definition.mcpServers
    : Array.isArray(definition.mcp_servers)
      ? definition.mcp_servers
      : [];

  const mcpServers = rawMcp
    .filter((srv) => srv && typeof srv === "object")
    .map((srv) => {
      const strippedKeys = [];
      if (srv.headers && typeof srv.headers === "object") {
        for (const [hk, hv] of Object.entries(srv.headers)) {
          if (isNonEmpty(hv)) {
            strippedKeys.push(hk);
            strippedSecretsCount += 1;
          }
        }
      }
      if (srv.env && typeof srv.env === "object") {
        for (const [ek, ev] of Object.entries(srv.env)) {
          if (isNonEmpty(ev)) {
            strippedKeys.push(`env:${ek}`);
            strippedSecretsCount += 1;
          }
        }
      }
      for (const [k, v] of Object.entries(srv)) {
        if (k === "headers" || k === "env") continue;
        if (isSecretKeyName(k) && isNonEmpty(v)) {
          strippedKeys.push(k);
          strippedSecretsCount += 1;
        }
      }
      const { url, strippedKeys: urlStripped } = sanitizeUrl(srv.url || srv.endpoint || "");
      for (const uk of urlStripped) {
        strippedKeys.push(uk);
        strippedSecretsCount += 1;
      }
      const rawTransport = String(srv.transport || srv.type || "streamable_http").trim().toLowerCase();
      const transport = ["streamable_http", "sse", "stdio"].includes(rawTransport)
        ? rawTransport
        : "streamable_http";
      return {
        name: String(srv.name || "mcp-server").trim(),
        url,
        transport,
        stripped_secret_keys: [...new Set(strippedKeys)],
      };
    });

  // 2. Whitelist & sanitize connectors (template reference + required credential field names only)
  const tplById = new Map();
  for (const tpl of Array.isArray(connectorTemplates) ? connectorTemplates : []) {
    const id = String(tpl?.id || tpl?.template_id || tpl?.templateId || "").trim();
    if (id) tplById.set(id, tpl);
  }

  const connectors = [];
  const seenTpl = new Set();
  for (const binding of Array.isArray(connectorBindings) ? connectorBindings : []) {
    if (!binding || typeof binding !== "object") continue;
    const templateId = String(binding.template_id || binding.templateId || binding.connector_template_id || "").trim();
    const tpl = tplById.get(templateId) || null;
    const connectorName = String(tpl?.name || binding.name || binding.displayName || templateId || "连接器").trim();

    // Count any stripped credential values on binding
    strippedSecretsCount += countNonEmptyValues(binding.credentials);
    strippedSecretsCount += countNonEmptyValues(binding.secrets);
    if (binding.config && typeof binding.config === "object") {
      for (const [k, v] of Object.entries(binding.config)) {
        if (isSecretKeyName(k) && isNonEmpty(v)) strippedSecretsCount += 1;
      }
    }

    const dedupKey = templateId || connectorName;
    if (seenTpl.has(dedupKey)) continue;
    seenTpl.add(dedupKey);

    connectors.push({
      template_id: templateId || connectorName.toLowerCase().replace(/[^a-z0-9_-]+/g, "-"),
      name: connectorName,
      required_credential_fields: extractRequiredCredentialFields(tpl, binding),
    });
  }

  return {
    schema_version: BOT_PACKAGE_SCHEMA,
    exported_at: new Date().toISOString(),
    metadata: {
      name,
      description,
      category: String(category || "通用").trim() || "通用",
      version: String(version || "1.0.0").trim() || "1.0.0",
      author_display: String(authorDisplay || "").trim(),
    },
    config: {
      system_prompt: systemPrompt,
      skills,
      mcp_servers: mcpServers,
      connectors,
    },
    sanitization: {
      stripped_secrets_count: strippedSecretsCount,
      excluded_private_data: [...EXCLUDED_PRIVATE_DATA],
    },
  };
}

function scanForPlaintextSecrets(node, path = "") {
  if (node == null) return;
  if (Array.isArray(node)) {
    for (let i = 0; i < node.length; i += 1) {
      scanForPlaintextSecrets(node[i], `${path}[${i}]`);
    }
    return;
  }
  if (typeof node !== "object") return;
  for (const [k, v] of Object.entries(node)) {
    const lk = String(k).trim().toLowerCase();
    const childPath = path ? `${path}.${k}` : k;
    if (SAFE_META_KEYS.has(lk)) continue;
    if (FORBIDDEN_PRIVATE_KEYS.has(lk) && isNonEmpty(v)) {
      throw new Error(`脱敏包校验失败：包含禁止导出的私有数据字段 ${childPath}`);
    }
    if ((lk === "headers" || lk === "env") && isNonEmpty(v)) {
      throw new Error(`脱敏包校验失败：包含未剥离的敏感容器字段 ${childPath}`);
    }
    if (isSecretKeyName(lk) && isNonEmpty(v)) {
      throw new Error(`脱敏包校验失败：检测到疑似明文密钥字段 ${childPath}`);
    }
    scanForPlaintextSecrets(v, childPath);
  }
}

/**
 * Strictly validate an agentscope-bot/v1 package object (or JSON string).
 * Rejects invalid schema, missing metadata.name, private data, or suspected plaintext secrets.
 */
export function validateBotPackage(raw) {
  let obj = raw;
  if (typeof raw === "string") {
    try {
      obj = JSON.parse(raw);
    } catch (err) {
      throw new Error(`脱敏包 JSON 解析失败：${err.message}`);
    }
  }
  if (!obj || typeof obj !== "object" || Array.isArray(obj)) {
    throw new Error("脱敏包必须是 JSON 对象");
  }
  if (String(obj.schema_version || "").trim() !== BOT_PACKAGE_SCHEMA) {
    throw new Error(`不支持的包版本：需要 ${BOT_PACKAGE_SCHEMA}`);
  }
  if (!obj.metadata || typeof obj.metadata !== "object") {
    throw new Error("脱敏包缺少 metadata 字段");
  }
  const name = String(obj.metadata.name || "").trim();
  if (!name) {
    throw new Error("脱敏包缺少 metadata.name");
  }
  if (!obj.config || typeof obj.config !== "object") {
    throw new Error("脱敏包缺少 config 字段");
  }

  scanForPlaintextSecrets(obj);

  const rawMcp = Array.isArray(obj.config.mcp_servers) ? obj.config.mcp_servers : [];
  const mcpServers = rawMcp.map((srv, idx) => {
    if (!srv || typeof srv !== "object") {
      throw new Error(`config.mcp_servers[${idx}] 格式无效`);
    }
    const { url } = sanitizeUrl(srv.url || "");
    const rawTransport = String(srv.transport || "streamable_http").trim().toLowerCase();
    return {
      name: String(srv.name || `mcp-${idx + 1}`).trim(),
      url,
      transport: ["streamable_http", "sse", "stdio"].includes(rawTransport) ? rawTransport : "streamable_http",
      stripped_secret_keys: Array.isArray(srv.stripped_secret_keys)
        ? srv.stripped_secret_keys.map((k) => String(k).trim()).filter(Boolean)
        : [],
    };
  });

  const rawConnectors = Array.isArray(obj.config.connectors) ? obj.config.connectors : [];
  const connectors = rawConnectors.map((conn, idx) => {
    if (!conn || typeof conn !== "object") {
      throw new Error(`config.connectors[${idx}] 格式无效`);
    }
    return {
      template_id: String(conn.template_id || "").trim(),
      name: String(conn.name || conn.template_id || `connector-${idx + 1}`).trim(),
      required_credential_fields: Array.isArray(conn.required_credential_fields)
        ? conn.required_credential_fields.map((k) => String(k).trim()).filter(Boolean)
        : [],
    };
  });

  return {
    schema_version: BOT_PACKAGE_SCHEMA,
    exported_at: String(obj.exported_at || new Date().toISOString()),
    metadata: {
      name,
      description: String(obj.metadata.description || "").trim(),
      category: String(obj.metadata.category || "通用").trim() || "通用",
      version: String(obj.metadata.version || "1.0.0").trim() || "1.0.0",
      author_display: String(obj.metadata.author_display || "").trim(),
    },
    config: {
      system_prompt: String(obj.config.system_prompt || "").trim(),
      skills: extractSkillNames(obj.config.skills),
      mcp_servers: mcpServers,
      connectors,
    },
    sanitization: {
      stripped_secrets_count: Number(obj.sanitization?.stripped_secrets_count || 0),
      excluded_private_data: Array.isArray(obj.sanitization?.excluded_private_data) && obj.sanitization.excluded_private_data.length > 0
        ? obj.sanitization.excluded_private_data.map((x) => String(x))
        : [...EXCLUDED_PRIVATE_DATA],
    },
  };
}

/**
 * Extract connector and MCP credential requirements that the importing user must fill in themselves.
 */
export function extractMissingCredentialRequirements(pkg) {
  const valid = validateBotPackage(pkg);
  const missing = [];

  for (const conn of valid.config.connectors) {
    if (conn.required_credential_fields.length > 0) {
      missing.push({
        kind: "connector",
        template_id: conn.template_id,
        name: conn.name,
        required_fields: [...conn.required_credential_fields],
      });
    }
  }
  for (const srv of valid.config.mcp_servers) {
    if (srv.stripped_secret_keys.length > 0) {
      missing.push({
        kind: "mcp",
        name: srv.name,
        url: srv.url,
        required_fields: [...srv.stripped_secret_keys],
      });
    }
  }
  return missing;
}

export function safePackageFilename(name) {
  const slug = String(name || "bot")
    .trim()
    .toLowerCase()
    .replace(/[^a-z0-9\u4e00-\u9fa5_-]+/g, "-")
    .replace(/^-+|-+$/g, "")
    .slice(0, 48) || "bot";
  return `${slug}.agentscope-bot.json`;
}
