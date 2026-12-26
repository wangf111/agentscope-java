import assert from "node:assert/strict";
import http from "node:http";
import test from "node:test";
import { PlazaDbClient } from "./plaza-db.mjs";
import { checkQuotaBeforeChat, handleQuotaAuditRoute } from "./quota-audit-routes.mjs";

function createFakeRes() {
  return {
    statusCode: 0,
    headers: {},
    body: null,
  };
}

function makeHelpers() {
  const json = (res, status, payload) => {
    res.statusCode = status;
    res.body = payload;
  };
  const fail = (res, status, message) => {
    res.statusCode = status;
    res.body = { error: message, detail: message };
  };
  return { json, fail };
}

async function startMockAistio() {
  const seen = [];
  const rules = new Map();
  let seq = 1;
  let quotaMode = "ok"; // "ok" | "warn" | "block"

  const server = http.createServer((req, res) => {
    const chunks = [];
    req.on("data", (c) => chunks.push(c));
    req.on("end", () => {
      const raw = Buffer.concat(chunks).toString("utf8");
      const parsedBody = raw ? JSON.parse(raw) : null;
      const url = new URL(req.url, "http://127.0.0.1");
      seen.push({
        method: req.method,
        pathname: url.pathname,
        query: Object.fromEntries(url.searchParams.entries()),
        internalToken: req.headers["x-builder-internal-token"] || "",
        body: parsedBody,
      });

      const send = (status, data) => {
        res.writeHead(status, { "Content-Type": "application/json" });
        res.end(JSON.stringify(data));
      };

      if (req.headers["x-builder-internal-token"] !== "test-internal-token-32-chars-minimum") {
        return send(401, { error: "unauthorized internal token" });
      }

      const actorUserId = url.searchParams.get("actorUserId") || parsedBody?.actorUserId || "";
      const isAdmin = actorUserId === "admin-1";
      const isBotAdmin = actorUserId === "botadmin-1";

      if (url.pathname === "/api/internal/plaza/quota/rules" && req.method === "GET") {
        if (!isAdmin && !isBotAdmin) {
          return send(403, { error: "仅超级管理员或 Bot 管理员可查看配额规则" });
        }
        const items = Array.from(rules.values());
        return send(200, { items, total: items.length });
      }

      if (url.pathname === "/api/internal/plaza/quota/rules" && req.method === "POST") {
        if (!isAdmin) {
          return send(403, { error: "仅超级管理员可创建配额规则" });
        }
        for (const existing of rules.values()) {
          if (
            existing.scopeType === parsedBody.scopeType
            && existing.scopeId === (parsedBody.scopeId || "")
            && existing.period === parsedBody.period
          ) {
            return send(409, { error: "该维度和周期的配额规则已存在" });
          }
        }
        const id = `qr_${seq++}`;
        const rule = {
          id,
          scopeType: parsedBody.scopeType,
          scopeId: parsedBody.scopeId || "",
          period: parsedBody.period,
          limitTokens: parsedBody.limitTokens,
          warnPercent: parsedBody.warnPercent ?? 80,
          action: parsedBody.action || "warn",
          enabled: parsedBody.enabled !== false,
          note: parsedBody.note || "",
          createdBy: actorUserId,
          updatedBy: actorUserId,
        };
        rules.set(id, rule);
        return send(201, rule);
      }

      const ruleIdMatch = url.pathname.match(/^\/api\/internal\/plaza\/quota\/rules\/([^/]+)$/);
      if (ruleIdMatch && req.method === "PUT") {
        if (!isAdmin) return send(403, { error: "仅超级管理员可修改配额规则" });
        const id = decodeURIComponent(ruleIdMatch[1]);
        const cur = rules.get(id);
        if (!cur) return send(404, { error: "配额规则不存在" });
        const updated = { ...cur, ...parsedBody, id, updatedBy: actorUserId };
        rules.set(id, updated);
        return send(200, updated);
      }

      if (ruleIdMatch && req.method === "DELETE") {
        if (!isAdmin) return send(403, { error: "仅超级管理员可删除配额规则" });
        const id = decodeURIComponent(ruleIdMatch[1]);
        if (!rules.has(id)) return send(404, { error: "配额规则不存在" });
        rules.delete(id);
        return send(200, { deleted: true, id });
      }

      if (url.pathname === "/api/internal/plaza/quota/status" && req.method === "GET") {
        const agentId = url.searchParams.get("agentId") || "";
        return send(200, {
          actorUserId,
          myStatus: {
            allowed: true,
            blocked: false,
            warning: quotaMode === "warn",
            message: quotaMode === "warn" ? "日度员工配额已达预警阈值（85.0%）" : "",
            matchedRules: [
              {
                ruleId: "qr_1",
                scopeType: "user",
                scopeId: actorUserId,
                period: "daily",
                periodKey: "2026-12-26",
                limitTokens: 10000,
                usedTokens: 8500,
                usagePercent: 85,
                warnPercent: 80,
                action: "warn",
                warnReached: true,
                exceeded: false,
              },
            ],
          },
          agentEcho: agentId,
        });
      }

      if (url.pathname === "/api/internal/plaza/quota/check" && req.method === "GET") {
        if (quotaMode === "block") {
          return send(200, {
            allowed: false,
            blocked: true,
            warning: false,
            message: "已触发日度员工配额上限（已用 12,000 / 上限 10,000 Token），当前对话已被拦截，请联系管理员调整配额",
            blockingRule: {
              ruleId: "qr_block",
              scopeType: "user",
              scopeId: actorUserId,
              period: "daily",
              periodKey: "2026-12-26",
              limitTokens: 10000,
              usedTokens: 12000,
              usagePercent: 120,
              warnPercent: 80,
              action: "block",
              warnReached: true,
              exceeded: true,
            },
            matchedRules: [],
          });
        }
        if (quotaMode === "warn") {
          return send(200, {
            allowed: true,
            blocked: false,
            warning: true,
            message: "日度员工配额已达预警阈值（已用 8,500 / 上限 10,000 Token，85.0%）",
            matchedRules: [],
          });
        }
        return send(200, { allowed: true, blocked: false, warning: false, message: "", matchedRules: [] });
      }

      if (url.pathname === "/api/internal/plaza/audit/logs" && req.method === "GET") {
        if (!isAdmin && !isBotAdmin) {
          return send(403, { error: "无权查看管理审计日志" });
        }
        const rawLimit = Number(url.searchParams.get("limit") || 20);
        const limit = Math.min(Math.max(rawLimit || 20, 1), 100);
        const offset = Math.max(Number(url.searchParams.get("offset") || 0), 0);
        return send(200, {
          total: 1,
          limit,
          offset,
          items: [
            {
              id: "aud_1",
              createdAt: "2026-12-26T12:00:00Z",
              actorUserId: "admin-1",
              actorEmployeeNo: "E0001",
              actorName: "管理员",
              actorRoles: "admin",
              action: url.searchParams.get("action") || "quota.rule.create",
              targetType: "quota_rule",
              targetId: "qr_1",
              summary: { limitTokens: 10000 },
              status: url.searchParams.get("status") || "success",
              source: "api",
              ipOrChannel: "127.0.0.1",
            },
          ],
        });
      }

      return send(404, { error: "not found" });
    });
  });

  await new Promise((resolve) => server.listen(0, "127.0.0.1", resolve));
  const { port } = server.address();
  return {
    baseUrl: `http://127.0.0.1:${port}`,
    seen,
    setQuotaMode(mode) {
      quotaMode = mode;
    },
    close: () => new Promise((resolve) => server.close(resolve)),
  };
}

test("quota-audit routes with real PlazaDbClient: auth, CRUD, 409/403 passthrough, status, audit, chat check", async (t) => {
  const mock = await startMockAistio();
  t.after(() => mock.close());

  const client = new PlazaDbClient({
    baseUrl: mock.baseUrl,
    internalToken: "test-internal-token-32-chars-minimum",
  });
  // Explicit regression guard: real PlazaDbClient must NOT have a fake enabled property.
  assert.equal("enabled" in client, false);

  const { json, fail } = makeHelpers();
  const callRoute = async ({ method, path, user, body, plazaDb = client }) => {
    const res = createFakeRes();
    const url = new URL(`http://localhost${path}`);
    const handled = await handleQuotaAuditRoute({
      req: {},
      res,
      url,
      pathname: url.pathname,
      method,
      user,
      plazaDb,
      json,
      fail,
      readJson: async () => body,
    });
    return { handled, res };
  };

  // 1. Unauthenticated -> 401
  {
    const { handled, res } = await callRoute({ method: "GET", path: "/bot-plaza/quota/rules", user: null });
    assert.equal(handled, true);
    assert.equal(res.statusCode, 401);
  }

  // 2. Admin create quota rule + forged actorUserId overridden by user.id
  let createdId = "";
  {
    const { res } = await callRoute({
      method: "POST",
      path: "/bot-plaza/quota/rules",
      user: { id: "admin-1" },
      body: {
        actorUserId: "forged-user",
        scopeType: "user",
        scopeId: "member-1",
        period: "daily",
        limitTokens: 10000,
        warnPercent: 80,
        action: "block",
      },
    });
    assert.equal(res.statusCode, 201);
    createdId = res.body.id;
    assert.equal(res.body.createdBy, "admin-1");
    assert.equal(mock.seen.at(-1).body.actorUserId, "admin-1");
  }

  // 3. Duplicate quota rule -> 409 passthrough
  {
    const { res } = await callRoute({
      method: "POST",
      path: "/bot-plaza/quota/rules",
      user: { id: "admin-1" },
      body: {
        scopeType: "user",
        scopeId: "member-1",
        period: "daily",
        limitTokens: 20000,
      },
    });
    assert.equal(res.statusCode, 409);
    assert.match(res.body.error, /已存在/);
    assert.equal(res.body.detail, res.body.error);
  }

  // 4. Member write quota -> 403 passthrough
  {
    const { res } = await callRoute({
      method: "POST",
      path: "/bot-plaza/quota/rules",
      user: { id: "member-1" },
      body: { scopeType: "global", period: "daily", limitTokens: 5000 },
    });
    assert.equal(res.statusCode, 403);
    assert.match(res.body.error, /超级管理员/);
  }

  // 5. Admin update + list + delete quota rule
  {
    const upd = await callRoute({
      method: "PUT",
      path: `/bot-plaza/quota/rules/${createdId}`,
      user: { id: "admin-1" },
      body: { limitTokens: 15000, actorUserId: "spoofed" },
    });
    assert.equal(upd.res.statusCode, 200);
    assert.equal(upd.res.body.limitTokens, 15000);
    assert.equal(upd.res.body.updatedBy, "admin-1");

    const list = await callRoute({
      method: "GET",
      path: "/bot-plaza/quota/rules",
      user: { id: "admin-1" },
    });
    assert.equal(list.res.statusCode, 200);
    assert.equal(list.res.body.total, 1);

    const del = await callRoute({
      method: "DELETE",
      path: `/bot-plaza/quota/rules/${createdId}`,
      user: { id: "admin-1" },
    });
    assert.equal(del.res.statusCode, 200);
    assert.equal(del.res.body.deleted, true);
  }

  // 6. GET /bot-plaza/quota/status forwarding
  {
    mock.setQuotaMode("warn");
    const { res } = await callRoute({
      method: "GET",
      path: "/bot-plaza/quota/status?agentId=bot-9",
      user: { id: "member-1" },
    });
    assert.equal(res.statusCode, 200);
    assert.equal(res.body.actorUserId, "member-1");
    assert.equal(res.body.agentEcho, "bot-9");
    assert.equal(res.body.myStatus.warning, true);
  }

  // 7. GET /bot-plaza/audit/logs filter/pagination forwarding + member 403 passthrough
  {
    const ok = await callRoute({
      method: "GET",
      path: "/bot-plaza/audit/logs?limit=500&offset=0&action=quota.rule.create&status=success&actor=admin&from=2026-12-01&to=2026-12-31",
      user: { id: "admin-1" },
    });
    assert.equal(ok.res.statusCode, 200);
    assert.equal(ok.res.body.limit, 100);
    assert.equal(ok.res.body.items.length, 1);
    const reqSent = mock.seen.at(-1);
    assert.equal(reqSent.query.actorUserId, "admin-1");
    assert.equal(reqSent.query.action, "quota.rule.create");
    assert.equal(reqSent.query.status, "success");

    const denied = await callRoute({
      method: "GET",
      path: "/bot-plaza/audit/logs",
      user: { id: "member-1" },
    });
    assert.equal(denied.res.statusCode, 403);
    assert.match(denied.res.body.error, /无权/);
  }

  // 8. checkQuotaBeforeChat: warn and block
  {
    mock.setQuotaMode("warn");
    const w = await checkQuotaBeforeChat({ plazaDb: client, user: { id: "member-1" }, agentId: "bot-1", source: "web" });
    assert.equal(w.blocked, false);
    assert.equal(w.warning, true);
    assert.match(w.message, /预警/);

    mock.setQuotaMode("block");
    const b = await checkQuotaBeforeChat({ plazaDb: client, user: { id: "member-1" }, agentId: "bot-1", source: "web" });
    assert.equal(b.blocked, true);
    assert.equal(b.warning, false);
    assert.match(b.message, /拦截/);
  }

  // 9. Non-PG fallback returns empty structures without throwing
  {
    const list = await callRoute({ method: "GET", path: "/bot-plaza/quota/rules", user: { id: "admin-1" }, plazaDb: null });
    assert.equal(list.res.statusCode, 200);
    assert.deepEqual(list.res.body, { items: [], total: 0 });

    const st = await callRoute({ method: "GET", path: "/bot-plaza/quota/status", user: { id: "member-1" }, plazaDb: null });
    assert.equal(st.res.statusCode, 200);
    assert.equal(st.res.body.myStatus.allowed, true);

    const aud = await callRoute({ method: "GET", path: "/bot-plaza/audit/logs", user: { id: "admin-1" }, plazaDb: null });
    assert.equal(aud.res.statusCode, 200);
    assert.equal(aud.res.body.total, 0);
  }
});
