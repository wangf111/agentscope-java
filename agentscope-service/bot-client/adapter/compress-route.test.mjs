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
      if (url.pathname === "/api/auth/me") return send(200, { userId: "u-test", username: "tester", roles: ["user"] });
      if (url.pathname === "/api/v1/agents" || url.pathname === "/api/v1/chat-agents") {
        return send(200, { items: [{ id: "bot-1", name: "测试Bot", displayName: "测试Bot" }] });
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
        return send(200, { items: [{ id: "chat-1", sessionId: "sess_rt_1", agentId: "bot-1", status: "active", title: "对话" }] });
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

async function call(port, method, pathname, body) {
  const res = await fetch("http://127.0.0.1:" + port + pathname, {
    method,
    headers: { Authorization: "Bearer test-token", "Content-Type": "application/json" },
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
    const res = await call(adapter.port, "POST", "/sessions/sess_rt_1/compress?agent_id=bot-1", {});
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
        session_id: "sess_rt_1",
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
      session_id: "sess_rt_1",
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
