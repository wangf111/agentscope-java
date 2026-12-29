import test from "node:test";
import assert from "node:assert/strict";
import http from "node:http";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";
import { signBotCommToken } from "./bot-comm-mcp.mjs";
import { internalTokenMatches, validateCreateBotInput } from "./bot-management.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));
const INTERNAL = "create-bot-internal-test-token";

const USERS = {
  "token-a": { userId: "u-a", username: "empa", roles: ["user"] },
  "token-b": { userId: "u-b", username: "empb", roles: ["user"] },
  "token-admin": { userId: "u-admin", username: "admin", roles: ["admin"] },
};
const LOGIN = { empa: "token-a", empb: "token-b", admin: "token-admin", "admin-test-only": "token-admin" };

function listen(server) {
  return new Promise((resolve) => server.listen(0, "127.0.0.1", () => resolve(server.address().port)));
}

async function freePort() {
  const probe = http.createServer();
  const port = await listen(probe);
  await new Promise((resolve) => probe.close(resolve));
  return port;
}

function createWorld() {
  return {
    agents: [{ id: "pub-zl", displayName: "资料助手", description: "公共", status: "active", version: 1, labels: {} }],
    chats: [],
    kv: {},
    creates: [],
    sessions: {},
    forbidEmployeeCreate: false,
    seq: 0,
    chatSeq: 0,
  };
}

async function startMockControl(world) {
  const server = http.createServer((req, res) => {
    let body = "";
    req.on("data", (c) => (body += c));
    req.on("end", () => {
      const url = new URL(req.url, "http://127.0.0.1");
      const send = (code, data) => {
        res.writeHead(code, { "Content-Type": "application/json" });
        res.end(JSON.stringify(data));
      };
      let parsed = {};
      try {
        parsed = body ? JSON.parse(body) : {};
      } catch {
        parsed = {};
      }
      const token = String(req.headers.authorization || "").replace(/^Bearer /, "");
      const p = url.pathname;
      if (p === "/api/auth/login" && req.method === "POST") {
        const t = parsed.username === "admin" && parsed.password === "admin-test-only" ? "token-admin" : LOGIN[parsed.username];
        if (!t) return send(401, { error: "bad credentials" });
        return send(200, { token: t, ...USERS[t] });
      }
      if (p === "/api/auth/me") return USERS[token] ? send(200, USERS[token]) : send(401, { error: "unauthorized" });
      const avail = p.match(/^\/api\/internal\/sessions\/([^/]+)\/available-bots$/);
      if (avail) {
        if (req.headers["x-builder-internal-token"] !== INTERNAL) return send(401, { error: "invalid internal token" });
        const s = world.sessions[decodeURIComponent(avail[1])];
        if (!s) return send(404, { error: "session not found" });
        return send(200, { resolvedUserId: s.userId, nested: Boolean(s.nested), coordinatorBotId: s.agentId || "", bots: [] });
      }
      if (p.startsWith("/api/internal/plaza/")) {
        const kvList = p.match(/^\/api\/internal\/plaza\/kv\/([^/]+)$/);
        if (kvList && req.method === "GET") return send(200, { items: world.kv[decodeURIComponent(kvList[1])] || {} });
        const kvDel = p.match(/^\/api\/internal\/plaza\/kv\/([^/]+)\/(.+)$/);
        if (kvDel && req.method === "DELETE") {
          const ns = decodeURIComponent(kvDel[1]);
          if (world.kv[ns]) delete world.kv[ns][decodeURIComponent(kvDel[2])];
          return send(200, { ok: true });
        }
        const kvPut = p.match(/^\/api\/internal\/plaza\/kv\/([^/]+)\/(.+)$/);
        if (kvPut && req.method === "PUT") {
          const ns = decodeURIComponent(kvPut[1]);
          world.kv[ns] = world.kv[ns] || {};
          world.kv[ns][decodeURIComponent(kvPut[2])] = parsed.value;
          return send(200, { ok: true });
        }
        if (p === "/api/internal/plaza/migrate-json") return send(200, { already_migrated: true, imported: {} });
        if (p.startsWith("/api/internal/plaza/enterprise/users/")) return send(404, { error: "not found" });
        if (p.includes("/groups")) return send(200, { groups: [], members: [] });
        if (p.includes("/prefs/")) return send(200, { rules: "", preferences: [] });
        return send(200, { items: [] });
      }
      if (p === "/api/v1/agents" && req.method === "GET") {
        const isAdmin = token === "token-admin";
        return send(200, {
          items: world.agents.filter((a) => a.status !== "archived").map((a) => (isAdmin ? { ...a } : { ...a, labels: null })),
        });
      }
      if (p === "/api/v1/agents" && req.method === "POST") {
        if (world.forbidEmployeeCreate && token !== "token-admin") return send(403, { error: "forbidden" });
        world.seq += 1;
        const agent = {
          id: "created-" + world.seq,
          agentKey: parsed.agentKey,
          displayName: parsed.displayName,
          description: parsed.description || "",
          status: "active",
          version: 1,
          labels: parsed.labels || {},
          model: parsed.definition?.model,
          system: parsed.definition?.system,
        };
        world.agents.push(agent);
        world.creates.push({ token, id: agent.id, labels: agent.labels, model: agent.model, agentKey: agent.agentKey });
        return send(201, { agent });
      }
      if (p === "/api/v1/chat-agents") {
        return send(200, {
          items: world.agents.filter((a) => a.status !== "archived").map((a) => ({ id: a.id, name: a.displayName, description: a.description })),
        });
      }
      const def = p.match(/^\/api\/v1\/agents\/([^/]+)\/definition$/);
      if (def) return send(200, { definition: { name: "x", system: "s", model: "qwen-plus" } });
      const one = p.match(/^\/api\/v1\/agents\/([^/]+)$/);
      if (one) {
        const agent = world.agents.find((a) => a.id === decodeURIComponent(one[1]));
        if (!agent) return send(404, { error: "not found" });
        if (req.method === "PATCH") {
          world.patches = world.patches || [];
          if (world.forbidEmployeeWrite && token !== "token-admin") return send(403, { error: "forbidden" });
          if (parsed.displayName) agent.displayName = parsed.displayName;
          if (parsed.status) agent.status = parsed.status;
          agent.version += 1;
          world.patches.push({ token, id: agent.id, body: parsed });
          return send(200, { agent });
        }
        return send(200, { agent });
      }
      if (p === "/api/v1/chats" && req.method === "GET") {
        return send(200, { items: world.chats.filter((c) => !c.creator || c.creator === token) });
      }
      if (p === "/api/v1/chats" && req.method === "POST") {
        world.chatSeq += 1;
        const chat = {
          id: "chat-" + world.chatSeq,
          sessionId: "sess-" + world.chatSeq,
          runtimeSessionId: "rt-" + world.chatSeq,
          agentId: parsed.agentId,
          status: "active",
          title: parsed.title || "",
          creator: token,
        };
        world.chats.push(chat);
        return send(201, { chat });
      }
      if (/\/events$/.test(p)) return send(200, { events: [] });
      return send(200, {});
    });
  });
  const port = await listen(server);
  return { server, port };
}

async function startAdapter(controlPort, dataDir) {
  const adapterPort = await freePort();
  const child = spawn(process.execPath, [path.join(here, "server.mjs")], {
    cwd: path.resolve(here, ".."),
    env: {
      ...process.env,
      BOT_ADAPTER_PORT: String(adapterPort),
      BOT_DATA_DIR: dataDir,
      JAVA_BASE: "http://127.0.0.1:" + controlPort,
      JAVA_CONTROL_BASE: "http://127.0.0.1:" + controlPort,
      JAVA_DATA_BASE: "http://127.0.0.1:" + controlPort,
      PLAZA_CONTROL_BASE: "http://127.0.0.1:" + controlPort,
      JAVA_ADMIN_USERNAME: "admin",
      JAVA_ADMIN_PASSWORD: "admin-test-only",
      BUILDER_INTERNAL_TOKEN: INTERNAL,
      PLAZA_USE_PG: "1",
      PLAZA_BOT_COMM_MCP_SECRET: "",
    },
    stdio: ["ignore", "pipe", "pipe"],
  });
  await new Promise((resolve, reject) => {
    let out = "";
    const timer = setTimeout(() => reject(new Error("adapter start timeout: " + out)), 15000);
    child.stdout.on("data", (chunk) => {
      out += chunk.toString();
      if (/listening on http:\/\/127\.0\.0\.1:(\d+)/.test(out)) {
        clearTimeout(timer);
        resolve();
      }
    });
    child.stderr.on("data", (chunk) => (out += chunk.toString()));
    child.on("exit", (code) => {
      clearTimeout(timer);
      reject(new Error("adapter exited " + code + ": " + out));
    });
  });
  return { child, port: adapterPort };
}

async function stopAdapter(child) {
  if (!child || child.exitCode !== null || child.signalCode !== null) return;
  await new Promise((resolve) => {
    child.once("exit", resolve);
    child.kill("SIGTERM");
  });
}

async function call(port, method, pathname, body, token, extraHeaders = {}) {
  const res = await fetch("http://127.0.0.1:" + port + pathname, {
    method,
    headers: { ...(token ? { Authorization: "Bearer " + token } : {}), "Content-Type": "application/json", ...extraHeaders },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await res.text();
  let data = null;
  try {
    data = JSON.parse(text);
  } catch {
    data = text;
  }
  return { status: res.status, data };
}

async function login(port, username) {
  const r = await call(port, "POST", "/bot-plaza/auth/login", { username, password: "x" });
  assert.equal(r.status, 200, JSON.stringify(r.data));
  return r.data.token;
}

const internal = (port, body, token = INTERNAL) =>
  call(port, "POST", "/internal/bot-management/create-bot", body, undefined, token === null ? {} : { "X-Builder-Internal-Token": token });

const names = (home) => (home.data.bots || []).map((b) => b.name);

test("unit: internal token constant-time check and input validation", () => {
  assert.equal(internalTokenMatches("abc", "abc"), true);
  assert.equal(internalTokenMatches("abd", "abc"), false);
  assert.equal(internalTokenMatches("", ""), false);
  assert.throws(() => validateCreateBotInput({ sessionId: "s", name: "  " }), (e) => e.status === 400);
  assert.throws(() => validateCreateBotInput({ sessionId: "s", name: "名".repeat(65) }), (e) => e.status === 400);
  assert.equal(validateCreateBotInput({ sessionId: "s", name: " 答疑 " }).name, "答疑");
});

test("http: create_bot 内部接口归属、私有标记、隔离与拒绝路径", async (t) => {
  const world = createWorld();
  const ctl = await startMockControl(world);
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), "create-bot-"));
  const adapter = await startAdapter(ctl.port, dataDir);
  t.after(async () => {
    await stopAdapter(adapter.child);
    await new Promise((r) => ctl.server.close(r));
    fs.rmSync(dataDir, { recursive: true, force: true });
  });

  const ta = await login(adapter.port, "empa");
  const tb = await login(adapter.port, "empb");
  const homeA = await call(adapter.port, "GET", "/bot-plaza/home", undefined, ta);
  await call(adapter.port, "GET", "/bot-plaza/home", undefined, tb);
  const pa = homeA.data.primary_bot_id;
  const detailA = await call(adapter.port, "GET", "/bot-plaza/bots/" + pa, undefined, ta);
  assert.equal(detailA.status, 200, JSON.stringify(detailA.data));
  const sessionA = detailA.data.session_id;
  assert.ok(sessionA, "primary bot session id");
  const chatA = world.chats.find((c) => c.sessionId === sessionA);
  const runtimeA = chatA?.runtimeSessionId || sessionA;
  world.sessions[runtimeA] = { userId: "u-a", agentId: pa };
  world.sessions[sessionA] = { userId: "u-a", agentId: pa };

  await t.test("缺失或错误内部令牌 401", async () => {
    assert.equal((await internal(adapter.port, { sessionId: runtimeA, name: "答疑" }, null)).status, 401);
    assert.equal((await internal(adapter.port, { sessionId: runtimeA, name: "答疑" }, "wrong")).status, 401);
  });

  await t.test("空名/超长名 400", async () => {
    assert.equal((await internal(adapter.port, { sessionId: runtimeA, name: "   " })).status, 400);
    assert.equal((await internal(adapter.port, { sessionId: runtimeA, name: "名".repeat(65) })).status, 400);
  });

  let createdId = "";
  await t.test("正常创建：labels 私有且非个人主 Bot，写 private_bot_meta，模型留空", async () => {
    const r = await internal(adapter.port, { sessionId: runtimeA, name: "答疑", description: "回答问题", systemPrompt: "你是答疑助手" });
    assert.equal(r.status, 200, JSON.stringify(r.data));
    assert.equal(r.data.ok, true);
    assert.equal(r.data.bot.name, "答疑");
    assert.equal(r.data.bot.description, "回答问题");
    createdId = r.data.bot.id;
    const create = world.creates.find((c) => c.id === createdId);
    assert.equal(create.labels["plaza.visibility"], "private");
    assert.equal(create.labels["plaza.owner_id"], "u-a");
    assert.equal("plaza.personal_primary" in create.labels, false);
    assert.equal(create.model, undefined);
    assert.equal(create.token, "token-a", "优先使用本人 token 创建");
    const meta = world.kv.private_bot_meta?.[createdId];
    assert.deepEqual(meta, { visibility: "private", owner_id: "u-a" });
  });

  await t.test("允许同一用户重名", async () => {
    const r = await internal(adapter.port, { sessionId: runtimeA, name: "答疑" });
    assert.equal(r.status, 200, JSON.stringify(r.data));
    assert.notEqual(r.data.bot.id, createdId);
    const keys = world.creates.filter((c) => world.agents.find((a) => a.id === c.id)?.displayName === "答疑").map((c) => c.agentKey);
    assert.equal(new Set(keys).size, keys.length);
  });

  await t.test("员工 A 侧边栏可见并可进入对话", async () => {
    const home = await call(adapter.port, "GET", "/bot-plaza/home", undefined, ta);
    assert.ok(names(home).includes("答疑"), JSON.stringify(names(home)));
    const open = await call(adapter.port, "GET", "/bot-plaza/bots/" + createdId, undefined, ta);
    assert.equal(open.status, 200, JSON.stringify(open.data));
    assert.ok(open.data.session_id);
  });

  await t.test("员工 B 侧边栏、广场、bot_list 不可见，直连 403", async () => {
    const home = await call(adapter.port, "GET", "/bot-plaza/home", undefined, tb);
    assert.equal(names(home).includes("答疑"), false, JSON.stringify(names(home)));
    const listings = await call(adapter.port, "GET", "/bot-plaza/listings", undefined, tb);
    assert.equal(listings.status, 200);
    assert.equal(JSON.stringify(listings.data).includes(createdId), false);
    const direct = await call(adapter.port, "GET", "/bot-plaza/bots/" + createdId, undefined, tb);
    assert.equal(direct.status, 403);
    const mcpToken = signBotCommToken({ userId: "u-b", fromBotId: home.data.primary_bot_id || "x", sessionId: "" }, INTERNAL);
    const list = await call(adapter.port, "POST", "/mcp/bot-comm", { jsonrpc: "2.0", id: 1, method: "tools/call", params: { name: "bot_list", arguments: {} } }, undefined, { "X-Bot-Comm-Token": mcpToken });
    assert.equal(list.status, 200, JSON.stringify(list.data));
    assert.equal(JSON.stringify(list.data).includes(createdId), false, JSON.stringify(list.data));
  });

  await t.test("普通员工创建 403 时走管理员代建，归属仍为本人", async () => {
    world.forbidEmployeeCreate = true;
    const r = await internal(adapter.port, { sessionId: runtimeA, name: "代建Bot" });
    world.forbidEmployeeCreate = false;
    assert.equal(r.status, 200, JSON.stringify(r.data));
    const create = world.creates.find((c) => c.id === r.data.bot.id);
    assert.equal(create.token, "token-admin");
    assert.equal(create.labels["plaza.owner_id"], "u-a");
    assert.equal(create.labels["plaza.visibility"], "private");
    const homeB = await call(adapter.port, "GET", "/bot-plaza/home", undefined, tb);
    assert.equal(names(homeB).includes("代建Bot"), false);
    const homeAA = await call(adapter.port, "GET", "/bot-plaza/home", undefined, ta);
    assert.ok(names(homeAA).includes("代建Bot"));
  });

  await t.test("delegation 子会话 403 拒绝", async () => {
    world.sessions["rt-deleg-1"] = { userId: "u-a", nested: true };
    const r = await internal(adapter.port, { sessionId: "rt-deleg-1", name: "套娃" });
    assert.equal(r.status, 403, JSON.stringify(r.data));
    assert.equal(r.data.code, "nested_delegation_forbidden");
  });

  await t.test("无法确定真人归属时 403", async () => {
    const r = await internal(adapter.port, { sessionId: "unknown-session", name: "孤儿" });
    assert.equal(r.status, 403, JSON.stringify(r.data));
    world.sessions["rt-nouser"] = { userId: "" };
    const r2 = await internal(adapter.port, { sessionId: "rt-nouser", name: "孤儿" });
    assert.equal(r2.status, 403);
  });
});

async function lifecycleSetup(t, prefix) {
  const world = createWorld();
  const ctl = await startMockControl(world);
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), prefix));
  const adapter = await startAdapter(ctl.port, dataDir);
  t.after(async () => {
    await stopAdapter(adapter.child);
    await new Promise((r) => ctl.server.close(r));
    fs.rmSync(dataDir, { recursive: true, force: true });
  });
  const ta = await login(adapter.port, "empa");
  const tb = await login(adapter.port, "empb");
  const tadm = await login(adapter.port, "admin");
  const homeA = await call(adapter.port, "GET", "/bot-plaza/home", undefined, ta);
  await call(adapter.port, "GET", "/bot-plaza/home", undefined, tb);
  await call(adapter.port, "GET", "/bot-plaza/home", undefined, tadm);
  const pa = homeA.data.primary_bot_id;
  const detailA = await call(adapter.port, "GET", "/bot-plaza/bots/" + pa, undefined, ta);
  const sessionA = detailA.data.session_id;
  const chatA = world.chats.find((c) => c.sessionId === sessionA);
  const runtimeA = chatA?.runtimeSessionId || sessionA;
  world.sessions[runtimeA] = { userId: "u-a", agentId: pa };
  world.sessions[sessionA] = { userId: "u-a", agentId: pa };
  const created = await internal(adapter.port, { sessionId: runtimeA, name: "答疑", description: "回答问题" });
  assert.equal(created.status, 200, JSON.stringify(created.data));
  return { world, adapter, ta, tb, tadm, pa, id: created.data.bot.id };
}

const homeNames = async (port, token) => ((await call(port, "GET", "/bot-plaza/home", undefined, token)).data.bots || []).map((b) => b.name);

test("http: 本人对 create_bot 私有 Bot 的 PATCH 改名/改描述", async (t) => {
  const { world, adapter, ta, tb, tadm, id } = await lifecycleSetup(t, "create-bot-patch-");
  const r = await call(adapter.port, "PATCH", "/bot-plaza/bots/" + id, { name: "答疑助手", summary: "新的简介", visibility: "public", owner_id: "u-b", is_personal_primary: true }, ta);
  assert.equal(r.status, 200, JSON.stringify(r.data));
  assert.equal(r.data.name, "答疑助手");
  assert.equal(world.agents.find((a) => a.id === id).displayName, "答疑助手");
  assert.equal(r.data.summary, "新的简介");
  assert.equal(r.data.visibility, "private");
  assert.equal(r.data.owner_id, "u-a");
  assert.equal(r.data.is_personal_primary, false);
  const labels = world.agents.find((a) => a.id === id).labels;
  assert.deepEqual(labels, { "plaza.visibility": "private", "plaza.owner_id": "u-a" });
  assert.ok((await homeNames(adapter.port, ta)).includes("答疑助手"));

  world.forbidEmployeeWrite = true;
  const r2 = await call(adapter.port, "PATCH", "/bot-plaza/bots/" + id, { name: "答疑二号" }, ta);
  world.forbidEmployeeWrite = false;
  assert.equal(r2.status, 200, JSON.stringify(r2.data));
  const lastPatch = world.patches.filter((x) => x.id === id && x.body.displayName === "答疑二号").pop();
  assert.equal(lastPatch.token, "token-admin", "普通员工 403 时管理员代改");
  assert.deepEqual(world.agents.find((a) => a.id === id).labels, { "plaza.visibility": "private", "plaza.owner_id": "u-a" });
  assert.equal(r2.data.visibility, "private");
  assert.equal(r2.data.is_personal_primary, false);

  const writesBefore = (world.patches || []).length;
  for (const [who, token] of [["员工 B", tb], ["admin", tadm]]) {
    assert.equal((await call(adapter.port, "PATCH", "/bot-plaza/bots/" + id, { name: "劫持" }, token)).status, 403, who);
  }
  assert.equal((world.patches || []).length, writesBefore, "越权 PATCH 不得写 control");
  assert.equal(world.agents.find((a) => a.id === id).displayName, "答疑二号");

  for (const token of [ta, tb]) {
    assert.equal((await call(adapter.port, "PATCH", "/bot-plaza/bots/pub-zl", { name: "改公共" }, token)).status, 403);
  }
  assert.equal((world.patches || []).length, writesBefore);
});

test("http: 本人删除 create_bot 私有 Bot，主 Bot 与越权边界保持", async (t) => {
  const { world, adapter, ta, tb, tadm, pa, id } = await lifecycleSetup(t, "create-bot-delete-");
  assert.equal((await call(adapter.port, "DELETE", "/bot-plaza/bots/" + pa, undefined, ta)).status, 400);

  const writesBefore = (world.patches || []).length;
  for (const [who, token] of [["员工 B", tb], ["admin", tadm]]) {
    assert.equal((await call(adapter.port, "DELETE", "/bot-plaza/bots/" + id, undefined, token)).status, 403, who);
    assert.equal((await call(adapter.port, "DELETE", "/bot-plaza/bots/" + pa, undefined, token)).status, 403, who + " 主 Bot");
  }
  for (const token of [ta, tb]) {
    assert.equal((await call(adapter.port, "DELETE", "/bot-plaza/bots/pub-zl", undefined, token)).status, 403);
  }
  assert.equal((world.patches || []).length, writesBefore, "越权 DELETE 不得写 control");

  // 先打开该 Bot 建立会话映射，便于验证删除后清理。
  assert.equal((await call(adapter.port, "GET", "/bot-plaza/bots/" + id, undefined, ta)).status, 200);
  world.forbidEmployeeWrite = true;
  const del = await call(adapter.port, "DELETE", "/bot-plaza/bots/" + id, undefined, ta);
  world.forbidEmployeeWrite = false;
  assert.equal(del.status, 200, JSON.stringify(del.data));
  const archive = (world.patches || []).filter((x) => x.id === id && x.body.status === "archived").pop();
  assert.ok(archive, "archive called");
  assert.equal(archive.token, "token-admin", "普通员工 403 时管理员代删");
  assert.equal(world.agents.find((a) => a.id === id).status, "archived");
  assert.equal(world.kv.private_bot_meta?.[id], undefined, "private_bot_meta KV 已清理");
  assert.equal((await homeNames(adapter.port, ta)).includes("答疑"), false);
  assert.equal((await call(adapter.port, "GET", "/bot-plaza/bots/" + id, undefined, ta)).status, 403);
});

test("http: 仅含篡改字段的 PATCH 不得污染私有 Bot，随后本人仍可删除", async (t) => {
  const { world, adapter, ta, tb, id } = await lifecycleSetup(t, "create-bot-tamper-");
  const tamper = {
    visibility: "public",
    owner_id: "u-b",
    is_personal_primary: true,
    labels: { "plaza.visibility": "public", "plaza.personal_primary": "true" },
  };
  const writesBefore = (world.patches || []).length;
  const r = await call(adapter.port, "PATCH", "/bot-plaza/bots/" + id, tamper, ta);
  assert.equal(r.status, 200, JSON.stringify(r.data));
  assert.equal(r.data.visibility, "private");
  assert.equal(r.data.owner_id, "u-a");
  assert.equal(r.data.is_personal_primary, false);
  assert.equal((world.patches || []).length, writesBefore, "纯篡改请求不应写 control");
  assert.deepEqual(world.agents.find((a) => a.id === id).labels, { "plaza.visibility": "private", "plaza.owner_id": "u-a" });
  const persisted = await call(adapter.port, "GET", "/bot-plaza/bots/" + id, undefined, ta);
  assert.equal(persisted.status, 200);
  assert.equal(persisted.data.profile.visibility, "private");
  assert.equal(persisted.data.profile.owner_id, "u-a");
  assert.notEqual(persisted.data.profile.is_personal_primary, true);
  assert.equal((await homeNames(adapter.port, tb)).includes("答疑"), false, "员工 B 侧边栏不可见");
  assert.equal((await call(adapter.port, "GET", "/bot-plaza/bots/" + id, undefined, tb)).status, 403);

  const mixed = await call(adapter.port, "PATCH", "/bot-plaza/bots/" + id, { name: "答疑改名", summary: "混合", ...tamper }, ta);
  assert.equal(mixed.status, 200, JSON.stringify(mixed.data));
  assert.equal(mixed.data.name, "答疑改名");
  assert.equal(mixed.data.summary, "混合");
  assert.equal(mixed.data.visibility, "private");
  assert.equal(mixed.data.owner_id, "u-a");
  assert.equal(mixed.data.is_personal_primary, false);

  const del = await call(adapter.port, "DELETE", "/bot-plaza/bots/" + id, undefined, ta);
  assert.equal(del.status, 200, JSON.stringify(del.data));
  assert.equal(world.agents.find((a) => a.id === id).status, "archived");
});

test("validateCreateBotInput ignores template_id and defaults to blank systemPrompt", () => {
  const parsed = validateCreateBotInput({ sessionId: "s-1", name: "空白测试Bot", template_id: "tpl-coord", templateId: "tpl-coord" });
  assert.equal(parsed.name, "空白测试Bot");
  assert.equal(parsed.systemPrompt, "");
  assert.equal("template_id" in parsed, false);
  assert.equal("templateId" in parsed, false);
});
