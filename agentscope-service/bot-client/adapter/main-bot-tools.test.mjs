import test from "node:test";
import assert from "node:assert/strict";
import http from "node:http";
import { handleInternalMainBotToolExecute, containsSuspectedSecret, compactToolResult, MAX_RESULT_CHARS, MAX_LIST_ITEMS } from "./main-bot-tools.mjs";

function mockRes() {
  const out = { status: 0, body: null };
  return {
    out,
    res: {
      writeHead(code) { out.status = code; },
      end(str) { out.body = str ? JSON.parse(str) : null; },
    },
    json(r, code, data) { out.status = code; out.body = data; },
  };
}

test("containsSuspectedSecret catches PAT / API keys / Bearer tokens", () => {
  assert.equal(containsSuspectedSecret({ a: "hello" }), false);
  assert.equal(containsSuspectedSecret({ a: "pm_pat_12345678" }), true);
  assert.equal(containsSuspectedSecret({ nested: ["sk-abcdefghijklm"] }), true);
});

test("handleInternalMainBotToolExecute lets the bot owner train the current non-primary bot", async () => {
  process.env.BUILDER_INTERNAL_TOKEN = "test-tok";
  const calls = [];
  const srv = http.createServer((req, res) => {
    let raw = "";
    req.on("data", (c) => (raw += c));
    req.on("end", () => {
      calls.push({ method: req.method, url: req.url, body: raw ? JSON.parse(raw) : null });
      res.writeHead(200, { "Content-Type": "application/json" });
      if (req.url === "/bot-plaza/home") {
        res.end(JSON.stringify({ bots: [{ agent_id: "qa-bot", name: "答疑" }], folders: [], groups: [] }));
        return;
      }
      res.end(JSON.stringify({ ok: true }));
    });
  });
  await new Promise((r) => srv.listen(0, "127.0.0.1", r));
  const port = srv.address().port;
  try {
    const owner = mockRes();
    await handleInternalMainBotToolExecute({
      req: { headers: { "x-builder-internal-token": "test-tok" } },
      res: owner.res,
      readBody: async () => ({
        sessionId: "s-qa",
        toolName: "save_bot_memory_item",
        args: { path: "rules/style.md", content: "只回答知识库问题" },
      }),
      json: owner.json,
      botManagementService: { resolveOwner: async () => ({ userId: "u1", agentId: "qa-bot" }) },
      store: { state: { primaryBots: { u1: "main-bot" }, profiles: { "qa-bot": { owner_id: "u1" } } } },
      getUserToken: () => "jwt-u1",
      adapterBaseUrl: "http://127.0.0.1:" + port,
    });
    assert.equal(owner.out.status, 200, JSON.stringify(owner.out.body));
    assert.equal(calls[1].method, "PUT");
    assert.equal(calls[1].url, "/bot-plaza/bots/qa-bot/memory/items");

    const visitor = mockRes();
    await handleInternalMainBotToolExecute({
      req: { headers: { "x-builder-internal-token": "test-tok" } },
      res: visitor.res,
      readBody: async () => ({
        sessionId: "s-qa",
        toolName: "save_bot_memory_item",
        args: { bot: "qa-bot", path: "rules/style.md", content: "hack" },
      }),
      json: visitor.json,
      botManagementService: { resolveOwner: async () => ({ userId: "visitor", agentId: "qa-bot" }) },
      store: { state: { primaryBots: { visitor: "visitor-main" }, profiles: { "qa-bot": { owner_id: "u1" } } } },
      getUserToken: () => "jwt-visitor",
      adapterBaseUrl: "http://127.0.0.1:" + port,
    });
    assert.equal(visitor.out.status, 403);
    assert.match(visitor.out.body.error, /主人/);
  } finally {
    srv.close();
  }
});

test("handleInternalMainBotToolExecute rejects non-primary Bot and nested delegation with 403", async () => {
  process.env.BUILDER_INTERNAL_TOKEN = "test-tok";
  const m1 = mockRes();
  await handleInternalMainBotToolExecute({
    req: { headers: { "x-builder-internal-token": "test-tok" } },
    res: m1.res,
    readBody: async () => ({ sessionId: "s-1", toolName: "get_bot_detail", args: { bot: "b1" } }),
    json: m1.json,
    botManagementService: { resolveOwner: async () => ({ userId: "u1", agentId: "other-bot" }) },
    store: { state: { primaryBots: { u1: "main-bot" } } },
    getUserToken: () => "jwt-u1",
    adapterBaseUrl: "http://127.0.0.1:1",
  });
  assert.equal(m1.out.status, 403);
  assert.match(m1.out.body.error, /主人|主 Bot/);

  const m2 = mockRes();
  await handleInternalMainBotToolExecute({
    req: { headers: { "x-builder-internal-token": "test-tok" } },
    res: m2.res,
    readBody: async () => ({ sessionId: "s-deleg", toolName: "get_bot_detail", args: { bot: "b1" } }),
    json: m2.json,
    botManagementService: {
      resolveOwner: async () => {
        const err = new Error("禁止在派活子会话中执行");
        err.status = 403;
        throw err;
      },
    },
    store: { state: { primaryBots: { u1: "main-bot" } } },
    getUserToken: () => "jwt-u1",
    adapterBaseUrl: "http://127.0.0.1:1",
  });
  assert.equal(m2.out.status, 403);
});

test("handleInternalMainBotToolExecute dispatches Category A rename_bot & delete_bot via BFF with real user token", async () => {
  process.env.BUILDER_INTERNAL_TOKEN = "test-tok";
  const calls = [];
  const srv = http.createServer((req, res) => {
    let raw = "";
    req.on("data", (c) => (raw += c));
    req.on("end", () => {
      calls.push({ method: req.method, url: req.url, auth: req.headers.authorization, body: raw ? JSON.parse(raw) : null });
      res.writeHead(200, { "Content-Type": "application/json" });
      if (req.url === "/bot-plaza/home") {
        res.end(JSON.stringify({ bots: [{ agent_id: "bot-42", name: "测试助手" }], folders: [], groups: [] }));
        return;
      }
      res.end(JSON.stringify({ ok: true }));
    });
  });
  await new Promise((r) => srv.listen(0, "127.0.0.1", r));
  const port = srv.address().port;
  try {
    const m = mockRes();
    await handleInternalMainBotToolExecute({
      req: { headers: { "x-builder-internal-token": "test-tok" } },
      res: m.res,
      readBody: async () => ({ sessionId: "s-main", toolName: "rename_bot", args: { bot: "测试助手", new_name: "新助手" } }),
      json: m.json,
      botManagementService: { resolveOwner: async () => ({ userId: "u1", agentId: "main-bot" }) },
      store: { state: { primaryBots: { u1: "main-bot" } } },
      getUserToken: () => "jwt-real-user",
      adapterBaseUrl: "http://127.0.0.1:" + port,
    });
    assert.equal(m.out.status, 200);
    assert.equal(m.out.body.ok, true);
    assert.equal(m.out.body.agent_id, "bot-42");
    assert.equal(calls.length, 2);
    assert.equal(calls[1].method, "PATCH");
    assert.equal(calls[1].url, "/bot-plaza/bots/bot-42");
    assert.equal(calls[1].auth, "Bearer jwt-real-user");
    assert.deepEqual(calls[1].body, { name: "新助手" });
  } finally {
    srv.close();
  }
});

test("compactToolResult enforces length cap, pagination truncation, and strips all sensitive fields", () => {
  const hugeItems = Array.from({ length: 80 }, (_, i) => ({
    id: "id-" + i,
    name: "项目-" + i + "-" + "x".repeat(120),
    appSecret: "super-secret-" + i,
    api_key: "sk-1234567890abcdef",
    nested: { subject_token: "pm_pat_abcdef123456", webhookUrl: "https://oapi.dingtalk.com/robot/send?access_token=abc" },
  }));
  const out = compactToolResult("list_global_connectors", {
    ok: true,
    items: hugeItems,
    result: { id: "r1", hugeDump: "z".repeat(15000), clientSecret: "top-secret" },
  });
  const json = JSON.stringify(out);
  assert.equal(out.ok, true);
  assert.equal(out.truncated, true);
  assert.ok(out.items.length <= MAX_LIST_ITEMS);
  assert.ok(json.length <= MAX_RESULT_CHARS, "expected <= " + MAX_RESULT_CHARS + " got " + json.length);
  assert.doesNotMatch(json, /super-secret|top-secret|pm_pat_|sk-123456|webhookUrl|appSecret|clientSecret/i);
});

test("update_enterprise_channel persists name and description and reads them back", async () => {
  process.env.BUILDER_INTERNAL_TOKEN = "test-tok";
  const { buildDingtalkUpdateProperties } = await import("./plaza-config.mjs");
  const channel = {
    channel_id: "ch-ent-1",
    default_agent_id: "bot-1",
    properties: { name: "旧名称", description: "旧说明" },
  };
  const srv = http.createServer((req, res) => {
    let raw = "";
    req.on("data", (c) => (raw += c));
    req.on("end", () => {
      const body = raw ? JSON.parse(raw) : {};
      res.writeHead(200, { "Content-Type": "application/json" });
      if (req.method === "GET" && req.url === "/bot-plaza/channels") {
        res.end(JSON.stringify({ items: [channel] }));
        return;
      }
      if (req.method === "PATCH" && req.url === "/bot-plaza/channels/ch-ent-1") {
        const next = buildDingtalkUpdateProperties(body, channel.properties);
        if (next) channel.properties = { ...channel.properties, ...next };
        res.end(JSON.stringify({ channel }));
        return;
      }
      res.end(JSON.stringify({ ok: true }));
    });
  });
  await new Promise((r) => srv.listen(0, "127.0.0.1", r));
  const port = srv.address().port;
  try {
    const m = mockRes();
    await handleInternalMainBotToolExecute({
      req: { headers: { "x-builder-internal-token": "test-tok" } },
      res: m.res,
      readBody: async () => ({
        sessionId: "s-main",
        toolName: "update_enterprise_channel",
        args: { channel: "ch-ent-1", name: "新名称", description: "新说明" },
      }),
      json: m.json,
      botManagementService: { resolveOwner: async () => ({ userId: "u1", agentId: "main-bot" }) },
      store: { state: { primaryBots: { u1: "main-bot" } } },
      getUserToken: () => "jwt-real-user",
      adapterBaseUrl: "http://127.0.0.1:" + port,
    });
    assert.equal(m.out.status, 200, JSON.stringify(m.out.body));
    assert.equal(channel.properties.name, "新名称");
    assert.equal(channel.properties.description, "新说明");
    assert.equal(m.out.body.name, "新名称");
    assert.equal(m.out.body.description, "新说明");
  } finally {
    srv.close();
  }
});
