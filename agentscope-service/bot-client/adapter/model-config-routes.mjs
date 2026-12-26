// Model Parameter Configuration routes (/bot-plaza/models/*).
// Proxies to aistio /api/internal/plaza/models/* via real PlazaDbClient in PG mode,
// enforcing server-side actorUserId and transparent 4xx/5xx status passthrough.

function hasPgModelConfig(plazaDb) {
  return Boolean(plazaDb && typeof plazaDb.listPlatformModels === "function");
}

function forwardPlazaError(res, err, fail) {
  const status = Number(err?.status ?? err?.statusCode ?? 0);
  if (status >= 400 && status <= 599) {
    fail(res, status, err?.message || `HTTP ${status}`);
    return;
  }
  fail(res, 502, err?.message || "上游模型配置服务异常");
}

function parseBoolParam(raw) {
  const s = String(raw || "").trim().toLowerCase();
  return s === "1" || s === "true";
}

function emptyBotModelConfig(agentId) {
  return {
    agentId: String(agentId || ""),
    modelSource: "",
    modelRefId: "",
    params: {},
    locked: false,
    updatedBy: "",
    updatedAt: "",
  };
}

export async function handleModelConfigRoute({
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
}) {
  if (!pathname.startsWith("/bot-plaza/models/")) {
    return false;
  }

  if (!user || !user.id) {
    fail(res, 401, "未登录或登录态已过期");
    return true;
  }

  const actorUserId = String(user.id);
  const usePg = hasPgModelConfig(plazaDb);

  // ---- 1. Platform Model Catalog ----
  if (pathname === "/bot-plaza/models/platform") {
    if (method === "GET") {
      if (!usePg) {
        json(res, 200, { items: [] });
        return true;
      }
      try {
        const includeDisabled = parseBoolParam(url.searchParams.get("includeDisabled"));
        const data = await plazaDb.listPlatformModels({ actorUserId, includeDisabled });
        json(res, 200, data);
      } catch (err) {
        forwardPlazaError(res, err, fail);
      }
      return true;
    }
    if (method === "POST") {
      if (!usePg) {
        fail(res, 501, "当前为内存模式，模型配置需启用 PostgreSQL 持久化");
        return true;
      }
      try {
        const body = (await readJson(req)) || {};
        const data = await plazaDb.createPlatformModel({ ...body, actorUserId });
        json(res, 201, data);
      } catch (err) {
        forwardPlazaError(res, err, fail);
      }
      return true;
    }
  }

  const platformIdMatch = pathname.match(/^\/bot-plaza\/models\/platform\/([^/]+)$/);
  if (platformIdMatch) {
    const id = decodeURIComponent(platformIdMatch[1]);
    if (method === "PUT") {
      if (!usePg) {
        fail(res, 501, "当前为内存模式，模型配置需启用 PostgreSQL 持久化");
        return true;
      }
      try {
        const body = (await readJson(req)) || {};
        const data = await plazaDb.updatePlatformModel(id, { ...body, actorUserId });
        json(res, 200, data);
      } catch (err) {
        forwardPlazaError(res, err, fail);
      }
      return true;
    }
    if (method === "DELETE") {
      if (!usePg) {
        fail(res, 501, "当前为内存模式，模型配置需启用 PostgreSQL 持久化");
        return true;
      }
      try {
        const data = await plazaDb.deletePlatformModel(id, actorUserId);
        json(res, 200, data);
      } catch (err) {
        forwardPlazaError(res, err, fail);
      }
      return true;
    }
  }

  // ---- 2. Personal Custom Models ----
  if (pathname === "/bot-plaza/models/personal") {
    if (method === "GET") {
      if (!usePg) {
        json(res, 200, { items: [] });
        return true;
      }
      try {
        const data = await plazaDb.listPersonalModels(actorUserId);
        json(res, 200, data);
      } catch (err) {
        forwardPlazaError(res, err, fail);
      }
      return true;
    }
    if (method === "POST") {
      if (!usePg) {
        fail(res, 501, "当前为内存模式，模型配置需启用 PostgreSQL 持久化");
        return true;
      }
      try {
        const body = (await readJson(req)) || {};
        const data = await plazaDb.createPersonalModel({ ...body, actorUserId });
        json(res, 201, data);
      } catch (err) {
        forwardPlazaError(res, err, fail);
      }
      return true;
    }
  }

  const personalIdMatch = pathname.match(/^\/bot-plaza\/models\/personal\/([^/]+)$/);
  if (personalIdMatch) {
    const id = decodeURIComponent(personalIdMatch[1]);
    if (method === "PUT") {
      if (!usePg) {
        fail(res, 501, "当前为内存模式，模型配置需启用 PostgreSQL 持久化");
        return true;
      }
      try {
        const body = (await readJson(req)) || {};
        const data = await plazaDb.updatePersonalModel(id, { ...body, actorUserId });
        json(res, 200, data);
      } catch (err) {
        forwardPlazaError(res, err, fail);
      }
      return true;
    }
    if (method === "DELETE") {
      if (!usePg) {
        fail(res, 501, "当前为内存模式，模型配置需启用 PostgreSQL 持久化");
        return true;
      }
      try {
        const data = await plazaDb.deletePersonalModel(id, actorUserId);
        json(res, 200, data);
      } catch (err) {
        forwardPlazaError(res, err, fail);
      }
      return true;
    }
  }

  // ---- 3. Bot Default Model & Lock ----
  const botMatch = pathname.match(/^\/bot-plaza\/models\/bots\/([^/]+)$/);
  if (botMatch) {
    const agentId = decodeURIComponent(botMatch[1]);
    if (method === "GET") {
      if (!usePg) {
        json(res, 200, {
          config: emptyBotModelConfig(agentId),
          platformDefault: null,
          canEdit: false,
        });
        return true;
      }
      try {
        const data = await plazaDb.getBotModelConfig(agentId, actorUserId);
        json(res, 200, data);
      } catch (err) {
        forwardPlazaError(res, err, fail);
      }
      return true;
    }
    if (method === "PUT") {
      if (!usePg) {
        fail(res, 501, "当前为内存模式，模型配置需启用 PostgreSQL 持久化");
        return true;
      }
      try {
        const body = (await readJson(req)) || {};
        const data = await plazaDb.putBotModelConfig(agentId, { ...body, actorUserId });
        json(res, 200, data);
      } catch (err) {
        forwardPlazaError(res, err, fail);
      }
      return true;
    }
  }

  // ---- 4. Conversation-level Override & Reset ----
  const convMatch = pathname.match(/^\/bot-plaza\/models\/conversations\/([^/]+)$/);
  if (convMatch) {
    const sessionId = decodeURIComponent(convMatch[1]);
    if (method === "GET") {
      const agentId = String(url.searchParams.get("agentId") || "").trim();
      if (!usePg) {
        json(res, 200, {
          pref: null,
          botConfig: emptyBotModelConfig(agentId),
          locked: false,
          canOverride: true,
          platformModels: [],
          personalModels: [],
          platformDefault: null,
        });
        return true;
      }
      try {
        const data = await plazaDb.getConversationModelPref(sessionId, { actorUserId, agentId });
        json(res, 200, data);
      } catch (err) {
        forwardPlazaError(res, err, fail);
      }
      return true;
    }
    if (method === "PUT") {
      if (!usePg) {
        fail(res, 501, "当前为内存模式，模型配置需启用 PostgreSQL 持久化");
        return true;
      }
      try {
        const body = (await readJson(req)) || {};
        const data = await plazaDb.putConversationModelPref(sessionId, { ...body, actorUserId });
        json(res, 200, data);
      } catch (err) {
        forwardPlazaError(res, err, fail);
      }
      return true;
    }
    if (method === "DELETE") {
      if (!usePg) {
        json(res, 200, { reset: true, sessionId });
        return true;
      }
      try {
        const data = await plazaDb.deleteConversationModelPref(sessionId, actorUserId);
        json(res, 200, data);
      } catch (err) {
        forwardPlazaError(res, err, fail);
      }
      return true;
    }
  }

  fail(res, 404, "未找到模型配置接口");
  return true;
}
