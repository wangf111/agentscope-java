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
});

test("intake prompt asks for assignments only", () => {
  const d = buildIntakePrompt({
    groupName: "产品群",
    memberListText: "@协调官、@调研员、@分析师",
    userText: "做竞品对比",
  });
  assert.match(d, /协调 Bot/);
  assert.match(d, /@名字/);
  assert.match(d, /不要自己长篇作答/);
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
