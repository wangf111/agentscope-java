import {
  containsSensitiveSecret,
  extractCandidateMemories,
  findConflictFactId,
  formatMemoryContext,
  parseLlmMemoryOperations,
} from "./bot-memory.mjs";

const ADMIN_ROLES = new Set(["admin", "owner"]);

function isEvolutionAdmin(user) {
  const roles = Array.isArray(user?.roles) ? user.roles : [];
  return roles.some((role) => ADMIN_ROLES.has(String(role).toLowerCase()));
}

function appendUniqueLine(existing, line) {
  const add = String(line || "").trim();
  if (!add) return String(existing || "").trim();
  const lines = String(existing || "")
    .split(/\r?\n/)
    .map((s) => s.trim())
    .filter(Boolean);
  if (lines.includes(add)) return lines.join("\n");
  lines.push(add);
  return lines.join("\n");
}

function assertSelfOnlyUserMemoryTarget(user, url, body) {
  const queryTarget = String(url?.searchParams?.get("userId") || url?.searchParams?.get("user_id") || "").trim();
  if (queryTarget && queryTarget !== user.id) {
    return "个人记忆与偏好严格仅本人可见与操作，禁止跨用户访问";
  }
  const bodyTarget = String(body?.userId || body?.user_id || "").trim();
  if (bodyTarget && bodyTarget !== user.id) {
    return "个人记忆与偏好严格仅本人可见与操作，禁止跨用户访问";
  }
  return "";
}

export async function injectMemoryContextForTurn({ plazaDb, user, agentId, text }) {
  if (!plazaDb || !user?.id || !agentId) return text;
  try {
    let bundle = null;
    if (typeof plazaDb.getUserMemoryBundle === "function") {
      try {
        bundle = await plazaDb.getUserMemoryBundle(user.id, user.id);
      } catch {
        bundle = null;
      }
    }
    const globalEnabled = bundle?.profile?.global_enabled !== false;
    if (!globalEnabled) return text;

    const mem = typeof plazaDb.getMemory === "function" ? await plazaDb.getMemory(user.id, agentId) : null;
    const block = formatMemoryContext({
      globalEnabled,
      enabled: mem?.enabled !== false,
      facts: bundle?.facts || [],
      userProfile: bundle?.profile || null,
      projectContexts: bundle?.projects || [],
      privateItems: mem?.items || [],
      publicItems: mem?.public_items || [],
    });
    return block ? `${block}\n\n${text}` : text;
  } catch {
    return text;
  }
}

export async function captureExplicitTurnMemories({
  plazaDb,
  user,
  agentId,
  sessionId = "",
  userText = "",
  assistantText = "",
  llmExtractor = null,
}) {
  if (!plazaDb || !user?.id || !agentId) return [];
  const rawUserText = String(userText || "").trim();
  if (!rawUserText || containsSensitiveSecret(rawUserText)) return [];

  try {
    let bundle = null;
    if (typeof plazaDb.getUserMemoryBundle === "function") {
      try {
        bundle = await plazaDb.getUserMemoryBundle(user.id, user.id);
      } catch {
        bundle = null;
      }
    }
    const profile = bundle?.profile || { global_enabled: true, auto_memory_mode: "auto", custom_rules: "" };
    if (profile.global_enabled === false || profile.auto_memory_mode === "off") {
      return [];
    }

    const mode = String(profile.auto_memory_mode || "auto").toLowerCase();
    const existingFacts = Array.isArray(bundle?.facts) ? bundle.facts : [];

    // 1. Try async LLM extraction first (6s timeout handled in Go control plane or injected llmExtractor)
    let llmOps = [];
    let usedLlm = false;
    const extractorFn =
      typeof llmExtractor === "function"
        ? llmExtractor
        : typeof plazaDb.extractUserMemoryWithLLM === "function"
          ? (payload) => plazaDb.extractUserMemoryWithLLM(user.id, payload, user.id)
          : null;

    if (extractorFn) {
      try {
        const llmRes = await extractorFn({
          agent_id: agentId,
          user_text: rawUserText,
          assistant_text: String(assistantText || "").slice(0, 800),
          existing_facts: existingFacts.slice(0, 40).map((f) => ({
            id: f.id,
            category: f.category,
            fact: f.fact,
          })),
        });
        if (llmRes && llmRes.used_llm === true) {
          usedLlm = true;
          llmOps = parseLlmMemoryOperations(llmRes.operations ?? llmRes);
        }
      } catch {
        usedLlm = false;
        llmOps = [];
      }
    }

    const saved = [];

    // 2a. Apply LLM operations if LLM succeeded
    if (usedLlm) {
      if (!llmOps.length) return [];
      if (mode === "confirm" && typeof plazaDb.createUserMemorySuggestion === "function") {
        for (const op of llmOps) {
          if (op.action === "delete") continue;
          const res = await plazaDb.createUserMemorySuggestion(
            user.id,
            {
              scope: op.category,
              agent_id: agentId,
              target_path: op.replaces_id || "",
              title: op.action === "replace" ? "更新记忆" : "",
              content: op.fact,
              source_excerpt: rawUserText.slice(0, 180),
            },
            user.id,
          );
          saved.push(res);
        }
        return saved;
      }

      // auto mode
      for (const op of llmOps) {
        if (op.action === "delete" && op.replaces_id && typeof plazaDb.deleteUserMemoryFact === "function") {
          const res = await plazaDb.deleteUserMemoryFact(user.id, op.replaces_id, user.id);
          saved.push(res);
          continue;
        }
        if (typeof plazaDb.upsertUserMemoryFact === "function") {
          const res = await plazaDb.upsertUserMemoryFact(
            user.id,
            {
              category: op.category,
              fact: op.fact,
              source: "auto",
              replaces_id: op.replaces_id || "",
              session_id: sessionId,
              agent_id: agentId,
            },
            user.id,
          );
          saved.push(res);
        }
      }
      return saved;
    }

    // 2b. Graceful deterministic fallback with conflict detection against existingFacts
    const candidates = extractCandidateMemories({ userText: rawUserText, assistantText });
    if (!candidates.length) return [];

    if (mode === "confirm" && typeof plazaDb.createUserMemorySuggestion === "function") {
      for (const item of candidates) {
        const scope = item.scope === "bot_private" ? "bot_private" : item.category || item.scope || "behavior";
        const replacesId =
          scope === "bot_private" ? "" : findConflictFactId(existingFacts, scope, item.content);
        const res = await plazaDb.createUserMemorySuggestion(
          user.id,
          {
            scope,
            agent_id: scope === "bot_private" ? agentId : "",
            target_path: replacesId || item.path || "",
            title: item.title || "",
            content: item.content,
            source_excerpt: rawUserText.slice(0, 180),
          },
          user.id,
        );
        saved.push(res);
      }
      return saved;
    }

    // auto mode deterministic fallback
    let botMemEnabled = null;
    let currentRules = String(profile.custom_rules || "");
    const existingProjects = Array.isArray(bundle?.projects) ? bundle.projects : [];

    for (const item of candidates) {
      const scope = item.scope || "bot_private";
      if (scope !== "bot_private" && typeof plazaDb.upsertUserMemoryFact === "function") {
        const category = item.category || (scope === "project" ? "project" : "behavior");
        const replacesId = findConflictFactId(existingFacts, category, item.content);
        const res = await plazaDb.upsertUserMemoryFact(
          user.id,
          {
            category,
            fact: item.content,
            source: "auto",
            replaces_id: replacesId,
            session_id: sessionId,
            agent_id: agentId,
          },
          user.id,
        );
        if (res?.fact) {
          const idx = existingFacts.findIndex((f) => f.id === res.fact.id);
          if (idx >= 0) existingFacts[idx] = res.fact;
          else existingFacts.unshift(res.fact);
        }
        saved.push(res);
        continue;
      }

      if (scope === "profile" && typeof plazaDb.updateUserMemoryProfile === "function") {
        const nextRules = appendUniqueLine(currentRules, item.content);
        if (nextRules !== currentRules) {
          const res = await plazaDb.updateUserMemoryProfile(user.id, { custom_rules: nextRules }, user.id);
          currentRules = nextRules;
          saved.push(res);
        }
        continue;
      }
      if (scope === "project" && typeof plazaDb.createUserProject === "function") {
        const name = String(item.title || "日常项目背景").trim();
        const existing = existingProjects.find(
          (p) => String(p?.name || "").trim().toLowerCase() === name.toLowerCase(),
        );
        if (existing && typeof plazaDb.updateUserProject === "function") {
          const res = await plazaDb.updateUserProject(user.id, existing.id, { summary: item.content, enabled: true }, user.id);
          saved.push(res);
        } else {
          const res = await plazaDb.createUserProject(user.id, { name, summary: item.content, enabled: true }, user.id);
          if (res?.project) existingProjects.push(res.project);
          saved.push(res);
        }
        continue;
      }
      if (botMemEnabled === null && typeof plazaDb.getMemory === "function") {
        const mem = await plazaDb.getMemory(user.id, agentId);
        botMemEnabled = mem?.enabled !== false;
      }
      if (botMemEnabled !== false && typeof plazaDb.putMemoryItem === "function") {
        const res = await plazaDb.putMemoryItem(user.id, agentId, { path: item.path, content: item.content });
        saved.push(res);
      }
    }
    return saved;
  } catch {
    return [];
  }
}

export async function handleBotMemoryRoute({
  req,
  res,
  url,
  pathname,
  method,
  user,
  plazaDb,
  json,
  fail,
  readJson,
  assertVisibleBot,
}) {
  // Enterprise cross-bot User Memory Center routes (/bot-plaza/user-memory/*)
  if (pathname === "/bot-plaza/user-memory" || pathname.startsWith("/bot-plaza/user-memory/")) {
    if (!plazaDb) return fail(res, 503, "个人记忆中心需要 PostgreSQL 控制面支持"), true;
    try {
      const queryErr = assertSelfOnlyUserMemoryTarget(user, url, null);
      if (queryErr) return fail(res, 403, queryErr), true;

      if (pathname === "/bot-plaza/user-memory" && method === "GET") {
        const data = await plazaDb.getUserMemoryBundle(user.id, user.id);
        json(res, 200, data);
        return true;
      }
      if (pathname === "/bot-plaza/user-memory/profile" && method === "PUT") {
        const body = await readJson(req);
        const bodyErr = assertSelfOnlyUserMemoryTarget(user, url, body);
        if (bodyErr) return fail(res, 403, bodyErr), true;
        if (
          containsSensitiveSecret(body?.role_title) ||
          containsSensitiveSecret(body?.reply_style_custom) ||
          containsSensitiveSecret(body?.custom_rules)
        ) {
          return fail(res, 400, "疑似包含明文密钥、手机号或银行卡号，已拦截保存"), true;
        }
        const data = await plazaDb.updateUserMemoryProfile(user.id, body || {}, user.id);
        json(res, 200, data);
        return true;
      }

      // Grok-Bot facts routes
      if (pathname === "/bot-plaza/user-memory/facts" && method === "GET") {
        const category = String(url.searchParams.get("category") || "").trim();
        const q = String(url.searchParams.get("q") || "").trim();
        const data = await plazaDb.listUserMemoryFacts(user.id, { category, q }, user.id);
        json(res, 200, data);
        return true;
      }
      if (pathname === "/bot-plaza/user-memory/facts" && method === "POST") {
        const body = await readJson(req);
        const bodyErr = assertSelfOnlyUserMemoryTarget(user, url, body);
        if (bodyErr) return fail(res, 403, bodyErr), true;
        const fact = String(body?.fact || "").trim();
        if (!fact) return fail(res, 400, "请填写记忆内容"), true;
        if (containsSensitiveSecret(fact)) {
          return fail(res, 400, "记忆内容疑似包含明文密钥、Token、手机号或银行卡号，已拦截保存"), true;
        }
        const data = await plazaDb.upsertUserMemoryFact(
          user.id,
          {
            category: String(body?.category || "behavior").trim(),
            fact,
            source: String(body?.source || "manual").trim(),
            replaces_id: String(body?.replaces_id || "").trim(),
            session_id: String(body?.session_id || "").trim(),
            agent_id: String(body?.agent_id || "").trim(),
          },
          user.id,
        );
        json(res, 201, data);
        return true;
      }
      const factUndoMatch = pathname.match(/^\/bot-plaza\/user-memory\/facts\/([^/]+)\/undo$/);
      if (factUndoMatch && method === "POST") {
        const factId = decodeURIComponent(factUndoMatch[1]);
        const data = await plazaDb.undoUserMemoryFact(user.id, factId, user.id);
        json(res, 200, data);
        return true;
      }
      const factMatch = pathname.match(/^\/bot-plaza\/user-memory\/facts\/([^/]+)$/);
      if (factMatch) {
        const factId = decodeURIComponent(factMatch[1]);
        if (method === "PATCH") {
          const body = await readJson(req);
          const bodyErr = assertSelfOnlyUserMemoryTarget(user, url, body);
          if (bodyErr) return fail(res, 403, bodyErr), true;
          if (containsSensitiveSecret(body?.fact)) {
            return fail(res, 400, "记忆内容疑似包含明文密钥、Token、手机号或银行卡号，已拦截保存"), true;
          }
          const data = await plazaDb.updateUserMemoryFact(user.id, factId, body || {}, user.id);
          json(res, 200, data);
          return true;
        }
        if (method === "DELETE") {
          const data = await plazaDb.deleteUserMemoryFact(user.id, factId, user.id);
          json(res, 200, data);
          return true;
        }
      }

      if (pathname === "/bot-plaza/user-memory/recent-notices" && method === "GET") {
        const sessionId = String(url.searchParams.get("session_id") || "").trim();
        const agentId = String(url.searchParams.get("agent_id") || "").trim();
        const data = await plazaDb.getUserMemoryRecentNotices(user.id, { sessionId, agentId }, user.id);
        json(res, 200, data);
        return true;
      }
      if (pathname === "/bot-plaza/user-memory/notices/dismiss" && method === "POST") {
        const body = await readJson(req);
        const bodyErr = assertSelfOnlyUserMemoryTarget(user, url, body);
        if (bodyErr) return fail(res, 403, bodyErr), true;
        const data = await plazaDb.dismissUserMemoryNotices(user.id, body || {}, user.id);
        json(res, 200, data);
        return true;
      }

      if (pathname === "/bot-plaza/user-memory/projects" && method === "POST") {
        const body = await readJson(req);
        const bodyErr = assertSelfOnlyUserMemoryTarget(user, url, body);
        if (bodyErr) return fail(res, 403, bodyErr), true;
        const name = String(body?.name || "").trim();
        const summary = String(body?.summary || "").trim();
        if (!name || !summary) return fail(res, 400, "请填写项目名称和一句话背景"), true;
        if (containsSensitiveSecret(name) || containsSensitiveSecret(summary)) {
          return fail(res, 400, "项目内容疑似包含明文密钥、手机号或银行卡号，已拦截保存"), true;
        }
        const data = await plazaDb.createUserProject(
          user.id,
          { name, summary, enabled: body?.enabled !== false },
          user.id,
        );
        json(res, 201, data);
        return true;
      }
      const projMatch = pathname.match(/^\/bot-plaza\/user-memory\/projects\/([^/]+)$/);
      if (projMatch) {
        const projectId = decodeURIComponent(projMatch[1]);
        if (method === "PATCH") {
          const body = await readJson(req);
          const bodyErr = assertSelfOnlyUserMemoryTarget(user, url, body);
          if (bodyErr) return fail(res, 403, bodyErr), true;
          if (containsSensitiveSecret(body?.name) || containsSensitiveSecret(body?.summary)) {
            return fail(res, 400, "项目内容疑似包含明文密钥、手机号或银行卡号，已拦截保存"), true;
          }
          const data = await plazaDb.updateUserProject(user.id, projectId, body || {}, user.id);
          json(res, 200, data);
          return true;
        }
        if (method === "DELETE") {
          const data = await plazaDb.deleteUserProject(user.id, projectId, user.id);
          json(res, 200, data);
          return true;
        }
      }
      if (pathname === "/bot-plaza/user-memory/suggestions" && method === "GET") {
        const status = String(url.searchParams.get("status") || "pending").trim();
        const data = await plazaDb.listUserMemorySuggestions(user.id, status, user.id);
        json(res, 200, data);
        return true;
      }
      if (pathname === "/bot-plaza/user-memory/suggestions" && method === "POST") {
        const body = await readJson(req);
        const bodyErr = assertSelfOnlyUserMemoryTarget(user, url, body);
        if (bodyErr) return fail(res, 403, bodyErr), true;
        if (
          containsSensitiveSecret(body?.title) ||
          containsSensitiveSecret(body?.content) ||
          containsSensitiveSecret(body?.source_excerpt)
        ) {
          return fail(res, 400, "建议内容疑似包含明文密钥、手机号或银行卡号，已拦截保存"), true;
        }
        const data = await plazaDb.createUserMemorySuggestion(user.id, body || {}, user.id);
        json(res, 201, data);
        return true;
      }
      const sugActionMatch = pathname.match(/^\/bot-plaza\/user-memory\/suggestions\/([^/]+)\/(accept|dismiss)$/);
      if (sugActionMatch && method === "POST") {
        const sugId = decodeURIComponent(sugActionMatch[1]);
        const action = sugActionMatch[2];
        const data =
          action === "accept"
            ? await plazaDb.acceptUserMemorySuggestion(user.id, sugId, user.id)
            : await plazaDb.dismissUserMemorySuggestion(user.id, sugId, user.id);
        json(res, 200, data);
        return true;
      }
      if (pathname === "/bot-plaza/user-memory/bot-memories" && method === "GET") {
        const data = await plazaDb.listUserBotMemories(user.id, user.id);
        json(res, 200, data);
        return true;
      }
    } catch (error) {
      fail(res, Number(error?.status) || 400, error?.message || "个人记忆操作失败");
      return true;
    }
    return false;
  }

  const memMatch = pathname.match(/^\/bot-plaza\/bots\/([^/]+)\/memory(?:\/(toggle|items|versions|rollback))?$/);
  if (memMatch) {
    if (!plazaDb) return fail(res, 503, "记忆服务需要 PostgreSQL 控制面支持"), true;
    const agentId = decodeURIComponent(memMatch[1]);
    const sub = memMatch[2] || "";
    try {
      if (assertVisibleBot) await assertVisibleBot(user, agentId);
      if (method === "GET" && sub === "") {
        const data = await plazaDb.getMemory(user.id, agentId);
        json(res, 200, data);
        return true;
      }
      if (method === "PUT" && sub === "toggle") {
        const body = await readJson(req);
        if (typeof body?.enabled !== "boolean") return fail(res, 400, "缺少 enabled 布尔值"), true;
        const data = await plazaDb.toggleMemory(user.id, agentId, body.enabled);
        json(res, 200, data);
        return true;
      }
      if (method === "PUT" && sub === "items") {
        const body = await readJson(req);
        const memPath = String(body?.path || "").trim();
        const content = String(body?.content || "").trim();
        if (!memPath || !content) return fail(res, 400, "请填写记忆名称与内容"), true;
        if (containsSensitiveSecret(content) || containsSensitiveSecret(memPath)) {
          return fail(res, 400, "疑似包含明文密钥或敏感凭据，已拦截写入"), true;
        }
        const data = await plazaDb.putMemoryItem(user.id, agentId, { path: memPath, content });
        json(res, 200, data);
        return true;
      }
      if (method === "DELETE" && sub === "items") {
        const memPath = String(url.searchParams.get("path") || "").trim();
        if (!memPath) return fail(res, 400, "缺少 path 参数"), true;
        const data = await plazaDb.deleteMemoryItem(user.id, agentId, memPath);
        json(res, 200, data);
        return true;
      }
      if (method === "GET" && sub === "versions") {
        const memPath = String(url.searchParams.get("path") || "").trim();
        if (!memPath) return fail(res, 400, "缺少 path 参数"), true;
        const data = await plazaDb.listMemoryVersions(user.id, agentId, memPath);
        json(res, 200, data);
        return true;
      }
      if (method === "POST" && sub === "rollback") {
        const body = await readJson(req);
        const memPath = String(body?.path || "").trim();
        const version = Number(body?.version || 0);
        if (!memPath || !Number.isInteger(version) || version <= 0) {
          return fail(res, 400, "请提供合法的 path 与目标版本号"), true;
        }
        const data = await plazaDb.rollbackMemoryItem(user.id, agentId, { path: memPath, version });
        json(res, 200, data);
        return true;
      }
    } catch (error) {
      fail(res, Number(error?.status) || 400, error?.message || "记忆操作失败");
      return true;
    }
    return false;
  }

  const evoReviewMatch = pathname.match(/^\/bot-plaza\/bots\/([^/]+)\/evolution\/proposals\/([^/]+)\/review$/);
  if (evoReviewMatch && method === "POST") {
    if (!plazaDb) return fail(res, 503, "进化审批需要 PostgreSQL 控制面支持"), true;
    if (!isEvolutionAdmin(user)) return fail(res, 403, "仅管理员或 Bot 所有者可以审批进化提案"), true;
    const agentId = decodeURIComponent(evoReviewMatch[1]);
    const proposalId = decodeURIComponent(evoReviewMatch[2]);
    try {
      if (assertVisibleBot) await assertVisibleBot(user, agentId);
      const body = await readJson(req);
      const decision = String(body?.decision || "").trim().toLowerCase();
      const reason = String(body?.reason || "").trim();
      if (decision !== "approve" && decision !== "reject") {
        return fail(res, 400, "decision 仅支持 approve 或 reject"), true;
      }
      if (decision === "reject" && !reason) {
        return fail(res, 400, "驳回提案时必须填写审批原因"), true;
      }
      const data = await plazaDb.reviewEvolutionProposal(proposalId, {
        decision,
        reviewer_id: user.id,
        reason,
      });
      json(res, 200, data);
    } catch (error) {
      fail(res, Number(error?.status) || 400, error?.message || "审批进化提案失败");
    }
    return true;
  }

  const evoMatch = pathname.match(/^\/bot-plaza\/bots\/([^/]+)\/evolution\/(proposals|versions|rollback)$/);
  if (evoMatch) {
    if (!plazaDb) return fail(res, 503, "进化管理需要 PostgreSQL 控制面支持"), true;
    const agentId = decodeURIComponent(evoMatch[1]);
    const sub = evoMatch[2];
    try {
      if (assertVisibleBot) await assertVisibleBot(user, agentId);
      if (method === "GET" && sub === "proposals") {
        const status = String(url.searchParams.get("status") || "").trim();
        const data = await plazaDb.listEvolutionProposals(agentId, { status });
        json(res, 200, data);
        return true;
      }
      if (method === "POST" && sub === "proposals") {
        const body = await readJson(req);
        const kind = String(body?.kind || "").trim().toLowerCase();
        if (kind !== "system_prompt" && kind !== "public_knowledge") {
          return fail(res, 400, "kind 仅支持 system_prompt 或 public_knowledge"), true;
        }
        const title = String(body?.title || "").trim();
        const proposedContent = String(body?.proposed_content || "").trim();
        if (!title || !proposedContent) return fail(res, 400, "请填写提案标题与建议内容"), true;
        if (containsSensitiveSecret(proposedContent) || containsSensitiveSecret(title) || containsSensitiveSecret(body?.rationale)) {
          return fail(res, 400, "提案内容疑似包含明文密钥或敏感凭据，已拦截提交"), true;
        }
        const data = await plazaDb.createEvolutionProposal(agentId, {
          kind,
          title,
          rationale: String(body?.rationale || "").trim(),
          proposed_content: proposedContent,
          target_path: String(body?.target_path || "").trim(),
          submitter_id: user.id,
          submitter_name: user.display_name || user.username || user.id,
        });
        json(res, 201, data);
        return true;
      }
      if (method === "GET" && sub === "versions") {
        const data = await plazaDb.listEvolutionVersions(agentId);
        json(res, 200, data);
        return true;
      }
      if (method === "POST" && sub === "rollback") {
        if (!isEvolutionAdmin(user)) return fail(res, 403, "仅管理员或 Bot 所有者可以回滚 Bot 版本"), true;
        const body = await readJson(req);
        const targetVersion = Number(body?.target_version || 0);
        if (!Number.isInteger(targetVersion) || targetVersion <= 0) {
          return fail(res, 400, "请提供合法的目标版本号"), true;
        }
        const data = await plazaDb.rollbackEvolutionVersion(agentId, {
          target_version: targetVersion,
          reviewer_id: user.id,
          reason: String(body?.reason || "").trim(),
        });
        json(res, 200, data);
        return true;
      }
    } catch (error) {
      fail(res, Number(error?.status) || 400, error?.message || "进化操作失败");
      return true;
    }
    return false;
  }

  return false;
}
