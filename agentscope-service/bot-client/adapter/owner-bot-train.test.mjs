import test from "node:test";
import assert from "node:assert/strict";
import {
  botOwnerIdFromStore,
  isOwnerSelfTrainTool,
  ownerCanTrainSessionBot,
} from "./owner-bot-train.mjs";

test("owner self-train tools cover memory and rules, not create_bot", () => {
  assert.equal(isOwnerSelfTrainTool("save_bot_memory_item"), true);
  assert.equal(isOwnerSelfTrainTool("update_bot_rules"), true);
  assert.equal(isOwnerSelfTrainTool("save_bot_persona"), true);
  assert.equal(isOwnerSelfTrainTool("create_bot"), false);
  assert.equal(isOwnerSelfTrainTool("delete_bot"), false);
});

test("any bot session can create another bot", () => {
  assert.equal(
    ownerCanTrainSessionBot({
      userId: "u-owner",
      agentId: "qa-bot",
      ownerId: "u-owner",
      toolName: "create_bot",
      isPrimary: false,
    }).ok,
    true,
  );
  assert.equal(
    ownerCanTrainSessionBot({
      userId: "visitor",
      agentId: "qa-bot",
      ownerId: "u-owner",
      toolName: "create_bot",
      isPrimary: false,
    }).ok,
    true,
  );
});

test("bot owner id comes from profile first, then listing publisher", () => {
  const store = {
    state: {
      profiles: { "bot-a": { owner_id: "u-owner" } },
      listings: [{ agent_id: "bot-b", owner_id: "u-pub" }],
    },
  };
  assert.equal(botOwnerIdFromStore(store, "bot-a"), "u-owner");
  assert.equal(botOwnerIdFromStore(store, "bot-b"), "u-pub");
  assert.equal(botOwnerIdFromStore(store, "bot-missing"), "");
});

test("owner can train the current non-primary bot, visitors and other tools cannot", () => {
  assert.deepEqual(
    ownerCanTrainSessionBot({
      userId: "u-owner",
      agentId: "qa-bot",
      ownerId: "u-owner",
      toolName: "save_bot_memory_item",
      isPrimary: false,
    }),
    { ok: true, forceBotId: "qa-bot" },
  );
  assert.equal(
    ownerCanTrainSessionBot({
      userId: "visitor",
      agentId: "qa-bot",
      ownerId: "u-owner",
      toolName: "save_bot_memory_item",
      isPrimary: false,
    }).ok,
    false,
  );
  assert.equal(
    ownerCanTrainSessionBot({
      userId: "u-owner",
      agentId: "qa-bot",
      ownerId: "u-owner",
      toolName: "delete_bot",
      isPrimary: false,
    }).ok,
    false,
  );
  assert.equal(
    ownerCanTrainSessionBot({
      userId: "u-owner",
      agentId: "main-bot",
      ownerId: "u-owner",
      toolName: "create_bot",
      isPrimary: true,
    }).ok,
    true,
  );
});
