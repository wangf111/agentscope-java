import test from "node:test";
import assert from "node:assert/strict";
import { eventsToMessages } from "./events.mjs";
import { catalogMcpAppUri, createMcpAppMetadataEnricher } from "./mcp-app-metadata.mjs";

const catalog = {
  servers: [
    {
      serverName: "demo",
      tools: [
        { name: "show_form", _meta: { ui: { resourceUri: "ui://demo/form" } } },
        { name: "plain" },
        { name: "model_only", _meta: { ui: { resourceUri: "ui://demo/hidden", visibility: ["model"] } } },
      ],
    },
    {
      serverName: "legacy",
      tools: [
        { name: "invoice", meta: { "ui/resourceUri": "ui://legacy/invoice" } },
        { name: "plain", _meta: { ui: { resourceUri: "ui://legacy/plain" } } },
      ],
    },
  ],
};

function turn(names) {
  const events = [
    { id: 1, seq: 1, eventType: "user.message", content: "开始" },
    { id: 2, seq: 2, eventType: "session.status_running" },
  ];
  names.forEach((name, i) => {
    events.push({ id: 10 + i * 2, seq: 10 + i * 2, eventType: "agent.tool_use", toolCallId: String(i), toolName: name });
    events.push({ id: 11 + i * 2, seq: 11 + i * 2, eventType: "agent.tool_result", toolCallId: String(i), toolName: name, content: "完成" });
  });
  events.push({ id: 90, seq: 90, eventType: "session.status_idle" });
  return eventsToMessages(events);
}
const tools = (messages) => messages.flatMap((m) => m.content || []).filter((b) => b.type === "tool");
const uri = (block) => block._meta?.ui?.resourceUri;

test("annotates historical and new tool calls only when the MCP definition declares an App", async () => {
  const calls = [];
  const enrich = createMcpAppMetadataEnricher({
    baseUrl: () => "http://dataplane.test",
    fetchImpl: async (url, init) => {
      calls.push({ url, init });
      return new Response(JSON.stringify(catalog), { status: 200 });
    },
  });
  const names = ["create_bot", "bash", "demo__plain", "plain__unknown", "demo__show_form", "invoice", "demo__model_only"];
  const result = tools(await enrich(turn(names), "test-user-token", async () => "sess_1"));
  assert.deepEqual(result.map((t) => [t.toolName, uri(t)]), [
    ["create_bot", undefined],
    ["bash", undefined],
    ["demo__plain", undefined],
    ["plain__unknown", undefined],
    ["demo__show_form", "ui://demo/form"],
    ["invoice", "ui://legacy/invoice"],
    ["demo__model_only", undefined],
  ]);
  assert.equal(calls.length, 1);
  assert.equal(calls[0].url, "http://dataplane.test/api/sessions/sess_1/mcp-apps/catalog");
  assert.equal(calls[0].init.headers.Authorization, "Bearer test-user-token");

  await enrich(turn(names), "test-user-token", async () => "sess_1");
  assert.equal(calls.length, 1, "polling reuses the cached catalog");
  await enrich(turn(names), "another-test-token", async () => "sess_1");
  assert.equal(calls.length, 2, "cache is separated by caller credentials");
});

test("sessions without MCP servers and conversations without tools add no metadata", async () => {
  let calls = 0;
  const enrich = createMcpAppMetadataEnricher({
    baseUrl: () => "http://dataplane.test",
    fetchImpl: async () => {
      calls++;
      return new Response(JSON.stringify({ servers: [] }), { status: 200 });
    },
  });
  await enrich([{ role: "assistant", content: [{ type: "text", text: "你好" }] }], "t", async () => {
    throw new Error("must not resolve a session without tools");
  });
  assert.equal(calls, 0);
  const result = tools(await enrich(turn(["create_bot"]), "t", async () => "sess_2"));
  assert.equal(result[0]._meta, undefined);
  assert.equal(calls, 1);
});

test("metadata lookup failures leave the conversation unchanged and retry later", async () => {
  for (const mode of [401, 404, 500, "network", "invalid"]) {
    let clock = 0;
    let calls = 0;
    const enrich = createMcpAppMetadataEnricher({
      baseUrl: () => "http://dataplane.test",
      now: () => clock,
      fetchImpl: async () => {
        calls++;
        if (calls > 1) return new Response(JSON.stringify(catalog), { status: 200 });
        if (mode === "network") throw new Error("offline");
        if (mode === "invalid") return new Response("not json", { status: 200 });
        return new Response("", { status: mode });
      },
    });
    const first = turn(["demo__show_form"]);
    const copy = structuredClone(first);
    assert.deepEqual(await enrich(first, "t", async () => "sess_3"), copy);
    clock = 6000;
    const second = tools(await enrich(turn(["demo__show_form"]), "t", async () => "sess_3"));
    assert.equal(uri(second[0]), "ui://demo/form");
  }
});

test("forwards explicit event metadata and ignores App-like text in tool output", () => {
  const messages = eventsToMessages([
    { id: 1, seq: 1, eventType: "user.message", content: "开始" },
    { id: 2, seq: 2, eventType: "agent.tool_use", toolCallId: "a", toolName: "first" },
    { id: 3, seq: 3, eventType: "agent.tool_result", toolCallId: "a", toolName: "first", content: "ok", frameworkMeta: { _meta: { "ui/resourceUri": "ui://x/a" } } },
    { id: 4, seq: 4, eventType: "agent.tool_use", toolCallId: "b", toolName: "second", _meta: { ui: { resourceUri: "ui://x/b" } } },
    { id: 5, seq: 5, eventType: "agent.tool_use", toolCallId: "c", toolName: "third" },
    { id: 6, seq: 6, eventType: "agent.tool_result", toolCallId: "c", toolName: "third", content: JSON.stringify({ _meta: { ui: { resourceUri: "ui://x/c" } } }) },
  ]);
  assert.deepEqual(tools(messages).map(uri), ["ui://x/a", "ui://x/b", undefined]);
});

test("catalog matching preserves server prefixes and first-match behavior", () => {
  assert.equal(catalogMcpAppUri(catalog, "demo__show_form"), "ui://demo/form");
  assert.equal(catalogMcpAppUri(catalog, "show_form"), "ui://demo/form");
  assert.equal(catalogMcpAppUri(catalog, "legacy__show_form"), "");
  assert.equal(catalogMcpAppUri(catalog, "plain"), "");
});
