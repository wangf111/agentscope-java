import test from "node:test";
import assert from "node:assert/strict";
import http from "node:http";
import {
  listConnectorTemplates,
  createConnectorTemplate,
  updateConnectorTemplate,
  deleteConnectorTemplate,
  listConnectorSubmissions,
  updateConnectorSubmission,
  approveConnectorSubmission,
  rejectConnectorSubmission,
} from "./java.mjs";
import {
  maskConnectorHeadersTemplate,
  sanitizeConnectorTemplateResponse,
  sanitizeConnectorSubmissionResponse,
} from "./connector-sanitize.mjs";

function listenServer(handler) {
  return new Promise((resolve) => {
    const server = http.createServer(handler);
    server.listen(0, "127.0.0.1", () => {
      const addr = server.address();
      resolve({ server, url: `http://127.0.0.1:${addr.port}` });
    });
  });
}

test("F1: admin-impersonated connector template & submission calls hit PLAZA_CONTROL_BASE directly with internal token + real actor", async (t) => {
  const gatewayHits = [];
  const controlHits = [];

  const gw = await listenServer((req, res) => {
    gatewayHits.push({ method: req.method, url: req.url });
    res.writeHead(500, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ error: "gateway should not receive control-plane admin-proxy calls" }));
  });
  const ctrl = await listenServer((req, res) => {
    controlHits.push({
      method: req.method,
      url: req.url,
      auth: req.headers.authorization || "",
      internalToken: req.headers["x-builder-internal-token"] || "",
      realActor: req.headers["x-builder-real-actor"] || "",
    });
    res.writeHead(200, { "Content-Type": "application/json" });
    res.end(JSON.stringify({ ok: true, items: [], pendingCount: 0 }));
  });

  const prevJavaBase = process.env.JAVA_BASE;
  const prevControlBase = process.env.PLAZA_CONTROL_BASE;
  const prevInternal = process.env.BUILDER_INTERNAL_TOKEN;

  process.env.JAVA_BASE = gw.url;
  process.env.PLAZA_CONTROL_BASE = ctrl.url;
  process.env.BUILDER_INTERNAL_TOKEN = "test-internal-token-f1-regression";

  t.after(async () => {
    if (prevJavaBase === undefined) delete process.env.JAVA_BASE;
    else process.env.JAVA_BASE = prevJavaBase;
    if (prevControlBase === undefined) delete process.env.PLAZA_CONTROL_BASE;
    else process.env.PLAZA_CONTROL_BASE = prevControlBase;
    if (prevInternal === undefined) delete process.env.BUILDER_INTERNAL_TOKEN;
    else process.env.BUILDER_INTERNAL_TOKEN = prevInternal;
    await new Promise((r) => gw.server.close(r));
    await new Promise((r) => ctrl.server.close(r));
  });

  await listConnectorTemplates("admin-jwt", { includeUnpublished: true });
  await createConnectorTemplate("admin-jwt", { name: "T1" }, { realActorUserId: "bot-admin-u1" });
  await updateConnectorTemplate("admin-jwt", "tpl-1", { name: "T1-upd" }, { realActorUserId: "bot-admin-u1" });
  await deleteConnectorTemplate("admin-jwt", "tpl-1", { realActorUserId: "bot-admin-u1" });
  await listConnectorSubmissions("admin-jwt", "pending");
  await updateConnectorSubmission("admin-jwt", "sub-1", { name: "S1" }, { realActorUserId: "reviewer-u2" });
  await approveConnectorSubmission("admin-jwt", "sub-1", { note: "ok" }, { realActorUserId: "reviewer-u2" });
  await rejectConnectorSubmission("admin-jwt", "sub-1", { note: "no" }, { realActorUserId: "reviewer-u2" });

  assert.equal(gatewayHits.length, 0, "none of the 8 connector control calls should go through JAVA_BASE gateway");
  assert.equal(controlHits.length, 8);

  const writeCalls = controlHits.filter((h) => h.method !== "GET");
  assert.equal(writeCalls.length, 6);
  for (const call of writeCalls) {
    assert.equal(call.internalToken, "test-internal-token-f1-regression", `missing internal token on ${call.method} ${call.url}`);
    assert.ok(
      call.realActor === "bot-admin-u1" || call.realActor === "reviewer-u2",
      `missing real actor on ${call.method} ${call.url}: got ${call.realActor}`,
    );
  }
});

test("F2: connector template & submission response sanitization masks literal secrets while preserving {{...}} placeholders", () => {
  const masked = maskConnectorHeadersTemplate({
    Authorization: "Bearer sk-plain-9999abcdef",
    "X-API-Key": "secret-key-8888",
    "X-Token-Placeholder": "Bearer {{API_KEY}}",
    "X-Plain-Placeholder": "{{SECRET_TOKEN}}",
    "Content-Type": "application/json",
    "X-Trace-Source": "plaza",
  });

  assert.equal(masked.Authorization, "Bearer ****");
  assert.equal(masked["X-API-Key"], "****");
  assert.equal(masked["X-Token-Placeholder"], "Bearer {{API_KEY}}");
  assert.equal(masked["X-Plain-Placeholder"], "{{SECRET_TOKEN}}");
  assert.equal(masked["Content-Type"], "application/json");
  assert.equal(masked["X-Trace-Source"], "plaza");

  const tpl = sanitizeConnectorTemplateResponse({
    templateId: "tpl-1",
    headersTemplate: {
      Authorization: "Bearer sk-secret-leak-12345",
      "X-Auth-Placeholder": "Bearer {{API_KEY}}",
    },
    queryParamsTemplate: {
      api_key: "plain-query-secret-999",
      token: "{{QUERY_TOKEN}}",
      mode: "fast",
    },
  });
  const tplJson = JSON.stringify(tpl);
  assert.equal(tplJson.includes("sk-secret-leak-12345"), false);
  assert.equal(tplJson.includes("plain-query-secret-999"), false);
  assert.equal(tpl.headersTemplate["X-Auth-Placeholder"], "Bearer {{API_KEY}}");
  assert.equal(tpl.queryParamsTemplate.token, "{{QUERY_TOKEN}}");
  assert.equal(tpl.queryParamsTemplate.mode, "fast");

  const sub = sanitizeConnectorSubmissionResponse({
    submissionId: "sub-1",
    manifest: {
      headersTemplate: {
        Authorization: "Bearer sk-sub-secret-9999",
        "X-Keep": "Bearer {{KEEP_ME}}",
      },
    },
  });
  assert.equal(JSON.stringify(sub).includes("sk-sub-secret-9999"), false);
  assert.equal(sub.manifest.headersTemplate.Authorization, "Bearer ****");
  assert.equal(sub.manifest.headersTemplate["X-Keep"], "Bearer {{KEEP_ME}}");
});
