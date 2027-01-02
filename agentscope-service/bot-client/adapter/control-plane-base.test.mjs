import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import http from "node:http";
import path from "node:path";
import { fileURLToPath } from "node:url";
import {
  resolveControlPlaneBase, resolveGatewayBase, resolveDataplaneBase,
  resolvePublicBase, resolveSelftestAdapterBase,
  resolveAdapterPort, resolveAdapterBase,
} from "./control-plane-base.mjs";

const keys = ["JAVA_BASE", "JAVA_DATA_BASE", "PLAZA_CONTROL_BASE", "PLAZA_USE_PG",
  "JAVA_CONTROL_BASE", "AISTIO_CONTROL_URL", "CONTROL_BASE", "BUILDER_INTERNAL_TOKEN",
  "BOT_ADAPTER_PORT", "ADAPTER_PORT", "PORT", "DATAPLANE_BASE"];
async function withEnv(values, fn) {
  const old = Object.fromEntries(keys.map((k) => [k, process.env[k]]));
  for (const k of keys) delete process.env[k];
  Object.assign(process.env, values);
  try { return await fn(); }
  finally {
    for (const k of keys) {
      if (old[k] === undefined) delete process.env[k]; else process.env[k] = old[k];
    }
  }
}
async function listen(name) {
  const hits = [];
  const server = http.createServer((req, res) => {
    hits.push(req.method + " " + req.url);
    req.resume();
    res.writeHead(name === "control" ? 200 : 404, { "Content-Type": "application/json" });
    res.end(JSON.stringify(name === "control" ? { ok: true, decision: "allow", server: name } : {}));
  });
  await new Promise((r) => server.listen(0, "127.0.0.1", r));
  return { hits, server, url: "http://127.0.0.1:" + server.address().port,
    close: () => new Promise((r) => server.close(r)) };
}

test("生产同款变量只配 JAVA_BASE、JAVA_DATA_BASE、PLAZA_CONTROL_BASE、PLAZA_USE_PG 时指向控制面", async () => {
  const production = { JAVA_BASE: "http://gateway.test:28080", JAVA_DATA_BASE: "http://data.test:18082",
    PLAZA_CONTROL_BASE: "http://control.test:8081/", PLAZA_USE_PG: "1" };
  await withEnv(production, async () => {
    const { PlazaDbClient } = await import("./plaza-db.mjs");
    const { resolveControlBase, javaConfig } = await import("./java.mjs");
    assert.equal(resolveControlPlaneBase(), "http://control.test:8081");
    assert.equal(resolveControlBase(), "http://control.test:8081");
    assert.equal(javaConfig().CONTROL_BASE, "http://control.test:8081");
    assert.equal(new PlazaDbClient().baseUrl, "http://control.test:8081");
    assert.equal(resolveGatewayBase(), "http://gateway.test:28080");
    assert.equal(resolveDataplaneBase(), "http://data.test:18082");
  });
});

test("审批与安全凭证卡片在生产同款变量下请求控制面，不请求 gateway", async () => {
  const control = await listen("control");
  const gateway = await listen("gateway");
  try {
    await withEnv({ JAVA_BASE: gateway.url, JAVA_DATA_BASE: gateway.url, PLAZA_CONTROL_BASE: control.url,
      PLAZA_USE_PG: "1", BUILDER_INTERNAL_TOKEN: "test-internal-token" }, async () => {
      const { handleInternalToolApprovalEvaluate } = await import("./tool-approval.mjs");
      const { resolveRuntimeSession } = await import("./java.mjs");
      let result;
      await handleInternalToolApprovalEvaluate({
        req: { headers: { "x-builder-internal-token": "test-internal-token" } }, res: {},
        readBody: async () => ({ sessionId: "s1", toolName: "create_bot" }),
        json: (_res, status, data) => { result = { status, data }; },
        botManagementService: { resolveOwner: async () => ({ userId: "admin", agentId: "main" }) },
        store: { state: { primaryBots: { admin: "main" } } },
      });
      assert.equal(result.status, 200);
      assert.equal(result.data.decision, "allow");
      await resolveRuntimeSession("runtime-1");
      assert.deepEqual(control.hits, ["POST /api/internal/tool-approval/evaluate", "GET /api/internal/sessions/runtime-1/resolve"]);
      assert.deepEqual(gateway.hits, []);

      const credential = await import("./credential-form-routes.mjs");
      let credResult;
      await credential.handleInternalCredentialFormRoute({
        req: { headers: { "x-builder-internal-token": "test-internal-token" } },
        res: { setHeader() {} },
        pathname: credential.CREDENTIAL_FORMS_INTERNAL_PREFIX, method: "POST",
        url: new URL("http://localhost/"),
        readBody: async () => ({ sessionId: "s1", targetType: "enterprise_channel", operation: "replace" }),
        json: (_res, status, data) => { credResult = { status, data }; },
        botManagementService: { resolveOwner: async () => ({ userId: "admin", agentId: "main" }) },
        store: { state: {} },
      });
      assert.equal(credResult.status, 200);
      assert.deepEqual(control.hits.slice(-1), ["POST /api/internal/credential-forms"]);
      assert.deepEqual(gateway.hits, []);
    });
  } finally {
    await control.close(); await gateway.close();
  }
});

test("控制面优先级、兼容别名与默认值", () => {
  const all = { PLAZA_CONTROL_BASE: "http://plaza/", JAVA_CONTROL_BASE: "http://java-control/",
    AISTIO_CONTROL_URL: "http://legacy-aistio/", CONTROL_BASE: "http://legacy/", JAVA_BASE: "http://gateway/" };
  const expected = [["PLAZA_CONTROL_BASE", "http://plaza"], ["JAVA_CONTROL_BASE", "http://java-control"],
    ["AISTIO_CONTROL_URL", "http://legacy-aistio"], ["CONTROL_BASE", "http://legacy"], ["JAVA_BASE", "http://gateway"]];
  for (const [key, value] of expected) {
    assert.equal(resolveControlPlaneBase(all), value);
    all[key] = "";
  }
  assert.throws(() => resolveControlPlaneBase({}), /must be set explicitly/);
  assert.throws(() => resolveControlPlaneBase({ JAVA_BASE: "not-a-url" }), /must be a valid http\(s\) URL/);
  assert.equal(resolveControlPlaneBase({ PLAZA_CONTROL_BASE: "http://plaza" }, "http://explicit/"), "http://explicit");
  assert.throws(() => resolveGatewayBase({}), /JAVA_BASE must be set explicitly/);
  assert.equal(resolveGatewayBase({ JAVA_BASE: "http://gateway" }, "http://explicit"), "http://explicit");
  assert.throws(() => resolveDataplaneBase({}), /DATAPLANE_BASE/);
  assert.equal(resolveDataplaneBase({ DATAPLANE_BASE: "http://override", JAVA_DATA_BASE: "http://data" }), "http://override");
  assert.equal(resolvePublicBase({}), "");
  assert.throws(() => resolvePublicBase({}, { required: true }), /BOT_PUBLIC_BASE/);
  assert.equal(resolvePublicBase({ BOT_PUBLIC_BASE: "https://bot.example/" }, { required: true }), "https://bot.example");
  assert.throws(() => resolveSelftestAdapterBase({}), /BOT_ADAPTER/);
  assert.equal(resolveSelftestAdapterBase({ BOT_ADAPTER_PORT: "59002" }), "http://127.0.0.1:59002");
});

test("主 Bot 工具回调使用实际监听端口，默认与监听端口一致", () => {
  assert.equal(resolveAdapterPort({}), 52775);
  assert.equal(resolveAdapterPort({ BOT_ADAPTER_PORT: "58775" }), 58775);
  assert.equal(resolveAdapterBase(null, {}), "http://127.0.0.1:52775");
  assert.equal(resolveAdapterBase(null, { BOT_ADAPTER_PORT: "58775" }), "http://127.0.0.1:58775");
  assert.equal(resolveAdapterBase({ socket: { localPort: 59001 } }, { PORT: "1234", BOT_ADAPTER_PORT: "58775" }), "http://127.0.0.1:59001");
});

test("adapter 不再各自解析控制面、网关或数据面地址", () => {
  const dir = path.dirname(fileURLToPath(import.meta.url));
  for (const file of fs.readdirSync(dir)) {
    if (!file.endsWith(".mjs") || file.endsWith(".test.mjs") || file === "control-plane-base.mjs") continue;
    const src = fs.readFileSync(path.join(dir, file), "utf8");
    assert.doesNotMatch(src, /process\.env(?:\.|\[)["']?(?:PLAZA_CONTROL_BASE|JAVA_CONTROL_BASE|AISTIO_CONTROL_URL|CONTROL_BASE|JAVA_BASE|JAVA_DATA_BASE|DATAPLANE_BASE|BOT_ADAPTER_PORT|ADAPTER_PORT|BOT_PUBLIC_BASE)\b/, file);
  }
});
