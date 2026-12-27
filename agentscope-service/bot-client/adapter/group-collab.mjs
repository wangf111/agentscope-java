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
    "3. 不要向用户提问。预算、权重等可自行写明假设的非必要信息，请直接写假设后继续。",
    "4. 你的回复不会直接出现在群聊里，而是交给协调 Bot 收口。",
    "5. 不要调用工具去起子代理，不要把工作转交给其他 Bot。",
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
    `你是工作群「${groupName}」的协调 Bot。用户刚交代了一件事，你只负责分派或提问，不要自己长篇作答。`,
    `用户原话：${userText}`,
    restrict,
    "先判断：有没有「缺了就给不出用户要的最终交付」的关键信息（例如选型却没给竞品名称）。",
    "- 预算、权重、篇幅等可以写明假设的，不算关键信息，不要问。",
    "- 若缺关键信息，且群内上下文也没有：只问一句，问清那一项即可，然后停止，不要分派。",
    "- 若不缺：把工作拆成至少 2 个彼此独立、可同时开工的任务。每个任务只靠用户原话就能做完，禁止「基于调研结果 / 根据上一位产出 / 核对事实清单后给推荐结论」这类依赖。核对与最终推荐留给你收口时做。",
    "只输出一个 JSON 对象，不要其它文字、不要 Markdown 代码围栏、不要调用工具、不要起子代理：",
    '{"action":"clarify","question":"只一句问清关键信息"}',
    "或",
    '{"action":"assign","assignments":[{"bot":"成员显示名","task":"独立具体任务","depends_on":[]}]}',
    "assign 时：bot 必须逐字等于上面群成员显示名（例如正好是「调研员」「分析师」），禁止编造人名或其它称呼；depends_on 一律给空数组；task 必须彼此独立；至少 2 项（成员不足则能派几个派几个）。",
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
    `你是工作群「${groupName}」的协调 Bot。执行 Bot 已完成各自部分，请给出一条结论。`,
    `用户原话：${userText || ""}`,
    processText ? `各执行 Bot 的过程结果：\n${processText}` : "",
    contextText ? `群内可见消息：\n${contextText}` : "",
    `群成员：${memberListText}`,
    "先判断关键输入是否仍缺失（缺了就做不到用户要求的最终交付，例如没给竞品名称却要求选型结论）。",
    "- 若仍缺失：不要编框架充数，不要自称可直接使用或可直接发老板。只输出一句提问：",
    '{"action":"clarify","question":"只一句问清关键信息"}',
    "- 若不缺失：输出可直接使用的结论（针对用户已给出的具体对象），严格三节：",
    "【结果】……",
    "【依据】……",
    "【未完成】……（若全部完成写「无」）",
    "要求：不要再 @ 任何 Bot，不要客套；不要调用工具、不要起子代理。",
    "若执行结果声明「等待他人产出」或只是空框架，把该部分写入【未完成】，不要当成已完成。",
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

/**
 * Extract a JSON object from model text (raw or fenced). Returns null if none.
 */
export function extractJsonObject(text) {
  const raw = String(text || "").trim();
  if (!raw) return null;
  const tryParse = (s) => {
    try {
      return JSON.parse(s);
    } catch {
      return null;
    }
  };
  let parsed = tryParse(raw);
  if (parsed && typeof parsed === "object") return parsed;
  const fence = raw.match(/```(?:json)?\s*([\s\S]*?)```/i);
  if (fence) {
    parsed = tryParse(fence[1].trim());
    if (parsed && typeof parsed === "object") return parsed;
  }
  const start = raw.indexOf("{");
  const end = raw.lastIndexOf("}");
  if (start >= 0 && end > start) {
    parsed = tryParse(raw.slice(start, end + 1));
    if (parsed && typeof parsed === "object") return parsed;
  }
  return null;
}

/**
 * Parse coordinator intake/conclusion structured result.
 * @returns {{ ok: boolean, action: 'clarify'|'assign'|'conclude'|'fail', question?: string, assignments?: array, conclusionText?: string, reason?: string }}
 */
export function parseIntakeResult(replyText, botMembers) {
  const text = String(replyText || "").trim();
  if (!text || text === "（回复超时）") {
    return { ok: false, action: "fail", reason: "empty_or_timeout", assignments: [] };
  }
  const obj = extractJsonObject(text);
  if (obj) {
    const action = String(obj.action || "").toLowerCase();
    if (action === "clarify") {
      const question = String(obj.question || obj.ask || "").trim();
      if (!question) return { ok: false, action: "fail", reason: "clarify_missing_question", assignments: [] };
      return { ok: true, action: "clarify", question, assignments: [] };
    }
    if (action === "assign") {
      const rows = Array.isArray(obj.assignments) ? obj.assignments : [];
      const assignments = [];
      const used = new Set();
      for (const row of rows) {
        const botName = String(row.bot || row.botName || row.name || "").trim();
        const taskText = String(row.task || row.taskText || "").trim();
        if (!botName || !taskText) continue;
        const m =
          botMembers.find((x) => String(x.display_name || "").trim() === botName) ||
          botMembers.find((x) => x.member_id === botName);
        if (!m?.member_id || used.has(m.member_id)) continue;
        used.add(m.member_id);
        const dependsOn = Array.isArray(row.depends_on || row.dependsOn)
          ? (row.depends_on || row.dependsOn).map(String).filter(Boolean)
          : [];
        assignments.push({
          botId: m.member_id,
          botName: String(m.display_name || m.member_id),
          taskText,
          dependsOn,
        });
      }
      if (!assignments.length) {
        return { ok: false, action: "fail", reason: "assign_empty", assignments: [] };
      }
      return { ok: true, action: "assign", assignments };
    }
  }

  // Fallback: line-based @Name task (still valid structured-ish); never invent tasks.
  const parsed = parseExplicitAssignments(text, botMembers);
  if (parsed.ok && parsed.assignments?.length) {
    return {
      ok: true,
      action: "assign",
      assignments: parsed.assignments.map((a) => ({ ...a, dependsOn: a.dependsOn || [] })),
    };
  }

  // Plain clarify sentence heuristic: short question ending with ?/？ and no @ assignments
  if (/[？?]/.test(text) && text.length <= 200 && !parseBotMentions(text, botMembers).length) {
    return { ok: true, action: "clarify", question: text.replace(/^协调[^：:]*[：:]\s*/, "").trim(), assignments: [] };
  }

  // Conclusion body (【结果】…)
  if (/【结果】/.test(text)) {
    return { ok: true, action: "conclude", conclusionText: text, assignments: [] };
  }

  return { ok: false, action: "fail", reason: "unparsed", assignments: [] };
}

/** Filter to assignments that do not depend on other executors' outputs. */
export function selectIndependentAssignments(assignments) {
  return (assignments || []).filter((a) => !Array.isArray(a.dependsOn) || a.dependsOn.length === 0);
}

export const INTAKE_KIND = "intake";
export const CONCLUSION_KIND = "conclusion";
export const CLARIFY_KIND = "clarify";
export const SUMMARY_KIND = CONCLUSION_KIND; // backward-compatible alias
export const ASSIGNMENT_NOTICE_KIND = INTAKE_KIND;

export function isIntakeMessage(msg) {
  if (!msg) return false;
  if (msg.kind === INTAKE_KIND || msg.message_kind === INTAKE_KIND) return true;
  return msg.sender_type === "system" && (msg.sender_id === "intake" || msg.sender_id === "assignment");
}

export function isClarifyMessage(msg) {
  if (!msg) return false;
  if (msg.kind === CLARIFY_KIND || msg.message_kind === CLARIFY_KIND) return true;
  return msg.sender_type === "system" && msg.sender_id === "clarify";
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

export function isProcessSystemNotice(msg) {
  if (!msg) return false;
  if (msg.sender_type !== "system") return false;
  if (isIntakeMessage(msg) || isConclusionMessage(msg) || isClarifyMessage(msg)) return false;
  return true;
}

export function isBusySessionError(err) {
  if (!err) return false;
  const status = Number(err.status || err.statusCode || 0);
  const msg = String(err.message || err || "");
  // Exact managed-session busy (status may be 503, 409, or missing when wrapped)
  if (/managed session is busy/i.test(msg)) return true;
  if (status === 503 && /\bbusy\b/i.test(msg)) return true;
  if (/\b503\b/.test(msg) && /\bbusy\b/i.test(msg)) return true;
  return false;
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


export function executorResultMissing(item) {
  if (!item) return true;
  const status = String(item.status || "");
  const content = String(item.content || "").trim();
  if (status !== "done") return true;
  if (!content) return true;
  if (
    content === "executor_reply_timeout" ||
    content === "executor_result_missing" ||
    content === "executor_session_failed" ||
    content === "（执行失败）" ||
    content === "（回复超时）"
  ) return true;
  return false;
}

export function missingExecutorReason(item) {
  if (!item) return "没有本轮过程记录";
  const status = String(item.status || "");
  const content = String(item.content || "").trim();
  if (status !== "done") return "状态为 " + (status || "空") + (content ? "，" + content.slice(0, 180) : "");
  if (!content) return "状态为 done，但结果内容为空";
  return "结果是失败标记：" + content.slice(0, 180);
}

/** System-authored conclusion when an assigned executor has no usable result. */
export function buildMissingExecutorConclusion(missing) {
  const rows = (missing || []).filter((row) => row && row.name);
  const lines = rows.map((row) => "- " + row.name + "：" + (row.reason || "执行结果缺失"));
  return [
    "【结果】",
    "本轮有执行 Bot 的结果缺失，这条结论不能直接使用、不能转发、不能发给老板。",
    "",
    "【依据】",
    "按本轮过程记录判断，以下执行 Bot 没有可用结果：",
    ...(lines.length ? lines : ["- 未记录到可用的执行结果"]),
    "",
    "【未完成】",
    "缺失的执行 Bot：" + (rows.map((row) => row.name).join("、") || "未知") + "。",
  ].join("\n");
}
