const SENSITIVE_KEY_RE =
  /token|secret|password|passwd|api[_-]?key|authorization|cookie|credential|appsecret|access[_-]?token|private[_-]?key/i;

export function redactToolInput(value, { maxStringLength = 400, maxDepth = 5 } = {}) {
  function walk(node, depth) {
    if (node == null) return node;
    if (typeof node === "string") {
      const trimmed = node.trim();
      if (depth === 0 && ((trimmed.startsWith("{") && trimmed.endsWith("}")) || (trimmed.startsWith("[") && trimmed.endsWith("]")))) {
        try {
          return walk(JSON.parse(trimmed), depth + 1);
        } catch {
          // fall through as plain string
        }
      }
      return node.length > maxStringLength ? node.slice(0, maxStringLength) + "…" : node;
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
  return value.includes("你正在工作群「") || value.includes("请互相介绍并同步当前任务。") || value.includes("[DELEGATION_WAKE]");
}

export function isRunning(events) {
  for (let i = events.length - 1; i >= 0; i -= 1) {
    const type = events[i]?.eventType;
    if (type === "session.status_idle" || type === "session.status_error" || type === "session.interrupted") {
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
    if (fallbackText && !content.some((block) => block.type === "text" && block.text)) {
      content.push({ type: "text", text: fallbackText });
    }
    return content;
  };

  const flushAssistant = (fallbackText = "") => {
    if (!pendingAssistant && (thinking || tools.length || confirmations.length || fallbackText)) {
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
  };

  for (const event of events || []) {
    const type = event?.eventType;
    if (type === "user.message") {
      flushAssistant();
      closed = false;
      const internal = !includeInternal && isInternalTurn(event.content);
      const wakeOnly = internal && String(event.content || "").includes("[DELEGATION_WAKE]");
      skipInternal = internal && !wakeOnly;
      if (internal) continue;
      messages.push({
        id: String(event.id || event.seq),
        role: "user",
        name: "user",
        content: [{ type: "text", text: String(event.content || "") }],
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
        toolName: event.toolName || event.name || "工具",
        toolInput: redactToolInput(event.toolInput ?? event.content ?? {}),
        toolOutput: undefined,
      });
      continue;
    }
    if (type === "agent.tool_result") {
      const name = event.toolName || event.name || "";
      const current = [...tools].reverse().find((item) => !name || item.toolName === name) || tools[tools.length - 1];
      if (current) current.toolOutput = event.toolOutput ?? event.content ?? "";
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
    if (type === "session.status_idle" || type === "session.status_error") {
      flushAssistant();
    }
    if (type === "session.interrupted") {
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
  return {
    translate(event) {
      const out = [];
      const type = event?.eventType;
      if (type === "session.status_running" || type === "session.run_started") {
        if (!started) {
          started = true;
          thinking = "";
          text = "";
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
        out.push({
          type: "TOOL_CALL_START",
          tool_call_name: event.toolName || event.name || "工具",
          name: event.toolName || event.name || "工具",
        });
        return out;
      }
      if (type === "agent.tool_result") {
        out.push({ type: "TOOL_RESULT_END" });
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
      if (type === "session.status_idle" || type === "session.status_error" || type === "session.interrupted") {
        if (started) out.push({ type: "REPLY_END" });
        started = false;
        thinking = "";
        text = "";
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
