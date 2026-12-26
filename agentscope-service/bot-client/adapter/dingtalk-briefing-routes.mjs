import { resolveControlBase } from "./java.mjs";
import { buildDingtalkCreateProperties, forcedDisabled, redactSecretsDeep } from "./plaza-config.mjs";
import { requireEnterpriseRole } from "./enterprise-rbac.mjs";

export function createDingtalkBriefingControlClient(options = {}) {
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
    const res = await fetchImpl(`${baseUrl}/api/internal/plaza${pathname}`, {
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
      const err = new Error(parsed?.error || parsed?.message || text || `HTTP ${res.status}`);
      err.status = res.status;
      throw err;
    }
    return parsed;
  }

  return {
    request,
    listGroupTargets(actorUserId, scope = "") {
      const qs = new URLSearchParams();
      if (scope) qs.set("scope", scope);
      const suffix = qs.toString() ? `?${qs.toString()}` : "";
      return request("GET", `/dingtalk-group-targets${suffix}`, { actorUserId });
    },
    createGroupTarget(payload, actorUserId) {
      return request("POST", "/dingtalk-group-targets", {
        actorUserId,
        body: { ...payload, actorUserId },
      });
    },
    updateGroupTarget(id, payload, actorUserId) {
      return request("PUT", `/dingtalk-group-targets/${encodeURIComponent(id)}`, {
        actorUserId,
        body: { ...payload, actorUserId },
      });
    },
    deleteGroupTarget(id, actorUserId) {
      return request("DELETE", `/dingtalk-group-targets/${encodeURIComponent(id)}`, { actorUserId });
    },
    testGroupTarget(id, payload, actorUserId) {
      return request("POST", `/dingtalk-group-targets/${encodeURIComponent(id)}/test`, {
        actorUserId,
        body: { ...(payload || {}), actorUserId },
      });
    },
    listDeliveryTargets(automationId, actorUserId) {
      return request("GET", `/automations/${encodeURIComponent(automationId)}/delivery-targets`, { actorUserId });
    },
    putDeliveryTargets(automationId, targetIds, actorUserId) {
      return request("PUT", `/automations/${encodeURIComponent(automationId)}/delivery-targets`, {
        actorUserId,
        body: { targetIds: Array.isArray(targetIds) ? targetIds : [], actorUserId },
      });
    },
    listDeliveryLogs(automationId, actorUserId) {
      return request("GET", `/automations/${encodeURIComponent(automationId)}/delivery-logs`, { actorUserId });
    },
    deliverBriefing(automationId, payload, actorUserId) {
      return request("POST", `/automations/${encodeURIComponent(automationId)}/deliver-briefing`, {
        actorUserId,
        body: { ...(payload || {}), actorUserId },
      });
    },
  };
}

export async function handleDingtalkBriefingRoute({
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
  const actorUserId = String(user?.userId || user?.id || "").trim();

  try {
    if (pathname === "/api/dingtalk-group-targets" && method === "GET") {
      const scope = url?.searchParams?.get("scope") || "";
      const data = await controlClient.listGroupTargets(actorUserId, scope);
      json(res, 200, data);
      return true;
    }
    if (pathname === "/api/dingtalk-group-targets" && method === "POST") {
      const body = await readJson(req);
      const data = await controlClient.createGroupTarget(body || {}, actorUserId);
      json(res, 201, data);
      return true;
    }

    const testMatch = pathname.match(/^\/api\/dingtalk-group-targets\/([^/]+)\/test$/);
    if (testMatch && method === "POST") {
      const body = await readJson(req).catch(() => ({}));
      const data = await controlClient.testGroupTarget(decodeURIComponent(testMatch[1]), body || {}, actorUserId);
      json(res, 200, data);
      return true;
    }

    const itemMatch = pathname.match(/^\/api\/dingtalk-group-targets\/([^/]+)$/);
    if (itemMatch) {
      const id = decodeURIComponent(itemMatch[1]);
      if (method === "PUT") {
        const body = await readJson(req);
        const data = await controlClient.updateGroupTarget(id, body || {}, actorUserId);
        json(res, 200, data);
        return true;
      }
      if (method === "DELETE") {
        const data = await controlClient.deleteGroupTarget(id, actorUserId);
        json(res, 200, data);
        return true;
      }
    }

    const delTargetsMatch = pathname.match(/^\/schedule\/([^/]+)\/delivery-targets$/);
    if (delTargetsMatch) {
      const autoId = decodeURIComponent(delTargetsMatch[1]);
      if (method === "GET") {
        const data = await controlClient.listDeliveryTargets(autoId, actorUserId);
        json(res, 200, data);
        return true;
      }
      if (method === "PUT") {
        const body = await readJson(req);
        const ids = Array.isArray(body?.targetIds) ? body.targetIds : Array.isArray(body?.target_ids) ? body.target_ids : [];
        const data = await controlClient.putDeliveryTargets(autoId, ids, actorUserId);
        json(res, 200, data);
        return true;
      }
    }

    const delLogsMatch = pathname.match(/^\/schedule\/([^/]+)\/delivery-logs$/);
    if (delLogsMatch && method === "GET") {
      const autoId = decodeURIComponent(delLogsMatch[1]);
      const data = await controlClient.listDeliveryLogs(autoId, actorUserId);
      json(res, 200, data);
      return true;
    }

    const delBriefMatch = pathname.match(/^\/schedule\/([^/]+)\/deliver-briefing$/);
    if (delBriefMatch && method === "POST") {
      const autoId = decodeURIComponent(delBriefMatch[1]);
      const body = await readJson(req).catch(() => ({}));
      const data = await controlClient.deliverBriefing(autoId, body || {}, actorUserId);
      json(res, 200, data);
      return true;
    }
  } catch (error) {
    fail(res, error?.status || 500, error?.message || "钉钉推群操作失败");
    return true;
  }

  return false;
}

export async function handlePlazaChannelCreate({ req, res, user, readJson, json, createChannel }) {
  requireEnterpriseRole(user, "bot_admin", "admin");
  const body = await readJson(req);
  const type = String(body.type || "dingtalk").trim() || "dingtalk";
  const properties = type === "dingtalk" ? buildDingtalkCreateProperties(body) : (body.properties || {});
  const created = await createChannel(user.token, {
    channelId: body.channel_id || body.channelId || undefined,
    type,
    defaultAgentId: body.default_agent_id ?? body.defaultAgentId ?? "",
    disabled: forcedDisabled(),
    properties,
  });
  json(res, 201, redactSecretsDeep({ channel: created, ...created }));
}
