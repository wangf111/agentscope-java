import { eventMcpAppMeta } from "./mcp-app-metadata.mjs";
import { visiblePersonaUserText } from "./bot-persona.mjs";
const SENSITIVE_KEY_RE =
  /token|secret|password|passwd|api[_-]?key|authorization|cookie|credential|appsecret|access[_-]?token|private[_-]?key/i;

const TEXT_SECRET_PATTERNS = [
  // Bearer <token>
  /(Bearer\s+)([A-Za-z0-9._~+\/=-]{4,})/gi,
  // token=xxx / api_key: xxx / password = xxx（纯文本或查询串）
  /((?:token|secret|password|passwd|api[_-]?key|authorization|cookie|credential|appsecret|access[_-]?token|private[_-]?key)["']?\s*[=:]\s*)("(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*'|[^\s,;&}\]"']+)/gi,
];

function redactPlainText(text) {
  let out = String(text);
  out = out.replace(TEXT_SECRET_PATTERNS[0], (_m, prefix) => prefix + "********");
  out = out.replace(TEXT_SECRET_PATTERNS[1], (_m, prefix, value) => {
    const quote = value.startsWith('"') ? '"' : value.startsWith("'") ? "'" : "";
    return prefix + quote + "********" + quote;
  });
  return out;
}

function looksLikeJson(text) {
  const trimmed = String(text).trim();
  return (trimmed.startsWith("{") && trimmed.endsWith("}")) || (trimmed.startsWith("[") && trimmed.endsWith("]"));
}

/**
 * 统一脱敏：对象/数组递归掩码敏感键；JSON 字符串先解析再递归脱敏并保持字符串形态；
 * 纯文本中的 Bearer / token=xxx / "api_key":"xxx" 同样掩码；超长字符串截断。
 */
export function redactToolInput(value, { maxStringLength = 400, maxDepth = 5 } = {}) {
  function walk(node, depth) {
    if (node == null) return node;
    if (typeof node === "string") {
      if (looksLikeJson(node)) {
        try {
          const parsed = JSON.parse(node.trim());
          if (parsed && typeof parsed === "object") {
            const redacted = JSON.stringify(walk(parsed, depth + 1));
            return redacted.length > maxStringLength ? redacted.slice(0, maxStringLength) + "…" : redacted;
          }
        } catch {
          // fall through as plain string
        }
      }
      const masked = redactPlainText(node);
      return masked.length > maxStringLength ? masked.slice(0, maxStringLength) + "…" : masked;
    }
    if (typeof node !== "object") return node;
    if (depth >= maxDepth) return "[已截断]";
    if (Array.isArray(node)) {
      return node.slice(0, 20).map((item) => walk(item, depth + 1));
    }
    const out = {};
    for (const [key, val] of Object.entries(node)) {
      if (SENSITIVE_KEY_RE.test(key) && val !== undefined && val !== null && val !== "") {
        out[key] = "********";
      } else {
        out[key] = walk(val, depth + 1);
      }
    }
    return out;
  }
  return walk(value, 0);
}

/** 工具结果脱敏：与入参同一套规则（JSON 字符串解析、敏感键递归掩码、纯文本凭据掩码、长度截断）。 */
export function redactToolOutput(value, options = {}) {
  return redactToolInput(value, { maxStringLength: 400, maxDepth: 6, ...options });
}

/** 供前端步骤卡片展示的结果摘要：始终为脱敏后的字符串，最长 maxLength 字符。 */
export function toolOutputPreview(value, maxLength = 600) {
  if (value === undefined || value === null) return "";
  const redacted = redactToolOutput(value);
  let text;
  if (typeof redacted === "string") text = redacted;
  else {
    try {
      text = JSON.stringify(redacted);
    } catch {
      text = String(redacted);
    }
  }
  text = redactPlainText(text || "");
  return text.length > maxLength ? text.slice(0, maxLength) + "…" : text;
}

function parseJsonObject(raw) {
  if (raw && typeof raw === "object" && !Array.isArray(raw)) return raw;
  if (typeof raw === "string" && looksLikeJson(raw) && raw.trim().startsWith("{")) {
    try {
      const parsed = JSON.parse(raw.trim());
      if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) return parsed;
    } catch {
      return null;
    }
  }
  return null;
}

/**
 * 保守错误识别：只依据明确的结构化信号判定工具失败，绝不按文本关键词模糊匹配。
 */
export function isToolResultError(event, meta = {}, rawOutput) {
  const m = meta && typeof meta === "object" ? meta : {};
  if (event?.isError === true || m.isError === true || m.is_error === true) return true;
  const state = String(m.state || m.status || event?.status || "").toUpperCase();
  if (["ERROR", "FAILED", "DENIED"].includes(state)) return true;
  const parsed = parseJsonObject(rawOutput);
  if (parsed) {
    if (parsed.ok === false) return true;
    if (parsed.error != null && parsed.error !== "" && parsed.error !== false) return true;
  }
  return false;
}

function toolUseIdOf(event, meta = eventMeta(event)) {
  return String(
    event?.toolUseId ||
      event?.tool_use_id ||
      meta.toolUseId ||
      meta.tool_use_id ||
      meta.toolCallId ||
      meta.callId ||
      "",
  ).trim();
}

function durationBetween(startedAt, endedAt) {
  if (!startedAt || !endedAt) return null;
  const start = Date.parse(startedAt);
  const end = Date.parse(endedAt);
  if (!Number.isFinite(start) || !Number.isFinite(end)) return null;
  const diff = end - start;
  return diff >= 0 ? diff : null;
}

function findToolForResult(tools, toolUseId, name) {
  if (toolUseId) {
    const byId = tools.find((item) => item.toolUseId && item.toolUseId === toolUseId);
    if (byId) return byId;
  }
  const reversed = [...tools].reverse();
  return (
    reversed.find((item) => item.status === "running" && (!name || item.toolName === name)) ||
    reversed.find((item) => !name || item.toolName === name) ||
    tools[tools.length - 1]
  );
}

function parseMetaObject(raw) {
  if (!raw) return {};
  if (typeof raw === "object" && !Array.isArray(raw)) return raw;
  if (typeof raw === "string") {
    try {
      const parsed = JSON.parse(raw);
      if (parsed && typeof parsed === "object" && !Array.isArray(parsed)) return parsed;
    } catch {
      return {};
    }
  }
  return {};
}

function eventMeta(event) {
  return {
    ...parseMetaObject(event?.frameworkMeta),
    ...parseMetaObject(event?.metadata),
    ...parseMetaObject(event?.payload),
  };
}

function extractToolConfirmationRequest(event) {
  if (!event || event.eventType !== "session.requires_action") return null;
  const meta = eventMeta(event);
  const kind = String(event.kind || meta.kind || "").trim();
  const toolUseId = String(
    event.toolUseId ||
      event.tool_use_id ||
      meta.toolUseId ||
      meta.tool_use_id ||
      meta.toolCallId ||
      meta.callId ||
      "",
  ).trim();
  if (kind && kind !== "tool_confirmation") return null;
  if (!kind && !toolUseId) return null;
  const toolName = String(event.toolName || event.name || meta.toolName || meta.name || "工具").trim();
  const rawInput =
    event.toolInput !== undefined
      ? event.toolInput
      : event.inputPreview !== undefined
        ? event.inputPreview
        : meta.inputPreview !== undefined
          ? meta.inputPreview
          : meta.input !== undefined
            ? meta.input
            : {};
  return {
    toolUseId: toolUseId || `confirm-${event.id || event.seq || toolName}`,
    toolName,
    toolInput: redactToolInput(rawInput),
  };
}

function extractToolConfirmationResolution(event) {
  if (
    !event ||
    (event.eventType !== "user.tool_confirmation" &&
      event.eventType !== "session.tool_confirmation_resolved")
  ) {
    return null;
  }
  const meta = eventMeta(event);
  const toolUseId = String(
    event.toolUseId ||
      event.tool_use_id ||
      meta.toolUseId ||
      meta.tool_use_id ||
      meta.toolCallId ||
      "",
  ).trim();
  const allow =
    typeof event.allow === "boolean"
      ? event.allow
      : typeof meta.allow === "boolean"
        ? meta.allow
        : String(meta.status || "").toLowerCase() === "approved";
  const denyMessage = String(
    event.denyMessage || meta.denyMessage || meta.reason || "",
  ).trim();
  return { toolUseId, allow, denyMessage };
}

export function deltaFrom(previous, next) {
  const prev = String(previous || "");
  const value = String(next || "");
  if (!value) return "";
  if (value.startsWith(prev)) return value.slice(prev.length);
  return value;
}

export function isInternalTurn(text) {
  const value = String(text || "");
  return value.includes("你正在工作群「") || value.includes("请互相介绍并同步当前任务。") || value.includes("[DELEGATION_WAKE]") || value.includes("[CREDENTIAL_FORM_SAVED]");
}


const TERMINAL_ERROR_TYPES = new Set(["session.error", "session.status_error", "session.status_terminated"]);

function classifyChineseError(rawText = "", categoryHint = "") {
  const cat = String(categoryHint || "").trim().toLowerCase();
  const low = String(rawText || "").toLowerCase();
  if (cat === "auth" || /401|invalidapikey|invalid_api_key|unauthorized|authentication|incorrect api key/.test(low)) {
    return { category: "auth", message: "模型鉴权失败（401），请检查模型 API Key 配置或切换其他可用模型后重试。" };
  }
  if (cat === "rate_limit" || /429|too many requests|rate[_\s]?limit|throttl|quota/.test(low)) {
    return { category: "rate_limit", message: "模型请求频率或配额已达上限（429），请稍后重试或切换其他模型。" };
  }
  if (cat === "timeout" || /timeout|timed out|504|gateway timeout/.test(low)) {
    return { category: "timeout", message: "模型响应超时，请稍后重试。" };
  }
  if (cat === "network" || /connectexception|unknownhost|connection refused|connection reset|econnrefused|502|503|bad gateway|service unavailable/.test(low)) {
    return { category: "network", message: "无法连接到模型服务（网络异常），请检查模型地址配置或稍后重试。" };
  }
  return { category: cat || "other", message: "模型调用失败，请稍后重试或切换其他模型。" };
}

export function extractSessionError(event) {
  if (!event || !TERMINAL_ERROR_TYPES.has(event.eventType)) return null;
  const meta = eventMeta(event);
  const errObj =
    (meta.error && typeof meta.error === "object" ? meta.error : null) ||
    (event.error && typeof event.error === "object" ? event.error : null) ||
    {};
  const code = String(errObj.code || meta.code || event.code || "turn_failed").trim();
  const categoryHint = String(errObj.error_category || errObj.category || meta.error_category || "").trim();
  const userMsg = String(errObj.user_message || meta.user_message || "").trim();
  const rawMsg = String(errObj.message || meta.message || event.content || "").trim();
  const fallback = classifyChineseError(rawMsg || code, categoryHint);
  const hasChinese = /[\u4e00-\u9fff]/.test(userMsg || rawMsg);
  const message = userMsg || (hasChinese ? redactPlainText(rawMsg) : fallback.message);
  const retryable = errObj.retryable !== false && meta.retryable !== false;
  return {
    type: "error",
    category: categoryHint || fallback.category,
    code,
    message,
    retryable,
  };
}

export function isRunning(events) {
  for (let i = events.length - 1; i >= 0; i -= 1) {
    const type = events[i]?.eventType;
    if (type === "session.status_idle" || TERMINAL_ERROR_TYPES.has(type) || type === "session.interrupted") {
      return false;
    }
    if (
      type === "session.status_running" ||
      type === "session.run_started" ||
      type === "session.requires_action" ||
      type === "user.tool_confirmation" ||
      type === "agent.thinking" ||
      type === "agent.message" ||
      type === "agent.tool_use"
    ) {
      return true;
    }
  }
  return false;
}

export function eventsToMessages(events, { includeInternal = false } = {}) {
  const messages = [];
  let thinking = "";
  let pendingAssistant = null;
  let tools = [];
  let confirmations = [];
  let turnErrors = [];
  let skipInternal = false;
  let closed = false;

  const assistantContent = (fallbackText = "") => {
    const content = [];
    const thinkingText =
      thinking || pendingAssistant?.content?.find((block) => block.type === "thinking")?.thinking || "";
    if (thinkingText) content.push({ type: "thinking", thinking: thinkingText });
    if (pendingAssistant) {
      for (const block of pendingAssistant.content || []) {
        if (block.type !== "thinking") content.push(block);
      }
    }
    for (const conf of confirmations) content.push(conf);
    for (const tool of tools) content.push(tool);
    for (const te of turnErrors) content.push(te);
    if (fallbackText && !content.some((block) => block.type === "text" && block.text)) {
      content.push({ type: "text", text: fallbackText });
    }
    return content;
  };

  // 轮次结束时仍未收到 tool_result 的工具：中断/出错置为 error，正常 idle 视为已结束（done）。
  const settleRunningTools = (status) => {
    for (const tool of tools) {
      if (tool.status === "running") tool.status = status;
    }
  };

  const flushAssistant = (fallbackText = "") => {
    if (!pendingAssistant && (thinking || tools.length || confirmations.length || turnErrors.length || fallbackText)) {
      pendingAssistant = {
        id: `assistant-${messages.length + 1}`,
        role: "assistant",
        name: "assistant",
        content: assistantContent(fallbackText),
        created_at: "",
      };
    } else if (pendingAssistant) {
      pendingAssistant = {
        ...pendingAssistant,
        content: assistantContent(fallbackText),
      };
    }
    if (!skipInternal && pendingAssistant) messages.push(pendingAssistant);
    pendingAssistant = null;
    thinking = "";
    tools = [];
    confirmations = [];
    turnErrors = [];
  };

  for (const event of events || []) {
    const type = event?.eventType;
    if (type === "user.message") {
      flushAssistant();
      closed = false;
      const internal = !includeInternal && isInternalTurn(event.content);
      const marker = String(event.content || "");
      // 委派唤醒与凭证卡片保存后的续跑都要隐藏内部触发消息本身，但保留随后智能体的回复。
      const wakeOnly = internal && (marker.includes("[DELEGATION_WAKE]") || marker.includes("[CREDENTIAL_FORM_SAVED]"));
      skipInternal = internal && !wakeOnly;
      if (internal) {
        // 隐藏续跑触发消息，但留下边界，避免续跑前后的 assistant 消息被合并成一个气泡。
        if (marker.includes("[CREDENTIAL_FORM_SAVED]")) {
          messages.push({
            id: "credential-boundary-" + String(event.id || event.seq),
            role: "system",
            name: "credential-boundary",
            credentialBoundary: true,
            content: [],
            created_at: event.occurredAt || "",
          });
        }
        continue;
      }
      messages.push({
        id: String(event.id || event.seq),
        role: "user",
        name: "user",
        content: [{ type: "text", text: visiblePersonaUserText(event.content) }],
        created_at: event.occurredAt || "",
      });
      continue;
    }
    if (closed) continue;
    if (type === "agent.thinking") {
      thinking = String(event.content || thinking);
      continue;
    }
    if (type === "session.requires_action") {
      const req = extractToolConfirmationRequest(event);
      if (req) {
        const existing = confirmations.find((item) => item.toolUseId === req.toolUseId);
        if (existing) {
          existing.toolName = req.toolName;
          existing.toolInput = req.toolInput;
        } else {
          confirmations.push({
            type: "tool_confirmation",
            toolUseId: req.toolUseId,
            toolName: req.toolName,
            toolInput: req.toolInput,
            status: "pending",
            denyMessage: "",
          });
        }
      }
      continue;
    }
    if (type === "user.tool_confirmation" || type === "session.tool_confirmation_resolved") {
      const res = extractToolConfirmationResolution(event);
      if (res) {
        const target =
          (res.toolUseId && confirmations.find((item) => item.toolUseId === res.toolUseId)) ||
          [...confirmations].reverse().find((item) => item.status === "pending");
        if (target) {
          target.status = res.allow ? "approved" : "rejected";
          if (!res.allow) {
            target.denyMessage = res.denyMessage || "用户终止了该工具调用";
          }
        }
      }
      continue;
    }
    if (type === "agent.tool_use") {
      tools.push({
        type: "tool",
        toolUseId: toolUseIdOf(event),
        toolName: event.toolName || event.name || "工具",
        toolInput: redactToolInput(event.toolInput ?? event.content ?? {}),
        toolOutput: undefined,
        toolOutputPreview: "",
        status: "running",
        startedAt: event.occurredAt || "",
        endedAt: "",
        durationMs: null,
      });
      const startMeta = eventMcpAppMeta(event);
      if (startMeta) tools[tools.length - 1]._meta = startMeta;
      continue;
    }
    if (type === "agent.tool_result") {
      const name = event.toolName || event.name || "";
      const resultMeta = eventMeta(event);
      const current = findToolForResult(tools, toolUseIdOf(event, resultMeta), name);
      if (current) {
        const rawOutput = event.toolOutput ?? event.content ?? "";
        current.toolOutput = redactToolOutput(rawOutput);
        current.toolOutputPreview = toolOutputPreview(rawOutput);
        current.status = isToolResultError(event, resultMeta, rawOutput) ? "error" : "done";
        current.endedAt = event.occurredAt || "";
        current.durationMs = durationBetween(current.startedAt, current.endedAt);
        if (!current.toolUseId) current.toolUseId = toolUseIdOf(event, resultMeta);
        const resultAppMeta = eventMcpAppMeta(event);
        if (resultAppMeta) current._meta = resultAppMeta;
      }
      const meta = eventMeta(event);
      const resToolUseId = String(meta.toolUseId || meta.tool_use_id || meta.toolCallId || "").trim();
      const pendingConf =
        (resToolUseId && confirmations.find((item) => item.toolUseId === resToolUseId && item.status === "pending")) ||
        confirmations.find((item) => (!name || item.toolName === name) && item.status === "pending");
      if (pendingConf) {
        const denied = String(meta.state || meta.status || "").toUpperCase() === "DENIED";
        pendingConf.status = denied ? "rejected" : "approved";
      }
      continue;
    }
    if (type === "agent.message") {
      const content = [];
      if (thinking) content.push({ type: "thinking", thinking });
      content.push({ type: "text", text: String(event.content || "") });
      pendingAssistant = {
        id: String(event.id || event.seq),
        role: "assistant",
        name: "assistant",
        content,
        created_at: event.occurredAt || "",
      };
      thinking = "";
      continue;
    }
    if (type === "session.status_idle") {
      settleRunningTools("done");
      flushAssistant();
      continue;
    }
    if (TERMINAL_ERROR_TYPES.has(type)) {
      settleRunningTools("error");
      const errBlock = extractSessionError(event);
      if (errBlock) {
        const dup = turnErrors.some((e) => e.message === errBlock.message && e.category === errBlock.category);
        if (!dup) turnErrors.push(errBlock);
      }
      flushAssistant();
      continue;
    }
    if (type === "session.interrupted") {
      settleRunningTools("error");
      flushAssistant(pendingAssistant ? "" : "已停止生成");
      closed = true;
    }
  }
  flushAssistant();
  return messages;
}

export function createStreamTranslator() {
  let started = false;
  let thinking = "";
  let text = "";
  let activeTools = [];
  return {
    translate(event) {
      const out = [];
      const type = event?.eventType;
      if (type === "session.status_running" || type === "session.run_started") {
        if (!started) {
          started = true;
          thinking = "";
          text = "";
          activeTools = [];
          out.push({ type: "REPLY_START" });
        }
        return out;
      }
      if (type === "agent.thinking") {
        if (!started) {
          started = true;
          out.push({ type: "REPLY_START" });
        }
        const delta = deltaFrom(thinking, event.content);
        thinking = String(event.content || thinking);
        if (delta) out.push({ type: "THINKING_BLOCK_DELTA", delta });
        return out;
      }
      if (type === "session.requires_action") {
        const req = extractToolConfirmationRequest(event);
        if (req) {
          if (!started) {
            started = true;
            out.push({ type: "REPLY_START" });
          }
          out.push({
            type: "tool_confirmation_required",
            toolUseId: req.toolUseId,
            toolName: req.toolName,
            toolInput: req.toolInput,
          });
        }
        return out;
      }
      if (type === "user.tool_confirmation" || type === "session.tool_confirmation_resolved") {
        const res = extractToolConfirmationResolution(event);
        if (res) {
          out.push({
            type: "tool_confirmation_resolved",
            toolUseId: res.toolUseId,
            allow: res.allow,
            denyMessage: res.denyMessage,
          });
        }
        return out;
      }
      if (type === "agent.tool_use") {
        if (!started) {
          started = true;
          out.push({ type: "REPLY_START" });
        }
        const toolName = event.toolName || event.name || "工具";
        const step = {
          toolUseId: toolUseIdOf(event),
          toolName,
          status: "running",
          startedAt: event.occurredAt || "",
        };
        activeTools.push(step);
        out.push({
          type: "TOOL_CALL_START",
          tool_call_name: toolName,
          name: toolName,
          toolUseId: step.toolUseId,
          toolInput: redactToolInput(event.toolInput ?? event.content ?? {}),
          startedAt: step.startedAt,
        });
        return out;
      }
      if (type === "agent.tool_result") {
        const name = event.toolName || event.name || "";
        const meta = eventMeta(event);
        const rawOutput = event.toolOutput ?? event.content ?? "";
        const step = findToolForResult(activeTools, toolUseIdOf(event, meta), name);
        const endedAt = event.occurredAt || "";
        const status = isToolResultError(event, meta, rawOutput) ? "error" : "done";
        if (step) step.status = status;
        out.push({
          type: "TOOL_RESULT_END",
          toolUseId: (step && step.toolUseId) || toolUseIdOf(event, meta),
          toolName: (step && step.toolName) || name || "工具",
          status,
          toolOutput: redactToolOutput(rawOutput),
          toolOutputPreview: toolOutputPreview(rawOutput),
          endedAt,
          durationMs: step ? durationBetween(step.startedAt, endedAt) : null,
        });
        return out;
      }
      if (type === "agent.message") {
        if (!started) {
          started = true;
          out.push({ type: "REPLY_START" });
        }
        const delta = deltaFrom(text, event.content);
        text = String(event.content || text);
        if (delta) out.push({ type: "TEXT_BLOCK_DELTA", delta });
        return out;
      }
      if (type === "session.status_idle" || TERMINAL_ERROR_TYPES.has(type) || type === "session.interrupted") {
        if (started && type !== "session.status_idle") {
          // 中断/出错结束时，把仍在执行中的工具步骤以 error 收尾，前端不再停留在「执行中」。
          for (const step of activeTools) {
            if (step.status !== "running") continue;
            step.status = "error";
            out.push({
              type: "TOOL_RESULT_END",
              toolUseId: step.toolUseId,
              toolName: step.toolName,
              status: "error",
              toolOutput: "",
              toolOutputPreview: "",
              endedAt: event.occurredAt || "",
              durationMs: durationBetween(step.startedAt, event.occurredAt || ""),
            });
          }
        }
        if (TERMINAL_ERROR_TYPES.has(type)) {
          const errBlock = extractSessionError(event);
          if (errBlock) out.push({ ...errBlock, type: "TURN_ERROR" });
          out.push({ type: "REPLY_END" });
        } else if (started) {
          out.push({ type: "REPLY_END" });
        }
        started = false;
        thinking = "";
        text = "";
        activeTools = [];
      }
      return out;
    },
  };
}

export function lastAssistantText(events, options = {}) {
  const messages = eventsToMessages(events, { includeInternal: true, ...options });
  for (let i = messages.length - 1; i >= 0; i -= 1) {
    if (messages[i].role === "assistant") {
      return (messages[i].content || [])
        .map((block) => block.text || "")
        .filter(Boolean)
        .join("\n");
    }
  }
  return "";
}
