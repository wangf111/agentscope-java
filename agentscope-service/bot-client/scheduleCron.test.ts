import { describe, it } from "node:test";
import assert from "node:assert/strict";
import {
  buildCronFromVisual,
  defaultVisualSchedule,
  describeScheduleHuman,
  parseCronToVisual,
  formatBeijingDateTime,
} from "./src/scheduleCron.ts";

describe("scheduleCron visual <-> 5-field cron", () => {
  it("builds and parses daily schedule with Chinese summary", () => {
    const cfg = { ...defaultVisualSchedule(), frequency: "daily" as const, hour: 8, minute: 30 };
    const cron = buildCronFromVisual(cfg);
    assert.equal(cron, "30 8 * * *");
    const parsed = parseCronToVisual(cron);
    assert.equal(parsed.frequency, "daily");
    assert.equal(parsed.hour, 8);
    assert.equal(parsed.minute, 30);
    assert.equal(describeScheduleHuman(cron), "每天 08:30（北京时间）");
  });

  it("builds and parses weekdays schedule", () => {
    const cfg = { ...defaultVisualSchedule(), frequency: "weekdays" as const, hour: 9, minute: 0 };
    const cron = buildCronFromVisual(cfg);
    assert.equal(cron, "0 9 * * 1-5");
    const parsed = parseCronToVisual(cron);
    assert.equal(parsed.frequency, "weekdays");
    assert.equal(parsed.hour, 9);
    assert.equal(parsed.minute, 0);
    assert.equal(describeScheduleHuman(cron), "每个工作日 09:00（北京时间）");
  });

  it("builds and parses weekly multi-day schedule including Sunday (7 <-> 0)", () => {
    const cfg = {
      ...defaultVisualSchedule(),
      frequency: "weekly" as const,
      hour: 18,
      minute: 15,
      weekdays: [7, 1, 3],
    };
    const cron = buildCronFromVisual(cfg);
    assert.equal(cron, "15 18 * * 1,3,0");
    const parsed = parseCronToVisual(cron);
    assert.equal(parsed.frequency, "weekly");
    assert.equal(parsed.hour, 18);
    assert.equal(parsed.minute, 15);
    assert.deepEqual(parsed.weekdays, [1, 3, 7]);
    assert.equal(describeScheduleHuman(cron), "每周一、周三、周日 18:15（北京时间）");
  });

  it("builds and parses monthly schedule (1..28)", () => {
    const cfg = { ...defaultVisualSchedule(), frequency: "monthly" as const, hour: 10, minute: 5, monthDay: 15 };
    const cron = buildCronFromVisual(cfg);
    assert.equal(cron, "5 10 15 * *");
    const parsed = parseCronToVisual(cron);
    assert.equal(parsed.frequency, "monthly");
    assert.equal(parsed.monthDay, 15);
    assert.equal(describeScheduleHuman(cron), "每月 15 号 10:05（北京时间）");
  });

  it("builds and parses interval_hours schedule", () => {
    const cfg = { ...defaultVisualSchedule(), frequency: "interval_hours" as const, minute: 0, intervalHours: 4 };
    const cron = buildCronFromVisual(cfg);
    assert.equal(cron, "0 */4 * * *");
    const parsed = parseCronToVisual(cron);
    assert.equal(parsed.frequency, "interval_hours");
    assert.equal(parsed.intervalHours, 4);
    assert.equal(describeScheduleHuman(cron), "每隔 4 小时执行一次（北京时间）");
  });

  it("falls back cleanly to custom frequency for complex cron expressions", () => {
    const complex = "*/15 9-18 * 1-6 1-5";
    const parsed = parseCronToVisual(complex, "UTC");
    assert.equal(parsed.frequency, "custom");
    assert.equal(parsed.customCron, complex);
    assert.equal(buildCronFromVisual(parsed), complex);
    assert.equal(describeScheduleHuman(complex, "UTC"), "自定义计划（*/15 9-18 * 1-6 1-5 · UTC）");
  });
});

describe("formatBeijingDateTime", () => {
  it("formats UTC ISO timestamps as Asia/Shanghai Beijing time", () => {
    assert.equal(formatBeijingDateTime("2026-12-26T17:15:18Z"), "2026-12-27 01:15:18（北京时间）");
    assert.equal(formatBeijingDateTime(""), "—");
  });
});
