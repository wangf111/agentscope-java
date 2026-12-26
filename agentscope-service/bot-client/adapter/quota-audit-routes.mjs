// Token Quota Budget & Admin Audit Log routes (/bot-plaza/quota/*, /bot-plaza/audit/logs).
// Proxies to aistio /api/internal/plaza/quota/* and /api/internal/plaza/audit/logs via real PlazaDbClient,
// enforcing server-side actorUserId and transparent 4xx/5xx status passthrough.

function hasPgQuotaAudit(plazaDb) {
  return Boolean(plazaDb && typeof plazaDb.listQuotaRules === "function");
}

function forwardPlazaError(res, err, json) {
  const status = Number(err?.status ?? err?.statusCode ?? 0);
  const message = err?.message || (status ? `HTTP ${status}` : "上游配额与审计服务异常");
  if (status >= 400 && status <= 599) {
    json(res, status, { error: message, detail: message });
    return;
  }
  json(res, 502, { error: message, detail: message });
}

function emptyQuotaEvaluation() {
  return {
    allowed: true,
    blocked: false,
    warning: false,
    message: "",
    matchedRules: [],
  };
}

export async function checkQuotaBeforeChat({ plazaDb, user, agentId, source = "web" }) {
  if (!plazaDb || typeof plazaDb.checkQuota !== "function" || !user?.id) {
    return { blocked: false, warning: false, message: "", result: null };
  }
  const result = await plazaDb.checkQuota(String(user.id), String(agentId || ""), String(source || "web"));
  const blocked = Boolean(result && (result.blocked === true || result.allowed === false));
  const warning = Boolean(!blocked && result && result.warning === true);
  const message = String(result?.message || "");
  return { blocked, warning, message, result };
}

export async function handleQuotaAuditRoute({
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
  const isQuotaRoute = pathname === "/bot-plaza/quota/rules"
    || pathname.startsWith("/bot-plaza/quota/rules/")
    || pathname === "/bot-plaza/quota/status";
  const isAuditRoute = pathname === "/bot-plaza/audit/logs";

  if (!isQuotaRoute && !isAuditRoute) {
    return false;
  }

  if (!user || !user.id) {
    json(res, 401, { error: "未登录或登录态已过期", detail: "未登录或登录态已过期" });
    return true;
  }

  const actorUserId = String(user.id);
  const usePg = hasPgQuotaAudit(plazaDb);

  // ---- 1. Quota Rules List & Create ----
  if (pathname === "/bot-plaza/quota/rules") {
    if (method === "GET") {
      if (!usePg) {
        json(res, 200, { items: [], total: 0 });
        return true;
      }
      try {
        const data = await plazaDb.listQuotaRules(actorUserId);
        json(res, 200, data);
      } catch (err) {
        forwardPlazaError(res, err, json);
      }
      return true;
    }
    if (method === "POST") {
      if (!usePg) {
        json(res, 501, {
          error: "当前为内存模式，配额预算管理需启用 PostgreSQL 持久化",
          detail: "当前为内存模式，配额预算管理需启用 PostgreSQL 持久化",
        });
        return true;
      }
      try {
        const body = (await readJson(req)) || {};
        const data = await plazaDb.createQuotaRule({ ...body, actorUserId });
        json(res, 201, data);
      } catch (err) {
        forwardPlazaError(res, err, json);
      }
      return true;
    }
    fail(res, 405, "不支持的请求方法");
    return true;
  }

  // ---- 2. Quota Rule Update & Delete ----
  const ruleMatch = pathname.match(/^\/bot-plaza\/quota\/rules\/([^/]+)$/);
  if (ruleMatch) {
    const id = decodeURIComponent(ruleMatch[1]);
    if (method === "PUT") {
      if (!usePg) {
        json(res, 501, {
          error: "当前为内存模式，配额预算管理需启用 PostgreSQL 持久化",
          detail: "当前为内存模式，配额预算管理需启用 PostgreSQL 持久化",
        });
        return true;
      }
      try {
        const body = (await readJson(req)) || {};
        const data = await plazaDb.updateQuotaRule(id, { ...body, actorUserId });
        json(res, 200, data);
      } catch (err) {
        forwardPlazaError(res, err, json);
      }
      return true;
    }
    if (method === "DELETE") {
      if (!usePg) {
        json(res, 501, {
          error: "当前为内存模式，配额预算管理需启用 PostgreSQL 持久化",
          detail: "当前为内存模式，配额预算管理需启用 PostgreSQL 持久化",
        });
        return true;
      }
      try {
        const data = await plazaDb.deleteQuotaRule(id, actorUserId);
        json(res, 200, data);
      } catch (err) {
        forwardPlazaError(res, err, json);
      }
      return true;
    }
    fail(res, 405, "不支持的请求方法");
    return true;
  }

  // ---- 3. Quota Status ----
  if (pathname === "/bot-plaza/quota/status") {
    if (method !== "GET") {
      fail(res, 405, "不支持的请求方法");
      return true;
    }
    if (!usePg) {
      json(res, 200, {
        actorUserId,
        myStatus: emptyQuotaEvaluation(),
      });
      return true;
    }
    try {
      const agentId = url.searchParams.get("agentId") || "";
      const data = await plazaDb.getQuotaStatus({ actorUserId, agentId });
      json(res, 200, data);
    } catch (err) {
      forwardPlazaError(res, err, json);
    }
    return true;
  }

  // ---- 4. Admin Audit Logs ----
  if (pathname === "/bot-plaza/audit/logs") {
    if (method !== "GET") {
      fail(res, 405, "不支持的请求方法");
      return true;
    }
    if (!usePg) {
      json(res, 200, { total: 0, limit: 20, offset: 0, items: [] });
      return true;
    }
    try {
      const data = await plazaDb.listAuditLogs({
        actorUserId,
        limit: url.searchParams.get("limit") || "",
        offset: url.searchParams.get("offset") || "",
        from: url.searchParams.get("from") || "",
        to: url.searchParams.get("to") || "",
        actor: url.searchParams.get("actor") || "",
        action: url.searchParams.get("action") || "",
        targetType: url.searchParams.get("targetType") || "",
        targetId: url.searchParams.get("targetId") || "",
        status: url.searchParams.get("status") || "",
      });
      json(res, 200, data);
    } catch (err) {
      forwardPlazaError(res, err, json);
    }
    return true;
  }

  return false;
}
