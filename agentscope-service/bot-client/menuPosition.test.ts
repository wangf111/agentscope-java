import assert from "node:assert/strict";
import { describe, it } from "node:test";
import { placeContextMenu } from "./src/menuPosition.ts";

describe("placeContextMenu", () => {
  it("keeps the menu at the click point when there is enough room", () => {
    assert.deepEqual(
      placeContextMenu(120, 80, 180, 240, 1200, 800),
      { x: 120, y: 80 },
    );
  });

  it("flips the menu upward when the delete row would fall below the window", () => {
    const placed = placeContextMenu(160, 620, 180, 320, 1200, 800);
    assert.equal(placed.x, 160);
    assert.ok(placed.y + 320 <= 800 - 8);
    assert.ok(placed.y >= 8);
  });

  it("keeps the whole menu inside a short window", () => {
    const placed = placeContextMenu(40, 500, 180, 360, 900, 560);
    assert.ok(placed.y >= 8);
    assert.ok(placed.y + 360 <= 560 - 8);
  });
});
