// Group collaboration helpers: mention boundary matching, assignment parsing,
// intake / executor / conclusion prompts for Grok-like multi-bot work groups.
// Incremental module — does not replace bot-comm orchestration.

const NAME_CHAR_RE = /[\w\u4e00-\u9fa5.-]/;

export function isNameChar(ch) {
  return typeof ch === "string" && ch.length > 0 && NAME_CHAR_RE.test(ch);
}

/** Find non-prefix-overlapping @name spans. `@调研` must not hit name `调研员`. */
export function findMentionSpans(text, name) {
  const raw = String(text || "");
  const needle = `@${String(name || "")}`;
  if (!raw || needle === "@") return [];
  const spans = [];
  let from = 0;
  while (from < raw.length) {
    const idx = raw.indexOf(needle, from);
    if (idx < 0) break;
    const after = raw[idx + needle.length];
    if (after === undefined || !isNameChar(after)) {
      spans.push({ start: idx, end: idx + needle.length, name: String(name) });
    }
    from = idx + 1;
  }
  return spans;
}

/**
 * Parse @mentions against bot members.
 * - @所有人 / @everyone → all bots except excludeBotId
 * - Longest / boundary-safe: `@调研` never matches display_name `调研员`
 * - Returns member_id list in appearance order
 */
export function parseBotMentions(content, botMembers, excludeBotId = "") {
  const text = String(content || "");
  if (!text || !botMembers?.length) return [];
  const lower = text.toLowerCase();
  if (text.includes("@所有人") || lower.includes("@everyone")) {
    return botMembers
      .filter((m) => m.member_id && m.member_id !== excludeBotId)
      .map((m) => m.member_id);
  }

  const candidates = [];
  for (const m of botMembers) {
    if (!m?.member_id || m.member_id === excludeBotId) continue;
    const name = String(m.display_name || "").trim();
    if (name) {
      for (const span of findMentionSpans(text, name)) {
        candidates.push({ id: m.member_id, name, start: span.start, end: span.end, len: span.end - span.start });
      }
    }
    for (const span of findMentionSpans(text, m.member_id)) {
      candidates.push({
        id: m.member_id,
        name: m.member_id,
        start: span.start,
        end: span.end,
        len: span.end - span.start,
      });
    }
  }
  // Prefer earlier position; at same start prefer longer match
  candidates.sort((a, b) => a.start - b.start || b.len - a.len);
  const occupied = [];
  const targets = [];
  const seen = new Set();
  for (const c of candidates) {
    if (occupied.some((u) => !(c.end <= u.start || c.start >= u.end))) continue;
    occupied.push({ start: c.start, end: c.end });
    if (!seen.has(c.id)) {
      seen.add(c.id);
      targets.push(c.id);
    }
  }
  return targets;
}

/**
 * Parse explicit "@Name 任务" assignment lines from user or coordinator text.
 * Returns { ok, reason, mentionedIds, assignments:[{botId,botName,taskText}] }
 */
export function parseExplicitAssignments(content, botMembers) {
  const text = String(content || "");
  const mentionedIds = parseBotMentions(text, botMembers);
  if (!mentionedIds.length) {
    return { ok: false, reason: "no_mention", mentionedIds: [], assignments: [] };
  }
  if (mentionedIds.length > 1) {
    // Try line-based: each line starting with @Name task
    const lines = text.split(/\r?\n/).map((l) => l.trim()).filter(Boolean);
    const assignments = [];
    const used = new Set();
    for (const line of lines) {
      for (const m of botMembers) {
        if (!m?.member_id || used.has(m.member_id)) continue;
        const name = String(m.display_name || "").trim();
        const needles = [name, m.member_id].filter(Boolean);
        for (const n of needles) {
          const spans = findMentionSpans(line, n);
          if (!spans.length) continue;
          const span = spans[0];
          if (span.start > 2) continue; // must be near start of line
          const taskText = line.slice(span.end).replace(/^[:：\s\-—]+/, "").trim();
          if (!taskText) continue;
          assignments.push({
            botId: m.member_id,
            botName: name || m.member_id,
            taskText,
          });
          used.add(m.member_id);
          break;
        }
      }
    }
    if (assignments.length >= 2) {
      return { ok: true, reason: "line_assignments", mentionedIds, assignments };
    }
    // Same-line pattern: @A 做X，@B 做Y
    const inline = [];
    const ordered = [];
    for (const id of mentionedIds) {
      const m = botMembers.find((x) => x.member_id === id);
      if (!m) continue;
      const name = String(m.display_name || "").trim() || id;
      const spans = findMentionSpans(text, name).concat(findMentionSpans(text, id));
      if (!spans.length) continue;
      spans.sort((a, b) => a.start - b.start);
      ordered.push({ botId: id, botName: name, start: spans[0].start, end: spans[0].end });
    }
    ordered.sort((a, b) => a.start - b.start);
    for (let i = 0; i < ordered.length; i++) {
      const cur = ordered[i];
      const nextStart = i + 1 < ordered.length ? ordered[i + 1].start : text.length;
      const taskText = text.slice(cur.end, nextStart).replace(/^[:：\s,，、;；\-—]+/, "").replace(/[,，、;；]+$/, "").trim();
      if (taskText) {
        inline.push({ botId: cur.botId, botName: cur.botName, taskText });
      }
    }
    if (inline.length === mentionedIds.length && inline.every((a) => a.taskText)) {
      return { ok: true, reason: "inline_assignments", mentionedIds, assignments: inline };
    }
    return { ok: false, reason: "ambiguous_multi_mention", mentionedIds, assignments: [] };
  }

  // Single mention
  const botId = mentionedIds[0];
  const m = botMembers.find((x) => x.member_id === botId);
  const botName = String(m?.display_name || botId);
  const escaped = botName.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  const taskText =
    text
      .replace(new RegExp("@" + escaped, "g"), "")
      .replace(new RegExp("@" + botId.replace(/[.*+?^${}()|[\]\\]/g, "\\$&"), "g"), "")
      .trim() || text;
  return {
    ok: true,
    reason: "single",
    mentionedIds,
    assignments: [{ botId, botName, taskText }],
  };
}

export function formatIntakeNotice(assignments, coordinatorName = "") {
  const rows = (assignments || []).filter((a) => a?.botName || a?.botId);
  if (!rows.length) {
    return coordinatorName
      ? `已接手。由 ${coordinatorName} 直接处理。`
      : "已接手。";
  }
  const parts = rows.map((a) => `@${a.botName || a.botId}（${a.taskText || "负责对应部分"}）`);
  const who = coordinatorName ? `${coordinatorName} 已接手` : "已接手";
  return `${who}。这件事分给：${parts.join("；")}。`;
}

/** @deprecated old name — keep alias for tests migrating */
export function formatAssignmentNotice(assignments) {
  return formatIntakeNotice(assignments);
}

export function buildExecutorPrompt({ groupName, botName, taskText, userText, contextText }) {
  return [
    `你是工作群「${groupName}」中的执行 Bot「${botName}」。`,
    `用户原话：${userText || "（见上下文）"}`,
    `你只负责这一部分：${taskText || "完成分配给你的工作"}`,
    contextText ? `参考上下文：\n${contextText}` : "",
    "要求：",
    "1. 只回答你负责的部分，给出可被汇总的实质结果与简要依据。",
    "2. 不要 @ 其他 Bot，不要客套寒暄，不要讨论分工。",
    "3. 不要向用户追问；缺信息时在结果里写明假设。",
    "4. 你的回复不会直接出现在群聊里，而是交给协调 Bot 收口。",
  ]
    .filter(Boolean)
    .join("\n");
}

/** @deprecated alias */
export function buildAssigneePrompt(args) {
  return buildExecutorPrompt({
    groupName: args.groupName,
    botName: args.botName,
    taskText: args.taskText,
    userText: args.userText || "",
    contextText: args.contextText,
  });
}

export function buildIntakePrompt({ groupName, memberListText, userText, restrictToNames = [] }) {
  const restrict =
    restrictToNames?.length > 0
      ? `只能从以下成员中分派：${restrictToNames.map((n) => "@" + n).join("、")}。`
      : `可从群成员中分派：${memberListText}。`;
  return [
    `你是工作群「${groupName}」的协调 Bot。用户刚交代了一件事，你需要接手并分派。`,
    `用户原话：${userText}`,
    restrict,
    "请用尽量少的行写出分派，每行一个：`@名字 具体任务`。",
    "要求：",
    "1. 不要自己长篇作答，不要客套。",
    "2. 至少分派 2 个执行 Bot（若成员不足则全部分派）。",
    "3. 不要 @ 用户，不要追问用户。",
    "4. 不要写汇总结论，只要分派。",
  ].join("\n");
}

/** @deprecated alias for old name */
export function buildCoordinatorDispatchPrompt(args) {
  return buildIntakePrompt(args);
}

export function buildConclusionPrompt({
  groupName,
  memberListText,
  userText,
  processText,
  contextText,
}) {
  return [
    `你是工作群「${groupName}」的协调 Bot。执行 Bot 已完成各自部分，请给出一条可直接使用的结论。`,
    `用户原话：${userText || ""}`,
    processText ? `各执行 Bot 的过程结果：\n${processText}` : "",
    contextText ? `群内可见消息：\n${contextText}` : "",
    `群成员：${memberListText}`,
    "请严格按下面三节输出（缺一不可）：",
    "【结果】……",
    "【依据】……",
    "【未完成】……（若全部完成写「无」）",
    "要求：不要再 @ 任何 Bot，不要客套，不要让用户再追问才能用。",
  ]
    .filter(Boolean)
    .join("\n");
}

/** @deprecated alias */
export function buildSummaryPrompt({ groupName, memberListText, contextText, manual, userText, processText }) {
  return buildConclusionPrompt({
    groupName,
    memberListText,
    userText: userText || (manual ? "（用户要求现在汇总）" : ""),
    processText,
    contextText,
  });
}

export const INTAKE_KIND = "intake";
export const CONCLUSION_KIND = "conclusion";
export const SUMMARY_KIND = CONCLUSION_KIND; // backward-compatible alias
export const ASSIGNMENT_NOTICE_KIND = INTAKE_KIND;

export function isIntakeMessage(msg) {
  if (!msg) return false;
  if (msg.kind === INTAKE_KIND || msg.message_kind === INTAKE_KIND) return true;
  return msg.sender_type === "system" && (msg.sender_id === "intake" || msg.sender_id === "assignment");
}

export function isConclusionMessage(msg) {
  if (!msg) return false;
  if (msg.kind === CONCLUSION_KIND || msg.message_kind === CONCLUSION_KIND) return true;
  if (msg.kind === "summary" || msg.message_kind === "summary") return true;
  return (
    msg.sender_type === "system" &&
    (msg.sender_id === "conclusion" || msg.sender_id === "summary")
  );
}

export function isSummaryMessage(msg) {
  return isConclusionMessage(msg);
}

export function isTrivialAck(text) {
  const t = String(text || "").trim();
  if (!t) return true;
  return /^(收到|好的|嗯|ok|okay|roger|了解|明白|知道了)[。.!！]?$/i.test(t);
}

/** Partition key per bot so executors can run in parallel (queue still serializes within one partition). */
export function groupBotPartitionKey(groupId, botId) {
  return `group:${groupId}:bot:${botId}`;
}
