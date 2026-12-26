import test from "node:test";
import assert from "node:assert/strict";
import {
  computeDailyBarMetrics,
  computeHorizontalBarWidth,
  formatTokensCompact,
  formatTokensFull,
  scopeBadgeMeta,
  validateCustomDateRange,
} from "./src/tokenUsage.ts";

test("formatTokensFull and formatTokensCompact format numbers cleanly", () => {
  assert.equal(formatTokensFull(0), "0");
  assert.equal(formatTokensFull(12580), "12,580");
  assert.equal(formatTokensCompact(850), "850");
  assert.equal(formatTokensCompact(12500), "12.5k");
  assert.equal(formatTokensCompact(1500000), "1.50M");
});

test("scopeBadgeMeta returns distinct labels for 3 scopes", () => {
  assert.equal(scopeBadgeMeta("admin").tone, "admin");
  assert.equal(scopeBadgeMeta("bot_admin").tone, "bot_admin");
  assert.equal(scopeBadgeMeta("member").tone, "member");
});

test("validateCustomDateRange validates format, ordering, and 366-day cap", () => {
  assert.equal(validateCustomDateRange("2026-12-01", "2026-12-26"), null);
  assert.ok(validateCustomDateRange("", "2026-12-26"));
  assert.ok(validateCustomDateRange("2026-02-30", "2026-03-01"));
  assert.ok(validateCustomDateRange("2026-12-26", "2026-12-20"));
  assert.ok(validateCustomDateRange("2025-01-01", "2026-12-26"));
});

test("computeDailyBarMetrics and computeHorizontalBarWidth produce bounded SVG coordinates", () => {
  const bars = computeDailyBarMetrics([
    { date: "2026-12-24", totalTokens: 450, inputTokens: 300, outputTokens: 150, callCount: 2 },
    { date: "2026-12-25", totalTokens: 1750, inputTokens: 1300, outputTokens: 450, callCount: 3 },
  ]);
  assert.equal(bars.length, 2);
  assert.equal(bars[0].shortDate, "12-24");
  assert.ok(bars[1].height > bars[0].height);
  assert.equal(computeHorizontalBarWidth(0, 100, 180), 0);
  assert.equal(computeHorizontalBarWidth(50, 100, 180), 90);
  assert.equal(computeHorizontalBarWidth(100, 100, 180), 180);
});
