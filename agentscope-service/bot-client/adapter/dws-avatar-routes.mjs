import { resolveControlBase } from "./java.mjs";

export function createDwsAvatarControlClient(options = {}) {
  const fetchImpl = options.fetchImpl || fetch;

  async function request(method, pathname, { actorUserId = "", body } = {}) {
    const baseUrl = String(options.baseUrl || resolveControlBase()).replace(/\/$/, "");
    const internalToken = String(
      options.internalToken !== undefined
        ? options.internalToken
        : process.env.BUILDER_INTERNAL_TOKEN || "",
    );
    const headers = {
      Accept: "application/json",
      ...(body !== undefined ? { "Content-Type": "application/json" } : {}),
    };
    if (internalToken) {
      headers["X-Builder-Internal-Token"] = internalToken;
    }
    const actor = String(actorUserId || "").trim();
    if (actor) {
      headers["X-Builder-Real-Actor"] = actor;
    }
    const res = await fetchImpl(baseUrl + "/api/internal/plaza" + pathname, {
      method,
      headers,
      body: body !== undefined ? JSON.stringify(body) : undefined,
    });
    const text = await res.text();
    let parsed = null;
    try {
      parsed = text ? JSON.parse(text) : null;
    } catch {
      parsed = { raw: text };
    }
    if (!res.ok) {
      const err = new Error(parsed?.error || parsed?.message || text || ("HTTP " + res.status));
      err.status = res.status;
      throw err;
    }
    return parsed;
  }

  return {
    request,
    getAccount(actorUserId) {
      return request("GET", "/dws-avatar/account", { actorUserId });
    },
    updateSettings(payload, actorUserId) {
      return request("PUT", "/dws-avatar/account/settings", {
        actorUserId,
        body: { ...(payload || {}), actorUserId },
      });
    },
    unbindAccount(actorUserId) {
      return request("DELETE", "/dws-avatar/account", { actorUserId });
    },
    startLogin(payload, actorUserId) {
      return request("POST", "/dws-avatar/login/start", {
        actorUserId,
        body: { ...(payload || {}), actorUserId },
      });
    },
    getLoginStatus(actorUserId) {
      return request("GET", "/dws-avatar/login/status", { actorUserId });
    },
    emergencyStop(payload, actorUserId) {
      return request("POST", "/dws-avatar/emergency-stop", {
        actorUserId,
        body: { ...(payload || {}), actorUserId },
      });
    },
    resume(actorUserId) {
      return request("POST", "/dws-avatar/resume", {
        actorUserId,
        body: { actorUserId },
      });
    },
    listRoutes(actorUserId) {
      return request("GET", "/dws-avatar/routes", { actorUserId });
    },
    createRoute(payload, actorUserId) {
      return request("POST", "/dws-avatar/routes", {
        actorUserId,
        body: { ...(payload || {}), actorUserId },
      });
    },
    updateRoute(id, payload, actorUserId) {
      return request("PUT", "/dws-avatar/routes/" + encodeURIComponent(id), {
        actorUserId,
        body: { ...(payload || {}), actorUserId },
      });
    },
    deleteRoute(id, actorUserId) {
      return request("DELETE", "/dws-avatar/routes/" + encodeURIComponent(id), { actorUserId });
    },
    listDrafts(actorUserId, { status = "", kind = "" } = {}) {
      const qs = new URLSearchParams();
      if (status) qs.set("status", status);
      if (kind) qs.set("kind", kind);
      const suffix = qs.toString() ? "?" + qs.toString() : "";
      return request("GET", "/dws-avatar/drafts" + suffix, { actorUserId });
    },
    sendDraft(id, payload, actorUserId) {
      return request("POST", "/dws-avatar/drafts/" + encodeURIComponent(id) + "/send", {
        actorUserId,
        body: { ...(payload || {}), actorUserId },
      });
    },
    dismissDraft(id, actorUserId) {
      return request("POST", "/dws-avatar/drafts/" + encodeURIComponent(id) + "/dismiss", {
        actorUserId,
        body: { actorUserId },
      });
    },
    listAuditLogs(actorUserId, limit = 50) {
      const qs = new URLSearchParams();
      if (limit) qs.set("limit", String(limit));
      return request("GET", "/dws-avatar/audit-logs?" + qs.toString(), { actorUserId });
    },
    processEvent(payload, actorUserId) {
      return request("POST", "/dws-avatar/events/process", {
        actorUserId,
        body: { ...(payload || {}), actorUserId },
      });
    },
  };
}

function actorIdOf(user) {
  return String(user?.id || user?.user_id || user?.sub || "").trim();
}

export async function handleDwsAvatarRoute({
  req,
  res,
  url,
  pathname,
  method,
  user,
  controlClient,
  json,
  fail,
  readJson,
}) {
  if (!pathname.startsWith("/bot-plaza/dws-avatar")) {
    return false;
  }
  const actorUserId = actorIdOf(user);
  if (!actorUserId) {
    fail(res, 401, "未登录，无法访问个人钉钉 DWS 分身");
    return true;
  }

  try {
    if (pathname === "/bot-plaza/dws-avatar/account" && method === "GET") {
      json(res, 200, await controlClient.getAccount(actorUserId));
      return true;
    }
    if (pathname === "/bot-plaza/dws-avatar/account/settings" && method === "PUT") {
      const body = await readJson(req);
      json(res, 200, await controlClient.updateSettings(body, actorUserId));
      return true;
    }
    if (pathname === "/bot-plaza/dws-avatar/account" && method === "DELETE") {
      json(res, 200, await controlClient.unbindAccount(actorUserId));
      return true;
    }
    if (pathname === "/bot-plaza/dws-avatar/login/start" && method === "POST") {
      const body = await readJson(req).catch(() => ({}));
      json(res, 200, await controlClient.startLogin(body, actorUserId));
      return true;
    }
    if (pathname === "/bot-plaza/dws-avatar/login/status" && method === "GET") {
      json(res, 200, await controlClient.getLoginStatus(actorUserId));
      return true;
    }
    if (pathname === "/bot-plaza/dws-avatar/emergency-stop" && method === "POST") {
      const body = await readJson(req).catch(() => ({}));
      json(res, 200, await controlClient.emergencyStop(body, actorUserId));
      return true;
    }
    if (pathname === "/bot-plaza/dws-avatar/resume" && method === "POST") {
      json(res, 200, await controlClient.resume(actorUserId));
      return true;
    }
    if (pathname === "/bot-plaza/dws-avatar/routes" && method === "GET") {
      json(res, 200, await controlClient.listRoutes(actorUserId));
      return true;
    }
    if (pathname === "/bot-plaza/dws-avatar/routes" && method === "POST") {
      const body = await readJson(req);
      json(res, 201, await controlClient.createRoute(body, actorUserId));
      return true;
    }
    const routeMatch = pathname.match(/^\/bot-plaza\/dws-avatar\/routes\/([^/]+)$/);
    if (routeMatch) {
      const id = decodeURIComponent(routeMatch[1]);
      if (method === "PUT") {
        const body = await readJson(req);
        json(res, 200, await controlClient.updateRoute(id, body, actorUserId));
        return true;
      }
      if (method === "DELETE") {
        json(res, 200, await controlClient.deleteRoute(id, actorUserId));
        return true;
      }
    }
    if (pathname === "/bot-plaza/dws-avatar/drafts" && method === "GET") {
      const status = url.searchParams.get("status") || "";
      const kind = url.searchParams.get("kind") || "";
      json(res, 200, await controlClient.listDrafts(actorUserId, { status, kind }));
      return true;
    }
    const draftSendMatch = pathname.match(/^\/bot-plaza\/dws-avatar\/drafts\/([^/]+)\/send$/);
    if (draftSendMatch && method === "POST") {
      const id = decodeURIComponent(draftSendMatch[1]);
      const body = await readJson(req).catch(() => ({}));
      json(res, 200, await controlClient.sendDraft(id, body, actorUserId));
      return true;
    }
    const draftDismissMatch = pathname.match(/^\/bot-plaza\/dws-avatar\/drafts\/([^/]+)\/dismiss$/);
    if (draftDismissMatch && method === "POST") {
      const id = decodeURIComponent(draftDismissMatch[1]);
      json(res, 200, await controlClient.dismissDraft(id, actorUserId));
      return true;
    }
    if (pathname === "/bot-plaza/dws-avatar/audit-logs" && method === "GET") {
      const limit = Number(url.searchParams.get("limit") || "50") || 50;
      json(res, 200, await controlClient.listAuditLogs(actorUserId, limit));
      return true;
    }
    if (pathname === "/bot-plaza/dws-avatar/events/process" && method === "POST") {
      const body = await readJson(req);
      json(res, 200, await controlClient.processEvent(body, actorUserId));
      return true;
    }
    fail(res, 404, "未找到对应的 DWS 个人分身接口");
    return true;
  } catch (err) {
    fail(res, Number(err?.status) || 502, err?.message || "DWS 个人分身请求失败");
    return true;
  }
}
