import test from "node:test";
import assert from "node:assert/strict";
import { handleTokenUsageRoute, resolveTokenUsageScope } from "./token-usage-routes.mjs";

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
  const mockDb = {
    enabled: true,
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
      plazaDb: { enabled: false },
      json,
      fail,
    });
    assert.equal(result.status, 200);
    assert.equal(result.body.scope, "member");
    assert.equal(result.body.dailyTrend.length, 7);
    assert.equal(result.body.overview.totalTokens, 0);
  }
});
