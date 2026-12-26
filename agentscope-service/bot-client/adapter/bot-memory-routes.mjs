import { containsSensitiveSecret, extractCandidateMemories, formatMemoryContext } from "./bot-memory.mjs";

const ADMIN_ROLES = new Set(["admin", "owner"]);

function isEvolutionAdmin(user) {
  const roles = Array.isArray(user?.roles) ? user.roles : [];
  return roles.some((role) => ADMIN_ROLES.has(String(role).toLowerCase()));
}

export async function injectMemoryContextForTurn({ plazaDb, user, agentId, text }) {
  if (!plazaDb || !user?.id || !agentId) return text;
  try {
    const mem = await plazaDb.getMemory(user.id, agentId);
    const block = formatMemoryContext({
      enabled: mem?.enabled !== false,
      privateItems: mem?.items || [],
      publicItems: mem?.public_items || [],
    });
    return block ? `${block}\n\n${text}` : text;
  } catch {
    return text;
  }
}

export async function captureExplicitTurnMemories({ plazaDb, user, agentId, userText, assistantText }) {
  if (!plazaDb || !user?.id || !agentId) return [];
  const candidates = extractCandidateMemories({ userText, assistantText });
  if (!candidates.length) return [];
  try {
    const mem = await plazaDb.getMemory(user.id, agentId);
    if (mem?.enabled === false) return [];
    const saved = [];
    for (const item of candidates) {
      const res = await plazaDb.putMemoryItem(user.id, agentId, item);
      saved.push(res);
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
        const kind = String(body?.kind || "").trim();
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
