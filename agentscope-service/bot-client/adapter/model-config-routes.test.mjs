import test from "node:test";
import assert from "node:assert/strict";
import http from "node:http";
import { PlazaDbClient } from "./plaza-db.mjs";
import { handleModelConfigRoute } from "./model-config-routes.mjs";

function makeCaptureRes() {
  return { status: 0, body: null };
}

function makeHelpers() {
  const json = (res, status, data) => {
    res.status = status;
    res.body = data;
  };
  const fail = (res, status, message) => {
    res.status = status;
    res.body = { error: message };
  };
  return { json, fail };
}

function startMockAistio() {
  const calls = [];
  const server = http.createServer((req, res) => {
    const chunks = [];
    req.on("data", (c) => chunks.push(c));
    req.on("end", () => {
      const raw = Buffer.concat(chunks).toString("utf8");
      let body = null;
      try {
        body = raw ? JSON.parse(raw) : null;
      } catch {
        body = raw;
      }
      const u = new URL(req.url, "http://127.0.0.1");
      calls.push({
        method: req.method,
        pathname: u.pathname,
        search: u.search,
        token: req.headers["x-builder-internal-token"] || "",
        body,
      });

      const send = (status, data) => {
        res.writeHead(status, { "Content-Type": "application/json" });
        res.end(JSON.stringify(data));
      };

      // Platform catalog
      if (u.pathname === "/api/internal/plaza/models/platform" && req.method === "GET") {
        return send(200, {
          items: [
            {
              id: "pm-1",
              displayName: "Qwen-Max",
              protocol: "openai",
              modelId: "qwen-max",
              baseUrl: "https://dashscope.aliyuncs.com/compatible-mode/v1",
              apiKeyConfigured: true,
              apiKeyMask: "sk-****1234",
              enabled: true,
              isDefault: true,
              maxTokensLimit: 8192,
            },
          ],
        });
      }
      if (u.pathname === "/api/internal/plaza/models/platform" && req.method === "POST") {
        if (body?.actorUserId !== "u-admin") {
          return send(403, { error: "仅超级管理员可管理平台模型目录" });
        }
        if (String(body?.baseUrl || "").includes("169.254.169.254")) {
          return send(400, { error: "禁止访问链路本地/云元数据地址" });
        }
        return send(201, {
          id: "pm-new",
          displayName: body.displayName,
          protocol: body.protocol || "openai",
          modelId: body.modelId,
          baseUrl: body.baseUrl,
          apiKeyConfigured: Boolean(body.apiKey),
          apiKeyMask: body.apiKey ? "sk-****9999" : "",
          enabled: true,
          isDefault: Boolean(body.isDefault),
          maxTokensLimit: body.maxTokensLimit || 8192,
        });
      }
      if (u.pathname === "/api/internal/plaza/models/platform/pm-new" && req.method === "PUT") {
        if (body?.actorUserId !== "u-admin") {
          return send(403, { error: "仅超级管理员可修改平台模型" });
        }
        return send(200, { id: "pm-new", displayName: body.displayName, enabled: body.enabled ?? true });
      }
      if (u.pathname === "/api/internal/plaza/models/platform/pm-new" && req.method === "DELETE") {
        if (u.searchParams.get("actorUserId") !== "u-admin") {
          return send(403, { error: "仅超级管理员可删除平台模型" });
        }
        return send(200, { deleted: true, id: "pm-new" });
      }

      // Personal custom models
      if (u.pathname === "/api/internal/plaza/models/personal" && req.method === "GET") {
        return send(200, {
          items: [{ id: "um-1", userId: u.searchParams.get("actorUserId"), displayName: "My DeepSeek" }],
        });
      }
      if (u.pathname === "/api/internal/plaza/models/personal" && req.method === "POST") {
        if (String(body?.baseUrl || "").startsWith("ftp://")) {
          return send(400, { error: "仅允许 http/https 协议" });
        }
        return send(201, { id: "um-new", userId: body.actorUserId, displayName: body.displayName });
      }
      if (u.pathname === "/api/internal/plaza/models/personal/um-alice" && req.method === "PUT") {
        if (body?.actorUserId !== "u-alice") {
          return send(403, { error: "无权修改他人的个人自定义模型" });
        }
        return send(200, { id: "um-alice", userId: "u-alice", displayName: body.displayName });
      }
      if (u.pathname === "/api/internal/plaza/models/personal/um-alice" && req.method === "DELETE") {
        if (u.searchParams.get("actorUserId") !== "u-alice") {
          return send(403, { error: "无权删除他人的个人自定义模型" });
        }
        return send(200, { deleted: true, id: "um-alice" });
      }

      // Bot default & lock
      if (u.pathname === "/api/internal/plaza/models/bots/bot-other" && req.method === "PUT") {
        if (body?.actorUserId !== "u-admin") {
          return send(403, { error: "仅超级管理员或该 Bot 负责人可修改默认模型与锁定配置" });
        }
        return send(200, { config: { agentId: "bot-other", locked: Boolean(body.locked) } });
      }
      if (u.pathname === "/api/internal/plaza/models/bots/bot-mine" && req.method === "GET") {
        return send(200, {
          config: { agentId: "bot-mine", modelSource: "platform", modelRefId: "pm-1", params: { temperature: 0.2 }, locked: false },
          platformDefault: null,
          canEdit: true,
        });
      }

      // Conversation override & reset
      if (u.pathname === "/api/internal/plaza/models/conversations/sess-locked" && req.method === "PUT") {
        return send(403, { error: "该 Bot 已锁定模型与参数，普通成员不可覆盖" });
      }
      if (u.pathname === "/api/internal/plaza/models/conversations/sess-1" && req.method === "DELETE") {
        return send(200, { reset: true, sessionId: "sess-1" });
      }

      return send(404, { error: "mock route not found" });
    });
  });

  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address();
      resolve({
        baseUrl: `http://127.0.0.1:${addr.port}`,
        calls,
        close: () => new Promise((done) => server.close(done)),
      });
    });
  });
}

test("model-config routes: real PlazaDbClient forwarding, RBAC 401/403/400 passthrough, and reset", async () => {
  const mock = await startMockAistio();
  const client = new PlazaDbClient({ baseUrl: mock.baseUrl, internalToken: "test-secret-tok" });
  assert.equal("enabled" in client, false, "Real PlazaDbClient must not rely on a fake enabled property");

  const { json, fail } = makeHelpers();
  const invoke = async ({ method, path, user, body }) => {
    const res = makeCaptureRes();
    const url = new URL(`http://127.0.0.1${path}`);
    const handled = await handleModelConfigRoute({
      req: {},
      res,
      url,
      pathname: url.pathname,
      method,
      user,
      plazaDb: client,
      json,
      fail,
      readJson: async () => body,
    });
    return { handled, res };
  };

  try {
    // 1. Unauthenticated -> 401
    {
      const { handled, res } = await invoke({ method: "GET", path: "/bot-plaza/models/platform", user: null });
      assert.equal(handled, true);
      assert.equal(res.status, 401);
    }

    // 2. Admin platform CRUD forwarding + actorUserId spoofing protection
    {
      const rGet = await invoke({ method: "GET", path: "/bot-plaza/models/platform?includeDisabled=1", user: { id: "u-admin" } });
      assert.equal(rGet.res.status, 200);
      assert.equal(rGet.res.body.items.length, 1);

      const rCreate = await invoke({
        method: "POST",
        path: "/bot-plaza/models/platform",
        user: { id: "u-admin" },
        body: { actorUserId: "u-spoofed", displayName: "GLM-4", modelId: "glm-4", baseUrl: "https://open.bigmodel.cn/api/paas/v4", apiKey: "sk-demo" },
      });
      assert.equal(rCreate.res.status, 201);
      assert.equal(rCreate.res.body.id, "pm-new");
      const postCall = mock.calls.find((c) => c.method === "POST" && c.pathname === "/api/internal/plaza/models/platform");
      assert.equal(postCall.token, "test-secret-tok");
      assert.equal(postCall.body.actorUserId, "u-admin", "Server must enforce user.id and ignore spoofed actorUserId");

      const rPut = await invoke({
        method: "PUT",
        path: "/bot-plaza/models/platform/pm-new",
        user: { id: "u-admin" },
        body: { displayName: "GLM-4-Plus", enabled: true },
      });
      assert.equal(rPut.res.status, 200);

      const rDel = await invoke({ method: "DELETE", path: "/bot-plaza/models/platform/pm-new", user: { id: "u-admin" } });
      assert.equal(rDel.res.status, 200);
      assert.equal(rDel.res.body.deleted, true);
    }

    // 3. Non-admin platform write -> 403 passthrough
    {
      const r = await invoke({
        method: "POST",
        path: "/bot-plaza/models/platform",
        user: { id: "u-member" },
        body: { displayName: "Hack", modelId: "x", baseUrl: "https://example.com/v1" },
      });
      assert.equal(r.res.status, 403);
      assert.match(r.res.body.error, /超级管理员/);
    }

    // 4. Personal model CRUD & cross-user 403 passthrough
    {
      const rList = await invoke({ method: "GET", path: "/bot-plaza/models/personal", user: { id: "u-alice" } });
      assert.equal(rList.res.status, 200);
      assert.equal(rList.res.body.items[0].userId, "u-alice");

      const rCreate = await invoke({
        method: "POST",
        path: "/bot-plaza/models/personal",
        user: { id: "u-alice" },
        body: { displayName: "Alice Key", modelId: "deepseek-chat", baseUrl: "https://api.deepseek.com/v1" },
      });
      assert.equal(rCreate.res.status, 201);

      const rOtherPut = await invoke({
        method: "PUT",
        path: "/bot-plaza/models/personal/um-alice",
        user: { id: "u-bob" },
        body: { displayName: "Hijacked" },
      });
      assert.equal(rOtherPut.res.status, 403);

      const rOtherDel = await invoke({
        method: "DELETE",
        path: "/bot-plaza/models/personal/um-alice",
        user: { id: "u-bob" },
      });
      assert.equal(rOtherDel.res.status, 403);
    }

    // 5. bot_admin unauthorized edit of another's Bot -> 403 passthrough
    {
      const r = await invoke({
        method: "PUT",
        path: "/bot-plaza/models/bots/bot-other",
        user: { id: "u-botadmin" },
        body: { modelSource: "platform", modelRefId: "pm-1", locked: true },
      });
      assert.equal(r.res.status, 403);
    }

    // 6. Locked Bot conversation override -> 403 passthrough
    {
      const r = await invoke({
        method: "PUT",
        path: "/bot-plaza/models/conversations/sess-locked",
        user: { id: "u-member" },
        body: { agentId: "bot-locked", modelSource: "user", modelRefId: "um-1", params: { temperature: 0.9 } },
      });
      assert.equal(r.res.status, 403);
      assert.match(r.res.body.error, /锁定/);
    }

    // 7. Invalid Base URL -> 400 passthrough (SSRF metadata + non-http scheme)
    {
      const rSsrf = await invoke({
        method: "POST",
        path: "/bot-plaza/models/platform",
        user: { id: "u-admin" },
        body: { displayName: "Bad", modelId: "x", baseUrl: "http://169.254.169.254/latest/meta-data" },
      });
      assert.equal(rSsrf.res.status, 400);

      const rFtp = await invoke({
        method: "POST",
        path: "/bot-plaza/models/personal",
        user: { id: "u-alice" },
        body: { displayName: "BadFtp", modelId: "x", baseUrl: "ftp://example.com" },
      });
      assert.equal(rFtp.res.status, 400);
    }

    // 8. Conversation reset DELETE -> 200 passthrough
    {
      const rReset = await invoke({
        method: "DELETE",
        path: "/bot-plaza/models/conversations/sess-1",
        user: { id: "u-member" },
      });
      assert.equal(rReset.res.status, 200);
      assert.equal(rReset.res.body.reset, true);
      assert.equal(rReset.res.body.sessionId, "sess-1");
    }

    // 9. Non-PG memory fallback does not crash
    {
      const res = makeCaptureRes();
      const url = new URL("http://127.0.0.1/bot-plaza/models/platform");
      await handleModelConfigRoute({
        req: {},
        res,
        url,
        pathname: url.pathname,
        method: "GET",
        user: { id: "u-member" },
        plazaDb: null,
        json,
        fail,
        readJson: async () => ({}),
      });
      assert.equal(res.status, 200);
      assert.deepEqual(res.body, { items: [] });
    }
  } finally {
    await mock.close();
  }
});
