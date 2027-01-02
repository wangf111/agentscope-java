import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import {
  applyToolCallStart,
  applyToolResultEnd,
  mergeToolSteps,
  redactToolText,
  toolStepsFromContent,
  toolStepsFromDelegationEvents,
} from "./src/toolSteps.ts";
import {
  deriveTurnPhaseLabel,
  filterChildDelegations,
  shouldShowOptimisticUserMessage,
} from "./src/chatTurnState.ts";
import { eventsToMessages } from "./src/javaChat.ts";

test("Issue 4: preserves full raw multi-line test output (>600 chars) and redacts only credentials", () => {
  const longOutput = [
    "============================= test session starts ==============================",
    ...Array.from({ length: 30 }, (_, i) => `tests/test_sample.py::test_case_${i + 1} PASSED`),
    "Authorization: Bearer sk-demo-secret-1234567890",
    "api_key=demo_secret_key_999 pm_pat_abcdef123456",
    "Ran 30 tests in 0.672s",
    "OK",
  ].join("\n");
  assert.ok(longOutput.length > 900);

  const steps = toolStepsFromContent([
    {
      type: "tool",
      toolUseId: "tu-1",
      toolName: "execute",
      toolInput: { command: "pytest -v" },
      toolOutput: longOutput,
      status: "done",
    },
  ]);
  assert.equal(steps.length, 1);
  assert.ok(steps[0].toolOutputPreview.includes("Ran 30 tests in 0.672s"));
  assert.ok(steps[0].toolOutputPreview.includes("OK"));
  assert.equal(steps[0].toolOutputPreview.includes("sk-demo-secret-1234567890"), false);
  assert.equal(steps[0].toolOutputPreview.includes("demo_secret_key_999"), false);
  assert.equal(steps[0].toolOutputPreview.includes("pm_pat_abcdef123456"), false);
  assert.ok(steps[0].toolOutputPreview.includes("Bearer ********"));
  assert.ok(steps[0].toolOutputPreview.includes("pm_pat_********"));

  // JSON tool output is NOT rewritten into "操作已完成" or summary prose
  const jsonSteps = toolStepsFromContent([
    {
      type: "tool",
      toolUseId: "tu-2",
      toolName: "execute",
      toolOutput: JSON.stringify({ exitCode: 0, stdout: "Ran 32 tests OK", summary: "done" }),
      status: "done",
    },
  ]);
  assert.ok(jsonSteps[0].toolOutputPreview.includes("Ran 32 tests OK"));
  assert.notEqual(jsonSteps[0].toolOutputPreview.trim(), "done");
  assert.equal(redactToolText("token=secret123"), "token=********");
});

test("Issue 1: converts delegation toolEvents to ToolSteps with real duration, error status, and merges live+persisted", () => {
  const steps = toolStepsFromDelegationEvents([
    {
      seq: 1,
      eventType: "agent.tool_use",
      toolName: "execute",
      toolInput: { command: "pytest" },
      frameworkMeta: { toolUseId: "c1" },
      occurredAt: "2027-01-02T01:00:00.000Z",
    },
    {
      seq: 2,
      eventType: "agent.tool_result",
      toolName: "execute",
      toolOutput: "1 failed",
      frameworkMeta: { toolUseId: "c1", state: "FAILED", truncated: true },
      occurredAt: "2027-01-02T01:00:01.500Z",
    },
  ]);
  assert.equal(steps.length, 1);
  assert.equal(steps[0].status, "error");
  assert.equal(steps[0].durationMs, 1500);
  assert.equal(steps[0].truncated, true);
  assert.equal(steps[0].toolOutputPreview, "1 failed");

  // Orphan tool result is preserved instead of dropped
  const orphan = applyToolResultEnd([], { toolUseId: "orphan-1", toolName: "execute", toolOutput: "ok", status: "done" });
  assert.equal(orphan.length, 1);
  assert.equal(orphan[0].toolOutputPreview, "ok");

  // Merge persisted + live keeps earlier persisted step and updates matching running step
  const persisted = toolStepsFromContent([
    { type: "tool", toolUseId: "t1", toolName: "read_file", toolOutput: "a", status: "done" },
    { type: "tool", toolUseId: "t2", toolName: "execute", status: "running" },
  ]);
  const live = applyToolCallStart([], { toolUseId: "t2", name: "execute" });
  const merged = mergeToolSteps(persisted, applyToolResultEnd(live, { toolUseId: "t2", toolOutput: "done", status: "done" }));
  assert.equal(merged.length, 2);
  assert.equal(merged[0].toolUseId, "t1");
  assert.equal(merged[1].status, "done");
});

test("Issue 3: filters child delegations for delegated child Bot and excludes coordinator", () => {
  const records = [
    {
      id: "dlg-1",
      chainId: "dlg-1",
      coordinatorBotId: "bot-coord",
      status: "completed",
      roundNo: 1,
      maxRounds: 6,
      steps: [
        { id: "s1", targetBotId: "bot-qa", status: "completed", taskText: "跑单测" },
      ],
    },
  ];
  assert.equal(filterChildDelegations(records, "bot-coord").length, 0);
  const child = filterChildDelegations(records, "bot-qa");
  assert.equal(child.length, 1);
  assert.equal(child[0].steps[0].id, "s1");
  assert.equal(filterChildDelegations(records, "bot-empty").length, 0);
});

test("Issue 5: accurate turn phase labels and optimistic user message deduplication", () => {
  assert.equal(
    deriveTurnPhaseLabel({ sending: true, running: true, hasPendingConfirmation: false, hasRunningTool: false, hasText: false, hasThinking: false }),
    "发送中…",
  );
  assert.equal(
    deriveTurnPhaseLabel({ sending: false, running: true, hasPendingConfirmation: false, hasRunningTool: true, hasText: false, hasThinking: true }),
    "执行工具中…",
  );
  assert.equal(
    deriveTurnPhaseLabel({ sending: false, running: true, hasPendingConfirmation: false, hasRunningTool: false, hasText: true, hasThinking: true }),
    "回复中…",
  );
  assert.equal(
    deriveTurnPhaseLabel({ sending: false, running: true, hasPendingConfirmation: true, hasRunningTool: true, hasText: false, hasThinking: false }),
    "等待确认",
  );

  const opt = { id: "opt-1", text: "你好", files: [], created_at: "2027-01-02T01:00:00Z" };
  const baseline = new Set(["m1"]);
  assert.equal(shouldShowOptimisticUserMessage(opt, [{ id: "m1", role: "user" }], baseline), true);
  assert.equal(shouldShowOptimisticUserMessage(opt, [{ id: "m1", role: "user" }, { id: "m2", role: "user" }], baseline), false);
});

test("Issue 5 & 6: javaChat preserves tool error state and api.ts uses per-stream translator + SSE cursor", () => {
  const msgs = eventsToMessages([
    { id: "e1", seq: 1, eventType: "user.message", content: "run test", occurredAt: "2027-01-02T01:00:00Z" },
    { id: "e2", seq: 2, eventType: "agent.tool_use", toolName: "execute", frameworkMeta: { toolUseId: "x1" }, occurredAt: "2027-01-02T01:00:01Z" },
    { id: "e3", seq: 3, eventType: "agent.tool_result", toolName: "execute", toolOutput: "boom", frameworkMeta: { toolUseId: "x1", state: "ERROR", truncated: true }, occurredAt: "2027-01-02T01:00:02Z" },
  ]);
  const tool = msgs[1].content.find((b: any) => b.type === "tool");
  assert.equal(tool.status, "error");
  assert.equal(tool.durationMs, 1000);
  assert.equal(tool.truncated, true);

  const apiSrc = fs.readFileSync(new URL("./src/api.ts", import.meta.url), "utf8");
  assert.equal(apiSrc.includes("__plazaStreamTranslator"), false);
  assert.match(apiSrc, /after=\$\{safeAfter\}/);
  assert.match(apiSrc, /include_events=1/);
});
