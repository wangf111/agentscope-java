import { PlazaDbClient } from "./plaza-db.mjs";
import test from "node:test";
import assert from "node:assert/strict";
import {
  captureExplicitTurnMemories,
  handleBotMemoryRoute,
  injectMemoryContextForTurn,
} from "./bot-memory-routes.mjs";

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

test("injectMemoryContextForTurn pauses immediately when enabled=false or global_enabled=false", async () => {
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

  const globalOffDb = {
    async getUserMemoryBundle() {
      return {
        profile: { global_enabled: false, role_title: "总监", custom_rules: "先给结论", updated_at: 1000 },
        projects: [{ name: "核心项目", summary: "背景", enabled: true }],
      };
    },
    async getMemory() {
      return { enabled: true, items: [{ path: "a.md", content: "隐藏内容" }], public_items: [] };
    },
  };
  const unchangedGlobal = await injectMemoryContextForTurn({
    plazaDb: globalOffDb,
    user: { id: "emp-a" },
    agentId: "bot-1",
    text: "你好",
  });
  assert.equal(unchangedGlobal, "你好");
});

test("captureExplicitTurnMemories respects confirm and off modes", async () => {
  const createdSuggestions = [];
  const confirmDb = {
    async getUserMemoryBundle() {
      return { profile: { global_enabled: true, auto_memory_mode: "confirm" }, projects: [] };
    },
    async createUserMemorySuggestion(userId, payload) {
      createdSuggestions.push({ userId, payload });
      return { suggestion: { id: "ums_1", ...payload } };
    },
  };
  await captureExplicitTurnMemories({
    plazaDb: confirmDb,
    user: { id: "emp-a" },
    agentId: "bot-1",
    userText: "我目前负责基因质控项目：升级自动化流程。以后回复都先给三点结论。",
  });
  assert.equal(createdSuggestions.length, 2);
  assert.equal(createdSuggestions[0].payload.scope, "project");
  assert.equal(createdSuggestions[1].payload.scope, "behavior");

  let offCalled = false;
  const offDb = {
    async getUserMemoryBundle() {
      return { profile: { global_enabled: true, auto_memory_mode: "off" }, projects: [] };
    },
    async createUserMemorySuggestion() { offCalled = true; },
    async updateUserMemoryProfile() { offCalled = true; },
  };
  const resOff = await captureExplicitTurnMemories({
    plazaDb: offDb,
    user: { id: "emp-a" },
    agentId: "bot-1",
    userText: "我偏好简洁结论优先。",
  });
  assert.equal(resOff.length, 0);
  assert.equal(offCalled, false);
});

test("user-memory routes block cross-user target with 403 even for admin", async () => {
  const plazaDb = {
    async getUserMemoryBundle() { throw new Error("should not be called"); },
    async updateUserMemoryProfile() { throw new Error("should not be called"); },
  };
  const res1 = makeRes();
  await handleBotMemoryRoute({
    req: {},
    res: res1,
    url: new URL("http://localhost/bot-plaza/user-memory?userId=emp-a"),
    pathname: "/bot-plaza/user-memory",
    method: "GET",
    user: { id: "admin-1", roles: ["admin"] },
    plazaDb,
    json: (_r, code, payload) => { res1.status = code; res1.body = payload; },
    fail: (_r, code, msg) => { res1.status = code; res1.body = { error: msg }; },
    readJson: async () => ({}),
  });
  assert.equal(res1.status, 403);

  const res2 = makeRes();
  await handleBotMemoryRoute({
    req: {},
    res: res2,
    url: new URL("http://localhost/bot-plaza/user-memory/profile"),
    pathname: "/bot-plaza/user-memory/profile",
    method: "PUT",
    user: { id: "admin-1", roles: ["admin"] },
    plazaDb,
    json: (_r, code, payload) => { res2.status = code; res2.body = payload; },
    fail: (_r, code, msg) => { res2.status = code; res2.body = { error: msg }; },
    readJson: async () => ({ userId: "emp-a", role_title: "tampered" }),
  });
  assert.equal(res2.status, 403);
});

test("GET evolution proposals forwards { status } option to PlazaDbClient for pending/rejected filtering", async () => {
  const seenUrls = [];
  const proposals = [
    { id: "p-1", status: "pending", title: "Pending proposal" },
    { id: "p-2", status: "rejected", title: "Rejected proposal" },
    { id: "p-3", status: "approved", title: "Approved proposal" },
  ];
  const plazaDb = new PlazaDbClient({
    baseUrl: "http://mock-control.local",
    internalToken: "test-tok",
    fetchImpl: async (reqUrl) => {
      seenUrls.push(String(reqUrl));
      const parsed = new URL(String(reqUrl));
      const st = parsed.searchParams.get("status") || "";
      const items = st ? proposals.filter((item) => item.status === st) : proposals;
      return {
        ok: true,
        status: 200,
        text: async () => JSON.stringify({ items }),
      };
    },
  });

  for (const status of ["pending", "rejected"]) {
    const res = makeRes();
    const handled = await handleBotMemoryRoute({
      req: {},
      res,
      url: new URL(`http://localhost/bot-plaza/bots/bot-1/evolution/proposals?status=${status}`),
      pathname: "/bot-plaza/bots/bot-1/evolution/proposals",
      method: "GET",
      user: { id: "emp-a", roles: ["member"] },
      plazaDb,
      json: (_r, code, payload) => { res.status = code; res.body = payload; },
      fail: (_r, code, msg) => { res.status = code; res.body = { error: msg }; },
      readJson: async () => ({}),
    });
    assert.equal(handled, true);
    assert.equal(res.status, 200);
    assert.equal(res.body.items.length, 1);
    assert.equal(res.body.items[0].status, status);
  }

  assert.equal(seenUrls[0], "http://mock-control.local/api/internal/plaza/evolution/bot-1/proposals?status=pending");
  assert.equal(seenUrls[1], "http://mock-control.local/api/internal/plaza/evolution/bot-1/proposals?status=rejected");
});

test("captureExplicitTurnMemories supports mock llmExtractor replace & graceful fallback on error", async () => {
  const upserts = [];
  const db = {
    async getUserMemoryBundle() {
      return {
        profile: { global_enabled: true, auto_memory_mode: "auto" },
        facts: [{ id: "umf_old", category: "behavior", fact: "汇报优先使用 Markdown 表格" }],
        projects: [],
      };
    },
    async upsertUserMemoryFact(userId, payload) {
      upserts.push({ userId, payload });
      return { fact: { id: payload.replaces_id || "umf_new", ...payload } };
    },
  };

  // Case 1: mock llmExtractor returns replace with replaces_id
  await captureExplicitTurnMemories({
    plazaDb: db,
    user: { id: "emp-a" },
    agentId: "bot-1",
    sessionId: "sess-9",
    userText: "以后别用表格了，直接给结论",
    assistantText: "好的",
    llmExtractor: async () => ({
      used_llm: true,
      operations: [
        { action: "replace", category: "behavior", fact: "以后不要用表格，直接给结论", replaces_id: "umf_old" },
      ],
    }),
  });
  assert.equal(upserts.length, 1);
  assert.equal(upserts[0].payload.replaces_id, "umf_old");
  assert.equal(upserts[0].payload.session_id, "sess-9");

  // Case 2: llmExtractor throws/times out -> graceful fallback to deterministic + conflict match
  upserts.length = 0;
  await captureExplicitTurnMemories({
    plazaDb: db,
    user: { id: "emp-a" },
    agentId: "bot-1",
    sessionId: "sess-10",
    userText: "以后别用表格，直接给三点结论",
    assistantText: "收到",
    llmExtractor: async () => { throw new Error("timeout 6s"); },
  });
  assert.equal(upserts.length, 1);
  assert.equal(upserts[0].payload.replaces_id, "umf_old");
  assert.equal(upserts[0].payload.session_id, "sess-10");
});

test("injectMemoryContextForTurn never prepends <memory_context> into user message history", async () => {
  const enabledDb = {
    async getUserMemoryBundle() {
      return {
        profile: { global_enabled: true, role_title: "院长", custom_rules: "先给结论", updated_at: 1000 },
        facts: [{ id: "f1", category: "profile", fact: "负责华大研究院", enabled: true }],
        projects: [{ name: "核心项目", summary: "背景", enabled: true }],
      };
    },
    async getMemory() {
      return { enabled: true, items: [{ path: "a.md", content: "私有记忆" }], public_items: [] };
    },
  };
  const result = await injectMemoryContextForTurn({
    plazaDb: enabledDb,
    user: { id: "emp-a" },
    agentId: "bot-1",
    text: "帮我总结进展",
  });
  assert.equal(result, "帮我总结进展");
  assert.ok(!result.includes("<memory_context>"));
});
