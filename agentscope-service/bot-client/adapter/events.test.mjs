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

test("hides persona setup prefix from displayed user messages", () => {
  const messages = eventsToMessages([
    {
      id: 1,
      seq: 1,
      eventType: "user.message",
      content: "[[BOT_PERSONA_SETUP]]\n内部引导\n\n[用户消息]\n你好",
      occurredAt: "t1",
    },
  ]);
  assert.equal(messages[0].content[0].text, "你好");
});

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

// ---------------------------------------------------------------------------
// P2：工具调用步骤（历史 + 流式）、保守错误识别、脱敏与耗时
// ---------------------------------------------------------------------------
import { isToolResultError, redactToolOutput, toolOutputPreview } from "./events.mjs";

const toolTurn = (resultExtra = {}, useExtra = {}) => [
  { id: 1, seq: 1, eventType: "user.message", content: "查资料", occurredAt: "2026-12-28T08:00:00.000Z" },
  {
    id: 2,
    seq: 2,
    eventType: "agent.tool_use",
    toolName: "web_search",
    toolInput: { q: "差旅", api_key: "sk-secret-1" },
    occurredAt: "2026-12-28T08:00:01.000Z",
    frameworkMeta: JSON.stringify({ toolUseId: "call-1" }),
    ...useExtra,
  },
  {
    id: 3,
    seq: 3,
    eventType: "agent.tool_result",
    toolName: "web_search",
    toolOutput: '{"ok":true,"token":"tok-secret","items":3}',
    occurredAt: "2026-12-28T08:00:02.400Z",
    frameworkMeta: JSON.stringify({ toolUseId: "call-1" }),
    ...resultExtra,
  },
  { id: 4, seq: 4, eventType: "agent.message", content: "已查到", occurredAt: "2026-12-28T08:00:03.000Z" },
  { id: 5, seq: 5, eventType: "session.status_idle" },
];

test("P2 history: tool_use/tool_result carry step status, redacted output and real duration", () => {
  const tool = eventsToMessages(toolTurn())[1].content.find((b) => b.type === "tool");
  assert.equal(tool.toolUseId, "call-1");
  assert.equal(tool.toolName, "web_search");
  assert.equal(tool.toolInput.api_key, "********");
  assert.equal(tool.status, "done");
  assert.equal(tool.toolOutput, '{"ok":true,"token":"********","items":3}');
  assert.ok(tool.toolOutputPreview.includes("********"));
  assert.ok(!JSON.stringify(tool).includes("tok-secret"));
  assert.ok(!JSON.stringify(tool).includes("sk-secret-1"));
  assert.equal(tool.durationMs, 1400);
});

test("P2 history: structured failure signals mark the step as error", () => {
  const cases = [
    { toolOutput: '{"ok":false}' },
    { toolOutput: '{"error":"boom"}' },
    { toolOutput: "x", frameworkMeta: JSON.stringify({ toolUseId: "call-1", isError: true }) },
    { toolOutput: "x", frameworkMeta: JSON.stringify({ toolUseId: "call-1", state: "DENIED" }) },
    { toolOutput: "x", status: "FAILED" },
  ];
  for (const extra of cases) {
    const tool = eventsToMessages(toolTurn(extra))[1].content.find((b) => b.type === "tool");
    assert.equal(tool.status, "error", JSON.stringify(extra));
  }
});

test("P2 conservative error detection: plain text mentioning error/失败 is not treated as failure", () => {
  assert.equal(isToolResultError({}, {}, "no error found, 失败次数为 0"), false);
  assert.equal(isToolResultError({}, {}, '{"ok":true,"error":""}'), false);
  assert.equal(isToolResultError({}, {}, '{"error":false}'), false);
  const tool = eventsToMessages(toolTurn({ toolOutput: "查询完成，没有 error，失败 0 次" }))[1].content.find((b) => b.type === "tool");
  assert.equal(tool.status, "done");
});

test("P2 duration is null when timestamps are missing or invalid (never fabricated)", () => {
  const noTs = toolTurn({ occurredAt: undefined }, { occurredAt: undefined });
  const tool = eventsToMessages(noTs)[1].content.find((b) => b.type === "tool");
  assert.equal(tool.durationMs, null);
  const badTs = toolTurn({}, { occurredAt: "t1" });
  assert.equal(eventsToMessages(badTs)[1].content.find((b) => b.type === "tool").durationMs, null);
});

test("P2 history: unfinished running tools settle to error on interrupt/status_error and done on idle", () => {
  const base = [
    { id: 1, seq: 1, eventType: "user.message", content: "跑一下" },
    { id: 2, seq: 2, eventType: "agent.tool_use", toolName: "shell", toolInput: {} },
  ];
  const interrupted = eventsToMessages([...base, { id: 3, seq: 3, eventType: "session.interrupted" }]);
  assert.equal(interrupted[1].content.find((b) => b.type === "tool").status, "error");
  const errored = eventsToMessages([...base, { id: 3, seq: 3, eventType: "session.status_error" }]);
  assert.equal(errored[1].content.find((b) => b.type === "tool").status, "error");
  const idle = eventsToMessages([...base, { id: 3, seq: 3, eventType: "session.status_idle" }]);
  assert.equal(idle[1].content.find((b) => b.type === "tool").status, "done");
  const running = eventsToMessages(base);
  assert.equal(running[1].content.find((b) => b.type === "tool").status, "running");
});

test("P2 history: tool_result matches by toolUseId before toolName", () => {
  const messages = eventsToMessages([
    { id: 1, seq: 1, eventType: "user.message", content: "并行" },
    { id: 2, seq: 2, eventType: "agent.tool_use", toolName: "search", frameworkMeta: { toolUseId: "a" } },
    { id: 3, seq: 3, eventType: "agent.tool_use", toolName: "search", frameworkMeta: { toolUseId: "b" } },
    { id: 4, seq: 4, eventType: "agent.tool_result", toolName: "search", toolOutput: "first", frameworkMeta: { toolUseId: "a" } },
    { id: 5, seq: 5, eventType: "session.status_idle" },
  ]);
  const tools = messages[1].content.filter((b) => b.type === "tool");
  assert.equal(tools[0].toolOutput, "first");
  assert.equal(tools[0].status, "done");
  assert.equal(tools[1].toolOutput, undefined);
});

test("P2 stream: TOOL_CALL_START / TOOL_RESULT_END carry step fields with redaction", () => {
  const translator = createStreamTranslator();
  const out = toolTurn({ toolOutput: '{"ok":false,"password":"pw-1"}' }).flatMap((e) => translator.translate(e));
  const start = out.find((e) => e.type === "TOOL_CALL_START");
  assert.equal(start.tool_call_name, "web_search");
  assert.equal(start.name, "web_search");
  assert.equal(start.toolUseId, "call-1");
  assert.equal(start.toolInput.api_key, "********");
  assert.equal(start.startedAt, "2026-12-28T08:00:01.000Z");
  const end = out.find((e) => e.type === "TOOL_RESULT_END");
  assert.equal(end.toolUseId, "call-1");
  assert.equal(end.toolName, "web_search");
  assert.equal(end.status, "error");
  assert.equal(end.durationMs, 1400);
  assert.ok(!JSON.stringify(end).includes("pw-1"));
});

test("P2 stream: interrupted turn closes running tool steps as error before REPLY_END", () => {
  const translator = createStreamTranslator();
  const out = [
    { eventType: "session.status_running" },
    { eventType: "agent.tool_use", toolName: "shell" },
    { eventType: "session.interrupted" },
  ].flatMap((e) => translator.translate(e));
  assert.deepEqual(out.map((e) => e.type), ["REPLY_START", "TOOL_CALL_START", "TOOL_RESULT_END", "REPLY_END"]);
  assert.equal(out[2].status, "error");
});

test("P2 redaction: output masks sensitive keys, JSON strings, Bearer and key=value text, and truncates", () => {
  assert.deepEqual(redactToolOutput({ Authorization: "Bearer x", nested: { cookie: "c", ok: 1 } }), {
    Authorization: "********",
    nested: { cookie: "********", ok: 1 },
  });
  assert.equal(redactToolOutput('{"private_key":"abc","n":1}'), '{"private_key":"********","n":1}');
  const text = redactToolOutput("header Bearer abcdef123456 then token=zzz999 and \"api_key\":\"sk-xyz\"");
  assert.ok(!text.includes("abcdef123456"), text);
  assert.ok(!text.includes("zzz999"), text);
  assert.ok(!text.includes("sk-xyz"), text);
  const long = toolOutputPreview("a".repeat(2000));
  assert.ok(long.length <= 601, String(long.length));
  const longSecret = redactToolOutput("password=" + "s".repeat(1000));
  assert.ok(!longSecret.includes("ssss"));
  assert.ok(redactToolOutput("b".repeat(1000)).length <= 401);
});

test("P0-01: session.error terminates running state and produces readable Chinese error block + TURN_ERROR stream event", () => {
  const evs = [
    { id: "1", eventType: "user.message", content: "你好" },
    { id: "2", eventType: "session.run_started" },
    {
      id: "3",
      eventType: "session.error",
      payload: {
        error: {
          code: "turn_failed",
          error_category: "auth",
          user_message: "模型鉴权失败（401），请检查模型 API Key 配置或切换其他可用模型后重试。",
          retryable: true,
        },
      },
    },
  ];
  assert.equal(isRunning(evs), false);
  const msgs = eventsToMessages(evs);
  assert.equal(msgs.length, 2);
  const errBlock = msgs[1].content.find((b) => b.type === "error");
  assert.ok(errBlock, "expected error block in assistant message");
  assert.equal(errBlock.category, "auth");
  assert.equal(errBlock.retryable, true);
  assert.match(errBlock.message, /401/);

  const tr = createStreamTranslator();
  tr.translate(evs[1]);
  const out = tr.translate(evs[2]);
  assert.ok(out.some((e) => e.type === "TURN_ERROR" && e.category === "auth"));
  assert.ok(out.some((e) => e.type === "REPLY_END"));
});
