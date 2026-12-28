import test from "node:test";
import assert from "node:assert/strict";
import http from "node:http";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { spawn } from "node:child_process";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));

function listen(server) {
  return new Promise((resolve) => server.listen(0, "127.0.0.1", () => resolve(server.address().port)));
}

async function startMockJava(calls) {
  const server = http.createServer((req, res) => {
    let body = "";
    req.on("data", (c) => (body += c));
    req.on("end", () => {
      const url = new URL(req.url, "http://127.0.0.1");
      calls.push({
        method: req.method,
        path: url.pathname,
        internalToken: req.headers["x-builder-internal-token"] || "",
        body,
      });
      const send = (code, data) => {
        res.writeHead(code, { "Content-Type": "application/json" });
        res.end(JSON.stringify(data));
      };
      const auth = String(req.headers.authorization || "");
      const isB = auth.includes("token-b");
      if (url.pathname === "/api/auth/me") {
        return isB
          ? send(200, { userId: "u-b", username: "userb", roles: ["user"] })
          : send(200, { userId: "u-a", username: "usera", roles: ["user"] });
      }
      if (url.pathname === "/api/v1/agents" || url.pathname === "/api/v1/chat-agents") {
        // 用户 B 看不到 bot-1，只能看到 bot-2；用户 A 可见 bot-1 与 bot-2。
        const items = isB
          ? [{ id: "bot-2", name: "B的Bot", displayName: "B的Bot" }]
          : [
              { id: "bot-1", name: "测试Bot", displayName: "测试Bot" },
              { id: "bot-2", name: "B的Bot", displayName: "B的Bot" },
            ];
        return send(200, { items });
      }
      const compress = url.pathname.match(/^\/agentscope\/sessions\/([^/]+)\/compress$/);
      if (compress && req.method === "POST") {
        if (!req.headers["x-builder-internal-token"]) return send(401, { error: "unauthorized" });
        return send(200, {
          sessionId: decodeURIComponent(compress[1]),
          command: "compress",
          status: "compacted",
          beforeMessages: 24,
          afterMessages: 6,
          beforeChars: 12480,
          afterChars: 3120,
          detail: "compacted",
        });
      }
      if (/\/turns$/.test(url.pathname)) return send(200, { ok: true });
      if (/\/events$/.test(url.pathname)) return send(200, { events: [] });
      if (url.pathname === "/api/v1/chats") {
        return send(200, { items: [{ id: "chat-1", sessionId: "sess_rt_1", runtimeSessionId: "sess_rt_1", agentId: "bot-1", status: "active", title: "对话" }] });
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

async function startAdapter(javaPort, dataDir) {
  const adapterPort = await freePort();
  const child = spawn(process.execPath, [path.join(here, "server.mjs")], {
    cwd: path.resolve(here, ".."),
    env: {
      ...process.env,
      BOT_ADAPTER_PORT: String(adapterPort),
      BOT_DATA_DIR: dataDir,
      JAVA_BASE: "http://127.0.0.1:" + javaPort,
      JAVA_CONTROL_BASE: "http://127.0.0.1:" + javaPort,
      JAVA_DATA_BASE: "http://127.0.0.1:" + javaPort,
      DATAPLANE_BASE: "",
      BUILDER_INTERNAL_TOKEN: "",
      PLAZA_USE_PG: "",
    },
    stdio: ["ignore", "pipe", "pipe"],
  });
  const port = await new Promise((resolve, reject) => {
    let out = "";
    const timer = setTimeout(() => reject(new Error("adapter start timeout: " + out)), 15000);
    child.stdout.on("data", (chunk) => {
      out += chunk.toString();
      const m = out.match(/listening on http:\/\/127\.0\.0\.1:(\d+)/);
      if (m) {
        clearTimeout(timer);
        resolve(Number(m[1]));
      }
    });
    child.stderr.on("data", (chunk) => (out += chunk.toString()));
    child.on("exit", (code) => {
      clearTimeout(timer);
      reject(new Error("adapter exited " + code + ": " + out));
    });
  });
  return { child, port };
}

async function call(port, method, pathname, body, token = "token-a") {
  const res = await fetch("http://127.0.0.1:" + port + pathname, {
    method,
    headers: { Authorization: "Bearer " + token, "Content-Type": "application/json" },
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

test("compress routes intercept /compress and never forward it to the LLM", async (t) => {
  const calls = [];
  const java = await startMockJava(calls);
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), "compress-route-"));
  // 服务端权威会话映射：用户 A 拥有 bot-1 的会话（本地 sessionId 与 runtimeSessionId 不同）。
  fs.writeFileSync(
    path.join(dataDir, "plaza.json"),
    JSON.stringify({
      sessions: {
        "u-a:bot-1": {
          chatId: "chat-1",
          sessionId: "local_sess_a1",
          runtimeSessionId: "sess_rt_1",
          agentId: "bot-1",
          userId: "u-a",
        },
      },
    }),
  );
  const adapter = await startAdapter(java.port, dataDir);
  t.after(() => {
    adapter.child.kill("SIGTERM");
    java.server.close();
    fs.rmSync(dataDir, { recursive: true, force: true });
  });

  const compressCalls = () => calls.filter((c) => /\/agentscope\/sessions\/[^/]+\/compress$/.test(c.path));
  const turnCalls = () => calls.filter((c) => /\/turns$/.test(c.path));

  await t.test("POST /sessions/:id/compress forwards to dataplane with internal token", async () => {
    const before = compressCalls().length;
    const res = await call(adapter.port, "POST", "/sessions/local_sess_a1/compress?agent_id=bot-1", {});
    assert.equal(res.status, 200, JSON.stringify(res.data));
    assert.equal(res.data.ok, true);
    assert.equal(res.data.command, "compress");
    assert.equal(res.data.compress.status, "compacted");
    assert.equal(res.data.compress.beforeMessages, 24);
    assert.equal(res.data.compress.afterMessages, 6);
    assert.equal(res.data.compress.beforeChars, 12480);
    assert.equal(res.data.compress.afterChars, 3120);
    const made = compressCalls().slice(before);
    assert.equal(made.length, 1);
    assert.equal(made[0].path, "/agentscope/sessions/sess_rt_1/compress");
    assert.ok(made[0].internalToken.length > 0, "internal token header must be sent");
    assert.equal(turnCalls().length, 0);
  });

  for (const text of ["/compress", "  /COMPRESS  "]) {
    await t.test("POST /chat/ with " + JSON.stringify(text) + " is intercepted", async () => {
      const beforeCompress = compressCalls().length;
      const beforeTurns = turnCalls().length;
      const res = await call(adapter.port, "POST", "/chat/", {
        agent_id: "bot-1",
        session_id: "local_sess_a1",
        input: { name: "user", role: "user", content: [{ type: "text", text }] },
      });
      assert.equal(res.status, 200, JSON.stringify(res.data));
      assert.equal(res.data.command, "compress");
      assert.equal(res.data.compress.status, "compacted");
      assert.equal(compressCalls().length, beforeCompress + 1);
      assert.equal(turnCalls().length, beforeTurns, "LLM chat turn must not be called");
    });
  }

  await t.test("POST /chat/ with normal text still goes to LLM chat", async () => {
    const beforeCompress = compressCalls().length;
    const beforeTurns = turnCalls().length;
    const res = await call(adapter.port, "POST", "/chat/", {
      agent_id: "bot-1",
      session_id: "local_sess_a1",
      input: { name: "user", role: "user", content: [{ type: "text", text: "hello /compress" }] },
    });
    assert.equal(res.status, 200, JSON.stringify(res.data));
    assert.notEqual(res.data.command, "compress");
    assert.equal(compressCalls().length, beforeCompress);
    assert.equal(turnCalls().length, beforeTurns + 1);
  });

  await t.test("compress requires login", async () => {
    const res = await fetch("http://127.0.0.1:" + adapter.port + "/sessions/sess_rt_1/compress", { method: "POST" });
    assert.equal(res.status, 401);
  });
});

test("compress authorization: IDOR, unmapped sessions and agent mismatch are rejected before dataplane", async (t) => {
  const calls = [];
  const java = await startMockJava(calls);
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), "compress-auth-"));
  fs.writeFileSync(
    path.join(dataDir, "plaza.json"),
    JSON.stringify({
      sessions: {
        "u-a:bot-1": {
          chatId: "chat-1",
          sessionId: "local_sess_a1",
          runtimeSessionId: "sess_rt_1",
          agentId: "bot-1",
          userId: "u-a",
        },
      },
    }),
  );
  const adapter = await startAdapter(java.port, dataDir);
  t.after(() => {
    adapter.child.kill("SIGTERM");
    java.server.close();
    fs.rmSync(dataDir, { recursive: true, force: true });
  });
  const compressCalls = () => calls.filter((c) => /\/agentscope\/sessions\/[^/]+\/compress$/.test(c.path));
  const turnCalls = () => calls.filter((c) => /\/turns$/.test(c.path));
  const compressText = (sessionId, agentId) => ({
    ...(agentId ? { agent_id: agentId } : {}),
    session_id: sessionId,
    input: { name: "user", role: "user", content: [{ type: "text", text: "/compress" }] },
  });

  for (const sid of ["local_sess_a1", "sess_rt_1"]) {
    await t.test("cross-user POST /sessions/" + sid + "/compress without agent_id -> 403, dataplane not called", async () => {
      const before = compressCalls().length;
      const res = await call(adapter.port, "POST", "/sessions/" + sid + "/compress", {}, "token-b");
      assert.equal(res.status, 403, JSON.stringify(res.data));
      assert.equal(compressCalls().length, before);
    });
  }

  for (const sid of ["local_sess_a1", "sess_rt_1"]) {
    await t.test("cross-user POST /chat/ /compress without agent_id (" + sid + ") -> 403, no dataplane, no LLM", async () => {
      const before = compressCalls().length;
      const beforeTurns = turnCalls().length;
      const res = await call(adapter.port, "POST", "/chat/", compressText(sid), "token-b");
      assert.equal(res.status, 403, JSON.stringify(res.data));
      assert.equal(compressCalls().length, before);
      assert.equal(turnCalls().length, beforeTurns);
    });
  }

  await t.test("cross-user POST /chat/ /compress with own visible agent_id bot-2 -> 403", async () => {
    const before = compressCalls().length;
    const res = await call(adapter.port, "POST", "/chat/", compressText("sess_rt_1", "bot-2"), "token-b");
    assert.equal(res.status, 403, JSON.stringify(res.data));
    assert.equal(compressCalls().length, before);
  });

  await t.test("unknown session via POST /sessions/:id/compress -> 403", async () => {
    const before = compressCalls().length;
    const res = await call(adapter.port, "POST", "/sessions/sess_nonexistent_404/compress", {});
    assert.equal(res.status, 403, JSON.stringify(res.data));
    const res2 = await call(adapter.port, "POST", "/sessions/sess_nonexistent_404/compress?agent_id=bot-1", {});
    assert.equal(res2.status, 403, JSON.stringify(res2.data));
    assert.equal(compressCalls().length, before);
  });

  await t.test("unknown session via POST /chat/ /compress -> 403, no LLM", async () => {
    const before = compressCalls().length;
    const beforeTurns = turnCalls().length;
    const res = await call(adapter.port, "POST", "/chat/", compressText("sess_nonexistent_404"));
    assert.equal(res.status, 403, JSON.stringify(res.data));
    const res2 = await call(adapter.port, "POST", "/chat/", compressText("sess_fake_999", "bot-1"));
    assert.equal(res2.status, 403, JSON.stringify(res2.data));
    assert.equal(compressCalls().length, before);
    assert.equal(turnCalls().length, beforeTurns);
  });

  await t.test("owner passing mismatched agent_id -> 403, dataplane not called", async () => {
    const before = compressCalls().length;
    const r1 = await call(adapter.port, "POST", "/sessions/local_sess_a1/compress?agent_id=bot-2", {});
    assert.equal(r1.status, 403, JSON.stringify(r1.data));
    const r2 = await call(adapter.port, "POST", "/sessions/sess_rt_1/compress", { agent_id: "bot-2" });
    assert.equal(r2.status, 403, JSON.stringify(r2.data));
    const r3 = await call(adapter.port, "POST", "/chat/", compressText("local_sess_a1", "bot-2"));
    assert.equal(r3.status, 403, JSON.stringify(r3.data));
    assert.equal(compressCalls().length, before);
  });

  const okCases = [
    ["route with matching agent_id", "POST", "/sessions/local_sess_a1/compress?agent_id=bot-1", {}],
    ["route without agent_id (local sessionId)", "POST", "/sessions/local_sess_a1/compress", {}],
    ["route without agent_id (runtime_session_id)", "POST", "/sessions/sess_rt_1/compress", {}],
    ["chat /compress without agent_id", "POST", "/chat/", compressText("local_sess_a1")],
    ["chat /compress via runtime_session_id with agent_id", "POST", "/chat/", compressText("sess_rt_1", "bot-1")],
  ];
  for (const [name, method, pathname, body] of okCases) {
    await t.test("owner succeeds: " + name, async () => {
      const before = compressCalls().length;
      const res = await call(adapter.port, method, pathname, body, "token-a");
      assert.equal(res.status, 200, JSON.stringify(res.data));
      assert.equal(res.data.command, "compress");
      assert.equal(res.data.compress.status, "compacted");
      const made = compressCalls().slice(before);
      assert.equal(made.length, 1);
      assert.equal(made[0].path, "/agentscope/sessions/sess_rt_1/compress");
      assert.ok(made[0].internalToken.length > 0, "internal token header must be sent");
    });
  }
});

test("P2 cold-start: empty session mapping is rebuilt from the caller's own chats for /compress", async (t) => {
  const calls = [];
  const java = await startMockJava(calls);
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), "compress-cold-"));
  // 模拟 PG 模式重启后 store.state.sessions 为空
  fs.writeFileSync(path.join(dataDir, "plaza.json"), JSON.stringify({ sessions: {} }));
  const adapter = await startAdapter(java.port, dataDir);
  t.after(() => {
    adapter.child.kill("SIGTERM");
    java.server.close();
    fs.rmSync(dataDir, { recursive: true, force: true });
  });
  const compressCalls = () => calls.filter((c) => /\/agentscope\/sessions\/[^/]+\/compress$/.test(c.path));

  // 用户 B 看不到 bot-1：即使控制面返回了该 chat，也必须拒绝且数据面 0 调用
  const denied = await call(adapter.port, "POST", "/sessions/sess_rt_1/compress", {}, "token-b");
  assert.equal(denied.status, 403, "B cold compress => " + denied.status);
  const deniedChat = await call(adapter.port, "POST", "/chat/", {
    session_id: "sess_rt_1",
    input: { name: "user", role: "user", content: [{ type: "text", text: "/compress" }] },
  }, "token-b");
  assert.equal(deniedChat.status, 403, "B cold /chat/ compress => " + deniedChat.status);
  assert.equal(compressCalls().length, 0, "越权冷启动不得调用数据面");
  const unknown = await call(adapter.port, "POST", "/sessions/sess_unknown/compress", {});
  assert.equal(unknown.status, 403);
  const unknownChat = await call(adapter.port, "POST", "/chat/", {
    session_id: "sess_unknown",
    input: { name: "user", role: "user", content: [{ type: "text", text: "/compress" }] },
  });
  assert.equal(unknownChat.status, 403);
  assert.equal(compressCalls().length, 0, "未知会话不得调用数据面");

  // 本人 A：冷启动自动重建映射并压缩
  const ok = await call(adapter.port, "POST", "/sessions/sess_rt_1/compress", {});
  assert.equal(ok.status, 200, JSON.stringify(ok.data));
  assert.equal(compressCalls().length, 1);
  assert.equal(compressCalls()[0].path, "/agentscope/sessions/sess_rt_1/compress");
  const persisted = JSON.parse(fs.readFileSync(path.join(dataDir, "plaza.json"), "utf8"));
  assert.equal(persisted.sessions["u-a:bot-1"].runtimeSessionId, "sess_rt_1");
});
