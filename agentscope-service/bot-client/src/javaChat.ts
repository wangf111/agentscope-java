function visiblePersonaUserText(text: string): string {
  const value = String(text || "");
  if (!value.includes("[[BOT_PERSONA_SETUP]]")) return value;
  const marker = "[用户消息]\n";
  const idx = value.lastIndexOf(marker);
  return idx >= 0 ? value.slice(idx + marker.length) : value;
}

export function eventsToMessages(events: any[]): any[] {
  const messages: any[] = [];
  let thinking = "";
  let pending: any = null;
  const flush = () => {
    if (!pending && !thinking) return;
    const content: any[] = [];
    if (thinking) content.push({ type: "thinking", thinking });
    if (pending?.content) content.push(...pending.content.filter((b: any) => b.type !== "thinking"));
    messages.push({
      id: pending?.id || `assistant-${messages.length + 1}`,
      role: "assistant",
      name: "assistant",
      content,
      created_at: pending?.created_at || "",
    });
    pending = null;
    thinking = "";
  };
  for (const event of events || []) {
    const type = event?.eventType;
    if (type === "user.message") {
      flush();
      messages.push({
        id: String(event.id || event.seq),
        role: "user",
        name: "user",
        content: [{ type: "text", text: visiblePersonaUserText(event.content) }],
        created_at: event.occurredAt || "",
      });
      continue;
    }
    if (type === "agent.thinking") {
      thinking = String(event.content || thinking);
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
    if (type === "session.status_idle") flush();
  }
  flush();
  return messages;
}

export function isRunning(events: any[]): boolean {
  for (let i = (events || []).length - 1; i >= 0; i -= 1) {
    const type = events[i]?.eventType;
    if (type === "session.status_idle" || type === "session.interrupted" || type === "session.error") return false;
    if (type === "session.status_running" || type === "session.run_started") return true;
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
        const next = String(event.content || "");
        const delta = next.startsWith(thinking) ? next.slice(thinking.length) : next;
        thinking = next || thinking;
        if (delta) out.push({ type: "THINKING_BLOCK_DELTA", delta });
        return out;
      }
      if (type === "agent.message") {
        if (!started) {
          started = true;
          out.push({ type: "REPLY_START" });
        }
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
