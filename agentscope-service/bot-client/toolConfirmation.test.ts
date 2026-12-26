import test from "node:test";
import assert from "node:assert/strict";
import {
  DEFAULT_ABORTED_CONFIRMATION_MESSAGE,
  DEFAULT_REJECT_CONFIRMATION_MESSAGE,
  abortPendingConfirmations,
  abortPendingConfirmationsInMessages,
  applyAbortedConfirmationIdsToMessages,
  buildConfirmationSummary,
  clampConfirmationPageIndex,
  collectPendingConfirmationIds,
  collectPendingConfirmations,
  formatOtherNoteDenyMessage,
  formatToolInputPreview,
  isEditableTarget,
  resolveConfirmationOptions,
  stepConfirmationPageIndex,
  toFloatingQuestionItem,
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

test("buildConfirmationSummary builds readable Chinese summary and masks sensitive fields", () => {
  const item = {
    toolName: "dingtalk-oa__approve_process",
    toolInput: {
      title: "Q4 采购预算审批",
      processInstanceId: "PROC-2026-8841",
      apiKey: "sk-live-secret-999",
      access_token: "tok-xyz",
    },
  };
  const summary = buildConfirmationSummary(item);
  assert.match(summary.title, /审批通过/);
  assert.match(summary.title, /Q4 采购预算审批/);
  assert.match(summary.riskHint, /dingtalk oa/i);
  assert.match(summary.riskHint, /可能改变真实状态/);
  assert.doesNotMatch(summary.title, /sk-live-secret-999/);
  assert.doesNotMatch(summary.riskHint, /tok-xyz/);

  const preview = formatToolInputPreview(item.toolInput);
  assert.match(preview, /"apiKey": "\*\*\*\*\*\*\*\*"/);
  assert.match(preview, /"access_token": "\*\*\*\*\*\*\*\*"/);
  assert.doesNotMatch(preview, /sk-live-secret-999/);
  assert.doesNotMatch(preview, /tok-xyz/);
});

test("buildConfirmationSummary uses read-only hint for query tools and supports explicit confirmTitle", () => {
  const querySummary = buildConfirmationSummary({
    toolName: "erp__query_inventory",
    toolInput: { query: "测序试剂盒" },
  });
  assert.match(querySummary.title, /查询/);
  assert.match(querySummary.title, /测序试剂盒/);
  assert.match(querySummary.riskHint, /获取外部数据/);

  const explicitSummary = buildConfirmationSummary({
    toolName: "hr__submit_leave",
    toolInput: { confirmTitle: "确认提交 2026 年假申请？" },
  });
  assert.equal(explicitSummary.title, "确认提交 2026 年假申请？");
});

test("formatOtherNoteDenyMessage formats trimmed note with prefix and rejects empty", () => {
  assert.equal(formatOtherNoteDenyMessage("  请先把金额改成 5000 元再提交  "), "用户补充意见：请先把金额改成 5000 元再提交");
  assert.equal(formatOtherNoteDenyMessage("   "), "");
  assert.equal(formatOtherNoteDenyMessage(""), "");
});

test("pager helpers enforce safe bounds for < 1/N > navigation", () => {
  assert.equal(clampConfirmationPageIndex(-1, 3), 0);
  assert.equal(clampConfirmationPageIndex(0, 3), 0);
  assert.equal(clampConfirmationPageIndex(5, 3), 2);
  assert.equal(clampConfirmationPageIndex(2, 0), 0);

  assert.equal(stepConfirmationPageIndex(0, -1, 3), 0);
  assert.equal(stepConfirmationPageIndex(0, 1, 3), 1);
  assert.equal(stepConfirmationPageIndex(1, 1, 3), 2);
  assert.equal(stepConfirmationPageIndex(2, 1, 3), 2);
  assert.equal(stepConfirmationPageIndex(0, 1, 1), 0);
});

test("isEditableTarget blocks shortcut keys when focus is inside inputs, textareas, selects, or contenteditable", () => {
  assert.equal(isEditableTarget({ tagName: "INPUT" }), true);
  assert.equal(isEditableTarget({ tagName: "textarea" }), true);
  assert.equal(isEditableTarget({ tagName: "SELECT" }), true);
  assert.equal(isEditableTarget({ tagName: "DIV", isContentEditable: true }), true);
  assert.equal(
    isEditableTarget({
      tagName: "DIV",
      getAttribute: (name: string) => (name === "contenteditable" ? "true" : null),
    }),
    true,
  );
  assert.equal(
    isEditableTarget({
      tagName: "SPAN",
      closest: () => ({ tagName: "DIV" }),
    }),
    true,
  );
  assert.equal(isEditableTarget({ tagName: "BUTTON" }), false);
  assert.equal(isEditableTarget({ tagName: "BODY" }), false);
  assert.equal(isEditableTarget(null), false);
});

test("resolveConfirmationOptions returns default 1 通过 / 2 终止 and supports extensible custom options", () => {
  const defaults = resolveConfirmationOptions({ toolInput: { id: "1" } });
  assert.equal(defaults.length, 2);
  assert.deepEqual(defaults[0], { id: "approve", label: "通过", allow: true });
  assert.deepEqual(defaults[1], {
    id: "reject",
    label: "终止",
    allow: false,
    denyMessage: DEFAULT_REJECT_CONFIRMATION_MESSAGE,
  });

  const custom = resolveConfirmationOptions({
    toolInput: {
      options: [
        { id: "pass", label: "通过", allow: true },
        { id: "return", label: "退回修改", allow: false, denyMessage: "请补充审批附件后重提" },
        { id: "stop", label: "终止", allow: false },
      ],
    },
  });
  assert.equal(custom.length, 3);
  assert.equal(custom[0].allow, true);
  assert.equal(custom[1].label, "退回修改");
  assert.equal(custom[1].allow, false);
  assert.equal(custom[1].denyMessage, "请补充审批附件后重提");
  assert.equal(custom[2].denyMessage, "用户选择了「终止」");
});

test("collectPendingConfirmations deduplicates messages + liveConfirmations and clears after abort", () => {
  const messages = [
    {
      id: "m1",
      role: "assistant",
      content: [
        { type: "tool_confirmation", toolUseId: "tu-1", toolName: "oa__approve", status: "pending" },
        { type: "tool_confirmation", toolUseId: "tu-done", toolName: "oa__read", status: "approved" },
      ],
    },
  ];
  const live: ToolConfirmationBlock[] = [
    { type: "tool_confirmation", toolUseId: "tu-1", toolName: "oa__approve", status: "pending" },
    { type: "tool_confirmation", toolUseId: "tu-2", toolName: "erp__update", status: "pending" },
  ];

  const pending = collectPendingConfirmations(live, messages);
  assert.deepEqual(
    pending.map((item) => item.toolUseId),
    ["tu-1", "tu-2"],
  );

  const abortedLive = abortPendingConfirmations(live);
  const abortedMessages = abortPendingConfirmationsInMessages(messages);
  assert.deepEqual(collectPendingConfirmations(abortedLive, abortedMessages), []);
});

test("toFloatingQuestionItem adapts ToolConfirmationBlock to generic FloatingQuestionItem", () => {
  const { question, optionMap } = toFloatingQuestionItem({
    type: "tool_confirmation",
    toolUseId: "tu-q1",
    toolName: "oa__approve_leave",
    toolInput: { title: "张三请假单", apiKey: "secret-123" },
    status: "pending",
  });
  assert.equal(question.id, "tu-q1");
  assert.match(question.title, /审批通过/);
  assert.match(question.title, /张三请假单/);
  assert.equal(question.allowCustom, true);
  assert.equal(question.customPlaceholder, "其他补充…");
  assert.equal(question.detailTitle, "原始参数详情");
  assert.equal(question.detailBadge, "oa__approve_leave");
  assert.match(question.detailContent || "", /\*\*\*\*\*\*\*\*/);
  assert.doesNotMatch(question.detailContent || "", /secret-123/);
  assert.equal(question.options.length, 2);
  assert.equal(question.options[0].tone, "primary");
  assert.equal(question.options[1].tone, "danger");
  assert.equal(optionMap.get(question.options[0].id)?.allow, true);
  assert.equal(optionMap.get(question.options[1].id)?.allow, false);
});

test("toFloatingQuestionItem maps ask_user_question to dynamic question with allow=false and USER_CHOICE_PREFIX", () => {
  const item: ToolConfirmationBlock = {
    type: "tool_confirmation",
    toolUseId: "tu-dyn-1",
    toolName: "ask_user_question",
    toolInput: {
      title: "请选择本单审批动作",
      description: "请根据预算审核结果决定后续步骤。",
      options: [
        { label: "通过", value: "approve", tone: "primary" },
        { label: "退回", value: "return" },
        { label: "终止", value: "terminate", tone: "danger" },
      ],
    },
    status: "pending",
  };
  const { question, optionMap } = toFloatingQuestionItem(item);
  assert.equal(question.title, "请选择本单审批动作");
  assert.equal(question.options.length, 3);
  assert.equal(question.detailTitle, undefined);
  assert.equal(question.detailBadge, undefined);

  const second = optionMap.get(question.options[1].id);
  assert.equal(second?.allow, false);
  assert.equal(second?.denyMessage, "用户选择：2 退回（value=return）");

  const aborted = abortPendingConfirmations([item]);
  assert.equal(aborted[0].status, "aborted");
});
