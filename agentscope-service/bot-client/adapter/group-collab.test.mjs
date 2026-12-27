import assert from "node:assert/strict";
import test from "node:test";
import {
  findMentionSpans,
  parseBotMentions,
  parseExplicitAssignments,
  formatIntakeNotice,
  buildExecutorPrompt,
  buildIntakePrompt,
  buildConclusionPrompt,
  isIntakeMessage,
  isConclusionMessage,
  isSummaryMessage,
  isTrivialAck,
  groupBotPartitionKey,
} from "./group-collab.mjs";

const members = [
  { member_id: "bot-coord", display_name: "协调官" },
  { member_id: "bot-research", display_name: "调研员" },
  { member_id: "bot-analyst", display_name: "分析师" },
  { member_id: "bot-writer", display_name: "写手" },
];

test("mention boundary: @调研 must not hit 调研员", () => {
  assert.deepEqual(findMentionSpans("请@调研 看一下", "调研员"), []);
  assert.ok(findMentionSpans("请@调研员 看一下", "调研员").length === 1);
  const ids = parseBotMentions("请@调研员 和 @分析师 合作", members);
  assert.deepEqual(ids, ["bot-research", "bot-analyst"]);
});

test("ambiguous multi mention without per-bot tasks", () => {
  const r = parseExplicitAssignments("@调研员 @分析师 一起看看竞品", members);
  assert.equal(r.ok, false);
  assert.equal(r.reason, "ambiguous_multi_mention");
  assert.deepEqual(r.mentionedIds, ["bot-research", "bot-analyst"]);
});

test("explicit line assignments parse", () => {
  const r = parseExplicitAssignments(
    "@调研员 查三家竞品价格\n@分析师 对比优缺点",
    members,
  );
  assert.equal(r.ok, true);
  assert.equal(r.assignments.length, 2);
  assert.equal(r.assignments[0].botId, "bot-research");
  assert.match(r.assignments[0].taskText, /竞品价格/);
});

test("intake notice lists assignees", () => {
  const text = formatIntakeNotice(
    [
      { botId: "bot-research", botName: "调研员", taskText: "查价格" },
      { botId: "bot-analyst", botName: "分析师", taskText: "做对比" },
    ],
    "协调官",
  );
  assert.match(text, /已接手/);
  assert.match(text, /@调研员/);
  assert.match(text, /@分析师/);
});

test("executor prompt forbids cross-bot chatter", () => {
  const a = buildExecutorPrompt({
    groupName: "产品群",
    botName: "调研员",
    taskText: "查三家竞品价格",
    userText: "做竞品对比",
    contextText: "...",
  });
  assert.match(a, /只负责/);
  assert.match(a, /查三家竞品价格/);
  assert.match(a, /不要 @ 其他 Bot/);
  assert.match(a, /不会直接出现在群聊/);
  assert.doesNotMatch(a, /不要向用户追问/);
});

test("intake prompt asks for assignments only", () => {
  const d = buildIntakePrompt({
    groupName: "产品群",
    memberListText: "@协调官、@调研员、@分析师",
    userText: "做竞品对比",
  });
  assert.match(d, /协调 Bot/);
  assert.match(d, /action":"assign"/);
  assert.match(d, /不要自己长篇作答/);
  assert.doesNotMatch(d, /不要追问用户/);
  assert.match(d, /关键信息/);
});

test("conclusion prompt requires 结果/依据/未完成", () => {
  const s = buildConclusionPrompt({
    groupName: "产品群",
    memberListText: "@协调官、@调研员",
    userText: "做竞品对比",
    processText: "[调研员] 价格已齐",
    contextText: "...",
  });
  assert.match(s, /【结果】/);
  assert.match(s, /【依据】/);
  assert.match(s, /【未完成】/);
  assert.match(s, /不要再 @ 任何 Bot/);
  assert.doesNotMatch(s, /不要让用户再追问才能用/);
  assert.match(s, /可直接发老板/);
});

test("message kind helpers", () => {
  assert.equal(isIntakeMessage({ kind: "intake", content: "已接手" }), true);
  assert.equal(isConclusionMessage({ kind: "conclusion", content: "结论" }), true);
  assert.equal(isSummaryMessage({ sender_type: "system", sender_id: "summary", sender_name: "汇总" }), true);
  assert.equal(isConclusionMessage({ sender_type: "bot", content: "普通回复" }), false);
  assert.equal(isTrivialAck("收到"), true);
});

test("per-bot partition keys differ for parallel executors", () => {
  const a = groupBotPartitionKey("g1", "bot-a");
  const b = groupBotPartitionKey("g1", "bot-b");
  assert.notEqual(a, b);
  assert.match(a, /^group:g1:bot:bot-a$/);
});

import {
  parseIntakeResult,
  selectIndependentAssignments,
  isBusySessionError,
  isClarifyMessage,
  isProcessSystemNotice,
  extractJsonObject,
} from "./group-collab.mjs";

test("parseIntakeResult clarify json", () => {
  const r = parseIntakeResult('{"action":"clarify","question":"请给出三家竞品名称？"}', [
    { member_id: "b1", display_name: "调研员" },
  ]);
  assert.equal(r.ok, true);
  assert.equal(r.action, "clarify");
  assert.match(r.question, /三家/);
});

test("parseIntakeResult assign json independent", () => {
  const members = [
    { member_id: "b1", display_name: "调研员" },
    { member_id: "b2", display_name: "分析师" },
  ];
  const r = parseIntakeResult(
    '{"action":"assign","assignments":[{"bot":"调研员","task":"整理A/B/C对比","depends_on":[]},{"bot":"分析师","task":"风险与口径","depends_on":[]}]}',
    members,
  );
  assert.equal(r.ok, true);
  assert.equal(r.action, "assign");
  assert.equal(r.assignments.length, 2);
  assert.equal(selectIndependentAssignments(r.assignments).length, 2);
});

test("parseIntakeResult does not invent fallback tasks", () => {
  const r = parseIntakeResult("我来想想怎么分", [
    { member_id: "b1", display_name: "调研员" },
    { member_id: "b2", display_name: "分析师" },
  ]);
  assert.equal(r.ok, false);
});

test("isBusySessionError recognizes 503 managed session is busy", () => {
  const err = new Error("managed session is busy");
  err.status = 503;
  assert.equal(isBusySessionError(err), true);
  const msgOnly = new Error("managed session is busy");
  assert.equal(isBusySessionError(msgOnly), true);
  const other = new Error("boom");
  other.status = 500;
  assert.equal(isBusySessionError(other), false);
});

test("clarify and process notice helpers", () => {
  assert.equal(isClarifyMessage({ sender_type: "system", sender_id: "clarify" }), true);
  assert.equal(isProcessSystemNotice({ sender_type: "system", sender_id: "system" }), true);
  assert.equal(isProcessSystemNotice({ sender_type: "system", sender_id: "intake" }), false);
  assert.ok(extractJsonObject('note {"action":"clarify","question":"x?"} trailing'));
});
