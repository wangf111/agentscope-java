import test from "node:test";
import assert from "node:assert/strict";
import {
  describeDwsSchedule,
  isWithinDwsSchedule,
  formatBeijingTime,
  triggerSourceLabel,
  actionModeLabel,
  buildDefaultDwsRouteName,
} from "./src/dwsSchedule.ts";

test("describeDwsSchedule renders clear Chinese summaries without raw expressions", () => {
  assert.equal(describeDwsSchedule("always"), "全天候（北京时间）");
  assert.equal(
    describeDwsSchedule("off_hours"),
    "仅非工作时间（工作日 18:00–次日 09:00 及周末全天，北京时间）",
  );
  assert.equal(
    describeDwsSchedule("custom", { weekdays: [1, 2, 3, 4, 5], startTime: "19:00", endTime: "08:30" }),
    "工作日（周一至周五） 19:00–次日 08:30（北京时间）",
  );
  assert.equal(
    describeDwsSchedule("custom", { weekdays: [6, 7], startTime: "10:00", endTime: "18:00" }),
    "周末（周六至周日） 10:00–18:00（北京时间）",
  );
});

test("isWithinDwsSchedule evaluates Beijing time including weekdays, weekends, and overnight spans", () => {
  // 2026-12-28 is Monday
  const monWork = new Date("2026-12-28T10:30:00+08:00");
  const monEve = new Date("2026-12-28T20:15:00+08:00");
  const sunNoon = new Date("2026-12-27T12:00:00+08:00");
  const tueEarly = new Date("2026-12-29T07:15:00+08:00");

  assert.equal(isWithinDwsSchedule("always", null, monWork), true);
  assert.equal(isWithinDwsSchedule("off_hours", null, monWork), false);
  assert.equal(isWithinDwsSchedule("off_hours", null, monEve), true);
  assert.equal(isWithinDwsSchedule("off_hours", null, sunNoon), true);

  const overnight = { weekdays: [1], startTime: "22:00", endTime: "08:00" };
  assert.equal(isWithinDwsSchedule("custom", overnight, new Date("2026-12-28T23:00:00+08:00")), true);
  assert.equal(isWithinDwsSchedule("custom", overnight, tueEarly), true);
  assert.equal(isWithinDwsSchedule("custom", overnight, monWork), false);
});

test("formatBeijingTime converts UTC ISO strings to UTC+8 Chinese display", () => {
  assert.equal(formatBeijingTime("2026-12-27T01:02:03Z"), "2026-12-27 09:02:03（北京时间）");
  assert.equal(formatBeijingTime(""), "—");
  assert.equal(triggerSourceLabel("o2o_all"), "我的钉钉单聊");
  assert.equal(actionModeLabel("direct_reply", "【AI 分身回复】"), "带「通过 AI 发送」角标直回（前缀：【AI 分身回复】）");
});

test("buildDefaultDwsRouteName generates clear Chinese names when user leaves name blank", () => {
  assert.equal(
    buildDefaultDwsRouteName("both", "科研助理", "draft_confirm"),
    "单聊+群@我 · 科研助理 · 草稿确认",
  );
  assert.equal(
    buildDefaultDwsRouteName("o2o_all", "值班助手", "direct_reply"),
    "单聊 · 值班助手 · 自动直回",
  );
  assert.equal(
    buildDefaultDwsRouteName("at_me", "", "summary_only"),
    "群@我 · 指定 Bot · 汇总提醒",
  );
});
