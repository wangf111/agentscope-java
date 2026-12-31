import assert from "node:assert/strict";
import { describe, it } from "node:test";
import {
  defaultBotAvatar,
  encodeBotAvatar,
  parseBotAvatar,
  resolveBotAvatar,
} from "./src/botAvatarSpec.ts";

describe("botAvatar", () => {
  it("round-trips shape and color tokens", () => {
    const token = encodeBotAvatar({ shape: "hex", color: "#8b5cf6" });
    assert.equal(token, "botface:v1:hex:#8b5cf6");
    assert.deepEqual(parseBotAvatar(token), { shape: "hex", color: "#8b5cf6" });
  });

  it("falls back to a stable generated face when no avatar is stored", () => {
    const first = defaultBotAvatar("答疑bot");
    const second = defaultBotAvatar("答疑bot");
    assert.deepEqual(first, second);
    assert.deepEqual(resolveBotAvatar("答疑bot", ""), first);
  });

  it("keeps uploaded image urls", () => {
    assert.deepEqual(resolveBotAvatar("文档", "https://example.com/a.png"), { image: "https://example.com/a.png" });
  });
});
