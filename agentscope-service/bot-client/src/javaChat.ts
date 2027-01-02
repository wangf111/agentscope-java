import { durationBetweenMs } from "./turnDuration.ts";

function visiblePersonaUserText(text: string): string {
  const value = String(text || "");
  if (!value.includes("[[BOT_PERSONA_SETUP]]")) return value;
  const marker = "[用户消息]\n";
  const idx = value.lastIndexOf(marker);
  return idx >= 0 ? value.slice(idx + marker.length) : value;
}

function eventMeta(event: any): Record<string, any> {
  const raw = event?.frameworkMeta ?? event?.metadata ?? event?.payload;
  if (raw && typeof raw === "object" && !Array.isArray(raw)) return raw;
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

function toolUseIdOf(event: any): string {
  const meta = eventMeta(event);
  return String(
    event?.toolUseId || event?.tool_use_id || meta.toolUseId || meta.tool_use_id || meta.toolCallId || meta.callId || "",
  ).trim();
}

function extractToolConfirmationRequest(event: any) {
  if (!event || event.eventType !== "session.requires_action") return null;
  const meta = eventMeta(event);
  const kind = String(event.kind || meta.kind || "").trim();
  const toolUseId = toolUseIdOf(event);
  if (kind && kind !== "tool_confirmation") return null;
  if (!kind && !toolUseId) return null;
  return {
    toolUseId: toolUseId || `confirm-${event.id || event.seq || event.toolName || "tool"}`,
    toolName: String(event.toolName || event.name || meta.toolName || "工具").trim(),
    toolInput: event.toolInput ?? event.inputPreview ?? meta.inputPreview ?? meta.input ?? {},
  };
}

function extractToolConfirmationResolution(event: any) {
  if (!event || (event.eventType !== "user.tool_confirmation" && event.eventType !== "session.tool_confirmation_resolved")) {
    return null;
  }
  const meta = eventMeta(event);
  const allow =
    typeof event.allow === "boolean"
      ? event.allow
      : typeof meta.allow === "boolean"
        ? meta.allow
        : String(meta.status || "").toLowerCase() === "approved";
  return {
    toolUseId: toolUseIdOf(event),
    allow,
    denyMessage: String(event.denyMessage || meta.denyMessage || meta.reason || "").trim(),
  };
}

export function eventsToMessages(events: any[]): any[] {
  const messages: any[] = [];
  let thinking = "";
  let pending: any = null;
  let tools: any[] = [];
  let confirmations: any[] = [];

  const assistantContent = () => {
    const content: any[] = [];
    if (thinking) content.push({ type: "thinking", thinking });
    if (pending?.content) content.push(...pending.content.filter((block: any) => block.type !== "thinking"));
    content.push(...confirmations);
    content.push(...tools);
    return content;
  };

  let turnStartedAt = "";
  let turnEndedAt = "";
  const markTurnTime = (event: any) => {
    if (event?.occurredAt) turnEndedAt = String(event.occurredAt);
  };

  const flush = () => {
    if (!pending && !thinking && !tools.length && !confirmations.length) return;
    const endedAt = turnEndedAt || pending?.created_at || "";
    messages.push({
      id: pending?.id || `assistant-${messages.length + 1}`,
      role: "assistant",
      name: "assistant",
      content: assistantContent(),
      created_at: endedAt,
      started_at: turnStartedAt,
      ended_at: endedAt,
      durationMs: durationBetweenMs(turnStartedAt, endedAt),
    });
    pending = null;
    thinking = "";
    tools = [];
    confirmations = [];
  };

  for (const event of events || []) {
    const type = event?.eventType;
    if (type === "user.message") {
      flush();
      turnStartedAt = event.occurredAt || "";
      turnEndedAt = turnStartedAt;
      messages.push({
        id: String(event.id || event.seq),
        role: "user",
        name: "user",
        content: [{ type: "text", text: visiblePersonaUserText(event.content) }],
        created_at: event.occurredAt || "",
      });
      continue;
    }
    markTurnTime(event);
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
        const apply = (item: any) => {
          item.status = res.allow ? "approved" : "rejected";
          if (!res.allow) item.denyMessage = res.denyMessage || "用户终止了该工具调用";
        };
        const target =
          (res.toolUseId && confirmations.find((item) => item.toolUseId === res.toolUseId)) ||
          [...confirmations].reverse().find((item) => item.status === "pending");
        if (target) {
          apply(target);
        } else {
          for (let i = messages.length - 1; i >= 0; i -= 1) {
            const content = messages[i]?.content;
            if (!Array.isArray(content)) continue;
            const flushed =
              (res.toolUseId &&
                content.find((block: any) => block?.type === "tool_confirmation" && block.toolUseId === res.toolUseId)) ||
              [...content].reverse().find((block: any) => block?.type === "tool_confirmation" && block.status === "pending");
            if (flushed) {
              apply(flushed);
              break;
            }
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
        toolInput: event.toolInput ?? event.content ?? {},
        status: "running",
        startedAt: event.occurredAt || "",
        durationMs: typeof event.durationMs === "number" ? event.durationMs : null,
      });
      continue;
    }
    if (type === "agent.tool_result") {
      const id = toolUseIdOf(event);
      const meta = eventMeta(event);
      const stateStr = String(meta.state || meta.status || "").toUpperCase();
      const isErr = stateStr === "ERROR" || stateStr === "FAILED" || meta.isError === true || meta.is_error === true;
      const current =
        (id && tools.find((item) => item.toolUseId === id)) ||
        [...tools].reverse().find((item) => item.status === "running");
      const rawOut = event.toolOutput ?? event.content ?? "";
      if (current) {
        current.toolOutput = rawOut;
        current.status = isErr ? "error" : "done";
        current.truncated = Boolean(meta.truncated);
        if (typeof event.durationMs === "number" && Number.isFinite(event.durationMs)) {
          current.durationMs = event.durationMs;
        } else if (current.startedAt && event.occurredAt) {
          current.durationMs = durationBetweenMs(current.startedAt, event.occurredAt);
        }
      } else {
        tools.push({
          type: "tool",
          toolUseId: id,
          toolName: event.toolName || event.name || "工具",
          toolOutput: rawOut,
          status: isErr ? "error" : "done",
          truncated: Boolean(meta.truncated),
          durationMs: typeof event.durationMs === "number" ? event.durationMs : null,
        });
      }
      continue;
    }
    if (type === "agent.message") {
      pending = {
        id: String(event.id || event.seq),
        content: [{ type: "text", text: String(event.content || "") }],
        created_at: event.occurredAt || "",
      };
      continue;
    }
    if (type === "session.status_idle" || type === "session.interrupted" || type === "session.error") flush();
  }
  flush();
  return messages;
}

export function isRunning(events: any[]): boolean {
  for (let i = (events || []).length - 1; i >= 0; i -= 1) {
    const type = events[i]?.eventType;
    if (type === "session.status_idle" || type === "session.interrupted" || type === "session.error") return false;
    if (
      type === "session.status_running" ||
      type === "session.run_started" ||
      type === "session.requires_action" ||
      type === "session.status_requires_action" ||
      type === "agent.thinking" ||
      type === "agent.message" ||
      type === "agent.tool_use"
    ) {
      return true;
    }
  }
  return false;
}

export function createStreamTranslator() {
  let started = false;
  let thinking = "";
  let text = "";
  return {
    translate(event: any) {
      const out: any[] = [];
      const type = event?.eventType;
      const start = () => {
        if (!started) {
          started = true;
          thinking = "";
          text = "";
          out.push({ type: "REPLY_START" });
        }
      };
      if (type === "session.status_running" || type === "session.run_started") {
        start();
        return out;
      }
      if (type === "agent.thinking") {
        start();
        const next = String(event.content || "");
        const delta = next.startsWith(thinking) ? next.slice(thinking.length) : next;
        thinking = next || thinking;
        if (delta) out.push({ type: "THINKING_BLOCK_DELTA", delta });
        return out;
      }
      if (type === "session.requires_action") {
        const req = extractToolConfirmationRequest(event);
        if (req) {
          start();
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
        start();
        const toolName = event.toolName || event.name || "工具";
        out.push({
          type: "TOOL_CALL_START",
          tool_call_name: toolName,
          name: toolName,
          toolUseId: toolUseIdOf(event),
          toolInput: event.toolInput ?? event.content ?? {},
        });
        return out;
      }
      if (type === "agent.tool_result") {
        const meta = eventMeta(event);
        const stateStr = String(meta.state || meta.status || "").toUpperCase();
        const isErr = stateStr === "ERROR" || stateStr === "FAILED" || meta.isError === true || meta.is_error === true;
        out.push({
          type: "TOOL_RESULT_END",
          toolUseId: toolUseIdOf(event),
          toolName: event.toolName || event.name || "工具",
          status: isErr ? "error" : "done",
          toolOutput: event.toolOutput ?? event.content ?? "",
          truncated: Boolean(meta.truncated),
          durationMs: typeof event.durationMs === "number" ? event.durationMs : null,
        });
        return out;
      }
      if (type === "agent.message") {
        start();
        const next = String(event.content || "");
        const delta = next.startsWith(text) ? next.slice(text.length) : next;
        text = next || text;
        if (delta) out.push({ type: "TEXT_BLOCK_DELTA", delta });
        return out;
      }
      if (type === "session.status_idle" || type === "session.interrupted" || type === "session.error") {
        if (started) out.push({ type: "REPLY_END" });
        started = false;
        thinking = "";
        text = "";
      }
      return out;
    },
  };
}
