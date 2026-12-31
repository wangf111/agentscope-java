import test, { after } from "node:test";
import assert from "node:assert/strict";
import { createServer } from "vite";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { catalogMcpAppUri, enrichMessagesWithMcpApps, mcpAppResourceUri, shouldResolveMcpApp } from "./src/mcpAppEligibility.ts";

const meta = { ui: { resourceUri: "ui://demo/form" } };

test("tools without MCP App metadata do not probe mcp-apps/resolve", () => {
  for (const toolName of [
    "delegate_to_bot", "list_available_bots", "read_file", "bash", "create_bot",
    "demo__show_form", "weather__forecast", "some_future_tool",
  ]) {
    assert.equal(shouldResolveMcpApp({ type: "tool", toolName, toolOutput: "ok" }), false, toolName);
  }
  assert.equal(shouldResolveMcpApp(null), false);
  assert.equal(shouldResolveMcpApp("demo__show_form"), false);
});

test("prefixed and unprefixed tools with MCP App metadata resolve", () => {
  assert.equal(shouldResolveMcpApp({ toolName: "demo__show_form", _meta: meta }), true);
  assert.equal(shouldResolveMcpApp({ toolName: "show_invoice_form", meta: { "ui/resourceUri": "ui://demo/invoice" } }), true);
  assert.equal(mcpAppResourceUri({ toolName: "result", toolOutput: { _meta: meta } }), "ui://demo/form");
});

test("catalog metadata is attached to prefixed invoice tools", () => {
  const catalog = {
    servers: [
      {
        serverName: "bgi-gateway-mcp",
        tools: [
          {
            name: "data_show_contract_oa_invoice_create",
            _meta: { ui: { resourceUri: "ui://data/pm/contract-oa-invoice-create/v26" } },
          },
        ],
      },
    ],
  };
  assert.equal(
    catalogMcpAppUri(catalog, "bgi-gateway-mcp__data_show_contract_oa_invoice_create"),
    "ui://data/pm/contract-oa-invoice-create/v26",
  );
  const enriched = enrichMessagesWithMcpApps(
    [{ role: "assistant", content: [{ type: "tool", toolName: "bgi-gateway-mcp__data_show_contract_oa_invoice_create" }] }],
    catalog,
  );
  assert.equal(enriched[0].content[0]._meta.ui.resourceUri, "ui://data/pm/contract-oa-invoice-create/v26");
});

test("ignores invalid metadata, hidden apps and text output", () => {
  assert.equal(shouldResolveMcpApp({ toolName: "x", _meta: { ui: { resourceUri: "https://example.com" } } }), false);
  assert.equal(shouldResolveMcpApp({ toolName: "x", _meta: { ui: { resourceUri: "ui://x", visibility: ["model"] } } }), false);
  assert.equal(shouldResolveMcpApp({ toolName: "x", toolOutput: JSON.stringify({ _meta: meta }) }), false);
  assert.equal(shouldResolveMcpApp({ toolName: "", _meta: meta }), false);
});

const cacheDir = mkdtempSync(join(tmpdir(), "mcp-app-test-"));
const vite = await createServer({
  cacheDir,
  configFile: false,
  esbuild: { jsx: "automatic" },
  root: new URL(".", import.meta.url).pathname,
  logLevel: "silent",
  server: { middlewareMode: true, hmr: false, ws: false },
  appType: "custom",
  optimizeDeps: { noDiscovery: true, include: [] },
});
after(async () => { await vite.close(); rmSync(cacheDir, { recursive: true, force: true }); });

test("resolve keeps the authorization header and silently degrades on failure", async () => {
  const originalFetch = globalThis.fetch;
  const originalStorage = Object.getOwnPropertyDescriptor(globalThis, "localStorage");
  const originalError = console.error;
  const errors: unknown[] = [];
  let calls = 0;
  try {
    Object.defineProperty(globalThis, "localStorage", {
      configurable: true,
      value: { getItem: () => "test-user-token" },
    });
    console.error = (...args: unknown[]) => { errors.push(args); };
    const client = await vite.ssrLoadModule("/src/forkMcpApps.ts");
    const host = await vite.ssrLoadModule("/src/ForkMcpAppHost.tsx");

    const blocks = host.toolBlocks([
      { type: "tool", toolName: "create_bot", toolOutput: "created" },
      { type: "tool", toolName: "show_form", _meta: meta },
    ]);
    assert.equal(blocks[0]._meta, undefined);
    assert.deepEqual(blocks[1]._meta, meta);

    globalThis.fetch = (async (_url: unknown, init?: RequestInit) => {
      calls++;
      assert.equal(new Headers(init?.headers).get("Authorization"), "Bearer test-user-token");
      return new Response(JSON.stringify({ supported: true, serverName: "demo", resourceUri: "ui://demo/form" }), { status: 200 });
    }) as typeof fetch;
    for (const block of blocks) {
      if (shouldResolveMcpApp(block)) await client.resolveForkMcpApp("s1", block.toolName);
    }
    assert.equal(calls, 1);
    assert.equal((await client.resolveForkMcpApp("s1", "show_form")).supported, true);

    for (const status of [401, 403, 404, 500]) {
      globalThis.fetch = (async () => new Response("failed", { status })) as typeof fetch;
      assert.deepEqual(await client.resolveForkMcpApp("s1", "show_form"), { supported: false, toolName: "show_form" });
    }
    globalThis.fetch = (async () => new Response("invalid json", { status: 200 })) as typeof fetch;
    assert.equal((await client.resolveForkMcpApp("s1", "show_form")).supported, false);
    globalThis.fetch = (async () => { throw new TypeError("network error"); }) as typeof fetch;
    assert.equal((await client.resolveForkMcpApp("s1", "show_form")).supported, false);
    assert.deepEqual(errors, []);
  } finally {
    globalThis.fetch = originalFetch;
    console.error = originalError;
    if (originalStorage) Object.defineProperty(globalThis, "localStorage", originalStorage);
    else delete (globalThis as any).localStorage;
  }
});
