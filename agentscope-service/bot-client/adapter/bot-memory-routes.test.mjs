import test from "node:test";
import assert from "node:assert/strict";
import { handleBotMemoryRoute, injectMemoryContextForTurn } from "./bot-memory-routes.mjs";

function makeRes() {
  return { status: 0, body: null };
}

test("memory route binds strictly to current logged-in user.id", async () => {
  let calledWith = null;
  const plazaDb = {
    async getMemory(userId, agentId) {
      calledWith = { userId, agentId };
      return { enabled: true, store_id: "ms_1", items: [], public_items: [] };
    },
  };
  const res = makeRes();
  const handled = await handleBotMemoryRoute({
    req: {},
    res,
    url: new URL("http://localhost/bot-plaza/bots/bot-1/memory"),
    pathname: "/bot-plaza/bots/bot-1/memory",
    method: "GET",
    user: { id: "emp-a", roles: ["user"] },
    plazaDb,
    json: (_r, code, payload) => { res.status = code; res.body = payload; },
    fail: (_r, code, msg) => { res.status = code; res.body = { error: msg }; },
    readJson: async () => ({}),
  });
  assert.equal(handled, true);
  assert.equal(res.status, 200);
  assert.deepEqual(calledWith, { userId: "emp-a", agentId: "bot-1" });
});

test("evolution review and rollback reject non-admin users with 403", async () => {
  const plazaDb = {
    async reviewEvolutionProposal() { throw new Error("should not be called"); },
    async rollbackEvolutionVersion() { throw new Error("should not be called"); },
  };
  const res1 = makeRes();
  await handleBotMemoryRoute({
    req: {},
    res: res1,
    url: new URL("http://localhost/bot-plaza/bots/bot-1/evolution/proposals/evo_1/review"),
    pathname: "/bot-plaza/bots/bot-1/evolution/proposals/evo_1/review",
    method: "POST",
    user: { id: "emp-a", roles: ["user"] },
    plazaDb,
    json: (_r, code, payload) => { res1.status = code; res1.body = payload; },
    fail: (_r, code, msg) => { res1.status = code; res1.body = { error: msg }; },
    readJson: async () => ({ decision: "approve" }),
  });
  assert.equal(res1.status, 403);

  const res2 = makeRes();
  await handleBotMemoryRoute({
    req: {},
    res: res2,
    url: new URL("http://localhost/bot-plaza/bots/bot-1/evolution/rollback"),
    pathname: "/bot-plaza/bots/bot-1/evolution/rollback",
    method: "POST",
    user: { id: "emp-a", roles: ["user"] },
    plazaDb,
    json: (_r, code, payload) => { res2.status = code; res2.body = payload; },
    fail: (_r, code, msg) => { res2.status = code; res2.body = { error: msg }; },
    readJson: async () => ({ target_version: 1 }),
  });
  assert.equal(res2.status, 403);
});

test("injectMemoryContextForTurn pauses immediately when enabled=false", async () => {
  const disabledDb = {
    async getMemory() {
      return { enabled: false, items: [{ path: "a.md", content: "隐藏内容" }], public_items: [] };
    },
  };
  const unchanged = await injectMemoryContextForTurn({
    plazaDb: disabledDb,
    user: { id: "emp-a" },
    agentId: "bot-1",
    text: "你好",
  });
  assert.equal(unchanged, "你好");
});
