import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { isNearBottom, shouldStickToBottom } from "./src/stickToBottom.ts";

describe("isNearBottom", () => {
  it("treats the viewport as pinned when the remaining gap is small", () => {
    assert.equal(isNearBottom(920, 400, 1400), true);
    assert.equal(isNearBottom(1000, 400, 1400), true);
  });

  it("treats the viewport as unpinned after the user scrolls up", () => {
    assert.equal(isNearBottom(200, 400, 1400), false);
  });
});

describe("shouldStickToBottom", () => {
  it("keeps following new messages while the user is already at the bottom", () => {
    assert.equal(shouldStickToBottom({ nearBottom: true, force: false }), true);
  });

  it("does not yank the user back down after they scrolled up to read history", () => {
    assert.equal(shouldStickToBottom({ nearBottom: false, force: false }), false);
  });

  it("always jumps to the latest message after the user sends", () => {
    assert.equal(shouldStickToBottom({ nearBottom: false, force: true }), true);
  });
});
