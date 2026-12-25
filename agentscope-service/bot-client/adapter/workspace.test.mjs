import test from "node:test";
import assert from "node:assert/strict";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { prepareWorkspace, readMemory, rememberTurn } from "./workspace.mjs";

test("writes conversation notes into Memory after a bot turn", () => {
  const root = fs.mkdtempSync(path.join(os.tmpdir(), "bot-memory-"));
  prepareWorkspace(root);
  rememberTurn(root, {
    userText: "请记住我喜欢先给结论",
    assistantText: "结论：已记下你的偏好。",
  });
  const memory = readMemory(root);
  assert.match(memory.index, /conversation\.md/);
  assert.match(memory.files.find((file) => file.name === "conversation.md")?.content || "", /请记住我喜欢先给结论/);
  assert.match(memory.files.find((file) => file.name === "conversation.md")?.content || "", /结论：已记下你的偏好/);
});
