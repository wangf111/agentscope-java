import test from "node:test";
import assert from "node:assert/strict";
import { privateChatTitle, scopedChatTitle, sessionStoreKey } from "./sessions.mjs";

test("keeps private, group and thread chats on separate store keys", () => {
  assert.equal(sessionStoreKey("admin", "bot-1"), "admin:bot-1");
  assert.equal(sessionStoreKey("admin", "bot-1", "group:g1"), "admin:bot-1:group:g1");
  assert.equal(sessionStoreKey("admin", "bot-1", "thread:t1"), "admin:bot-1:thread:t1");
  assert.equal(privateChatTitle("文档"), "Bot 对话");
  assert.equal(scopedChatTitle("group", "g1", "文档"), "Bot 群聊 g1 文档");
  assert.equal(scopedChatTitle("thread", "t1", "文档"), "Bot 互聊 t1 文档");
});
