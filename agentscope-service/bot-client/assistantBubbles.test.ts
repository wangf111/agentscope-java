import test from "node:test";
import assert from "node:assert/strict";
import {
  mergeConsecutiveAssistantMessages,
  mergeThinkingText,
  persistedCurrentTurnContent,
  suppressedHistoryBubbleIndexes,
  naturalizeAssistantText,
} from "./src/assistantBubbles.ts";

const user = (id: string, text: string) => ({ id, role: "user", name: "user", content: [{ type: "text", text }] });
const assistant = (id: string, content: any[]) => ({ id, role: "assistant", name: "assistant", content });

test("流式跨轮询去重：运行中本轮已落库 assistant 气泡被抑制，上一轮不受影响", () => {
  const messages = [
    user("u1", "你好"),
    assistant("a1", [{ type: "text", text: "你好，有什么可以帮你" }]),
    user("u2", "帮我创建一个答疑的 bot"),
    assistant("assistant-4", [
      { type: "thinking", thinking: "用户想创建 bot" },
      { type: "tool", toolUseId: "t1", toolName: "create_bot", status: "done" },
    ]),
  ];
  const suppressed = suppressedHistoryBubbleIndexes(messages, { active: true, baselineIds: new Set(["u1", "a1"]) });
  assert.deepEqual([...suppressed], [3]);
  // 结束后不再抑制，历史气泡正常显示
  assert.equal(suppressedHistoryBubbleIndexes(messages, { active: false }).size, 0);
});

test("抑制条件：发送后本轮用户消息尚未进入列表时，不误伤上一轮已结束的助手消息", () => {
  const before = [user("u1", "你好"), assistant("a1", [{ type: "text", text: "上一轮回复" }])];
  assert.equal(suppressedHistoryBubbleIndexes(before, { active: true, baselineIds: new Set(["u1", "a1"]) }).size, 0);
  // 即使没有基线（例如其它入口触发运行），最后一条是上一轮助手且其后没有新用户消息……最后一条是 assistant，
  // 但若它位于最后一条用户消息之后，仍视为本轮；因此基线是关键保护。
  const baseline = new Set(["u1", "a1"]);
  assert.equal(suppressedHistoryBubbleIndexes(before, { active: true, baselineIds: baseline }).has(1), false);
});

test("普通无工具多轮对话：结束后每轮各一条 assistant，不合并跨轮", () => {
  const messages = [
    user("u1", "一"),
    assistant("a1", [{ type: "thinking", thinking: "想一" }, { type: "text", text: "答一" }]),
    user("u2", "二"),
    assistant("a2", [{ type: "text", text: "答二" }]),
  ];
  const merged = mergeConsecutiveAssistantMessages(messages);
  assert.equal(merged.length, 4);
  assert.equal(suppressedHistoryBubbleIndexes(merged, { active: false }).size, 0);
});

test("同轮连续 assistant 合并：一个思考 + 工具步骤 + 最终正文，思考不重复拼接", () => {
  const messages = [
    user("u1", "创建 bot"),
    assistant("m1", [
      { type: "thinking", thinking: "先分析需求" },
      { type: "tool", toolUseId: "t1", toolName: "create_bot", status: "running" },
    ]),
    assistant("m2", [
      { type: "thinking", thinking: "先分析需求" },
      { type: "tool", toolUseId: "t1", toolName: "create_bot", status: "done" },
      { type: "text", text: "已创建答疑 bot" },
    ]),
  ];
  const merged = mergeConsecutiveAssistantMessages(messages);
  assert.equal(merged.length, 2);
  const content = merged[1].content as any[];
  assert.deepEqual(content.filter((b) => b.type === "thinking").map((b) => b.thinking), ["先分析需求"]);
  const tools = content.filter((b) => b.type === "tool");
  assert.equal(tools.length, 1);
  assert.equal(tools[0].status, "done");
  assert.deepEqual(content.filter((b) => b.type === "text").map((b) => b.text), ["已创建答疑 bot"]);
  assert.equal(content[0].type, "thinking");
  assert.equal(mergeThinkingText("abc", "abcdef"), "abcdef");
});

test("工具确认卡兼容：合并保留确认卡并以后到状态为准，抑制气泡不影响确认卡数据", () => {
  const messages = [
    user("u1", "执行"),
    assistant("m1", [
      { type: "thinking", thinking: "需要确认" },
      { type: "tool_confirmation", toolUseId: "c1", toolName: "shell", status: "pending" },
    ]),
    assistant("m2", [{ type: "tool_confirmation", toolUseId: "c1", toolName: "shell", status: "approved" }]),
  ];
  const merged = mergeConsecutiveAssistantMessages(messages);
  assert.equal(merged.length, 2);
  const confs = (merged[1].content as any[]).filter((b) => b.type === "tool_confirmation");
  assert.equal(confs.length, 1);
  assert.equal(confs[0].status, "approved");
  const suppressed = suppressedHistoryBubbleIndexes(merged, { active: true });
  assert.deepEqual([...suppressed], [1]);
  // 抑制只返回下标，消息内容（确认卡）保持不变
  assert.equal((merged[1].content as any[]).some((b) => b.type === "tool_confirmation"), true);
});

test("运行中抑制气泡但 MCP App 与确认卡仍渲染：渲染决策只去掉气泡本身", () => {
  const messages = [
    user("u1", "打开表单"),
    assistant("m1", [
      { type: "thinking", thinking: "打开" },
      { type: "tool", toolUseId: "t1", toolName: "open_form", status: "done", toolOutput: "{}" },
      { type: "tool_confirmation", toolUseId: "c1", toolName: "open_form", status: "pending" },
    ]),
  ];
  const suppressed = suppressedHistoryBubbleIndexes(messages, { active: true });
  const index = 1;
  const suppressBubble = suppressed.has(index);
  assert.equal(suppressBubble, true);
  const content = messages[index].content as any[];
  // 与 App.tsx 相同的渲染决策：气泡 suppressBubble ? null : bubble；确认卡与 MCP 工具块不看 suppressBubble
  const renderBubble = !suppressBubble;
  const confirmationsRendered = content.filter((b) => b.type === "tool_confirmation");
  const mcpToolsRendered = content.filter((b) => b.type === "tool" && b.toolName);
  assert.equal(renderBubble, false);
  assert.equal(confirmationsRendered.length, 1);
  assert.equal(mcpToolsRendered.length, 1);
  const fallback = persistedCurrentTurnContent(messages, suppressed);
  assert.equal(fallback.thinking, "打开");
  assert.equal(fallback.tools.length, 1);
});

test("App.tsx 接线：抑制时仍渲染确认卡与 MCP App，收尾与中断先加载历史再清 live", async () => {
  const fs = await import("node:fs");
  const src = fs.readFileSync(new URL("./src/App.tsx", import.meta.url), "utf8");
  assert.match(src, /\{suppressBubble \? null : \(/);
  assert.match(src, /\{confirmations\.map\(\(conf\) =>/);
  assert.match(src, /\{mcpTools\.map\(\(tool, toolIndex\) =>/);
  const end = src.indexOf('type === "REPLY_END"');
  const endBlock = src.slice(end, end + 700);
  assert.ok(endBlock.indexOf("await load(false)") < endBlock.indexOf('setLiveThinking("")'));
  assert.ok(endBlock.indexOf("await load(false)") < endBlock.indexOf("setBusy(false)"));
  const interrupt = src.indexOf('type === "RUN_INTERRUPTED"');
  const interruptBlock = src.slice(interrupt, interrupt + 1400);
  assert.ok(interruptBlock.indexOf("await load(false)") < interruptBlock.indexOf('setLiveThinking("")'));
  assert.ok(interruptBlock.indexOf('setLiveThinking("")') < interruptBlock.indexOf("setBusy(false)"));
});

test("对话正文中的工具 JSON 改写成自然语言", () => {
  const raw = '华大知识库个人连接器已保存，连通性测试返回："{\"tested\":true,\"ok\":true,\"testStatus\":\"passed\",\"testMessage\":\"连通正常 · 2 个工具\",\"toolCount\":2}"';
  const text = naturalizeAssistantText(raw);
  assert.equal(text.includes("{"), false);
  assert.equal(text.includes("tested"), false);
  assert.match(text, /连通性测试通过/);
  assert.equal(naturalizeAssistantText("已创建定时任务「每日战略简报」。"), "已创建定时任务「每日战略简报」。");
});
