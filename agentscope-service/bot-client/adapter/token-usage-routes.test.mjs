import test from "node:test";
import assert from "node:assert/strict";
import http from "node:http";
import { handleTokenUsageRoute, resolveTokenUsageScope } from "./token-usage-routes.mjs";
import { PlazaDbClient } from "./plaza-db.mjs";

function makeCapture() {
  const result = { status: null, body: null };
  const json = (_res, status, body) => {
    result.status = status;
    result.body = body;
  };
  const fail = (_res, status, message) => {
    result.status = status;
    result.body = { error: message };
  };
  return { result, json, fail };
}

test("resolveTokenUsageScope maps 4-tier RBAC to 3 usage scopes", () => {
  assert.equal(resolveTokenUsageScope({ enterprise_roles: ["member", "admin"] }), "admin");
  assert.equal(resolveTokenUsageScope({ enterprise_roles: ["member", "bot_admin"] }), "bot_admin");
  assert.equal(resolveTokenUsageScope({ enterprise_roles: ["member", "reviewer"] }), "member");
  assert.equal(resolveTokenUsageScope({ enterprise_roles: ["member"] }), "member");
});

test("handleTokenUsageRoute returns 401 when unauthenticated", async () => {
  const { result, json, fail } = makeCapture();
  const url = new URL("http://localhost/bot-plaza/usage/summary");
  const handled = await handleTokenUsageRoute({
    res: {},
    url,
    pathname: url.pathname,
    method: "GET",
    user: null,
    plazaDb: null,
    json,
    fail,
  });
  assert.equal(handled, true);
  assert.equal(result.status, 401);
});

test("handleTokenUsageRoute validates custom range and rejects invalid dates / >366d span", async () => {
  const user = { id: "u-mem", enterprise_roles: ["member"] };
  for (const qs of [
    "?range=custom&from=2026-02-30&to=2026-03-01",
    "?range=custom&from=2026-12-26&to=2026-12-20",
    "?range=custom&from=2025-01-01&to=2026-12-26",
    "?range=999d",
  ]) {
    const { result, json, fail } = makeCapture();
    const url = new URL("http://localhost/bot-plaza/usage/summary" + qs);
    await handleTokenUsageRoute({
      res: {},
      url,
      pathname: url.pathname,
      method: "GET",
      user,
      plazaDb: null,
      json,
      fail,
    });
    assert.equal(result.status, 400, `expected 400 for ${qs}, got ${result.status}`);
  }
});

test("handleTokenUsageRoute enforces 403 on privilege escalation across member/reviewer/bot_admin", async () => {
  const cases = [
    { user: { id: "u-mem", enterprise_roles: ["member"] }, qs: "?scope=admin" },
    { user: { id: "u-mem", enterprise_roles: ["member"] }, qs: "?scope=bot_admin" },
    { user: { id: "u-mem", enterprise_roles: ["member"] }, qs: "?filterUserId=u-other" },
    { user: { id: "u-rev", enterprise_roles: ["member", "reviewer"] }, qs: "?scope=admin" },
    { user: { id: "u-rev", enterprise_roles: ["member", "reviewer"] }, qs: "?filterUserId=u-other" },
    { user: { id: "u-ba", enterprise_roles: ["member", "bot_admin"] }, qs: "?scope=admin" },
    { user: { id: "u-ba", enterprise_roles: ["member", "bot_admin"] }, qs: "?filterUserId=u-other" },
  ];
  for (const c of cases) {
    const { result, json, fail } = makeCapture();
    const url = new URL("http://localhost/bot-plaza/usage/summary" + c.qs);
    await handleTokenUsageRoute({
      res: {},
      url,
      pathname: url.pathname,
      method: "GET",
      user: c.user,
      plazaDb: null,
      json,
      fail,
    });
    assert.equal(result.status, 403, `expected 403 for ${c.user.id} ${c.qs}`);
  }
});

test("handleTokenUsageRoute forwards real scope and propagates upstream 403 for non-managed bot", async () => {
  let captured = null;
  // 与真实 PlazaDbClient 契约一致：实例上不存在 enabled 属性。
  const mockDb = {
    async getTokenUsageSummary(params) {
      captured = params;
      if (params.filterAgentId === "bot-not-mine") {
        const err = new Error("无权查看非本人负责 Bot 的 Token 消耗统计");
        err.status = 403;
        throw err;
      }
      return { scope: params.scope, overview: { totalTokens: 1234 } };
    },
  };

  // bot_admin allowed query
  {
    const { result, json, fail } = makeCapture();
    const url = new URL("http://localhost/bot-plaza/usage/summary?range=30d");
    await handleTokenUsageRoute({
      res: {},
      url,
      pathname: url.pathname,
      method: "GET",
      user: { id: "u-ba", enterprise_roles: ["member", "bot_admin"] },
      plazaDb: mockDb,
      json,
      fail,
    });
    assert.equal(result.status, 200);
    assert.equal(captured.scope, "bot_admin");
    assert.equal(captured.actorUserId, "u-ba");
    assert.equal(captured.range, "30d");
  }

  // bot_admin querying non-managed bot -> upstream 403 preserved
  {
    const { result, json, fail } = makeCapture();
    const url = new URL("http://localhost/bot-plaza/usage/summary?filterAgentId=bot-not-mine");
    await handleTokenUsageRoute({
      res: {},
      url,
      pathname: url.pathname,
      method: "GET",
      user: { id: "u-ba", enterprise_roles: ["member", "bot_admin"] },
      plazaDb: mockDb,
      json,
      fail,
    });
    assert.equal(result.status, 403);
  }

  // memory fallback mode returns zeroed 7-day summary
  {
    const { result, json, fail } = makeCapture();
    const url = new URL("http://localhost/bot-plaza/usage/summary?range=7d");
    await handleTokenUsageRoute({
      res: {},
      url,
      pathname: url.pathname,
      method: "GET",
      user: { id: "u-mem", enterprise_roles: ["member"] },
      plazaDb: null,
      json,
      fail,
    });
    assert.equal(result.status, 200);
    assert.equal(result.body.scope, "member");
    assert.equal(result.body.dailyTrend.length, 7);
    assert.equal(result.body.overview.totalTokens, 0);
  }
});

// ---- 真实 PlazaDbClient 实例 + 本地 http.createServer 模拟 aistio ----

const TEST_INTERNAL_TOKEN = "unit-test-internal-token";

function startFakeAistio(handler) {
  const received = [];
  const server = http.createServer((req, res) => {
    const url = new URL(req.url, "http://127.0.0.1");
    received.push({
      method: req.method,
      pathname: url.pathname,
      query: Object.fromEntries(url.searchParams.entries()),
      internalToken: req.headers["x-builder-internal-token"] || "",
    });
    handler(req, res, url);
  });
  return new Promise((resolve) => {
    server.listen(0, "127.0.0.1", () => {
      const { port } = server.address();
      resolve({
        received,
        baseUrl: "http://127.0.0.1:" + port,
        close: () => new Promise((done) => server.close(() => done())),
      });
    });
  });
}

function sendJson(res, status, body) {
  res.writeHead(status, { "Content-Type": "application/json" });
  res.end(JSON.stringify(body));
}

async function callRoute({ plazaDb, user, qs }) {
  const { result, json, fail } = makeCapture();
  const url = new URL("http://localhost/bot-plaza/usage/summary" + (qs || ""));
  const handled = await handleTokenUsageRoute({
    res: {},
    url,
    pathname: url.pathname,
    method: "GET",
    user,
    plazaDb,
    json,
    fail,
  });
  assert.equal(handled, true);
  return result;
}

test("real PlazaDbClient instance has no enabled flag (guards against fake mock drift)", () => {
  const client = new PlazaDbClient({ baseUrl: "http://127.0.0.1:1", internalToken: TEST_INTERNAL_TOKEN });
  assert.equal("enabled" in client, false);
  assert.equal(typeof client.getTokenUsageSummary, "function");
});

test("real PlazaDbClient: admin aggregation is forwarded to aistio and non-zero data returned", async () => {
  const upstream = {
    range: "7d",
    scope: "admin",
    overview: { totalTokens: 4321, inputTokens: 3000, outputTokens: 1321, callCount: 9 },
    byDepartment: [{ department: "研发部", totalTokens: 4321 }],
    byUser: [{ userId: "u-mem", totalTokens: 1200 }],
    byBot: [{ agentId: "bot-owned", totalTokens: 4321 }],
  };
  const fake = await startFakeAistio((_req, res) => sendJson(res, 200, upstream));
  try {
    const plazaDb = new PlazaDbClient({ baseUrl: fake.baseUrl, internalToken: TEST_INTERNAL_TOKEN });
    const result = await callRoute({
      plazaDb,
      user: { id: "u-admin", enterprise_roles: ["member", "admin"] },
      qs: "?range=7d",
    });
    assert.equal(fake.received.length, 1, "aistio should receive exactly one forwarded request");
    const hit = fake.received[0];
    assert.equal(hit.method, "GET");
    assert.equal(hit.pathname, "/api/internal/plaza/usage/summary");
    assert.equal(hit.internalToken, TEST_INTERNAL_TOKEN);
    assert.equal(hit.query.range, "7d");
    assert.equal(hit.query.actorUserId, "u-admin");
    assert.equal(hit.query.scope, "admin");
    assert.match(hit.query.from, /^\d{4}-\d{2}-\d{2}$/);
    assert.match(hit.query.to, /^\d{4}-\d{2}-\d{2}$/);
    assert.equal(result.status, 200);
    assert.deepEqual(result.body, upstream);
    assert.ok(result.body.overview.totalTokens > 0);
  } finally {
    await fake.close();
  }
});

test("real PlazaDbClient: bot_admin unauthorized filterAgentId passes through HTTP 403 (not 200 zeros)", async () => {
  const fake = await startFakeAistio((_req, res, url) => {
    if (url.searchParams.get("filterAgentId") === "bot-other") {
      sendJson(res, 403, { error: "无权查看非本人负责 Bot 的 Token 消耗统计" });
      return;
    }
    sendJson(res, 200, { scope: "bot_admin", overview: { totalTokens: 777 }, byUser: [] });
  });
  try {
    const plazaDb = new PlazaDbClient({ baseUrl: fake.baseUrl, internalToken: TEST_INTERNAL_TOKEN });
    const user = { id: "u-ba", enterprise_roles: ["member", "bot_admin"] };
    const denied = await callRoute({ plazaDb, user, qs: "?range=7d&filterAgentId=bot-other" });
    assert.equal(denied.status, 403);
    assert.equal(denied.body.error, "无权查看非本人负责 Bot 的 Token 消耗统计");
    assert.equal(fake.received[0].query.filterAgentId, "bot-other");
    assert.equal(fake.received[0].query.scope, "bot_admin");

    const owned = await callRoute({ plazaDb, user, qs: "?range=7d&filterAgentId=bot-owned" });
    assert.equal(owned.status, 200);
    assert.equal(owned.body.overview.totalTokens, 777);
  } finally {
    await fake.close();
  }
});

test("real PlazaDbClient: upstream 400 and 401 are passed through with error message", async () => {
  const fake = await startFakeAistio((req, res) => {
    if (req.headers["x-builder-internal-token"] !== TEST_INTERNAL_TOKEN) {
      sendJson(res, 401, { error: "invalid internal token" });
      return;
    }
    sendJson(res, 400, { error: "上游拒绝该查询参数" });
  });
  try {
    const plazaDb = new PlazaDbClient({ baseUrl: fake.baseUrl, internalToken: TEST_INTERNAL_TOKEN });
    const bad = await callRoute({
      plazaDb,
      user: { id: "u-admin", enterprise_roles: ["admin"] },
      qs: "?range=custom&from=2026-12-01&to=2026-12-20",
    });
    assert.equal(bad.status, 400);
    assert.equal(bad.body.error, "上游拒绝该查询参数");

    const wrongToken = new PlazaDbClient({ baseUrl: fake.baseUrl, internalToken: "wrong" });
    const unauth = await callRoute({
      plazaDb: wrongToken,
      user: { id: "u-mem", enterprise_roles: ["member"] },
      qs: "?range=7d",
    });
    assert.equal(unauth.status, 401);
  } finally {
    await fake.close();
  }
});

test("no plazaDb (memory mode) still returns zeroed fallback", async () => {
  const result = await callRoute({ plazaDb: null, user: { id: "u-mem", enterprise_roles: ["member"] }, qs: "?range=7d" });
  assert.equal(result.status, 200);
  assert.equal(result.body.overview.totalTokens, 0);
});

test("member/reviewer requesting scope=all is rejected with 403 before any forwarding", async () => {
  let forwarded = 0;
  const fake = await startFakeAistio((_req, res) => {
    forwarded += 1;
    sendJson(res, 200, { scope: "member", overview: { totalTokens: 1 } });
  });
  try {
    const plazaDb = new PlazaDbClient({ baseUrl: fake.baseUrl, internalToken: TEST_INTERNAL_TOKEN });
    for (const user of [
      { id: "u-mem", enterprise_roles: ["member"] },
      { id: "u-rev", enterprise_roles: ["member", "reviewer"] },
    ]) {
      const result = await callRoute({ plazaDb, user, qs: "?range=7d&scope=all" });
      assert.equal(result.status, 403, user.id);
    }
    assert.equal(forwarded, 0);
  } finally {
    await fake.close();
  }
});
