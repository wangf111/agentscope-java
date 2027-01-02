import test from "node:test";
import assert from "node:assert/strict";
import { Readable } from "node:stream";

// Adapter integration regression for bot-portal-routes.mjs.
// Exercises the REAL java.mjs client (listBotConnectors returns { items, canManage })
// against a mocked fetch, so a shape mismatch between java.mjs and the portal routes is caught.

process.env.JAVA_BASE = process.env.JAVA_BASE || "http://gateway.test";
const FAKE_CONNECTOR_SECRET = "sk-fake-connector-secret-for-test";
const FAKE_MCP_SECRET = "Bearer fake-mcp-token-for-test";

const calls = [];
globalThis.fetch = async (input, init = {}) => {
  const u = new URL(String(input));
  const method = init.method || "GET";
  calls.push({ method, path: u.pathname });
  const reply = (status, body) =>
    new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

  if (method === "GET" && u.pathname === "/api/v1/agents/bot-alice-secret") {
    return reply(200, { agent: { id: "bot-alice-secret", displayName: "Alice密钥测试Bot", description: "描述" } });
  }
  if (method === "GET" && u.pathname === "/api/v1/agents/bot-alice-secret/definition") {
    return reply(200, {
      definition: {
        name: "Alice密钥测试Bot",
        system: "你是 Alice 的测试助手。",
        skills: ["web-search"],
        mcpServers: [
          {
            name: "secret-mcp",
            url: "https://mcp.example.test/sse?region=cn",
            transport: "sse",
            headers: { Authorization: FAKE_MCP_SECRET },
          },
        ],
      },
    });
  }
  if (method === "GET" && u.pathname === "/api/agents/bot-alice-secret/connectors") {
    // Real control-plane shape as returned by java.mjs listBotConnectors: { items, canManage }
    return reply(200, {
      items: [
        {
          id: "bind-1",
          agent_id: "bot-alice-secret",
          template_id: "tpl-weather",
          name: "天气连接器",
          enabled: true,
          credentials: { apiKey: FAKE_CONNECTOR_SECRET },
          config: { apiKey: FAKE_CONNECTOR_SECRET },
        },
      ],
      canManage: true,
    });
  }
  if (method === "GET" && u.pathname === "/api/connectors/templates") {
    return reply(200, {
      items: [{ id: "tpl-weather", name: "天气连接器", requiredCredentialFields: ["apiKey"] }],
    });
  }
  if (method === "POST" && u.pathname === "/api/v1/agents") {
    return reply(200, { agent: { id: "agent-installed-1", displayName: "installed" } });
  }
  if (method === "GET" && /^\/api\/v1\/agents\/[^/]+\/definition$/.test(u.pathname)) {
    return reply(200, { definition: {} });
  }
  if (method === "PATCH" && /^\/api\/v1\/agents\/[^/]+\/definition$/.test(u.pathname)) {
    return reply(200, {});
  }
  return reply(404, { error: `unmocked ${method} ${u.pathname}` });
};

const { handleBotPortalRoute } = await import("./bot-portal-routes.mjs");

function makeReq(body) {
  const req = Readable.from(body === undefined ? [] : [Buffer.from(JSON.stringify(body))]);
  req.headers = {};
  return req;
}

function makeRes() {
  const res = {
    statusCode: 0,
    headers: {},
    chunks: [],
    writeHead(status, headers) {
      this.statusCode = status;
      this.headers = headers || {};
    },
    end(payload) {
      if (payload) this.chunks.push(Buffer.from(payload));
    },
    json() {
      return JSON.parse(Buffer.concat(this.chunks).toString("utf8"));
    },
    text() {
      return Buffer.concat(this.chunks).toString("utf8");
    },
  };
  return res;
}

const submissions = [];
const listings = new Map();
const plazaDb = {
  async createPortalSubmission(input) {
    const row = { submission_id: `sub-${submissions.length + 1}`, status: "pending", ...input };
    submissions.push(row);
    return row;
  },
  async getPortalListing(id) {
    const l = listings.get(id);
    if (!l) throw new Error("listing not found");
    return l;
  },
  async incrementPortalListingCounter() {},
};

async function call(method, pathname, { body, user } = {}) {
  const res = makeRes();
  let failure = null;
  const handled = await handleBotPortalRoute({
    req: makeReq(body),
    res,
    url: new URL(`http://adapter.local${pathname}`),
    pathname,
    method,
    user: user || { id: "alice", username: "alice", display_name: "alice", roles: ["user", "publisher"], enterprise_roles: ["member", "bot_admin"], token: "tok-alice" },
    plazaDb,
    json: (r, status, obj) => {
      r.writeHead(status, { "Content-Type": "application/json" });
      r.end(JSON.stringify(obj));
    },
    fail: (r, status, message) => {
      failure = { status, message };
      r.writeHead(status, { "Content-Type": "application/json" });
      r.end(JSON.stringify({ error: message }));
    },
    readJson: async (req) => {
      const parts = [];
      for await (const c of req) parts.push(c);
      const raw = Buffer.concat(parts).toString("utf8");
      return raw ? JSON.parse(raw) : {};
    },
    requireRole: () => {},
    assertVisibleBot: async () => ({}),
  });
  assert.equal(handled, true, `route not handled: ${method} ${pathname}`);
  assert.equal(failure, null, `route failed: ${JSON.stringify(failure)}`);
  return res;
}

function assertWeatherConnector(connectors, where) {
  assert.ok(Array.isArray(connectors), `${where}: connectors must be an array`);
  assert.equal(connectors.length, 1, `${where}: expected exactly one connector reference`);
  assert.equal(connectors[0].template_id, "tpl-weather", where);
  assert.equal(connectors[0].name, "天气连接器", where);
  assert.deepEqual(connectors[0].required_credential_fields, ["apiKey"], where);
}

function assertNoSecret(text, where) {
  assert.ok(!text.includes(FAKE_CONNECTOR_SECRET), `${where}: connector credential leaked`);
  assert.ok(!text.includes("fake-mcp-token-for-test"), `${where}: MCP header leaked`);
}

let exportedPkg;

test("export GET /bot-plaza/portal/bots/:id/export keeps connector refs from { items, canManage }", async () => {
  const res = await call("GET", "/bot-plaza/portal/bots/bot-alice-secret/export");
  assert.equal(res.statusCode, 200);
  assert.match(String(res.headers["Content-Disposition"] || ""), /attachment/);
  exportedPkg = res.json();
  assertWeatherConnector(exportedPkg.config.connectors, "export");
  assert.deepEqual(exportedPkg.config.mcp_servers[0].stripped_secret_keys, ["Authorization"]);
  assertNoSecret(res.text(), "export");
  assert.ok(calls.some((c) => c.path === "/api/agents/bot-alice-secret/connectors"));
});

test("preview-export keeps connector refs", async () => {
  const res = await call("POST", "/bot-plaza/portal/preview-export", { body: { agent_id: "bot-alice-secret" } });
  assert.equal(res.statusCode, 200);
  const data = res.json();
  assertWeatherConnector(data.package_json.config.connectors, "preview-export");
  assert.ok(
    data.missing_credentials.some((m) => m.kind === "connector" && m.template_id === "tpl-weather" && m.required_fields.includes("apiKey")),
  );
  assertNoSecret(res.text(), "preview-export");
});

test("submission POST /bot-plaza/portal/submissions stores package_json with full config.connectors", async () => {
  const res = await call("POST", "/bot-plaza/portal/submissions", { body: { agent_id: "bot-alice-secret" } });
  assert.equal(res.statusCode, 201);
  assert.equal(submissions.length, 1);
  const stored = submissions[0].package_json;
  assertWeatherConnector(stored.config.connectors, "submission");
  assertNoSecret(JSON.stringify(stored), "submission");
  // Simulate approval: listing carries the submission package unchanged.
  listings.set("lst-1", { listing_id: "lst-1", name: stored.metadata.name, package_json: stored });
});

test("listing export keeps connector refs", async () => {
  const res = await call("GET", "/bot-plaza/portal/listings/lst-1/export");
  assert.equal(res.statusCode, 200);
  assertWeatherConnector(res.json().config.connectors, "listing export");
  assertNoSecret(res.text(), "listing export");
});

test("one-click install from listing returns connector credential guide fields", async () => {
  const res = await call("POST", "/bot-plaza/portal/import", {
    body: { listing_id: "lst-1" },
    user: { id: "bob", username: "bob", display_name: "bob", roles: ["member"], token: "tok-bob" },
  });
  assert.equal(res.statusCode, 201);
  const data = res.json();
  assert.equal(data.agent_id, "agent-installed-1");
  const conn = data.missing_credentials.find((m) => m.kind === "connector");
  assert.ok(conn, "install guide must list the connector credential requirement");
  assert.equal(conn.template_id, "tpl-weather");
  assert.equal(conn.name, "天气连接器");
  assert.deepEqual(conn.required_fields, ["apiKey"]);
  assert.ok(data.missing_credentials.some((m) => m.kind === "mcp" && m.required_fields.includes("Authorization")));
  assertNoSecret(res.text(), "install");
});

test("local import of exported package returns connector credential guide fields", async () => {
  const res = await call("POST", "/bot-plaza/portal/import", { body: { package_json: exportedPkg } });
  assert.equal(res.statusCode, 201);
  const conn = res.json().missing_credentials.find((m) => m.kind === "connector");
  assert.ok(conn);
  assert.deepEqual(conn.required_fields, ["apiKey"]);
});

test("RBAC rejects plain member with 403 on submit, direct publish, and review", async () => {
  const plainMember = { id: "carol", username: "carol", display_name: "carol", roles: ["user"], enterprise_roles: ["member"], token: "tok-carol" };
  await assert.rejects(
    () => call("POST", "/bot-plaza/portal/submissions", { user: plainMember, body: { agent_id: "bot-alice-secret" } }),
    (err) => err.status === 403,
  );
  await assert.rejects(
    () => call("POST", "/bot-plaza/portal/listings/direct", { user: plainMember, body: { agent_id: "bot-alice-secret" } }),
    (err) => err.status === 403,
  );
  await assert.rejects(
    () => call("POST", "/bot-plaza/portal/submissions/sub-1/review", { user: plainMember, body: { decision: "approve" } }),
    (err) => err.status === 403,
  );
});
