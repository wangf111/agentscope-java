import test from "node:test";
import assert from "node:assert/strict";
import { normalizeMcpAppResolveResponse } from "./mcp-app-resolve.mjs";

test("unmatched resolve 404 becomes 200 unsupported", () => {
  const out = normalizeMcpAppResolveResponse(404, "404 page not found", "delegate_to_bot");
  assert.equal(out.status, 200);
  const body = JSON.parse(out.body);
  assert.equal(body.supported, false);
  assert.equal(body.found, false);
  assert.equal(body.app, null);
  assert.equal(body.toolName, "delegate_to_bot");
});

test("successful MCP app resolve is passed through", () => {
  const payload = JSON.stringify({
    supported: true,
    serverName: "demo",
    resourceUri: "ui://demo/form",
  });
  const out = normalizeMcpAppResolveResponse(200, payload, "demo__show_form");
  assert.equal(out.status, 200);
  assert.equal(out.body, payload);
});

test("optional resolve failures degrade to an unsupported response", () => {
  for (const status of [401, 403, 500, 502, 0]) {
    const out = normalizeMcpAppResolveResponse(status, "upstream error", "demo__show_form");
    assert.equal(out.status, 200);
    assert.equal(JSON.parse(out.body).supported, false);
    assert.equal(out.body.includes("upstream error"), false);
  }
});
