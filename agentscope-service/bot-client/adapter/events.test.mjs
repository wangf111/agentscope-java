import test from "node:test";
import assert from "node:assert/strict";
import {
  createStreamTranslator,
  eventsToMessages,
  isRunning,
  lastAssistantText,
  redactToolInput,
} from "./events.mjs";

const sample = [
  { id: 1, seq: 1, eventType: "user.message", content: "你好", occurredAt: "t1" },
  { id: 2, seq: 2, eventType: "session.status_running" },
  { id: 3, seq: 3, eventType: "agent.thinking", content: "先想" },
  { id: 4, seq: 4, eventType: "agent.thinking", content: "先想一下" },
  { id: 5, seq: 5, eventType: "agent.tool_use", toolName: "search" },
  { id: 6, seq: 6, eventType: "agent.tool_result", content: "ok" },
  { id: 7, seq: 7, eventType: "agent.message", content: "你好，我是助手", occurredAt: "t2" },
  { id: 8, seq: 8, eventType: "session.status_idle" },
];

test("maps Java events into bot chat messages", () => {
  const messages = eventsToMessages(sample);
  assert.equal(messages.length, 2);
  assert.equal(messages[0].role, "user");
  assert.equal(messages[0].content[0].text, "你好");
  assert.equal(messages[1].role, "assistant");
  assert.equal(messages[1].content[0].thinking, "先想一下");
  assert.equal(messages[1].content[1].text, "你好，我是助手");
  assert.equal(lastAssistantText(sample), "你好，我是助手");
  assert.equal(isRunning(sample), false);
  assert.equal(isRunning(sample.slice(0, 4)), true);
});

test("translates Java stream events into original bot SSE types", () => {
  const translator = createStreamTranslator();
  const types = sample.flatMap((event) => translator.translate(event).map((item) => item.type));
  assert.deepEqual(types, [
    "REPLY_START",
    "THINKING_BLOCK_DELTA",
    "THINKING_BLOCK_DELTA",
    "TOOL_CALL_START",
    "TOOL_RESULT_END",
    "TEXT_BLOCK_DELTA",
    "REPLY_END",
  ]);
});

test("keeps interrupted thinking visible when generation stops before a reply", () => {
  const messages = eventsToMessages([
    { id: 1, seq: 1, eventType: "user.message", content: "请慢慢写一篇说明", occurredAt: "t1" },
    { id: 2, seq: 2, eventType: "session.status_running" },
    { id: 3, seq: 3, eventType: "agent.thinking", content: "先列提纲" },
    { id: 4, seq: 4, eventType: "session.interrupted" },
    { id: 5, seq: 5, eventType: "agent.thinking", content: "中断后还在想" },
    { id: 6, seq: 6, eventType: "session.status_idle" },
    { id: 7, seq: 7, eventType: "session.interrupted" },
  ]);
  assert.equal(messages.length, 2);
  assert.equal(messages[1].role, "assistant");
  assert.equal(messages[1].content[0].thinking, "先列提纲");
  assert.equal(messages[1].content.at(-1).text, "已停止生成");
});

test("keeps tool calls on assistant messages for MCP App hosting", () => {
  const messages = eventsToMessages([
    { id: 1, seq: 1, eventType: "user.message", content: "打开开票表", occurredAt: "t1" },
    {
      id: 2,
      seq: 2,
      eventType: "agent.tool_use",
      toolName: "bgi__data_show_contract_oa_invoice_create",
      toolInput: { _confirm: true },
    },
    {
      id: 3,
      seq: 3,
      eventType: "agent.tool_result",
      toolName: "bgi__data_show_contract_oa_invoice_create",
      toolOutput: "{\"ok\":true}",
    },
    { id: 4, seq: 4, eventType: "agent.message", content: "表单已打开", occurredAt: "t2" },
    { id: 5, seq: 5, eventType: "session.status_idle" },
  ]);
  const tool = messages[1].content.find((block) => block.type === "tool");
  assert.equal(tool.toolName, "bgi__data_show_contract_oa_invoice_create");
  assert.deepEqual(tool.toolInput, { _confirm: true });
  assert.equal(tool.toolOutput, "{\"ok\":true}");
});

test("hides group and thread turns that reused the private bot session", () => {
  const messages = eventsToMessages([
    { id: 1, seq: 1, eventType: "user.message", content: "私聊问题", occurredAt: "t1" },
    { id: 2, seq: 2, eventType: "agent.message", content: "私聊回答", occurredAt: "t2" },
    { id: 3, seq: 3, eventType: "session.status_idle" },
    {
      id: 4,
      seq: 4,
      eventType: "user.message",
      content: "你正在工作群「工作群」。\n最近消息：\nadmin: hi\n\n请回复这条消息：\nhi",
      occurredAt: "t3",
    },
    { id: 5, seq: 5, eventType: "agent.message", content: "群聊回复", occurredAt: "t4" },
    { id: 6, seq: 6, eventType: "session.status_idle" },
    {
      id: 7,
      seq: 7,
      eventType: "user.message",
      content: "沟通规则：始终先给结论\n\n请互相介绍并同步当前任务。",
      occurredAt: "t5",
    },
    { id: 8, seq: 8, eventType: "agent.message", content: "互聊回复", occurredAt: "t6" },
    { id: 9, seq: 9, eventType: "session.status_idle" },
    { id: 10, seq: 10, eventType: "user.message", content: "继续私聊", occurredAt: "t7" },
    { id: 11, seq: 11, eventType: "agent.message", content: "继续回答", occurredAt: "t8" },
    { id: 12, seq: 12, eventType: "session.status_idle" },
  ]);
  assert.deepEqual(
    messages.map((item) => item.content.map((block) => block.text || "").join("")),
    ["私聊问题", "私聊回答", "继续私聊", "继续回答"],
  );
  assert.equal(
    lastAssistantText(
      [
        {
          id: 1,
          seq: 1,
          eventType: "user.message",
          content: "你正在工作群「工作群」。\n请回复这条消息：\nhi",
        },
        { id: 2, seq: 2, eventType: "agent.message", content: "隔离自测" },
        { id: 3, seq: 3, eventType: "session.status_idle" },
      ],
      { includeInternal: true },
    ),
    "隔离自测",
  );
});

test("redacts sensitive fields in tool confirmation inputs", () => {
  const redacted = redactToolInput({
    topic: "travel",
    api_key: "sk-live-secret",
    nested: {
      Authorization: "Bearer super-secret",
      accessToken: "tok-123",
      password: "pw",
      safe: "visible",
    },
  });
  assert.equal(redacted.topic, "travel");
  assert.equal(redacted.api_key, "********");
  assert.equal(redacted.nested.Authorization, "********");
  assert.equal(redacted.nested.accessToken, "********");
  assert.equal(redacted.nested.password, "********");
  assert.equal(redacted.nested.safe, "visible");
});

test("maps session.requires_action and user.tool_confirmation in history and SSE stream", () => {
  const raw = [
    { id: 1, seq: 1, eventType: "user.message", content: "查一下差旅制度", occurredAt: "t1" },
    { id: 2, seq: 2, eventType: "session.status_running" },
    {
      id: 3,
      seq: 3,
      eventType: "session.requires_action",
      toolName: "live-demo-policy__get_company_policy",
      toolInput: { topic: "travel", api_key: "sk-should-hide", token: "tok-hide" },
      frameworkMeta: JSON.stringify({ kind: "tool_confirmation", toolUseId: "call-101" }),
    },
  ];

  // Pending state while waiting for user decision
  assert.equal(isRunning(raw), true);
  const pendingMessages = eventsToMessages(raw);
  const pendingCard = pendingMessages[1].content.find((b) => b.type === "tool_confirmation");
  assert.equal(pendingCard.toolUseId, "call-101");
  assert.equal(pendingCard.toolName, "live-demo-policy__get_company_policy");
  assert.equal(pendingCard.status, "pending");
  assert.equal(pendingCard.toolInput.topic, "travel");
  assert.equal(pendingCard.toolInput.api_key, "********");
  assert.equal(pendingCard.toolInput.token, "********");

  // Approved state
  const approvedRaw = [
    ...raw,
    {
      id: 4,
      seq: 4,
      eventType: "user.tool_confirmation",
      frameworkMeta: JSON.stringify({ toolUseId: "call-101", allow: true }),
    },
    { id: 5, seq: 5, eventType: "agent.message", content: "差旅标准为每天 500 元", occurredAt: "t2" },
    { id: 6, seq: 6, eventType: "session.status_idle" },
  ];
  const approvedMessages = eventsToMessages(approvedRaw);
  const approvedCard = approvedMessages[1].content.find((b) => b.type === "tool_confirmation");
  assert.equal(approvedCard.status, "approved");

  // Rejected state
  const rejectedRaw = [
    ...raw,
    {
      id: 4,
      seq: 4,
      eventType: "user.tool_confirmation",
      payload: { tool_use_id: "call-101", allow: false, denyMessage: "用户终止了该工具调用" },
    },
    { id: 5, seq: 5, eventType: "agent.message", content: "好的，已取消该工具调用。", occurredAt: "t2" },
    { id: 6, seq: 6, eventType: "session.status_idle" },
  ];
  const rejectedMessages = eventsToMessages(rejectedRaw);
  const rejectedCard = rejectedMessages[1].content.find((b) => b.type === "tool_confirmation");
  assert.equal(rejectedCard.status, "rejected");
  assert.equal(rejectedCard.denyMessage, "用户终止了该工具调用");

  // Stream translator
  const translator = createStreamTranslator();
  const streamEvents = approvedRaw.flatMap((ev) => translator.translate(ev));
  const reqEv = streamEvents.find((ev) => ev.type === "tool_confirmation_required");
  assert.equal(reqEv.toolUseId, "call-101");
  assert.equal(reqEv.toolInput.api_key, "********");
  const resEv = streamEvents.find((ev) => ev.type === "tool_confirmation_resolved");
  assert.equal(resEv.toolUseId, "call-101");
  assert.equal(resEv.allow, true);
});
