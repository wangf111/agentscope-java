import test from "node:test";
import assert from "node:assert/strict";
import { DelegationRunner, WAKE_PREFIX } from "./delegation-runner.mjs";
import { isInternalTurn, eventsToMessages } from "./events.mjs";

function memoryDb(initial) {
  const state = structuredClone(initial);
  return {
    state,
    async getDelegation(id) {
      return { delegation: state.delegations[id] };
    },
    async patchDelegation(id, body) {
      const d = state.delegations[id];
      if (!d || d.status === "cancelled" || d.cancelRequested) return { delegation: d, ignored: true };
      if (body.status) d.status = body.status;
      if (body.wakeState) d.wakeState = body.wakeState;
      if (body.errorMessage) d.errorMessage = body.errorMessage;
      return { delegation: d };
    },
    async patchDelegationStep(id, body) {
      for (const d of Object.values(state.delegations)) {
        const st = (d.steps || []).find((s) => s.id === id);
        if (!st) continue;
        if (d.cancelRequested || d.status === "cancelled") st.status = "cancelled";
        else if (body.status) st.status = body.status;
        if (body.errorMessage) st.errorMessage = body.errorMessage;
        if (body.outputSummary) st.outputSummary = body.outputSummary;
        if (body.scopeSessionId) st.scopeSessionId = body.scopeSessionId;
        if (body.durationMs) st.durationMs = body.durationMs;
        if (body.markEnded) st.endedAt = new Date().toISOString();
      }
      return {};
    },
    async maybeWakeDelegation(id) {
      const d = state.delegations[id];
      if (!d || d.cancelRequested || d.status === "cancelled") return { enqueued: false, reason: "cancelled" };
      const open = (d.steps || []).some((s) => !["completed", "failed", "cancelled"].includes(s.status));
      if (open) return { enqueued: false, reason: "steps_pending" };
      if (["pending", "done", "waking"].includes(d.wakeState)) return { enqueued: false, reason: "already" };
      d.wakeState = "pending";
      d.status = "waking";
      state.wakes.push(id);
      return { enqueued: true };
    },
    async cancelDelegation(id, userId) {
      const d = state.delegations[id];
      if (d.userId !== userId) {
        const err = new Error("forbidden");
        err.status = 403;
        throw err;
      }
      d.cancelRequested = true;
      d.status = "cancelled";
      d.wakeState = "skipped";
      for (const st of d.steps || []) {
        if (st.status === "queued" || st.status === "running") st.status = "cancelled";
      }
      return { delegation: d, scopeSessionIds: (d.steps || []).map((s) => s.scopeSessionId).filter(Boolean) };
    },
  };
}

function baseDelegation(overrides = {}) {
  return {
    id: "dlg_1",
    chainId: "dlg_1",
    userId: "u1",
    coordinatorBotId: "coord",
    originSessionId: "sess_origin",
    originChatId: "chat_origin",
    status: "queued",
    roundNo: 1,
    maxRounds: 6,
    cancelRequested: false,
    wakeState: "none",
    steps: [
      { id: "s1", seq: 1, targetBotId: "b1", targetBotName: "甲", role: "executor", status: "queued", taskText: "做A" },
      { id: "s2", seq: 2, targetBotId: "b2", targetBotName: "乙", role: "executor", status: "queued", taskText: "做B" },
    ],
    ...overrides,
  };
}

test("missing user context fails delegation instead of staying running", async () => {
  const db = memoryDb({ delegations: { dlg_1: baseDelegation() }, wakes: [] });
  const runner = new DelegationRunner({
    db,
    resolveUser: async () => null,
    assertBotVisible: async () => ({}),
    runBotTurn: async () => "ok",
    abortScopedChat: async () => undefined,
  });
  await runner.handleStep({ payload: { delegation_id: "dlg_1", step_id: "s1", user_id: "u1" }, user_id: "u1" });
  const d = db.state.delegations.dlg_1;
  assert.equal(d.status, "failed");
  assert.match(d.errorMessage, /缺少发起用户上下文/);
  assert.equal(d.steps[0].status, "failed");
  assert.ok(d.steps[0].endedAt);
  assert.equal(db.state.wakes.length, 0);
});

test("invisible target fails the step and parallel completion enqueues one wake", async () => {
  const db = memoryDb({ delegations: { dlg_1: baseDelegation() }, wakes: [] });
  const runner = new DelegationRunner({
    db,
    resolveUser: async () => ({ id: "u1", token: "t" }),
    assertBotVisible: async (_u, botId) => {
      if (botId === "b2") {
        const err = new Error("Bot 不可见或无访问权限：b2");
        err.status = 403;
        throw err;
      }
      return { id: botId };
    },
    runBotTurn: async (_u, botId, _text, scope) => {
      assert.match(scope, /^deleg:dlg_1:s/);
      return botId + " 完成";
    },
    abortScopedChat: async () => undefined,
    lookupScopeSession: () => ({ runtimeSessionId: "sess_scope" }),
  });
  await runner.handleStep({ payload: { delegation_id: "dlg_1", step_id: "s1", user_id: "u1" } });
  assert.equal(db.state.wakes.length, 0);
  await runner.handleStep({ payload: { delegation_id: "dlg_1", step_id: "s2", user_id: "u1" } });
  assert.equal(db.state.delegations.dlg_1.steps[1].status, "failed");
  assert.deepEqual(db.state.wakes, ["dlg_1"]);
});

test("busy origin session asks queue to retry and cancel prevents wake", async () => {
  const db = memoryDb({ delegations: { dlg_1: baseDelegation({ status: "waking", wakeState: "pending" }) }, wakes: [] });
  let calls = 0;
  const runner = new DelegationRunner({
    db,
    resolveUser: async () => ({ id: "u1", token: "t" }),
    assertBotVisible: async () => ({}),
    runBotTurn: async () => "ok",
    abortScopedChat: async () => undefined,
    sendOriginTurn: async () => {
      calls += 1;
      const err = new Error("conversation turn conflict");
      err.status = 409;
      throw err;
    },
  });
  await assert.rejects(() => runner.handleWake({ payload: { delegation_id: "dlg_1" } }), /managed session is busy/);
  assert.equal(calls, 1);
  assert.notEqual(db.state.delegations.dlg_1.wakeState, "done");

  await runner.cancelForUser({ id: "u1" }, "dlg_1");
  await runner.handleWake({ payload: { delegation_id: "dlg_1" } });
  assert.equal(calls, 1);
  assert.equal(db.state.delegations.dlg_1.status, "cancelled");
  assert.equal(db.state.delegations.dlg_1.wakeState, "skipped");
});

test("internal wake prefix is hidden from 1:1 messages", () => {
  assert.equal(isInternalTurn("[DELEGATION_WAKE]\nchainId=x"), true);
  const messages = eventsToMessages([
    { seq: 1, eventType: "user.message", content: "请协作" },
    { seq: 2, eventType: "agent.message", content: "已安排后台协作" },
    { seq: 3, eventType: "session.status_idle" },
    { seq: 4, eventType: "user.message", content: "[DELEGATION_WAKE]\n结果" },
    { seq: 5, eventType: "agent.message", content: "汇总完成" },
    { seq: 6, eventType: "session.status_idle" },
  ]);
  const texts = messages.map((m) => (m.content || []).map((b) => b.text || "").join(""));
  assert.equal(texts.some((t) => t.includes(WAKE_PREFIX)), false);
  assert.equal(texts.some((t) => t.includes("汇总完成")), true);
});
