import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  durationBetweenMs,
  formatTurnDuration,
  lastUserStartedAt,
  liveTurnDurationMs,
  turnDurationLabel,
} from "./src/turnDuration.ts";

describe("turn duration", () => {
  it("formats seconds and minutes the way the chat reply shows them", () => {
    assert.equal(formatTurnDuration(0), "0秒");
    assert.equal(formatTurnDuration(33400), "33秒");
    assert.equal(formatTurnDuration(210000), "3分30秒");
    assert.equal(formatTurnDuration(120000), "2分");
    assert.equal(formatTurnDuration(null), "");
  });

  it("labels running and finished turns", () => {
    assert.equal(turnDurationLabel(12000, true), "已用时 12秒");
    assert.equal(turnDurationLabel(33000, false), "用时 33秒");
    assert.equal(turnDurationLabel(null, true), "");
  });

  it("computes duration only from reliable timestamps", () => {
    assert.equal(durationBetweenMs("2026-12-31T15:42:58.000Z", "2026-12-31T15:43:31.000Z"), 33000);
    assert.equal(durationBetweenMs("", "2026-12-31T15:43:31.000Z"), null);
    assert.equal(durationBetweenMs("t1", "t2"), null);
  });

  it("uses the latest user message as the live turn start", () => {
    assert.equal(
      lastUserStartedAt([
        { role: "user", created_at: "2026-12-31T15:32:00.000Z" },
        { role: "assistant", created_at: "2026-12-31T15:32:50.000Z" },
        { role: "user", created_at: "2026-12-31T15:42:58.000Z" },
      ]),
      "2026-12-31T15:42:58.000Z",
    );
    assert.equal(liveTurnDurationMs("2026-12-31T15:42:58.000Z", Date.parse("2026-12-31T15:43:10.000Z")), 12000);
  });
});
