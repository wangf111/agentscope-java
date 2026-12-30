/** Pure helpers for Bot plaza schedule / MCP / channel config. */

export function mapSchedule(item) {
  const triggers = Array.isArray(item.triggers) ? item.triggers : [];
  const trigger =
    triggers.find((entry) => entry.type === "cron") ||
    (item.triggerType === "cron" ? item.triggerConfig || {} : {}) ||
    {};
  const agentId =
    item.execution?.assigneeRef ||
    item.assigneeRef ||
    item.assignee ||
    item.triggerConfig?.assigneeRef ||
    "";
  const cronExpression =
    trigger.schedule ||
    item.triggerConfig?.schedule ||
    (typeof item.schedule === "string" ? item.schedule : "") ||
    "";
  const timezone = trigger.timezone || item.triggerConfig?.timezone || item.timezone || "Asia/Shanghai";
  return {
    id: item.id,
    name: item.name,
    agent_id: agentId,
    enabled: item.enabled !== false,
    version: item.version,
    data: {
      name: item.name,
      enabled: item.enabled !== false,
      cron_expression: cronExpression,
      timezone,
      agent_id: agentId,
    },
  };
}

/** Filter automations by assigneeRef (execution.assigneeRef). */
export function filterSchedulesByAgent(items, agentId) {
  if (!agentId) return items;
  return items.filter((item) => item.agent_id === agentId || item.data?.agent_id === agentId);
}

export function mapAutomationRun(run) {
  return {
    id: run.id,
    status: run.status,
    source: run.source || run.triggerType || "",
    created_at: run.createdAt || "",
    started_at: run.startedAt || "",
    completed_at: run.completedAt || "",
    output: typeof run.output === "string" ? run.output : run.output == null ? "" : JSON.stringify(run.output),
  };
}

export function buildCronAutomationBody({
  tenant,
  namespace,
  name,
  description,
  agentId,
  cronExpression,
  timezone,
  enabled = true,
}) {
  return {
    tenant,
    namespace,
    name: name || "例行任务",
    description: description || "",
    enabled: enabled !== false,
    execution: {
      runbook: description || name || "按计划执行例行任务",
      assigneeType: "agent",
      assigneeRef: agentId,
      outputMode: "run_only",
      completionPolicy: "automatic",
      concurrencyPolicy: "skip",
      queueTimeoutSeconds: 60,
      runTimeoutSeconds: 600,
    },
    triggers: [
      {
        id: crypto.randomUUID(),
        type: "cron",
        enabled: true,
        schedule: cronExpression,
        timezone: timezone || "Asia/Shanghai",
      },
    ],
  };
}

function preserveMaskedMap(currentMap, nextMap) {
  if (!nextMap || typeof nextMap !== "object") return nextMap;
  const prev = currentMap && typeof currentMap === "object" ? currentMap : {};
  const out = {};
  for (const [k, v] of Object.entries(nextMap)) {
    if (v === SECRET_MASK && typeof prev[k] === "string" && prev[k]) {
      out[k] = prev[k];
    } else {
      out[k] = v;
    }
  }
  return out;
}

export function mergeMcpServers(currentServers, nextServers) {
  const currentByName = new Map(
    (Array.isArray(currentServers) ? currentServers : [])
      .filter((s) => s && typeof s.name === "string")
      .map((s) => [s.name, s]),
  );
  const list = Array.isArray(nextServers) ? nextServers : [];
  const merged = [];
  for (const server of list) {
    if (!server || typeof server.name !== "string" || !/^[A-Za-z0-9_-]{1,64}$/.test(server.name)) {
      throw new Error("MCP 连接名只能包含字母、数字、下划线和连字符，最长 64");
    }
    if (server.url && !/^https?:\/\//.test(server.url)) {
      throw new Error("MCP 连接 URL 必须以 http:// 或 https:// 开头");
    }
    const prev = currentByName.get(server.name) || {};
    const copy = { ...server };
    if (copy.headers) copy.headers = preserveMaskedMap(prev.headers, copy.headers);
    if (copy.env) copy.env = preserveMaskedMap(prev.env, copy.env);
    if (copy.queryParams) copy.queryParams = preserveMaskedMap(prev.queryParams, copy.queryParams);
    merged.push(copy);
  }
  return merged;
}

/** Preserve non-mcp toolsets; sync mcp_toolset entries to match servers. */
export function mergeToolsWithMcp(currentTools, servers) {
  const tools = Array.isArray(currentTools) ? currentTools : [];
  const kept = tools.filter((t) => t?.type !== "mcp_toolset");
  const byName = new Map(
    tools.filter((t) => t?.type === "mcp_toolset").map((t) => [t.mcpServerName, t]),
  );
  for (const server of servers) {
    const existing = byName.get(server.name);
    kept.push(
      existing || {
        type: "mcp_toolset",
        mcpServerName: server.name,
        defaultConfig: { enabled: true, permissionPolicy: { type: "always_ask" } },
        configs: [],
      },
    );
  }
  return kept;
}

export function buildPlaceholderDingtalkProperties() {
  return {
    appKey: "PLACEHOLDER_APP_KEY",
    appSecret: "PLACEHOLDER_APP_SECRET",
    robotCode: "PLACEHOLDER_ROBOT_CODE",
  };
}

export function mapChannel(channel) {
  return {
    channel_id: channel.channelId || channel.channel_id || "",
    type: channel.type || "",
    disabled: channel.disabled !== false,
    default_agent_id: channel.defaultAgentId || channel.default_agent_id || "",
    started: Boolean(channel.started),
    last_error: channel.lastError || channel.last_error || "",
    properties: channel.properties || {},
  };
}

export function channelsForAgent(channels, agentId) {
  return (channels || []).filter((ch) => (ch.default_agent_id || ch.defaultAgentId) === agentId);
}

export function redactSecretsDeep(value) {
  if (Array.isArray(value)) return value.map(redactSecretsDeep);
  if (!value || typeof value !== "object") return value;
  const out = {};
  for (const [k, v] of Object.entries(value)) {
    if (/secret|password|token|apikey|api_key|appkey|app_key|robotcode|robot_code|authorization/i.test(k) && typeof v === "string" && v && v !== "********") {
      out[k] = "********";
    } else {
      out[k] = redactSecretsDeep(v);
    }
  }
  return out;
}

/** Decide defaultAgentId forwarded to control-plane PUT.
 * Unbind (null or "") must forward "" so the control plane clears the binding.
 * Do not use || on an empty string, which would restore the previous binding.
 * Omitted field keeps the current binding.
 */
export function forwardedDefaultAgentId(incoming, currentDefaultAgentId) {
  if (incoming === null || incoming === "") return "";
  if (incoming === undefined) return currentDefaultAgentId ?? "";
  return incoming;
}

export const SECRET_MASK = "********";

function credentialSource(body) {
  const props = body?.properties && typeof body.properties === "object" ? body.properties : {};
  return {
    appKey: props.appKey ?? body?.appKey,
    appSecret: props.appSecret ?? body?.appSecret,
    robotCode: props.robotCode ?? body?.robotCode,
  };
}

function usableCredential(value) {
  return typeof value === "string" && value.trim() !== "" && value !== SECRET_MASK;
}

function extractAllowUnboundDm(body) {
  const props = body?.properties && typeof body.properties === "object" ? body.properties : {};
  for (const candidate of [props.allowUnboundDm, props.allow_unbound_dm, body?.allowUnboundDm, body?.allow_unbound_dm]) {
    if (typeof candidate === "boolean") return candidate;
  }
  return undefined;
}

function extractAllowGroupChat(body) {
  const props = body?.properties && typeof body.properties === "object" ? body.properties : {};
  for (const candidate of [props.allowGroupChat, props.allow_group_chat, body?.allowGroupChat, body?.allow_group_chat]) {
    if (typeof candidate === "boolean") return candidate;
  }
  return undefined;
}

function extractAllowUnboundGroup(body) {
  const props = body?.properties && typeof body.properties === "object" ? body.properties : {};
  for (const candidate of [props.allowUnboundGroup, props.allow_unbound_group, body?.allowUnboundGroup, body?.allow_unbound_group]) {
    if (typeof candidate === "boolean") return candidate;
  }
  return undefined;
}

function extractAutoAnswerFromKnowledge(body) {
  const props = body?.properties && typeof body.properties === "object" ? body.properties : {};
  for (const candidate of [
    props.autoAnswerFromKnowledge,
    props.auto_answer_from_knowledge,
    body?.autoAnswerFromKnowledge,
    body?.auto_answer_from_knowledge,
  ]) {
    if (typeof candidate === "boolean") return candidate;
  }
  return undefined;
}

function extractGroupBindings(body) {
  const props = body?.properties && typeof body.properties === "object" ? body.properties : {};
  const raw = props.groupBindings ?? props.group_bindings ?? body?.groupBindings ?? body?.group_bindings;
  if (raw === undefined || raw === null || typeof raw !== "object" || Array.isArray(raw)) return undefined;
  const out = {};
  for (const [k, v] of Object.entries(raw)) {
    const tk = String(k || "").trim();
    const tv = String(v || "").trim();
    if (tk && tv) out[tk] = tv;
  }
  return out;
}

function extractAllowedGroupIds(body) {
  const props = body?.properties && typeof body.properties === "object" ? body.properties : {};
  const raw = props.allowedGroupIds ?? props.allowed_group_ids ?? body?.allowedGroupIds ?? body?.allowed_group_ids;
  if (raw === undefined) return undefined;
  const list = Array.isArray(raw) ? raw : typeof raw === "string" ? raw.split(",") : [];
  const seen = new Set();
  const out = [];
  for (const item of list) {
    for (const part of String(item || "").split(",")) {
      const trimmed = part.trim();
      if (trimmed && !seen.has(trimmed)) {
        seen.add(trimmed);
        out.push(trimmed);
      }
    }
  }
  return out;
}

/** Create must store the submitted credentials. Do not substitute placeholders.
 * When robotCode is omitted or blank, default it to appKey.
 */

function extractProgressConfig(body) {
  const props = body?.properties && typeof body.properties === "object" ? body.properties : {};
  const out = {};
  const rawMode = props.progressFeedback ?? props.progress_feedback ?? body?.progressFeedback ?? body?.progress_feedback;
  if (typeof rawMode === "string" && rawMode.trim()) {
    const mode = rawMode.trim().toLowerCase();
    if (["off", "receipt", "card"].includes(mode)) {
      out.progressFeedback = mode;
    }
  }
  for (const candidate of [props.showThinkingSummary, props.show_thinking_summary, body?.showThinkingSummary, body?.show_thinking_summary]) {
    if (typeof candidate === "boolean") {
      out.showThinkingSummary = candidate;
      break;
    }
  }
  const rawMax = props.thinkingSummaryMaxChars ?? props.thinking_summary_max_chars ?? body?.thinkingSummaryMaxChars ?? body?.thinking_summary_max_chars;
  if (rawMax !== undefined && rawMax !== null && rawMax !== "") {
    const parsed = Number(rawMax);
    if (Number.isInteger(parsed) && parsed > 0 && parsed <= 2000) {
      out.thinkingSummaryMaxChars = parsed;
    }
  }
  const rawTpl = props.aiCardTemplateId ?? props.ai_card_template_id ?? body?.aiCardTemplateId ?? body?.ai_card_template_id;
  if (typeof rawTpl === "string") {
    out.aiCardTemplateId = rawTpl.trim();
  }
  const rawKey = props.aiCardContentKey ?? props.ai_card_content_key ?? body?.aiCardContentKey ?? body?.ai_card_content_key;
  if (typeof rawKey === "string" && rawKey.trim()) {
    out.aiCardContentKey = rawKey.trim();
  }
  return out;
}

export function buildDingtalkCreateProperties(body) {
  const src = credentialSource(body);
  if (!usableCredential(src.appKey) || !usableCredential(src.appSecret)) {
    const error = new Error("请填写 App Key 和 App Secret");
    error.status = 400;
    throw error;
  }
  const appKey = src.appKey.trim();
  const robotCode = usableCredential(src.robotCode) ? src.robotCode.trim() : appKey;
  const progress = extractProgressConfig(body);
  return {
    appKey,
    appSecret: src.appSecret,
    robotCode,
    allowUnboundDm: Boolean(extractAllowUnboundDm(body)),
    allowGroupChat: Boolean(extractAllowGroupChat(body)),
    allowUnboundGroup: Boolean(extractAllowUnboundGroup(body)),
    autoAnswerFromKnowledge: Boolean(extractAutoAnswerFromKnowledge(body)),
    allowedGroupIds: extractAllowedGroupIds(body) ?? [],
    groupBindings: extractGroupBindings(body) ?? {},
    progressFeedback: progress.progressFeedback ?? "card",
    showThinkingSummary: progress.showThinkingSummary ?? true,
    thinkingSummaryMaxChars: progress.thinkingSummaryMaxChars ?? 600,
    ...(progress.aiCardTemplateId ? { aiCardTemplateId: progress.aiCardTemplateId } : {}),
    aiCardContentKey: progress.aiCardContentKey ?? "content",
  };
}

/** Update sends only fields the caller actually changed.
 * Blank values and the mask ******** are omitted so existing credentials stay.
 * When robot_code_same_as_app_key / robotCodeSameAsAppKey is true, restore robotCode to appKey.
 * Returns undefined when nothing should be written, so the control plane keeps stored properties.
 */
export function buildDingtalkUpdateProperties(body, currentProperties = {}) {
  const src = credentialSource(body);
  const next = {};
  if (usableCredential(src.appKey)) next.appKey = src.appKey.trim();
  if (usableCredential(src.appSecret)) next.appSecret = src.appSecret;
  const sameAsAppKey = Boolean(
    body?.robot_code_same_as_app_key ||
      body?.robotCodeSameAsAppKey ||
      body?.properties?.robot_code_same_as_app_key ||
      body?.properties?.robotCodeSameAsAppKey,
  );
  if (sameAsAppKey) {
    const fallbackAppKey = next.appKey || (usableCredential(currentProperties?.appKey) ? currentProperties.appKey.trim() : "");
    next.robotCode = fallbackAppKey;
    next.robotCodeSameAsAppKey = true;
  } else if (usableCredential(src.robotCode)) {
    next.robotCode = src.robotCode.trim();
  }
  const allowUnboundDm = extractAllowUnboundDm(body);
  if (typeof allowUnboundDm === "boolean") {
    next.allowUnboundDm = allowUnboundDm;
  }
  const allowGroupChat = extractAllowGroupChat(body);
  if (typeof allowGroupChat === "boolean") {
    next.allowGroupChat = allowGroupChat;
  }
  const allowUnboundGroup = extractAllowUnboundGroup(body);
  if (typeof allowUnboundGroup === "boolean") {
    next.allowUnboundGroup = allowUnboundGroup;
  }
  const autoAnswerFromKnowledge = extractAutoAnswerFromKnowledge(body);
  if (typeof autoAnswerFromKnowledge === "boolean") {
    next.autoAnswerFromKnowledge = autoAnswerFromKnowledge;
  }
  const allowedGroupIds = extractAllowedGroupIds(body);
  if (Array.isArray(allowedGroupIds)) {
    next.allowedGroupIds = allowedGroupIds;
  }
  const groupBindings = extractGroupBindings(body);
  if (groupBindings !== undefined) {
    next.groupBindings = groupBindings;
  }
  const progress = extractProgressConfig(body);
  Object.assign(next, progress);
  // 通道没有独立的 name/description 列，名称和说明保存在 properties 中。
  // PATCH 处理只转发本函数产出的 properties，因此必须在这里收下这两个字段。
  const props = body?.properties && typeof body.properties === "object" ? body.properties : {};
  const name = typeof body?.name === "string" ? body.name : (typeof props.name === "string" ? props.name : undefined);
  if (typeof name === "string" && name.trim()) next.name = name.trim();
  const description = typeof body?.description === "string"
    ? body.description
    : (typeof props.description === "string" ? props.description : undefined);
  if (typeof description === "string") next.description = description.trim();
  return Object.keys(next).length ? next : undefined;
}

/** Saving credentials must keep the channel disabled, even if the request asks to enable it. */
export function forcedDisabled() {
  return true;
}

export function buildConnectorBindingPayload(body = {}) {
  const cleanMap = (m, dropMasks) => {
    if (!m || typeof m !== "object") return undefined;
    const out = {};
    for (const [k, v] of Object.entries(m)) {
      if (typeof v !== "string") continue;
      const trimmed = v.trim();
      if (dropMasks && (trimmed === "" || trimmed === SECRET_MASK)) continue;
      out[k] = trimmed;
    }
    return out;
  };
  const payload = {};
  if (typeof body.templateId === "string" && body.templateId.trim()) payload.templateId = body.templateId.trim();
  if (typeof body.serverName === "string") payload.serverName = body.serverName.trim();
  if (typeof body.enabled === "boolean") payload.enabled = body.enabled;
  if (body.params && typeof body.params === "object") payload.params = cleanMap(body.params, false);
  if (body.secrets && typeof body.secrets === "object") payload.secrets = cleanMap(body.secrets, true);
  if (body.values && typeof body.values === "object") payload.values = cleanMap(body.values, false);
  return payload;
}

export function buildGlobalConnectorPayload(body = {}) {
  const payload = buildConnectorBindingPayload(body);
  if (typeof body.scope === "string" && body.scope.trim()) {
    payload.scope = body.scope.trim().toLowerCase();
  }
  if (typeof body.displayName === "string") {
    payload.displayName = body.displayName.trim();
  }
  return payload;
}

export function sanitizeConnectorBindingResponse(binding) {
  if (!binding || typeof binding !== "object") return binding;
  const secrets = {};
  if (binding.secrets && typeof binding.secrets === "object") {
    for (const [k, v] of Object.entries(binding.secrets)) {
      secrets[k] = typeof v === "string" && v.trim() ? SECRET_MASK : "";
    }
  }
  return {
    ...binding,
    secrets,
  };
}
