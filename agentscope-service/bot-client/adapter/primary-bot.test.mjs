import test from "node:test";
import assert from "node:assert/strict";
import http from "node:http";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";
import { PlazaStore } from "./store.mjs";
import {
  createPrimaryBotService,
  PERSONAL_PRIMARY_NAME,
  PERSONAL_PRIMARY_DESCRIPTION,
} from "./primary-bot.mjs";

const here = path.dirname(fileURLToPath(import.meta.url));

// ---------------------------------------------------------------------------
// 单元级：纯依赖注入的 primary-bot 模块
// ---------------------------------------------------------------------------

function memoryStore() {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "primary-bot-unit-"));
  return new PlazaStore(path.join(dir, "plaza.json"));
}

function fakeControl({ denyUserCreate = false } = {}) {
  const agents = [
    { id: "pub-zl", displayName: "资料助手", description: "公共", status: "active", labels: {} },
    { id: "pub-doc", displayName: "文档", description: "公共", status: "active", labels: {} },
  ];
  const calls = { create: 0, createTokens: [] };
  let seq = 0;
  return {
    agents,
    calls,
    async listAgents(token) {
      if (token === "admin-token") return agents.filter((a) => a.status !== "archived").map((a) => ({ ...a }));
      // 普通用户：模拟 RBAC 抹掉 labels
      return agents.filter((a) => a.status !== "archived").map((a) => ({ ...a, labels: null }));
    },
    async listChatAgents() {
      return agents.filter((a) => a.status !== "archived").map((a) => ({ id: a.id, name: a.displayName, description: a.description }));
    },
    async createAgent(token, body) {
      calls.createTokens.push(token);
      if (denyUserCreate && token !== "admin-token") {
        const err = new Error("forbidden");
        err.status = 403;
        throw err;
      }
      calls.create += 1;
      await new Promise((r) => setTimeout(r, 30));
      seq += 1;
      const agent = { id: "personal-" + seq, displayName: body.name, description: body.description, status: "active", labels: body.labels || {} };
      agents.push(agent);
      return { ...agent };
    },
    async getAgent() {
      return { catalog: {}, definition: { model: "qwen-plus" } };
    },
    async getAdminToken() {
      return "admin-token";
    },
  };
}

function service(store, ctl, plazaDb = null) {
  return createPrimaryBotService({ store, plazaDb, ...ctl });
}

test("unit: 员工 A/B 首次登录各自创建不同的个人主 Bot，默认名「我的工作助手」", async () => {
  const store = memoryStore();
  const ctl = fakeControl();
  const svc = service(store, ctl);
  const a = await svc.ensurePrimary({ id: "u-a", token: "ta" });
  const b = await svc.ensurePrimary({ id: "u-b", token: "tb" });
  assert.ok(a.primary_bot_id && b.primary_bot_id);
  assert.notEqual(a.primary_bot_id, b.primary_bot_id);
  assert.equal(ctl.calls.create, 2);
  for (const id of [a.primary_bot_id, b.primary_bot_id]) {
    const agent = ctl.agents.find((x) => x.id === id);
    assert.equal(agent.displayName, PERSONAL_PRIMARY_NAME);
    assert.equal(agent.description, PERSONAL_PRIMARY_DESCRIPTION);
    assert.equal(agent.labels["plaza.visibility"], "private");
    assert.equal(agent.labels["plaza.personal_primary"], "true");
  }
  assert.equal(ctl.agents.find((x) => x.id === a.primary_bot_id).labels["plaza.owner_id"], "u-a");
  const visA = (await svc.visibleAgents({ id: "u-a", token: "ta" })).map((x) => x.id);
  assert.ok(visA.includes(a.primary_bot_id));
  assert.ok(!visA.includes(b.primary_bot_id));
  assert.ok(visA.includes("pub-zl"));
});

test("unit: 防 listChatAgents 绕过——chat-agents 返回不含 labels 的他人私有主 Bot 也必须剔除（含 admin）", async () => {
  const store = memoryStore();
  const ctl = fakeControl();
  const svc = service(store, ctl);
  const a = await svc.ensurePrimary({ id: "u-a", token: "ta" });
  for (const viewer of [{ id: "u-b", token: "tb" }, { id: "admin", token: "admin-token" }]) {
    const ids = (await svc.visibleAgents(viewer)).map((x) => x.id);
    assert.ok(!ids.includes(a.primary_bot_id), viewer.id + " 不应看到 A 的私有主 Bot");
  }
  // 仅 store profile 标记私有（labels 缺失）时同样剔除
  // 模拟历史遗留数据：直接落盘的 profile 私有标记（普通 upsertProfile 不再接受系统元字段）。
  store.state.profiles["legacy-private"] = { agent_id: "legacy-private", owner_id: "u-c", visibility: "private" };
  ctl.agents.push({ id: "legacy-private", displayName: "旧私有", status: "active", labels: null });
  const idsB = (await svc.visibleAgents({ id: "u-b", token: "tb" })).map((x) => x.id);
  assert.ok(!idsB.includes("legacy-private"));
});

test("unit: 10 路并发 ensurePrimary 仅创建 1 次且返回同一 agent_id", async () => {
  const store = memoryStore();
  const ctl = fakeControl();
  const svc = service(store, ctl);
  const results = await Promise.all(Array.from({ length: 10 }, () => svc.ensurePrimary({ id: "u-a", token: "ta" })));
  assert.equal(ctl.calls.create, 1);
  assert.equal(new Set(results.map((r) => r.primary_bot_id)).size, 1);
});

test("unit: 普通用户创建被 403 时，用管理员 token 代建且 owner 锁定为本人", async () => {
  const store = memoryStore();
  const ctl = fakeControl({ denyUserCreate: true });
  const svc = service(store, ctl);
  const a = await svc.ensurePrimary({ id: "u-a", token: "ta" });
  assert.deepEqual(ctl.calls.createTokens, ["ta", "admin-token"]);
  assert.equal(ctl.agents.find((x) => x.id === a.primary_bot_id).labels["plaza.owner_id"], "u-a");
});

test("unit: 重启失忆后经控制面 labels 复用，0 重复创建", async () => {
  const ctl = fakeControl();
  const first = await service(memoryStore(), ctl).ensurePrimary({ id: "u-a", token: "ta" });
  const restarted = await service(memoryStore(), ctl).ensurePrimary({ id: "u-a", token: "ta" });
  assert.equal(restarted.primary_bot_id, first.primary_bot_id);
  assert.equal(ctl.calls.create, 1);
});

test("unit: 重启失忆后经 plazaDb KV 复用（labels 丢失场景），0 重复创建", async () => {
  const kv = {};
  const plazaDb = {
    async listKV(ns) {
      return { items: { ...(kv[ns] || {}) } };
    },
    async putKV(ns, key, value) {
      kv[ns] = kv[ns] || {};
      kv[ns][key] = JSON.parse(JSON.stringify(value));
      return { ok: true };
    },
  };
  const ctl = fakeControl();
  const first = await service(memoryStore(), ctl, plazaDb).ensurePrimary({ id: "u-a", token: "ta" });
  assert.equal(kv.user_primary_bot["u-a"].primary_bot_id, first.primary_bot_id);
  assert.equal(kv.private_bot_meta[first.primary_bot_id].owner_id, "u-a");
  for (const agent of ctl.agents) agent.labels = null; // 模拟 labels 不可读
  const restarted = await service(memoryStore(), ctl, plazaDb).ensurePrimary({ id: "u-a", token: "ta" });
  assert.equal(restarted.primary_bot_id, first.primary_bot_id);
  assert.equal(ctl.calls.create, 1);
  const idsB = (await service(memoryStore(), ctl, plazaDb).visibleAgents({ id: "u-b", token: "tb" })).map((x) => x.id);
  assert.ok(!idsB.includes(first.primary_bot_id));
});

test("unit: 老账号 primary 指向公共「资料助手」时补建个人主 Bot，公共 Bot 仍可见", async () => {
  const store = memoryStore();
  store.upsertUser({ id: "u-old", username: "old" });
  store.setPrimary("u-old", "pub-zl");
  const ctl = fakeControl();
  const svc = service(store, ctl);
  const u = await svc.ensurePrimary({ id: "u-old", token: "to" });
  assert.notEqual(u.primary_bot_id, "pub-zl");
  assert.equal(ctl.calls.create, 1);
  const ids = (await svc.visibleAgents({ id: "u-old", token: "to" })).map((x) => x.id);
  assert.ok(ids.includes("pub-zl"));
  assert.ok(ids.includes(u.primary_bot_id));
  // 再次调用直接复用
  const again = await svc.ensurePrimary({ id: "u-old", token: "to" });
  assert.equal(again.primary_bot_id, u.primary_bot_id);
  assert.equal(ctl.calls.create, 1);
});

// ---------------------------------------------------------------------------
// HTTP 级：真实启动 adapter/server.mjs + 模拟控制面
// ---------------------------------------------------------------------------

function listen(server) {
  return new Promise((resolve) => server.listen(0, "127.0.0.1", () => resolve(server.address().port)));
}

const USERS = {
  "token-a": { userId: "u-a", username: "empa", roles: ["user"] },
  "token-b": { userId: "u-b", username: "empb", roles: ["user"] },
  "token-admin": { userId: "u-admin", username: "admin", roles: ["admin"] },
};
const LOGIN = {
  empa: "token-a",
  empb: "token-b",
  admin: "token-admin",
};

function createWorld() {
  return {
    agents: [
      { id: "pub-zl", displayName: "资料助手", description: "公共资料助手", status: "active", version: 1, labels: {} },
      { id: "pub-doc", displayName: "文档", description: "公共文档", status: "active", version: 1, labels: {} },
    ],
    chats: [],
    events: {},
    kv: {},
    creates: [],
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
      const parsed = body ? JSON.parse(body) : {};
      const token = String(req.headers.authorization || "").replace(/^Bearer /, "");
      const p = url.pathname;
      world.upstream = world.upstream || [];
      world.upstream.push(req.method + " " + p);
      if (p === "/api/auth/login" && req.method === "POST") {
        const t = LOGIN[parsed.username];
        if (!t) return send(401, { error: "bad credentials" });
        return send(200, { token: t, ...USERS[t] });
      }
      if (p === "/api/auth/me") {
        return USERS[token] ? send(200, USERS[token]) : send(401, { error: "unauthorized" });
      }
      if (p.startsWith("/api/internal/plaza/")) {
        const kvList = p.match(/^\/api\/internal\/plaza\/kv\/([^/]+)$/);
        if (kvList && req.method === "GET") return send(200, { items: world.kv[decodeURIComponent(kvList[1])] || {} });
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
          items: world.agents
            .filter((a) => a.status !== "archived")
            .map((a) => (isAdmin ? { ...a } : { ...a, labels: null })),
        });
      }
      if (p === "/api/v1/agents" && req.method === "POST") {
        world.seq += 1;
        const agent = {
          id: "created-" + world.seq,
          displayName: parsed.displayName,
          description: parsed.description || "",
          status: "active",
          version: 1,
          labels: parsed.labels || {},
          model: parsed.definition?.model,
          system: parsed.definition?.system,
        };
        world.agents.push(agent);
        world.creates.push({ token, id: agent.id, labels: agent.labels, model: agent.model });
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
          if (parsed.displayName) agent.displayName = parsed.displayName;
          if (parsed.status) agent.status = parsed.status;
          agent.version += 1;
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
        world.events[chat.sessionId] = world.events[chat.sessionId] || [];
        return send(201, { chat });
      }
      if (/\/events$/.test(p)) {
        const sid = decodeURIComponent(p.split("/").slice(-2)[0]);
        return send(200, { events: world.events[sid] || [] });
      }
      return send(200, {});
    });
  });
  const port = await listen(server);
  return { server, port };
}

async function freePort() {
  const probe = http.createServer();
  const port = await listen(probe);
  await new Promise((resolve) => probe.close(resolve));
  return port;
}

async function startAdapter(controlPort, dataDir, { pg = false } = {}) {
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
      BUILDER_INTERNAL_TOKEN: "",
      PLAZA_USE_PG: pg ? "1" : "",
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

async function call(port, method, pathname, body, token) {
  const res = await fetch("http://127.0.0.1:" + port + pathname, {
    method,
    headers: { ...(token ? { Authorization: "Bearer " + token } : {}), "Content-Type": "application/json" },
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

test("http: 双账号 + admin 隔离、并发幂等、越权 403、本人改名、删主 Bot 400", async (t) => {
  const world = createWorld();
  const ctl = await startMockControl(world);
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), "primary-bot-http-"));
  let adapter = await startAdapter(ctl.port, dataDir);
  t.after(async () => {
    await stopAdapter(adapter.child);
    await new Promise((r) => ctl.server.close(r));
    fs.rmSync(dataDir, { recursive: true, force: true });
  });

  const ta = await login(adapter.port, "empa");
  const tb = await login(adapter.port, "empb");
  const tadm = await login(adapter.port, "admin");

  // 员工 A：/me 与 /home 并发
  const [meA, homeA] = await Promise.all([
    call(adapter.port, "GET", "/bot-plaza/me", undefined, ta),
    call(adapter.port, "GET", "/bot-plaza/home", undefined, ta),
  ]);
  assert.equal(meA.status, 200);
  assert.equal(homeA.status, 200);
  const pa = meA.data.primary_bot_id;
  assert.ok(pa);
  assert.equal(homeA.data.primary_bot_id, pa);
  const aAgent = world.agents.find((x) => x.id === pa);
  assert.equal(aAgent.displayName, PERSONAL_PRIMARY_NAME);
  assert.equal(aAgent.labels["plaza.owner_id"], "u-a");
  assert.equal(aAgent.model, "qwen-plus");

  const homeB = await call(adapter.port, "GET", "/bot-plaza/home", undefined, tb);
  const pb = homeB.data.primary_bot_id;
  assert.ok(pb && pb !== pa);
  const homeAdmin = await call(adapter.port, "GET", "/bot-plaza/home", undefined, tadm);
  const padm = homeAdmin.data.primary_bot_id;
  assert.ok(padm && padm !== pa && padm !== pb);
  assert.equal(world.creates.length, 3);

  const ids = (home) => home.data.bots.map((b) => b.agent_id);
  assert.ok(ids(homeA).includes(pa));
  assert.ok(ids(homeA).includes("pub-zl"));
  assert.ok(!ids(homeA).includes(pb) && !ids(homeA).includes(padm));
  assert.ok(!ids(homeB).includes(pa) && !ids(homeB).includes(padm));
  assert.ok(ids(homeB).includes("pub-zl") && ids(homeB).includes("pub-doc"));
  // admin 与普通员工一致：不看他人私有主 Bot
  assert.ok(ids(homeAdmin).includes(padm));
  assert.ok(!ids(homeAdmin).includes(pa) && !ids(homeAdmin).includes(pb));
  assert.ok(ids(homeAdmin).includes("pub-zl"));

  // 10 路并发（新用户角度：重复调用同一用户）
  const before = world.creates.length;
  const conc = await Promise.all(
    Array.from({ length: 10 }, (_, i) => call(adapter.port, "GET", i % 2 ? "/bot-plaza/home" : "/bot-plaza/me", undefined, tb)),
  );
  assert.equal(world.creates.length, before);
  for (const r of conc) assert.equal(r.data.primary_bot_id, pb);

  // 越权：员工 B 访问员工 A 的私有主 Bot
  assert.equal((await call(adapter.port, "GET", "/bot-plaza/bots/" + pa, undefined, tb)).status, 403);
  assert.equal((await call(adapter.port, "PATCH", "/bot-plaza/bots/" + pa, { name: "劫持" }, tb)).status, 403);
  assert.equal((await call(adapter.port, "DELETE", "/bot-plaza/bots/" + pa, undefined, tb)).status, 403);
  assert.equal((await call(adapter.port, "POST", "/bot-plaza/primary", { agent_id: pa }, tb)).status, 403);
  // admin 也不能访问员工 A 的私有主 Bot
  assert.equal((await call(adapter.port, "GET", "/bot-plaza/bots/" + pa, undefined, tadm)).status, 403);
  assert.equal((await call(adapter.port, "POST", "/bot-plaza/primary", { agent_id: pa }, tadm)).status, 403);
  // 普通员工改公共 Bot
  assert.equal((await call(adapter.port, "PATCH", "/bot-plaza/bots/pub-zl", { name: "改公共" }, tb)).status, 403);
  assert.equal(world.agents.find((x) => x.id === "pub-zl").displayName, "资料助手");
  assert.equal(world.agents.find((x) => x.id === pa).displayName, PERSONAL_PRIMARY_NAME);

  // 本人改名
  const renamed = await call(adapter.port, "PATCH", "/bot-plaza/bots/" + pa, { name: "A 的助手" }, ta);
  assert.equal(renamed.status, 200, JSON.stringify(renamed.data));
  assert.equal(renamed.data.name, "A 的助手");
  assert.equal(world.agents.find((x) => x.id === pa).displayName, "A 的助手");
  // 本人删除主 Bot
  assert.equal((await call(adapter.port, "DELETE", "/bot-plaza/bots/" + pa, undefined, ta)).status, 400);
  assert.equal(world.agents.find((x) => x.id === pa).status, "active");

  // 重启复用（非 PG：plaza.json 持久化；同时 labels 可扫描）
  await stopAdapter(adapter.child);
  adapter = await startAdapter(ctl.port, dataDir);
  const meA2 = await call(adapter.port, "GET", "/bot-plaza/me", undefined, ta);
  assert.equal(meA2.data.primary_bot_id, pa);
  assert.equal(world.creates.length, 3);
});

test("http: PG 模式重启失忆后经 plazaDb KV 复用个人主 Bot，0 重复创建", async (t) => {
  const world = createWorld();
  const ctl = await startMockControl(world);
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), "primary-bot-pg-"));
  let adapter = await startAdapter(ctl.port, dataDir, { pg: true });
  t.after(async () => {
    await stopAdapter(adapter.child);
    await new Promise((r) => ctl.server.close(r));
    fs.rmSync(dataDir, { recursive: true, force: true });
  });
  const ta = await login(adapter.port, "empa");
  const me = await call(adapter.port, "GET", "/bot-plaza/me", undefined, ta);
  const pa = me.data.primary_bot_id;
  assert.ok(pa);
  assert.equal(world.kv.user_primary_bot?.["u-a"]?.primary_bot_id, pa);
  assert.equal(world.creates.length, 1);

  await stopAdapter(adapter.child);
  // 模拟控制面 labels 丢失，仅剩 KV
  for (const a of world.agents) a.labels = {};
  fs.rmSync(dataDir, { recursive: true, force: true });
  fs.mkdirSync(dataDir, { recursive: true });
  adapter = await startAdapter(ctl.port, dataDir, { pg: true });
  const tb = await login(adapter.port, "empb");
  const homeB = await call(adapter.port, "GET", "/bot-plaza/home", undefined, tb);
  assert.ok(!homeB.data.bots.some((b) => b.agent_id === pa), "labels 丢失时 KV 仍须隔离 A 的私有主 Bot");
  const ta2 = await login(adapter.port, "empa");
  const me2 = await call(adapter.port, "GET", "/bot-plaza/me", undefined, ta2);
  assert.equal(me2.data.primary_bot_id, pa);
  assert.equal(world.creates.length, 2); // 仅新增员工 B 的 1 个
});

test("http: 老账号 primary 指向公共「资料助手」，补建个人主 Bot 且旧会话零丢失", async (t) => {
  const world = createWorld();
  world.chats.push({ id: "chat-old", sessionId: "sess-old", runtimeSessionId: "rt-old", agentId: "pub-zl", status: "active", title: "旧对话" });
  world.events["sess-old"] = [
    { eventType: "user.message", content: "历史问题" },
    { eventType: "assistant.message", content: "历史回答" },
  ];
  const ctl = await startMockControl(world);
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), "primary-bot-old-"));
  fs.writeFileSync(
    path.join(dataDir, "plaza.json"),
    JSON.stringify({
      users: { "u-a": { id: "u-a", username: "empa", display_name: "empa", roles: ["user"], primary_bot_id: "pub-zl" } },
      sessions: { "u-a:pub-zl": { chatId: "chat-old", sessionId: "sess-old", runtimeSessionId: "rt-old", agentId: "pub-zl", userId: "u-a" } },
    }),
  );
  const adapter = await startAdapter(ctl.port, dataDir);
  t.after(async () => {
    await stopAdapter(adapter.child);
    await new Promise((r) => ctl.server.close(r));
    fs.rmSync(dataDir, { recursive: true, force: true });
  });
  const ta = await login(adapter.port, "empa");
  const home = await call(adapter.port, "GET", "/bot-plaza/home", undefined, ta);
  assert.equal(home.status, 200, JSON.stringify(home.data));
  const primary = home.data.primary_bot_id;
  assert.notEqual(primary, "pub-zl");
  assert.equal(world.agents.find((x) => x.id === primary).displayName, PERSONAL_PRIMARY_NAME);
  const pub = home.data.bots.find((b) => b.agent_id === "pub-zl");
  assert.ok(pub, "公共资料助手仍在列表");
  assert.equal(pub.session_id, "sess-old");
  assert.equal(world.events["sess-old"].length, 2);
  assert.equal(world.chats.filter((c) => c.id === "chat-old").length, 1);
  assert.equal(world.agents.find((x) => x.id === "pub-zl").status, "active");
});

// ---------------------------------------------------------------------------
// QA 打回回归：B1 会话跨用户越权 / B2 广场上架泄露私有主 Bot
// ---------------------------------------------------------------------------

async function rawStatus(port, method, pathname, token) {
  const res = await fetch("http://127.0.0.1:" + port + pathname, {
    method,
    headers: { Authorization: "Bearer " + token },
  });
  await res.text();
  return res.status;
}

test("http B1: 仅凭 session_id 跨用户读写/中断他人私有主 Bot 会话一律 403 且 0 上游调用", async (t) => {
  const world = createWorld();
  const ctl = await startMockControl(world);
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), "primary-bot-b1-"));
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
  const card = homeA.data.bots.find((b) => b.agent_id === pa);
  const sid = card.session_id;
  const chat = world.chats.find((c) => c.sessionId === sid);
  assert.ok(sid && chat, "A 私有主 Bot 会话已建立");
  const rt = chat.runtimeSessionId;
  const chatBody = (sessionId) => ({ session_id: sessionId, input: { name: "user", role: "user", content: [{ type: "text", text: "越权写入" }] } });

  for (const [who, token] of [["员工 B", tb], ["admin", tadm]]) {
    for (const target of [sid, rt]) {
      const before = world.upstream.length;
      const r1 = await call(adapter.port, "POST", "/chat/", chatBody(target), token);
      assert.equal(r1.status, 403, who + " POST /chat/ " + target + " => " + JSON.stringify(r1.data));
      const r2 = await call(adapter.port, "GET", "/sessions/" + target + "/messages", undefined, token);
      assert.equal(r2.status, 403, who + " GET messages " + target);
      const r3 = await call(adapter.port, "POST", "/sessions/" + target + "/interrupt", {}, token);
      assert.equal(r3.status, 403, who + " POST interrupt " + target);
      const r4 = await rawStatus(adapter.port, "GET", "/sessions/" + target + "/stream", token);
      assert.equal(r4, 403, who + " GET stream " + target);
      const r5 = await call(adapter.port, "GET", "/api/sessions/" + target + "/mcp-apps/resolve?toolName=x", undefined, token);
      assert.equal(r5.status, 403, who + " mcp-apps resolve " + target);
      // 带上自己可见的 agent_id 也不能绕过
      const r6 = await call(adapter.port, "POST", "/chat/", { ...chatBody(target), agent_id: "pub-zl" }, token);
      assert.equal(r6.status, 403, who + " POST /chat/ with own agent_id " + target);
      const upstreamAfter = world.upstream.slice(before).filter((c) => /sessions|turns|chats|interrupt|abort/.test(c));
      assert.deepEqual(upstreamAfter, [], who + " 越权请求不得触发上游会话调用: " + JSON.stringify(upstreamAfter));
    }
  }

  // 伪造/未知 session_id：无法证明归属当前用户，拒绝且 0 上游会话调用
  const beforeUnknown = world.upstream.length;
  assert.equal((await call(adapter.port, "GET", "/sessions/forged-xyz/messages", undefined, tb)).status, 403);
  assert.equal((await call(adapter.port, "POST", "/sessions/forged-xyz/interrupt", {}, tb)).status, 403);
  assert.equal((await call(adapter.port, "POST", "/chat/", chatBody("forged-xyz"), tb)).status, 403);
  assert.deepEqual(world.upstream.slice(beforeUnknown).filter((c) => /sessions|turns|abort/.test(c)), []);

  // 员工 A 本人正常访问
  for (const target of [sid, rt]) {
    const m = await call(adapter.port, "GET", "/sessions/" + target + "/messages?agent_id=" + pa, undefined, ta);
    assert.equal(m.status, 200, "A 本人 messages " + target + " " + JSON.stringify(m.data));
    const c = await call(adapter.port, "POST", "/chat/", { ...chatBody(target), agent_id: pa }, ta);
    assert.equal(c.status, 200, "A 本人 chat " + target + " " + JSON.stringify(c.data));
    const i = await call(adapter.port, "POST", "/sessions/" + target + "/interrupt?agent_id=" + pa, {}, ta);
    assert.equal(i.status, 200, "A 本人 interrupt " + target);
  }
  const noSid = await call(adapter.port, "POST", "/chat/", { agent_id: pa, input: { content: [{ type: "text", text: "你好" }] } }, ta);
  assert.equal(noSid.status, 200, "A 不带 session_id 正常对话");
  assert.ok(world.upstream.some((c) => /\/turns$/.test(c)), "本人对话应到达上游 turns");
});

test("http B2: 私有主 Bot 禁止上架/审批发布/订阅，列表不泄露", async (t) => {
  const world = createWorld();
  const ctl = await startMockControl(world);
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), "primary-bot-b2-"));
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
  const pa = homeA.data.primary_bot_id;
  const paName = world.agents.find((a) => a.id === pa).displayName;

  for (const [who, token] of [["admin", tadm], ["本人 A", ta], ["员工 B", tb]]) {
    const r = await call(adapter.port, "POST", "/bot-plaza/listings", { agent_id: pa, name: "泄露" }, token);
    assert.equal(r.status, 403, who + " 上架 A 私有主 Bot => " + r.status + " " + JSON.stringify(r.data));
  }
  // 公共 Bot 仍可由 admin 正常上架并审批
  const pub = await call(adapter.port, "POST", "/bot-plaza/listings", { agent_id: "pub-doc", name: "文档" }, tadm);
  assert.equal(pub.status, 200, JSON.stringify(pub.data));
  assert.equal((await call(adapter.port, "POST", "/bot-plaza/listings/" + pub.data.id + "/review", { decision: "approve" }, tadm)).status, 200);
  await stopAdapter(adapter.child);

  // 历史脏数据：直接写入指向 A 私有主 Bot 的 published / pending listing
  const state = JSON.parse(fs.readFileSync(path.join(dataDir, "plaza.json"), "utf8"));
  state.listings = state.listings || [];
  state.listings.push(
    { id: "dirty-pub", agent_id: pa, owner_id: "u-admin", publisher_id: "u-admin", name: paName, summary: "脏数据", category: "通用", status: "published", subscribe_count: 0 },
    { id: "dirty-pending", agent_id: pa, owner_id: "u-admin", publisher_id: "u-admin", name: paName, summary: "脏数据", category: "通用", status: "pending", subscribe_count: 0 },
  );
  fs.writeFileSync(path.join(dataDir, "plaza.json"), JSON.stringify(state));
  const adapter2 = await startAdapter(ctl.port, dataDir);
  try {
    for (const [who, token] of [["员工 B", tb], ["admin", tadm], ["本人 A", ta]]) {
      const list = await call(adapter2.port, "GET", "/bot-plaza/listings", undefined, token);
      assert.equal(list.status, 200);
      const text = JSON.stringify(list.data);
      assert.ok(!list.data.items.some((i) => i.agent_id === pa), who + " listings 不含私有主 Bot");
      assert.ok(!text.includes(pa) && !text.includes("dirty-pub"), who + " listings 不泄露私有主 Bot ID");
      assert.ok(list.data.items.some((i) => i.agent_id === "pub-doc"), who + " 公共 listing 仍可见");
    }
    const reviews = await call(adapter2.port, "GET", "/bot-plaza/reviews", undefined, tadm);
    assert.equal(reviews.status, 200);
    assert.ok(!JSON.stringify(reviews.data).includes("dirty-pending"), "审核列表不泄露私有 Bot listing");
    const sub = await call(adapter2.port, "POST", "/bot-plaza/listings/dirty-pub/subscribe", {}, tb);
    assert.equal(sub.status, 403, "员工 B 订阅私有主 Bot listing => " + sub.status);
    const approve = await call(adapter2.port, "POST", "/bot-plaza/listings/dirty-pending/review", { decision: "approve" }, tadm);
    assert.equal(approve.status, 403, "审批发布私有主 Bot listing => " + approve.status);
    const homeB = await call(adapter2.port, "GET", "/bot-plaza/home", undefined, tb);
    assert.ok(!homeB.data.bots.some((b) => b.agent_id === pa), "B 首页不含 A 私有主 Bot");
  } finally {
    await stopAdapter(adapter2.child);
  }
});

// ---------------------------------------------------------------------------
// P2：PG 模式重启后会话归属映射冷启动兜底 + 广场次级路由私有 Bot 收口
// ---------------------------------------------------------------------------

function clearPersistedSessions(dataDir) {
  const file = path.join(dataDir, "plaza.json");
  const state = fs.existsSync(file) ? JSON.parse(fs.readFileSync(file, "utf8")) : {};
  state.sessions = {};
  fs.writeFileSync(file, JSON.stringify(state));
}

test("http P2 cold-start: 重启后映射为空时本人按 listChats 重建并通过，他人/伪造/不可见 Bot 仍拒绝", async (t) => {
  const world = createWorld();
  const ctl = await startMockControl(world);
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), "primary-bot-cold-"));
  let adapter = await startAdapter(ctl.port, dataDir);
  t.after(async () => {
    await stopAdapter(adapter.child);
    await new Promise((r) => ctl.server.close(r));
    fs.rmSync(dataDir, { recursive: true, force: true });
  });
  const ta = await login(adapter.port, "empa");
  const tb = await login(adapter.port, "empb");
  const tadm = await login(adapter.port, "admin");
  const homeA = await call(adapter.port, "GET", "/bot-plaza/home", undefined, ta);
  const homeB = await call(adapter.port, "GET", "/bot-plaza/home", undefined, tb);
  await call(adapter.port, "GET", "/bot-plaza/home", undefined, tadm);
  const pa = homeA.data.primary_bot_id;
  const pb = homeB.data.primary_bot_id;
  const sid = homeA.data.bots.find((b) => b.agent_id === pa).session_id;
  const rt = world.chats.find((c) => c.sessionId === sid).runtimeSessionId;
  assert.ok(sid && rt);
  // A 的 chats 中混入一条指向 B 私有主 Bot 的会话（本人回查命中但 Bot 不可见）
  world.chats.push({
    id: "chat-invisible",
    sessionId: "sess-invisible-a",
    runtimeSessionId: "rt-invisible-a",
    agentId: pb,
    status: "active",
    title: "异常",
    creator: "token-a",
  });

  const restartCold = async () => {
    await stopAdapter(adapter.child);
    clearPersistedSessions(dataDir);
    adapter = await startAdapter(ctl.port, dataDir);
  };
  const chatBody = (sessionId, text = "冷启动后继续") => ({
    session_id: sessionId,
    input: { name: "user", role: "user", content: [{ type: "text", text }] },
  });
  const dataPlane = (from) => world.upstream.slice(from).filter((c) => /sessions|turns|interrupt|abort|compress/.test(c));

  // 本人：每个入口都在冷启动状态下单独验证
  const ownCases = [
    ["GET messages", "GET", "/sessions/" + sid + "/messages", undefined],
    ["POST interrupt", "POST", "/sessions/" + rt + "/interrupt", {}],
    ["POST /chat/", "POST", "/chat/", chatBody(sid)],
    ["POST compress", "POST", "/sessions/" + sid + "/compress", {}],
    ["POST /chat/ /compress", "POST", "/chat/", chatBody(rt, "/compress")],
  ];
  for (const [label, method, pathname, body] of ownCases) {
    await restartCold();
    const before = world.upstream.length;
    const r = await call(adapter.port, method, pathname, body, ta);
    assert.equal(r.status, 200, "本人冷启动 " + label + " => " + r.status + " " + JSON.stringify(r.data));
    assert.ok(world.upstream.slice(before).includes("GET /api/v1/chats"), label + " 应通过本人 listChats 重建映射");
  }

  // 他人（员工 B / admin）拿 A 的 session_id / runtimeSessionId：仍拒绝，数据面 0 调用
  for (const [who, token] of [["员工 B", tb], ["admin", tadm]]) {
    for (const target of [sid, rt]) {
      await restartCold();
      const before = world.upstream.length;
      const results = [
        ["POST /chat/", await call(adapter.port, "POST", "/chat/", chatBody(target, "越权"), token)],
        ["GET messages", await call(adapter.port, "GET", "/sessions/" + target + "/messages", undefined, token)],
        ["POST interrupt", await call(adapter.port, "POST", "/sessions/" + target + "/interrupt", {}, token)],
      ];
      for (const [label, r] of results) assert.equal(r.status, 403, who + " 冷启动 " + label + " " + target + " => " + r.status);
      const c1 = await call(adapter.port, "POST", "/sessions/" + target + "/compress", {}, token);
      assert.equal(c1.status, 403, who + " 冷启动 compress => " + c1.status);
      const c2 = await call(adapter.port, "POST", "/chat/", chatBody(target, "/compress"), token);
      assert.equal(c2.status, 403, who + " 冷启动 /chat/ /compress => " + c2.status);
      assert.deepEqual(dataPlane(before), [], who + " 冷启动越权不得触发数据面: " + JSON.stringify(dataPlane(before)));
    }
  }

  // 伪造 ID
  await restartCold();
  let before = world.upstream.length;
  assert.equal((await call(adapter.port, "GET", "/sessions/forged-cold/messages", undefined, ta)).status, 403);
  assert.equal((await call(adapter.port, "POST", "/chat/", chatBody("forged-cold"), ta)).status, 403);
  assert.equal((await call(adapter.port, "POST", "/sessions/forged-cold/compress", {}, ta)).status, 403);
  assert.equal((await call(adapter.port, "POST", "/chat/", chatBody("forged-cold", "/compress"), ta)).status, 403);
  for (const token of [tb, tadm]) {
    assert.equal((await call(adapter.port, "POST", "/sessions/forged-cold/compress", {}, token)).status, 403);
    assert.equal((await call(adapter.port, "POST", "/chat/", chatBody("forged-cold", "/compress"), token)).status, 403);
  }
  assert.deepEqual(dataPlane(before), []);

  // 本人 listChats 命中，但会话所属 Bot 对本人不可见 => 拒绝
  await restartCold();
  before = world.upstream.length;
  assert.equal((await call(adapter.port, "GET", "/sessions/sess-invisible-a/messages", undefined, ta)).status, 403);
  assert.equal((await call(adapter.port, "POST", "/chat/", chatBody("rt-invisible-a"), ta)).status, 403);
  assert.equal((await call(adapter.port, "POST", "/sessions/sess-invisible-a/interrupt", {}, ta)).status, 403);
  assert.equal((await call(adapter.port, "POST", "/sessions/sess-invisible-a/compress", {}, ta)).status, 403);
  assert.equal((await call(adapter.port, "POST", "/chat/", chatBody("rt-invisible-a", "/compress"), ta)).status, 403);
  assert.deepEqual(dataPlane(before), [], "不可见 Bot 会话不得触发数据面");

  // 他人会话已在映射中：直接 403，且不调用 listChats
  await restartCold();
  assert.equal((await call(adapter.port, "GET", "/sessions/" + sid + "/messages", undefined, ta)).status, 200);
  before = world.upstream.length;
  assert.equal((await call(adapter.port, "GET", "/sessions/" + sid + "/messages", undefined, tb)).status, 403);
  assert.ok(!world.upstream.slice(before).includes("GET /api/v1/chats"), "已映射的他人会话不应触发 listChats");
});

test("http P2 plaza: 历史脏数据私有 Bot listing 的 review(reject)/unsubscribe/rating 一律 403 且不泄露", async (t) => {
  const world = createWorld();
  const ctl = await startMockControl(world);
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), "primary-bot-p2-plaza-"));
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
  const pa = homeA.data.primary_bot_id;
  const paName = world.agents.find((a) => a.id === pa).displayName;
  await stopAdapter(adapter.child);

  const state = JSON.parse(fs.readFileSync(path.join(dataDir, "plaza.json"), "utf8"));
  state.listings = state.listings || [];
  state.listings.push(
    { id: "dirty-pub", agent_id: pa, owner_id: "u-admin", publisher_id: "u-admin", name: paName, summary: "脏数据", category: "通用", status: "published", subscribe_count: 1 },
    { id: "dirty-pending", agent_id: pa, owner_id: "u-admin", publisher_id: "u-admin", name: paName, summary: "脏数据", category: "通用", status: "pending", subscribe_count: 0 },
    { id: "public-doc", agent_id: "pub-doc", owner_id: "u-admin", publisher_id: "u-admin", name: "文档", summary: "公共", category: "通用", status: "published", subscribe_count: 0 },
  );
  state.subscriptions = [...(state.subscriptions || []), { user_id: "u-b", listing_id: "dirty-pub", created_at: "x" }];
  fs.writeFileSync(path.join(dataDir, "plaza.json"), JSON.stringify(state));
  const adapter2 = await startAdapter(ctl.port, dataDir);
  try {
    const leak = (data) => {
      const text = JSON.stringify(data);
      return text.includes(pa) || text.includes(paName) || Object.prototype.hasOwnProperty.call(data || {}, "listing");
    };
    for (const [who, token] of [["admin", tadm], ["本人 A", ta]]) {
      const reject = await call(adapter2.port, "POST", "/bot-plaza/listings/dirty-pending/review", { decision: "reject", reason: "x" }, token);
      assert.equal(reject.status, 403, who + " review reject => " + reject.status + " " + JSON.stringify(reject.data));
      assert.ok(!leak(reject.data), who + " reject 响应泄露: " + JSON.stringify(reject.data));
      const other = await call(adapter2.port, "POST", "/bot-plaza/listings/dirty-pending/review", { decision: "whatever" }, token);
      assert.equal(other.status, 403, who + " review 其他 decision => " + other.status);
    }
    const after = JSON.parse(fs.readFileSync(path.join(dataDir, "plaza.json"), "utf8"));
    assert.equal(after.listings.find((l) => l.id === "dirty-pending").status, "pending", "驳回被拒后状态不变");

    for (const [who, token] of [["员工 B", tb], ["admin", tadm], ["本人 A", ta]]) {
      const unsub = await call(adapter2.port, "POST", "/bot-plaza/listings/dirty-pub/unsubscribe", {}, token);
      assert.equal(unsub.status, 403, who + " unsubscribe => " + unsub.status);
      assert.ok(!leak(unsub.data), who + " unsubscribe 响应泄露");
      const rate = await call(adapter2.port, "POST", "/bot-plaza/listings/dirty-pub/rating", { score: 5, comment: "x" }, token);
      assert.equal(rate.status, 403, who + " rating => " + rate.status);
      assert.ok(!leak(rate.data), who + " rating 响应泄露: " + JSON.stringify(rate.data));
    }
    assert.equal((await call(adapter2.port, "POST", "/bot-plaza/listings/no-such/rating", { score: 5 }, tb)).status, 404);
    // 公共 listing 不受影响
    assert.equal((await call(adapter2.port, "POST", "/bot-plaza/listings/public-doc/rating", { score: 4 }, tb)).status, 200);
    assert.equal((await call(adapter2.port, "POST", "/bot-plaza/listings/public-doc/unsubscribe", {}, tb)).status, 200);
  } finally {
    await stopAdapter(adapter2.child);
  }
});
