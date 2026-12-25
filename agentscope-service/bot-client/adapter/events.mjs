export function deltaFrom(previous, next) {
  const prev = String(previous || "");
  const value = String(next || "");
  if (!value) return "";
  if (value.startsWith(prev)) return value.slice(prev.length);
  return value;
}

export function isInternalTurn(text) {
  const value = String(text || "");
  return value.includes("你正在工作群「") || value.includes("请互相介绍并同步当前任务。");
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
    for (const tool of tools) content.push(tool);
    if (fallbackText && !content.some((block) => block.type === "text" && block.text)) {
      content.push({ type: "text", text: fallbackText });
    }
    return content;
  };

  const flushAssistant = (fallbackText = "") => {
    if (!pendingAssistant && (thinking || tools.length || fallbackText)) {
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
  };

  for (const event of events || []) {
    const type = event?.eventType;
    if (type === "user.message") {
      flushAssistant();
      closed = false;
      skipInternal = !includeInternal && isInternalTurn(event.content);
      if (skipInternal) continue;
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
    if (type === "agent.tool_use") {
      tools.push({
        type: "tool",
        toolName: event.toolName || event.name || "工具",
        toolInput: event.toolInput ?? event.content ?? {},
        toolOutput: undefined,
      });
      continue;
    }
    if (type === "agent.tool_result") {
      const name = event.toolName || event.name || "";
      const current = [...tools].reverse().find((item) => !name || item.toolName === name) || tools[tools.length - 1];
      if (current) current.toolOutput = event.toolOutput ?? event.content ?? "";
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
