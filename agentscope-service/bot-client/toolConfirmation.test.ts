import test from "node:test";
import assert from "node:assert/strict";
import {
  DEFAULT_ABORTED_CONFIRMATION_MESSAGE,
  abortPendingConfirmations,
  abortPendingConfirmationsInMessages,
  applyAbortedConfirmationIdsToMessages,
  collectPendingConfirmationIds,
  type ToolConfirmationBlock,
} from "./src/toolConfirmation.ts";

test("abortPendingConfirmations marks pending cards aborted and preserves approved/rejected", () => {
  const input: ToolConfirmationBlock[] = [
    { type: "tool_confirmation", toolUseId: "tu-1", toolName: "conn__read", status: "pending" },
    { type: "tool_confirmation", toolUseId: "tu-2", toolName: "conn__write", status: "approved" },
    {
      type: "tool_confirmation",
      toolUseId: "tu-3",
      toolName: "conn__delete",
      status: "rejected",
      denyMessage: "用户终止了该工具调用",
    },
  ];
  const out = abortPendingConfirmations(input);
  assert.equal(out[0].status, "aborted");
  assert.equal(out[0].denyMessage, DEFAULT_ABORTED_CONFIRMATION_MESSAGE);
  assert.equal(out[1].status, "approved");
  assert.equal(out[2].status, "rejected");
  assert.equal(out[2].denyMessage, "用户终止了该工具调用");
});

test("abortPendingConfirmationsInMessages updates only pending tool_confirmation blocks", () => {
  const messages = [
    { id: "m1", role: "user", content: "hi" },
    {
      id: "m2",
      role: "assistant",
      content: [
        { type: "text", text: "请确认调用" },
        { type: "tool_confirmation", toolUseId: "tu-pending", toolName: "demo__run", status: "pending" },
        { type: "tool_confirmation", toolUseId: "tu-ok", toolName: "demo__ok", status: "approved" },
        { type: "tool_confirmation", toolUseId: "tu-no", toolName: "demo__no", status: "rejected", denyMessage: "拒绝" },
      ],
    },
  ];
  const ids = collectPendingConfirmationIds([], messages);
  assert.deepEqual(ids, ["tu-pending"]);

  const out = abortPendingConfirmationsInMessages(messages);
  assert.equal(out[0], messages[0]);
  const blocks = out[1].content as any[];
  assert.equal(blocks[0].type, "text");
  assert.equal(blocks[1].status, "aborted");
  assert.equal(blocks[1].denyMessage, DEFAULT_ABORTED_CONFIRMATION_MESSAGE);
  assert.equal(blocks[2].status, "approved");
  assert.equal(blocks[3].status, "rejected");
  assert.equal(blocks[3].denyMessage, "拒绝");
});

test("applyAbortedConfirmationIdsToMessages prevents server polls from resurrecting aborted pending cards", () => {
  const polledMessages = [
    {
      id: "m2",
      role: "assistant",
      content: [
        { type: "tool_confirmation", toolUseId: "tu-aborted", toolName: "demo__a", status: "pending" },
        { type: "tool_confirmation", toolUseId: "tu-new", toolName: "demo__b", status: "pending" },
      ],
    },
  ];
  const out = applyAbortedConfirmationIdsToMessages(polledMessages, new Set(["tu-aborted"]));
  const blocks = out[0].content as any[];
  assert.equal(blocks[0].status, "aborted");
  assert.equal(blocks[1].status, "pending");
});
