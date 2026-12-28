import test from "node:test";
import assert from "node:assert/strict";
import { createDwsAvatarControlClient, handleDwsAvatarRoute } from "./dws-avatar-routes.mjs";

function makeHelpers(bodyObj = {}) {
  let statusCode = 0;
  let payload = null;
  const res = {};
  const json = (_r, code, data) => {
    statusCode = code;
    payload = data;
  };
  const fail = (_r, code, message) => {
    statusCode = code;
    payload = { error: message };
  };
  const readJson = async () => bodyObj;
  return { res, json, fail, readJson, result: () => ({ statusCode, payload }) };
}

test("DWS avatar routes reject unauthenticated user with 401", async () => {
  const h = makeHelpers();
  const handled = await handleDwsAvatarRoute({
    req: {},
    res: h.res,
    url: new URL("http://localhost/bot-plaza/dws-avatar/account"),
    pathname: "/bot-plaza/dws-avatar/account",
    method: "GET",
    user: null,
    controlClient: {},
    json: h.json,
    fail: h.fail,
    readJson: h.readJson,
  });
  assert.equal(handled, true);
  assert.equal(h.result().statusCode, 401);
});

test("DWS avatar control client forwards X-Builder-Internal-Token and X-Builder-Real-Actor across all operations", async () => {
  const calls = [];
  const client = createDwsAvatarControlClient({
    baseUrl: "http://control.local:8081",
    internalToken: "tok-dws-123",
    fetchImpl: async (url, init) => {
      calls.push({ url, method: init.method, headers: init.headers, body: init.body ? JSON.parse(init.body) : null });
      return new Response(JSON.stringify({ ok: true, url }), { status: 200 });
    },
  });

  await client.getAccount("u-alice");
  await client.startLogin({ profileName: "corp1" }, "u-alice");
  await client.getLoginStatus("u-alice");
  await client.updateSettings({ autoMuteMinutes: 20, allowSelfChatTest: true }, "u-alice");
  await client.emergencyStop({ reason: "pause" }, "u-alice");
  await client.resume("u-alice");
  await client.createRoute({ name: "R1", targetAgentId: "bot-1" }, "u-alice");
  await client.updateRoute("r-1", { name: "R1-edit", targetAgentId: "bot-1" }, "u-alice");
  await client.deleteRoute("r-1", "u-alice");
  await client.listDrafts("u-alice", { status: "pending" });
  await client.sendDraft("d-1", { finalReply: "hi" }, "u-alice");
  await client.dismissDraft("d-1", "u-alice");
  await client.listAuditLogs("u-alice", 30);
  await client.unbindAccount("u-alice");

  assert.equal(calls.length, 14);
  const settingsCall = calls.find((c) => c.url.endsWith("/dws-avatar/account/settings"));
  assert.equal(settingsCall?.body?.allowSelfChatTest, true);
  for (const c of calls) {
    assert.equal(c.headers["X-Builder-Internal-Token"], "tok-dws-123");
    assert.equal(c.headers["X-Builder-Real-Actor"], "u-alice");
    assert.match(c.url, /^http:\/\/control\.local:8081\/api\/internal\/plaza\/dws-avatar\//);
  }
});

test("DWS avatar route handler covers CRUD, drafts, emergency-stop, and audit logs", async () => {
  const client = createDwsAvatarControlClient({
    baseUrl: "http://control.local:8081",
    internalToken: "tok",
    fetchImpl: async (url, init) => {
      if (url.includes("/routes/not-found")) {
        return new Response(JSON.stringify({ error: "规则不存在" }), { status: 404 });
      }
      return new Response(JSON.stringify({ ok: true, method: init.method, url }), { status: 200 });
    },
  });
  const user = { id: "u-alice" };

  const cases = [
    ["GET", "/bot-plaza/dws-avatar/account", 200],
    ["PUT", "/bot-plaza/dws-avatar/account/settings", 200],
    ["POST", "/bot-plaza/dws-avatar/login/start", 200],
    ["GET", "/bot-plaza/dws-avatar/login/status", 200],
    ["POST", "/bot-plaza/dws-avatar/emergency-stop", 200],
    ["POST", "/bot-plaza/dws-avatar/resume", 200],
    ["GET", "/bot-plaza/dws-avatar/routes", 200],
    ["POST", "/bot-plaza/dws-avatar/routes", 201],
    ["PUT", "/bot-plaza/dws-avatar/routes/r-1", 200],
    ["DELETE", "/bot-plaza/dws-avatar/routes/not-found", 404],
    ["GET", "/bot-plaza/dws-avatar/drafts?status=pending", 200],
    ["POST", "/bot-plaza/dws-avatar/drafts/d-1/send", 200],
    ["POST", "/bot-plaza/dws-avatar/drafts/d-1/dismiss", 200],
    ["GET", "/bot-plaza/dws-avatar/audit-logs?limit=20", 200],
    ["DELETE", "/bot-plaza/dws-avatar/account", 200],
  ];

  for (const [method, path, wantCode] of cases) {
    const h = makeHelpers({ name: "Test", targetAgentId: "bot-1" });
    const u = new URL("http://localhost" + path);
    const handled = await handleDwsAvatarRoute({
      req: {},
      res: h.res,
      url: u,
      pathname: u.pathname,
      method,
      user,
      controlClient: client,
      json: h.json,
      fail: h.fail,
      readJson: h.readJson,
    });
    assert.equal(handled, true);
    assert.equal(h.result().statusCode, wantCode, method + " " + path + " expected " + wantCode);
  }
});
