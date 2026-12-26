import { resolveControlBase } from "./java.mjs";
import {
  deleteSharedKbFile,
  readSharedKbFile,
  saveSharedKbFile,
} from "./shared-kb-store.mjs";

export function createTemplatesKbControlClient(options = {}) {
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
    listTemplates(actorUserId, scope = "") {
      const qs = new URLSearchParams();
      if (scope) qs.set("scope", scope);
      const suffix = qs.toString() ? `?${qs.toString()}` : "";
      return request("GET", `/bot-templates${suffix}`, { actorUserId });
    },
    getTemplate(id, actorUserId) {
      return request("GET", `/bot-templates/${encodeURIComponent(id)}`, { actorUserId });
    },
    createTemplate(payload, actorUserId) {
      return request("POST", "/bot-templates", { actorUserId, body: { ...payload, actorUserId } });
    },
    updateTemplate(id, payload, actorUserId) {
      return request("PUT", `/bot-templates/${encodeURIComponent(id)}`, { actorUserId, body: { ...payload, actorUserId } });
    },
    patchTemplateStatus(id, status, actorUserId) {
      return request("PATCH", `/bot-templates/${encodeURIComponent(id)}/status`, { actorUserId, body: { status, actorUserId } });
    },
    deleteTemplate(id, actorUserId) {
      return request("DELETE", `/bot-templates/${encodeURIComponent(id)}`, { actorUserId });
    },

    listSharedKBs(actorUserId, scope = "") {
      const qs = new URLSearchParams();
      if (scope) qs.set("scope", scope);
      const suffix = qs.toString() ? `?${qs.toString()}` : "";
      return request("GET", `/shared-kb${suffix}`, { actorUserId });
    },
    getSharedKB(id, actorUserId) {
      return request("GET", `/shared-kb/${encodeURIComponent(id)}`, { actorUserId });
    },
    createSharedKB(payload, actorUserId) {
      return request("POST", "/shared-kb", { actorUserId, body: { ...payload, actorUserId } });
    },
    updateSharedKB(id, payload, actorUserId) {
      return request("PUT", `/shared-kb/${encodeURIComponent(id)}`, { actorUserId, body: { ...payload, actorUserId } });
    },
    deleteSharedKB(id, actorUserId) {
      return request("DELETE", `/shared-kb/${encodeURIComponent(id)}`, { actorUserId });
    },

    listSharedKBDocuments(kbId, actorUserId) {
      return request("GET", `/shared-kb/${encodeURIComponent(kbId)}/documents`, { actorUserId });
    },
    getSharedKBDocument(kbId, docId, actorUserId) {
      return request("GET", `/shared-kb/${encodeURIComponent(kbId)}/documents/${encodeURIComponent(docId)}`, { actorUserId });
    },
    createSharedKBDocument(kbId, payload, actorUserId) {
      return request("POST", `/shared-kb/${encodeURIComponent(kbId)}/documents`, { actorUserId, body: { ...payload, actorUserId } });
    },
    deleteSharedKBDocument(kbId, docId, actorUserId) {
      return request("DELETE", `/shared-kb/${encodeURIComponent(kbId)}/documents/${encodeURIComponent(docId)}`, { actorUserId });
    },

    listBotSharedKBs(agentId, actorUserId, { includeDocs = false } = {}) {
      const qs = new URLSearchParams();
      if (includeDocs) qs.set("includeDocs", "1");
      const suffix = qs.toString() ? `?${qs.toString()}` : "";
      return request("GET", `/bots/${encodeURIComponent(agentId)}/shared-kb${suffix}`, { actorUserId });
    },
    bindBotSharedKB(agentId, kbId, actorUserId) {
      return request("POST", `/bots/${encodeURIComponent(agentId)}/shared-kb`, { actorUserId, body: { kbId, actorUserId } });
    },
    unbindBotSharedKB(agentId, kbId, actorUserId) {
      return request("DELETE", `/bots/${encodeURIComponent(agentId)}/shared-kb/${encodeURIComponent(kbId)}`, { actorUserId });
    },
  };
}

function forwardError(res, err, json) {
  const status = Number(err?.status ?? err?.statusCode ?? 0);
  const message = err?.message || (status ? `HTTP ${status}` : "上游模板与资料库服务异常");
  if (status >= 400 && status <= 599) {
    json(res, status, { error: message, detail: message });
    return;
  }
  json(res, 502, { error: message, detail: message });
}

export async function handleTemplatesKbRoute({
  req,
  res,
  url,
  pathname,
  method,
  user,
  controlClient,
  dataDir,
  json,
  fail,
  readJson,
  createBotFromEnterpriseTemplate,
}) {
  const isTemplateRoute = pathname === "/bot-plaza/bot-templates" || pathname.startsWith("/bot-plaza/bot-templates/");
  const isSharedKbRoute = pathname === "/bot-plaza/shared-kb" || pathname.startsWith("/bot-plaza/shared-kb/");
  const botKbMatch = pathname.match(/^\/bot-plaza\/bots\/([^/]+)\/shared-kb(?:\/([^/]+))?$/);

  if (!isTemplateRoute && !isSharedKbRoute && !botKbMatch) {
    return false;
  }

  if (!user || !user.id) {
    json(res, 401, { error: "未登录或登录态已过期", detail: "未登录或登录态已过期" });
    return true;
  }
  const actorUserId = String(user.id);

  // ---- 1. Bot Templates ----
  if (pathname === "/bot-plaza/bot-templates") {
    if (method === "GET") {
      try {
        const data = await controlClient.listTemplates(actorUserId, url.searchParams.get("scope") || "");
        json(res, 200, data);
      } catch (err) {
        forwardError(res, err, json);
      }
      return true;
    }
    if (method === "POST") {
      try {
        const body = (await readJson(req)) || {};
        const data = await controlClient.createTemplate(body, actorUserId);
        json(res, 201, data);
      } catch (err) {
        forwardError(res, err, json);
      }
      return true;
    }
    fail(res, 405, "不支持的请求方法");
    return true;
  }

  const tplCreateBotMatch = pathname.match(/^\/bot-plaza\/bot-templates\/([^/]+)\/create-bot$/);
  if (tplCreateBotMatch) {
    if (method !== "POST") {
      fail(res, 405, "不支持的请求方法");
      return true;
    }
    const tplId = decodeURIComponent(tplCreateBotMatch[1]);
    try {
      const tpl = await controlClient.getTemplate(tplId, actorUserId);
      const body = (await readJson(req)) || {};
      if (typeof createBotFromEnterpriseTemplate !== "function") {
        json(res, 501, { error: "当前环境未挂载模板创建 Bot 处理函数" });
        return true;
      }
      const created = await createBotFromEnterpriseTemplate({ user, template: tpl, overrides: body });
      json(res, 201, created);
    } catch (err) {
      forwardError(res, err, json);
    }
    return true;
  }

  const tplStatusMatch = pathname.match(/^\/bot-plaza\/bot-templates\/([^/]+)\/status$/);
  if (tplStatusMatch) {
    if (method !== "PATCH") {
      fail(res, 405, "不支持的请求方法");
      return true;
    }
    const id = decodeURIComponent(tplStatusMatch[1]);
    try {
      const body = (await readJson(req)) || {};
      const data = await controlClient.patchTemplateStatus(id, body.status, actorUserId);
      json(res, 200, data);
    } catch (err) {
      forwardError(res, err, json);
    }
    return true;
  }

  const tplItemMatch = pathname.match(/^\/bot-plaza\/bot-templates\/([^/]+)$/);
  if (tplItemMatch) {
    const id = decodeURIComponent(tplItemMatch[1]);
    if (method === "GET") {
      try {
        json(res, 200, await controlClient.getTemplate(id, actorUserId));
      } catch (err) {
        forwardError(res, err, json);
      }
      return true;
    }
    if (method === "PUT") {
      try {
        const body = (await readJson(req)) || {};
        json(res, 200, await controlClient.updateTemplate(id, body, actorUserId));
      } catch (err) {
        forwardError(res, err, json);
      }
      return true;
    }
    if (method === "DELETE") {
      try {
        json(res, 200, await controlClient.deleteTemplate(id, actorUserId));
      } catch (err) {
        forwardError(res, err, json);
      }
      return true;
    }
    fail(res, 405, "不支持的请求方法");
    return true;
  }

  // ---- 2. Shared Knowledge Bases ----
  if (pathname === "/bot-plaza/shared-kb") {
    if (method === "GET") {
      try {
        json(res, 200, await controlClient.listSharedKBs(actorUserId, url.searchParams.get("scope") || ""));
      } catch (err) {
        forwardError(res, err, json);
      }
      return true;
    }
    if (method === "POST") {
      try {
        const body = (await readJson(req)) || {};
        json(res, 201, await controlClient.createSharedKB(body, actorUserId));
      } catch (err) {
        forwardError(res, err, json);
      }
      return true;
    }
    fail(res, 405, "不支持的请求方法");
    return true;
  }

  const kbDocPreviewMatch = pathname.match(/^\/bot-plaza\/shared-kb\/([^/]+)\/documents\/([^/]+)\/preview$/);
  if (kbDocPreviewMatch) {
    if (method !== "GET") {
      fail(res, 405, "不支持的请求方法");
      return true;
    }
    const kbId = decodeURIComponent(kbDocPreviewMatch[1]);
    const docId = decodeURIComponent(kbDocPreviewMatch[2]);
    try {
      const meta = await controlClient.getSharedKBDocument(kbId, docId, actorUserId);
      const rawText = readSharedKbFile({ dataDir, storageKey: meta.storageKey });
      const previewLimit = 100_000;
      const truncated = rawText.length > previewLimit;
      json(res, 200, {
        ...meta,
        content: truncated ? rawText.slice(0, previewLimit) : rawText,
        truncated,
      });
    } catch (err) {
      forwardError(res, err, json);
    }
    return true;
  }

  const kbDocItemMatch = pathname.match(/^\/bot-plaza\/shared-kb\/([^/]+)\/documents\/([^/]+)$/);
  if (kbDocItemMatch) {
    const kbId = decodeURIComponent(kbDocItemMatch[1]);
    const docId = decodeURIComponent(kbDocItemMatch[2]);
    if (method === "DELETE") {
      try {
        const data = await controlClient.deleteSharedKBDocument(kbId, docId, actorUserId);
        if (data?.storageKey) {
          deleteSharedKbFile({ dataDir, storageKey: data.storageKey });
        }
        json(res, 200, data);
      } catch (err) {
        forwardError(res, err, json);
      }
      return true;
    }
    fail(res, 405, "不支持的请求方法");
    return true;
  }

  const kbDocsMatch = pathname.match(/^\/bot-plaza\/shared-kb\/([^/]+)\/documents$/);
  if (kbDocsMatch) {
    const kbId = decodeURIComponent(kbDocsMatch[1]);
    if (method === "GET") {
      try {
        json(res, 200, await controlClient.listSharedKBDocuments(kbId, actorUserId));
      } catch (err) {
        forwardError(res, err, json);
      }
      return true;
    }
    if (method === "POST") {
      let saved = null;
      try {
        const body = (await readJson(req)) || {};
        const fileName = body.fileName || body.originalName || "";
        let contentBuffer;
        if (typeof body.contentBase64 === "string") {
          contentBuffer = Buffer.from(body.contentBase64, "base64");
        } else if (typeof body.content === "string") {
          contentBuffer = Buffer.from(body.content, "utf8");
        } else {
          const err = new Error("缺少文档内容（content 或 contentBase64）");
          err.status = 400;
          throw err;
        }
        saved = saveSharedKbFile({ dataDir, kbId, originalName: fileName, contentBuffer });
        const created = await controlClient.createSharedKBDocument(kbId, saved, actorUserId);
        json(res, 201, created);
      } catch (err) {
        if (saved?.storageKey) {
          deleteSharedKbFile({ dataDir, storageKey: saved.storageKey });
        }
        forwardError(res, err, json);
      }
      return true;
    }
    fail(res, 405, "不支持的请求方法");
    return true;
  }

  const kbItemMatch = pathname.match(/^\/bot-plaza\/shared-kb\/([^/]+)$/);
  if (kbItemMatch) {
    const id = decodeURIComponent(kbItemMatch[1]);
    if (method === "GET") {
      try {
        json(res, 200, await controlClient.getSharedKB(id, actorUserId));
      } catch (err) {
        forwardError(res, err, json);
      }
      return true;
    }
    if (method === "PUT") {
      try {
        const body = (await readJson(req)) || {};
        json(res, 200, await controlClient.updateSharedKB(id, body, actorUserId));
      } catch (err) {
        forwardError(res, err, json);
      }
      return true;
    }
    if (method === "DELETE") {
      try {
        const data = await controlClient.deleteSharedKB(id, actorUserId);
        if (Array.isArray(data?.storageKeys)) {
          for (const key of data.storageKeys) {
            deleteSharedKbFile({ dataDir, storageKey: key });
          }
        }
        json(res, 200, data);
      } catch (err) {
        forwardError(res, err, json);
      }
      return true;
    }
    fail(res, 405, "不支持的请求方法");
    return true;
  }

  // ---- 3. Bot <-> Shared KB Bindings ----
  if (botKbMatch) {
    const agentId = decodeURIComponent(botKbMatch[1]);
    const kbId = botKbMatch[2] ? decodeURIComponent(botKbMatch[2]) : "";
    if (!kbId && method === "GET") {
      try {
        json(res, 200, await controlClient.listBotSharedKBs(agentId, actorUserId));
      } catch (err) {
        forwardError(res, err, json);
      }
      return true;
    }
    if (!kbId && method === "POST") {
      try {
        const body = (await readJson(req)) || {};
        json(res, 201, await controlClient.bindBotSharedKB(agentId, body.kbId, actorUserId));
      } catch (err) {
        forwardError(res, err, json);
      }
      return true;
    }
    if (kbId && method === "DELETE") {
      try {
        json(res, 200, await controlClient.unbindBotSharedKB(agentId, kbId, actorUserId));
      } catch (err) {
        forwardError(res, err, json);
      }
      return true;
    }
    fail(res, 405, "不支持的请求方法");
    return true;
  }

  return false;
}
