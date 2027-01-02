import test from "node:test";
import assert from "node:assert/strict";
import { createdBotAvailability, createdBotsFromContent } from "./src/createdBot.ts";

test("流式结束后的历史消息：从 create_bot 工具结果提取新 Bot id 与名称", () => {
  const content = [
    { type: "thinking", thinking: "创建" },
    {
      type: "tool",
      toolName: "create_bot",
      status: "done",
      toolOutput: "操作已完成，Bot 周报助手，Bot id：ag-weekly-1。",
    },
    { type: "text", text: "已创建周报助手，可以点击「打开新 Bot」。" },
  ];
  assert.deepEqual(createdBotsFromContent(content), [{ id: "ag-weekly-1", name: "周报助手" }]);
});

test("整页刷新后从后端事件重建的历史：结构化输出与预览字段都能解析", () => {
  const structured = [
    { type: "tool", toolName: "create_bot", status: "done", toolOutput: { ok: true, bot: { id: "ag-2", name: "答疑" } } },
  ];
  assert.deepEqual(createdBotsFromContent(structured), [{ id: "ag-2", name: "答疑" }]);
  const preview = [
    { type: "tool", toolName: "create_bot", status: "done", toolOutputPreview: "操作已完成，Bot 答疑，Bot id：ag-3。" },
  ];
  assert.deepEqual(createdBotsFromContent(preview), [{ id: "ag-3", name: "答疑" }]);
});

test("失败、进行中或其它工具不渲染打开按钮", () => {
  assert.deepEqual(
    createdBotsFromContent([
      { type: "tool", toolName: "create_bot", status: "error", toolOutput: "操作未执行。Bot id：ag-x。" },
      { type: "tool", toolName: "create_bot", status: "running" },
      { type: "tool", toolName: "rename_bot", status: "done", toolOutput: "Bot id：ag-y。" },
      { type: "text", text: "Bot id：ag-z。" },
    ]),
    [],
  );
});

test("Bot 后来被删除时标记为不可打开，仍在列表中时使用最新名称", () => {
  const bot = { id: "ag-2", name: "答疑" };
  assert.deepEqual(createdBotAvailability(bot, [{ agent_id: "ag-2", name: "答疑新名" }]), {
    available: true,
    name: "答疑新名",
  });
  assert.deepEqual(createdBotAvailability(bot, [{ agent_id: "other", name: "别的" }]), {
    available: false,
    name: "答疑",
  });
  assert.equal(createdBotAvailability(bot, undefined).available, true);
});
