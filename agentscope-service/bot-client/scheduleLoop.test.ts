import test from "node:test";
import assert from "node:assert/strict";
import {
  buildCreateSchedulePayload,
  buildEditSchedulePayload,
  formatScheduleRunOutput,
  formatScheduleRunStatus,
  formatScheduleRunTime,
  readSchedulePrompt,
} from "./src/scheduleLoop.ts";

test("buildCreateSchedulePayload defaults enabled=true and preserves prompt", () => {
  const payload = buildCreateSchedulePayload({
    name: "每日研发早报",
    prompt: "汇总今日重点、阻塞项和跟进人",
    cron: "0 9 * * 1-5",
    timezone: "Asia/Shanghai",
    agentId: "bot-001",
    enabled: true,
  });
  assert.equal(payload.name, "每日研发早报");
  assert.equal(payload.prompt, "汇总今日重点、阻塞项和跟进人");
  assert.equal(payload.enabled, true);
  assert.equal(payload.cron_expression, "0 9 * * 1-5");
  assert.equal(payload.agent_id, "bot-001");
});

test("buildEditSchedulePayload updates prompt, cron, and enabled flag", () => {
  const payload = buildEditSchedulePayload({
    name: "工作日早报",
    prompt: "更新后的指令",
    cron: "30 9 * * 1-5",
    timezone: "Asia/Shanghai",
    enabled: false,
  });
  assert.equal(payload.name, "工作日早报");
  assert.equal(payload.prompt, "更新后的指令");
  assert.equal(payload.enabled, false);
  assert.equal(payload.cron_expression, "30 9 * * 1-5");
});

test("formatScheduleRunTime handles both snake_case and camelCase timestamps", () => {
  const t1 = formatScheduleRunTime({ created_at: "2027-01-02T01:00:00Z" });
  const t2 = formatScheduleRunTime({ createdAt: "2027-01-02T01:00:00Z" });
  assert.ok(t1.includes("2027-01-02") && t1.includes("09:00"));
  assert.equal(t1, t2);
  assert.equal(formatScheduleRunTime({}), "—");
});

test("formatScheduleRunOutput preserves long outputs past 1200 chars without truncating", () => {
  const longText = "早报正文内容。".repeat(300) + "END_OF_REPORT";
  assert.ok(longText.length > 1200);
  const formatted = formatScheduleRunOutput(longText);
  assert.equal(formatted, longText);
  assert.ok(formatted.endsWith("END_OF_REPORT"));
});

test("readSchedulePrompt and formatScheduleRunStatus", () => {
  assert.equal(readSchedulePrompt({ data: { prompt: "巡检指令" } }), "巡检指令");
  assert.equal(formatScheduleRunStatus("completed"), "已完成");
  assert.equal(formatScheduleRunStatus("failed"), "执行失败");
});
